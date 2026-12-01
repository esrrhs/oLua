package main

import (
	"strings"
	"testing"

	"github.com/milochristiansen/lua/ast"
)

func firstFuncDecl(t *testing.T, src string) *ast.FuncDecl {
	t.Helper()
	block, err := parseSource(src)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, src)
	}
	var fd *ast.FuncDecl
	f := lua_visitor{f: func(n ast.Node, ok *bool) {
		if n == nil || fd != nil {
			return
		}
		if d, is := n.(*ast.FuncDecl); is {
			fd = d
			*ok = false
		}
	}}
	for _, s := range block {
		ast.Walk(&f, s)
		if fd != nil {
			break
		}
	}
	if fd == nil {
		t.Fatal("no FuncDecl")
	}
	gfilecontent = strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	gfilename = "private_proof.lua"
	return fd
}

func lastFuncDecl(t *testing.T, src string) *ast.FuncDecl {
	t.Helper()
	block, err := parseSource(src)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, src)
	}
	var fd *ast.FuncDecl
	f := lua_visitor{f: func(n ast.Node, ok *bool) {
		if n == nil {
			return
		}
		if d, is := n.(*ast.FuncDecl); is {
			fd = d
		}
	}}
	for _, s := range block {
		ast.Walk(&f, s)
	}
	if fd == nil {
		t.Fatal("no FuncDecl")
	}
	gfilecontent = strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	gfilename = "private_proof.lua"
	return fd
}

func TestPrivateTablePathsAllowsBreakAndScalarCalls(t *testing.T) {
	src := `local function f()
    local cfg={weight={x=2,y=3}}
    local sum=0
    for i=1,10 do
        if i>8 then
            break
        end
        sum=sum+cfg.weight.x
        sum=sum+cfg.weight.y
        sum=sum+math.floor(sum)
        print(cfg.weight.x)
        sum=sum+helper(sum)
    end
    return sum,cfg
end
`
	proven := privateTablePaths(firstFuncDecl(t, src))
	if proven == nil {
		t.Fatal("expected a proof, got hard skip")
	}
	for _, path := range []string{"cfg.weight", "cfg.weight.x", "cfg.weight.y"} {
		if proven[path] == 0 {
			t.Errorf("expected proven path %s, got %v", path, proven)
		}
	}
}

func TestPrivateTablePathsUnprovesEscapesOnly(t *testing.T) {
	src := `local function f()
    local cfg={x=2,y=3}
    local other={weight={x=4,y=5}}
    local sum=other.weight.x+other.weight.y
    foo(cfg)
    return sum,other.weight.x
end
`
	proven := privateTablePaths(firstFuncDecl(t, src))
	if proven == nil {
		t.Fatal("expected a proof, got hard skip")
	}
	if proven["cfg.x"] != 0 || proven["cfg"] != 0 {
		t.Errorf("escaped cfg should be unproven, got %v", proven)
	}
	if proven["other.weight.x"] == 0 {
		t.Errorf("unrelated other should stay proven, got %v", proven)
	}
}

func TestPrivateTablePathsRejectsCaptureWriteStore(t *testing.T) {
	cases := []string{
		`local function f()
    local cfg={x=2,y=3}
    local function bump() cfg.x=1 end
    return cfg.x+cfg.y+cfg.x
end
`,
		`local function f()
    local cfg={x=2,y=3}
    cfg.x=7
    return cfg.x+cfg.y+cfg.x
end
`,
		`local function f()
    local cfg={x=2,y=3}
    local box={t=cfg}
    return cfg.x+cfg.y+box.t.x
end
`,
		`local function f()
    local cfg={x=2,y=3}
    setmetatable(cfg, {})
    return cfg.x+cfg.y+cfg.x
end
`,
		`local function f()
    local cfg={weight={x=2,y=3}}
    foo(cfg.weight)
    return cfg.weight.x+cfg.weight.y
end
`,
		`local function f()
    local cfg={x=2,y=3}
    cfg:missing()
    return cfg.x+cfg.y+cfg.x
end
`,
		`local function f()
    local cfg={x=2,y=3}
    local n=#cfg
    return cfg.x+cfg.y+n
end
`,
	}
	for i, src := range cases {
		proven := privateTablePaths(firstFuncDecl(t, src))
		if proven["cfg.x"] != 0 || proven["cfg.weight.x"] != 0 {
			t.Errorf("case %d should unprove cfg, got %v", i, proven)
		}
	}
}

func TestPrivateTablePathsHardSkipGoto(t *testing.T) {
	src := `local function f()
    local cfg={x=2,y=3}
    goto done
    ::done::
    return cfg.x+cfg.y+cfg.x
end
`
	if proven := privateTablePaths(firstFuncDecl(t, src)); proven != nil {
		t.Errorf("goto/label should hard-skip the function, got %v", proven)
	}
}

func TestPrivateTablePathsInvoiceStillUnproven(t *testing.T) {
	data, err := readFileLines("testdata/bench/invoice_batch.lua")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.Join(data, "\n") + "\n"
	proven := privateTablePaths(lastFuncDecl(t, src))
	if proven == nil {
		return
	}
	for path := range proven {
		if strings.HasPrefix(path, "rows") || strings.HasPrefix(path, "row") {
			t.Errorf("invoice_batch should not prove array/iterator paths, got %v", proven)
		}
	}
}
