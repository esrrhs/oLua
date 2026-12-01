package main

import (
	"os"
	"strings"
	"testing"
)

func optimizeWithFlags(t *testing.T, source string, enable func()) string {
	t.Helper()
	var got string
	withPassFlags(t, enable, func() {
		gfilename = "licm_ctor.lua"
		goptcount = 0
		gfilecontent = strings.Split(strings.TrimSuffix(source, "\n"), "\n")
		if err := runOptLuaIterations(); err != nil {
			t.Fatalf("optimize: %v\n%s", err, strings.Join(gfilecontent, "\n"))
		}
		got = strings.Join(gfilecontent, "\n") + "\n"
	})
	return got
}

func loopBodyOfFor(src string) string {
	start := strings.Index(src, "for ")
	if start < 0 {
		return ""
	}
	do := strings.Index(src[start:], " do\n")
	if do < 0 {
		return ""
	}
	bodyStart := start + do + len(" do\n")
	end := strings.LastIndex(src, "\nend")
	if end < bodyStart {
		return src[bodyStart:]
	}
	return src[bodyStart:end]
}

func TestLicmHoistsLoopLocalLiteralConstructor(t *testing.T) {
	src := `local function f()
    local sum=0
    for i=1,10 do
        local record={x=2,y=3,meta={weight=5}}
        sum=sum+record.x+record.y+record.meta.weight
    end
    return sum
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	if !strings.Contains(got, "local record") || !strings.Contains(got, "{x=2,y=3,meta={weight=5}} -- opt by oLua") {
		t.Fatalf("expected hoisted constructor, got:\n%s", got)
	}
	head := got[:strings.Index(got, "for i=1,10 do")]
	if !strings.Contains(head, "local record") || !strings.Contains(head, "{x=2,y=3,meta={weight=5}}") {
		t.Fatalf("constructor should sit before the loop, got:\n%s", got)
	}
	if !strings.Contains(head, "record_meta_weight") || !strings.Contains(head, "record.meta.weight") ||
		!strings.Contains(head, "record_x") || !strings.Contains(head, "record.x") ||
		!strings.Contains(head, "record_y") || !strings.Contains(head, "record.y") {
		t.Fatalf("expected threshold-1 field caches before the loop, got:\n%s", got)
	}
	body := loopBodyOfFor(got)
	if strings.Contains(body, "local record") || strings.Contains(body, "{x=2") || strings.Contains(body, "record.x") || strings.Contains(body, "record.meta") {
		t.Fatalf("loop body still allocates or reads fields, body:\n%s\nfull:\n%s", body, got)
	}
	if !strings.Contains(body, "record_x") || !strings.Contains(body, "record_y") || !strings.Contains(body, "record_meta_weight") {
		t.Fatalf("loop body should use cached field locals, body:\n%s", body)
	}
}

func TestLicmCtorHoistAcceptsMergedConstructor(t *testing.T) {
	data, err := os.ReadFile("testdata/bench/constructor_records.lua")
	if err != nil {
		t.Fatal(err)
	}
	got := optimizeWithFlags(t, string(data), func() {
		*opt_table_constructor = true
		*opt_licm = true
	})
	assertConstructorRecordsHoisted(t, got)
}

func TestLicmCtorHoistFullSafeFlags(t *testing.T) {
	data, err := os.ReadFile("testdata/bench/constructor_records.lua")
	if err != nil {
		t.Fatal(err)
	}
	got := optimizeSource(t, string(data), 31)
	assertConstructorRecordsHoisted(t, got)
	if optimizeSource(t, got, 31) != got {
		t.Fatal("constructor_records hoist is not idempotent")
	}
}

func TestLicmDoesNotHoistEmptyCtorWritesWithoutMerge(t *testing.T) {
	data, err := os.ReadFile("testdata/bench/constructor_records.lua")
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	got := optimizeWithFlags(t, original, func() { *opt_licm = true })
	if got != original && !strings.HasSuffix(original, "\n") {
		if got != original+"\n" && got != original {
			// compare ignoring a possible trailing newline added by join
		}
	}
	if !strings.Contains(loopBodyOfFor(got), "local record={}") || !strings.Contains(loopBodyOfFor(got), "record.x=2") {
		t.Fatalf("merge-off must not hoist empty constructor + writes, got:\n%s", got)
	}
	if strings.Contains(got[:strings.Index(got, "for i=1,100000 do")], "local record=") {
		t.Fatalf("constructor escaped the loop without merge, got:\n%s", got)
	}
}

func TestInvoiceBatchUnchangedByCtorHoist(t *testing.T) {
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

func TestLicmCtorHoistSkipsEscapes(t *testing.T) {
	cases := map[string]string{
		"rawequal": `local function f()
    local prev,same,sum=nil,0,0
    for i=1,3 do
        local record={x=2,y=3}
        if prev and rawequal(prev,record) then same=same+1 end
        prev=record
        sum=sum+record.x
    end
    return sum,same
end
`,
		"eq": `local function f()
    local prev,same,sum=nil,0,0
    for i=1,3 do
        local record={x=2,y=3}
        if prev and record==prev then same=same+1 end
        prev=record
        sum=sum+record.x
    end
    return sum,same
end
`,
		"alias": `local function f()
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        local a=record
        sum=sum+a.x+record.y
    end
    return sum
end
`,
		"call": `local function f()
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        sum=sum+foo(record)+record.y
    end
    return sum
end
`,
		"store": `local function f()
    local box,sum={},0
    for i=1,3 do
        local record={x=2,y=3}
        box[i]=record
        sum=sum+record.x
    end
    return sum
end
`,
		"closure": `local function f()
    local fns,sum={},0
    for i=1,3 do
        local record={x=2,y=3}
        fns[i]=function() return record.x end
        sum=sum+record.x
    end
    return sum
end
`,
		"mutate": `local function f()
    local sum=0
    for i=1,10 do
        local record={x=2,y=3}
        record.x=i
        sum=sum+record.x+record.y
    end
    return sum
end
`,
		"in_if": `local function f()
    local sum=0
    for i=1,10 do
        if i>0 then
            local record={x=2,y=3}
            sum=sum+record.x+record.y
        end
    end
    return sum
end
`,
		"hash": `local function f()
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        sum=sum+record.x+#record
    end
    return sum
end
`,
		"method": `local function f()
    local sum=0
    for i=1,1 do
        local record={x=2,y=3}
        sum=sum+record.x
        record:missing()
    end
    return sum
end
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			got := optimizeWithFlags(t, src, func() { *opt_licm = true })
			if strings.Contains(got, "-- opt by oLua") {
				t.Fatalf("should not hoist escaped/invalid constructor, got:\n%s", got)
			}
		})
	}
}

func TestLicmCtorHoistRenamesToAvoidOuterShadow(t *testing.T) {
	src := `local function f()
    local record={x=9,y=9}
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        sum=sum+record.x+record.y
    end
    return sum,record.x
end
`
	got := optimizeWithFlags(t, src, func() { *opt_licm = true })
	if !strings.Contains(got, "-- opt by oLua") {
		t.Fatalf("expected hoist with a unique name, got:\n%s", got)
	}
	head := got[:strings.Index(got, "for i=1,3 do")]
	if strings.Contains(head, "\n    local record={x=2,y=3}") {
		t.Fatalf("must not reuse the outer record name, got:\n%s", got)
	}
	if !strings.Contains(head, "local record_1") || !strings.Contains(head, "{x=2,y=3} -- opt by oLua") {
		t.Fatalf("expected unique hoisted name, got:\n%s", got)
	}
	if !strings.Contains(got, "return sum,record.x") {
		t.Fatalf("outer record uses after the loop must stay, got:\n%s", got)
	}
}

func assertConstructorRecordsHoisted(t *testing.T, got string) {
	t.Helper()
	idx := strings.Index(got, "for i=1,100000 do")
	if idx < 0 {
		t.Fatalf("missing loop, got:\n%s", got)
	}
	head, body := got[:idx], loopBodyOfFor(got)
	if !strings.Contains(head, "local record") || !strings.Contains(head, "-- opt by oLua") || !strings.Contains(head, "weight") {
		t.Fatalf("expected hoisted record constructor before the loop, head:\n%s\nfull:\n%s", head, got)
	}
	if !strings.Contains(head, "record_meta_weight") || !strings.Contains(head, "record.meta.weight") {
		t.Fatalf("expected field cache of record.meta.weight, got:\n%s", got)
	}
	if strings.Contains(body, "local record") || strings.Contains(body, "record={") || strings.Contains(body, "record.x=") {
		t.Fatalf("loop body still allocates the record, body:\n%s\nfull:\n%s", body, got)
	}
}
