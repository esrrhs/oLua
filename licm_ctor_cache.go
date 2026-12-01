package main

import (
	"log"
	"sort"
	"strings"

	"github.com/milochristiansen/lua/ast"
)

// tryCacheLoopCtorFields caches static dotted scalar field reads of a loop-local
// private constructor that cannot be hoisted (typically because field values
// depend on loop binders or other non-literals). Caches are inserted after the
// constructor, still inside the loop. The read threshold is the same clamped
// LICM threshold (>= 2). One constructor per round.
func tryCacheLoopCtorFields(loopStmt ast.Stmt, body []ast.Stmt, binders map[string]bool, func_decl *ast.FuncDecl, tailExprs []ast.Expr, threshold int) bool {
	if has_opt || loopStmt == nil || func_decl == nil || len(body) == 0 {
		return false
	}
	if threshold < 2 {
		threshold = 2
	}
	if loopHasGotoOrLabel(body) {
		return false
	}
	minL, maxL := find_stmt_line_range(loopStmt)
	if minL < 1 || maxL > len(gfilecontent) || sourceRangeHasMultilineLiteral(minL, maxL) {
		return false
	}

	for i, stmt := range body {
		assign, ok := stmt.(*ast.Assign)
		if !ok || !assign.LocalDecl || assign.LocalFunc {
			continue
		}
		name, ctor, shape, ok := loopCtorCacheAssign(assign)
		if !ok {
			continue
		}
		if !standaloneConstructorStmt(stmt) {
			continue
		}
		ctorLine, ctorEnd := stmtLineRangeIncludingRHS(assign)
		if ctorLine < 1 || ctorEnd != ctorLine || ctorLine > len(gfilecontent) {
			continue
		}
		if !loopCtorPrivate(name, shape, ctor, body, i, tailExprs) {
			continue
		}
		if identReboundAfter(name, body[i+1:]) {
			continue
		}
		if applyLoopCtorFieldCache(loopStmt, body, i, name, assign, shape, func_decl, tailExprs, threshold) {
			return true
		}
	}
	return false
}

func loopCtorCacheAssign(assign *ast.Assign) (string, *ast.TableConstructor, *ctorShape, bool) {
	if assign == nil || len(assign.Targets) != 1 || len(assign.Values) != 1 {
		return "", nil, nil, false
	}
	id, ok := assign.Targets[0].(*ast.ConstIdent)
	if !ok || id.Value == "" || isLuaKeyword(id.Value) {
		return "", nil, nil, false
	}
	ctor, ok := assign.Values[0].(*ast.TableConstructor)
	if !ok {
		return "", nil, nil, false
	}
	shape := cacheCtorShape(ctor)
	if shape == nil || !shape.isTable() {
		return "", nil, nil, false
	}
	return id.Value, ctor, shape, true
}

// cacheCtorShape allows non-literal field values. Named string keys only;
// nested constructors remain tables, every other value is treated as a scalar.
// Later table use of such a value fails the private-table proof.
func cacheCtorShape(e ast.Expr) *ctorShape {
	switch v := e.(type) {
	case *ast.Parens:
		return cacheCtorShape(v.Inner)
	case *ast.TableConstructor:
		t := &ctorShape{fields: map[string]*ctorShape{}}
		for i, k := range v.Keys {
			key, ok := k.(*ast.ConstString)
			if !ok {
				return nil
			}
			if _, exists := t.fields[key.Value]; exists {
				return nil
			}
			if i >= len(v.Vals) {
				return nil
			}
			val := cacheCtorShape(v.Vals[i])
			if val == nil {
				return nil
			}
			t.fields[key.Value] = val
		}
		return t
	default:
		if e == nil {
			return nil
		}
		return &ctorShape{}
	}
}

func applyLoopCtorFieldCache(loopStmt ast.Stmt, body []ast.Stmt, ctorIdx int, name string, assign *ast.Assign, shape *ctorShape, func_decl *ast.FuncDecl, tailExprs []ast.Expr, threshold int) bool {
	ctorLine, ctorEnd := stmtLineRangeIncludingRHS(assign)
	if ctorLine < 1 || ctorEnd != ctorLine || ctorLine > len(gfilecontent) {
		return false
	}
	counts := collectLoopCtorScalarReadCounts(body[ctorIdx+1:], tailExprs, name, shape)
	var paths []string
	for path, n := range counts {
		if n >= threshold {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return false
	}
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], "."), strings.Count(paths[j], ".")
		if di != dj {
			return di > dj
		}
		return paths[i] < paths[j]
	})

	used := collectIdentifiers(func_decl.Block)
	used[name] = true
	type cache struct{ path, local string }
	var caches []cache
	room := 189 - countFunctionLocals(func_decl)
	if room <= 0 {
		return false
	}
	for _, path := range paths {
		if len(caches) >= room {
			break
		}
		base := table_access_to_local_name(name + path[len(name):])
		local := uniqueIdent(used, base)
		used[local] = true
		caches = append(caches, cache{path: path, local: local})
	}
	if len(caches) == 0 {
		return false
	}

	headerLine := loopStmt.Line()
	nested := collectNestedFuncLineRanges(body)
	bodyMin, bodyMax := ctorLine, ctorLine
	for _, stmt := range body[ctorIdx+1:] {
		a, b := find_stmt_line_range(stmt)
		if a > 0 && a < bodyMin {
			bodyMin = a
		}
		if b > bodyMax {
			bodyMax = b
		}
	}
	for _, expr := range tailExprs {
		a, b := find_stmt_line_range(expr)
		if a > 0 && a < bodyMin {
			bodyMin = a
		}
		if b > bodyMax {
			bodyMax = b
		}
	}

	rewriteLine := func(line string) string {
		if strings.Contains(line, "-- opt by oLua") {
			return line
		}
		for _, c := range caches {
			src := name + c.path[len(name):]
			line = replaceCodePath(line, src, c.local)
		}
		return line
	}

	indent := get_content_space(gfilecontent[ctorLine-1])
	var inserts []string
	for _, c := range caches {
		src := name + c.path[len(name):]
		inserts = append(inserts, indent+"local "+c.local+" = "+src+" -- opt by oLua")
	}

	var out []string
	for ln := 1; ln <= len(gfilecontent); ln++ {
		line := gfilecontent[ln-1]
		if ln != headerLine && ln != ctorLine && ln >= bodyMin && ln <= bodyMax && !lineInRanges(ln, nested) {
			line = rewriteLine(line)
		}
		out = append(out, line)
		if ln == ctorLine {
			out = append(out, inserts...)
		}
	}
	gfilecontent = out
	has_opt = true
	goptcount++
	log.Printf("opt licm ctor field cache at: %s:%d name=%s caches=%d", gfilename, ctorLine, name, len(caches))
	return true
}

func collectLoopCtorScalarReadCounts(body []ast.Stmt, tailExprs []ast.Expr, name string, root *ctorShape) map[string]int {
	counts := map[string]int{}
	var walkExpr func(ast.Expr, map[string]bool)
	walkExpr = func(expr ast.Expr, leaves map[string]bool) {
		if expr == nil {
			return
		}
		switch e := expr.(type) {
		case *ast.TableAccessor:
			if path, ok := getExprPath(e); ok && strings.HasPrefix(path, name+".") {
				if root.field(path[len(name)+1:]).isScalar() {
					leaves[path] = true
				}
				return
			}
			walkExpr(e.Obj, leaves)
			walkExpr(e.Key, leaves)
		case *ast.Operator:
			walkExpr(e.Left, leaves)
			walkExpr(e.Right, leaves)
		case *ast.FuncCall:
			walkExpr(e.Receiver, leaves)
			walkExpr(e.Function, leaves)
			for _, arg := range e.Args {
				walkExpr(arg, leaves)
			}
		case *ast.TableConstructor:
			for i, key := range e.Keys {
				walkExpr(key, leaves)
				walkExpr(e.Vals[i], leaves)
			}
		case *ast.Parens:
			walkExpr(e.Inner, leaves)
		case *ast.FuncDecl:
			return
		}
	}
	addLeaves := func(leaves map[string]bool) {
		for path := range leaves {
			counts[path]++
		}
	}
	var walkStmt func(ast.Stmt)
	walkStmt = func(stmt ast.Stmt) {
		if stmt == nil {
			return
		}
		leaves := map[string]bool{}
		switch s := stmt.(type) {
		case *ast.Assign:
			if s.LocalFunc {
				return
			}
			for _, t := range s.Targets {
				if _, ok := getExprPath(t); ok {
					continue
				}
				walkExpr(t, leaves)
			}
			for _, v := range s.Values {
				if _, isFunc := v.(*ast.FuncDecl); isFunc {
					continue
				}
				walkExpr(v, leaves)
			}
			addLeaves(leaves)
		case *ast.FuncCall:
			walkExpr(s, leaves)
			addLeaves(leaves)
		case *ast.DoBlock:
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.If:
			walkExpr(s.Cond, leaves)
			addLeaves(leaves)
			for _, b := range s.Then {
				walkStmt(b)
			}
			for _, b := range s.Else {
				walkStmt(b)
			}
		case *ast.WhileLoop:
			walkExpr(s.Cond, leaves)
			addLeaves(leaves)
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.RepeatUntilLoop:
			for _, b := range s.Block {
				walkStmt(b)
			}
			leaves = map[string]bool{}
			walkExpr(s.Cond, leaves)
			addLeaves(leaves)
		case *ast.ForLoopNumeric:
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.ForLoopGeneric:
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.Return:
			for _, it := range s.Items {
				walkExpr(it, leaves)
			}
			addLeaves(leaves)
		}
	}
	for _, stmt := range body {
		walkStmt(stmt)
	}
	if len(tailExprs) > 0 {
		leaves := map[string]bool{}
		for _, expr := range tailExprs {
			walkExpr(expr, leaves)
		}
		addLeaves(leaves)
	}
	return counts
}
