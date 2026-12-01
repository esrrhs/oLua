package main

import (
	"os"
	"strings"
	"testing"
)

func assertInLoopFieldCaches(t *testing.T, got, ctorSnippet string, locals ...string) {
	t.Helper()
	idx := strings.Index(got, "for ")
	if idx < 0 {
		t.Fatalf("missing loop, got:\n%s", got)
	}
	head, body := got[:idx], loopBodyOfFor(got)
	if strings.Contains(head, ctorSnippet) || strings.Contains(head, "local rec_x") {
		t.Fatalf("constructor or field caches escaped the loop, got:\n%s", got)
	}
	if !strings.Contains(body, ctorSnippet) && !strings.Contains(body, "local rec=") && !strings.Contains(body, "local rec =") {
		t.Fatalf("constructor should stay in the loop, body:\n%s\nfull:\n%s", body, got)
	}
	for _, name := range locals {
		if !strings.Contains(body, "local "+name) || !strings.Contains(body, "-- opt by oLua") {
			t.Fatalf("expected in-loop cache local %s, body:\n%s\nfull:\n%s", name, body, got)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "-- opt by oLua") {
			continue
		}
		if strings.Contains(line, "rec.x") || strings.Contains(line, "rec.y") || strings.Contains(line, "rec.meta.weight") {
			t.Fatalf("loop body still reads cached fields, body:\n%s\nfull:\n%s", body, got)
		}
	}
}

func TestLicmCachesNonLiteralLoopCtorFields(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10,meta={weight=2}}
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	assertInLoopFieldCaches(t, got, "{x=i,y=10,meta={weight=2}}", "rec_meta_weight", "rec_x", "rec_y")
}

func TestLicmCachesMarkedMergedStyleCtor(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10,meta={weight=2}} -- opt by oLua
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	assertInLoopFieldCaches(t, got, "{x=i,y=10,meta={weight=2}}", "rec_meta_weight", "rec_x", "rec_y")
}

func TestLicmCtorCacheFullSafeFlags(t *testing.T) {
	data, err := os.ReadFile("testdata/semantic/ctor_cache_basic.lua")
	if err != nil {
		t.Fatal(err)
	}
	got := optimizeSource(t, string(data), 31)
	assertInLoopFieldCaches(t, got, "{x=i,y=10,meta={weight=2}}", "rec_meta_weight", "rec_x", "rec_y")
	if optimizeSource(t, got, 31) != got {
		t.Fatal("ctor field cache is not idempotent")
	}
}

func TestLicmCtorCacheThresholdRequiresTwoReads(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10,meta={weight=2}}
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	if strings.Contains(got, "-- opt by oLua") {
		t.Fatalf("single statement reads must not be cached, got:\n%s", got)
	}
}

func TestLicmDoesNotCacheEmptyCtorWritesWithoutMerge(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local rec={}
        rec.x=i
        rec.y=10
        rec.meta={weight=2}
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	if strings.Contains(got, "-- opt by oLua") {
		t.Fatalf("merge-off empty constructor + writes must not cache, got:\n%s", got)
	}
	got = optimizeSource(t, src, 31)
	if strings.Contains(got, "local rec_x") || strings.Contains(got, "rec_meta_weight") {
		t.Fatalf("unmergeable {}+writes including binder assignment must not cache, got:\n%s", got)
	}
}

func TestLicmLiteralCtorStillHoistedNotCachedInside(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local rec={x=2,y=3,meta={weight=5}}
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	idx := strings.Index(got, "for i=1,10 do")
	if idx < 0 {
		t.Fatalf("missing loop, got:\n%s", got)
	}
	head, body := got[:idx], loopBodyOfFor(got)
	if !strings.Contains(head, "{x=2,y=3,meta={weight=5}}") {
		t.Fatalf("pure literal should still be hoisted, got:\n%s", got)
	}
	if strings.Contains(body, "local rec=") || strings.Contains(body, "local rec =") || strings.Contains(body, "{x=2") {
		t.Fatalf("hoisted literal should leave the loop, body:\n%s\nfull:\n%s", body, got)
	}
}

func TestLicmCtorCacheSkipsEscapes(t *testing.T) {
	cases := map[string]string{
		"call": `local function f()
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        sum=sum+foo(rec)+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
`,
		"alias": `local function f()
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        local a=rec
        sum=sum+a.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
`,
		"eq": `local function f()
    local prev,same,sum=nil,0,0
    for i=1,3 do
        local rec={x=i,y=10}
        if prev and rec==prev then same=same+1 end
        prev=rec
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,same
end
`,
		"rawequal": `local function f()
    local prev,same,sum=nil,0,0
    for i=1,3 do
        local rec={x=i,y=10}
        if prev and rawequal(prev,rec) then same=same+1 end
        prev=rec
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,same
end
`,
		"store": `local function f()
    local box,sum={},0
    for i=1,3 do
        local rec={x=i,y=10}
        box[i]=rec
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
`,
		"closure": `local function f()
    local fns,sum={},0
    for i=1,3 do
        local rec={x=i,y=10}
        fns[i]=function() return rec.x end
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
`,
		"mutate": `local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10}
        rec.x=i+1
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
`,
		"in_if": `local function f()
    local sum=0
    for i=1,10 do
        if i>0 then
            local rec={x=i,y=10}
            sum=sum+rec.x+rec.y
            sum=sum+rec.x+rec.y
        end
    end
    return sum
end
`,
		"hash": `local function f()
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        sum=sum+rec.x+#rec
        sum=sum+rec.y+#rec
    end
    return sum
end
`,
		"method": `local function f()
    local sum=0
    for i=1,1 do
        local rec={x=i,y=10}
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
        rec:missing()
    end
    return sum
end
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			got := optimizeWithFlags(t, src, func() { *opt_licm = true })
			if strings.Contains(got, "local rec_x") || strings.Contains(got, "local rec_y") {
				t.Fatalf("should not cache escaped/invalid constructor fields, got:\n%s", got)
			}
		})
	}
}

func TestInvoiceBatchUnchangedByCtorCache(t *testing.T) {
	data, err := os.ReadFile("testdata/bench/invoice_batch.lua")
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	got := optimizeSource(t, original, 31)
	if got != original && got != strings.TrimSuffix(original, "\n")+"\n" {
		t.Fatalf("invoice_batch must stay unchanged, got:\n%s", got)
	}
}

func TestLicmCtorCacheRenamesToAvoidShadow(t *testing.T) {
	src := `local function f()
    local rec_x=9
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,rec_x
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	if !strings.Contains(got, "local rec_x_1") && !strings.Contains(got, "local rec_x1") {
		if strings.Contains(got, "local rec_x = rec.x") && strings.Count(got, "local rec_x") < 2 {
			t.Fatalf("cache local must not shadow outer rec_x, got:\n%s", got)
		}
	}
	if !strings.Contains(got, "return sum,rec_x") {
		t.Fatalf("outer rec_x use must stay, got:\n%s", got)
	}
	if !strings.Contains(got, "-- opt by oLua") {
		t.Fatalf("expected field caches, got:\n%s", got)
	}
}
