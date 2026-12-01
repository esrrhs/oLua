package main

import (
	"log"
	"sort"
	"strconv"
	"strings"

	"github.com/milochristiansen/lua/ast"
)

// tryHoistCtorFromLoop attempts one loop-local private literal constructor hoist.
// The constructor must be a direct child of the loop body. A matching already-
// merged `-- opt by oLua` constructor is accepted. On success, the constructor
// is moved immediately before the loop header and scalar field reads of that
// root in the loop are cached with threshold 1.
func tryHoistCtorFromLoop(loopStmt ast.Stmt, body []ast.Stmt, binders map[string]bool, func_decl *ast.FuncDecl, tailExprs []ast.Expr) bool {
	if has_opt || loopStmt == nil || func_decl == nil || len(body) == 0 {
		return false
	}
	if binders == nil {
		binders = map[string]bool{}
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
		name, ctor, ok := loopCtorAssign(assign)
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
		if !loopCtorHoistable(name, ctor, body, i, tailExprs) {
			continue
		}
		if identReboundAfter(name, body[i+1:]) {
			continue
		}
		return applyLoopCtorHoist(loopStmt, body, i, name, assign, binders, func_decl, tailExprs)
	}
	return false
}

func loopCtorAssign(assign *ast.Assign) (string, *ast.TableConstructor, bool) {
	if assign == nil || len(assign.Targets) != 1 || len(assign.Values) != 1 {
		return "", nil, false
	}
	id, ok := assign.Targets[0].(*ast.ConstIdent)
	if !ok || id.Value == "" || isLuaKeyword(id.Value) {
		return "", nil, false
	}
	ctor, ok := assign.Values[0].(*ast.TableConstructor)
	if !ok || !safeConstructorLiteral(ctor) {
		return "", nil, false
	}
	if literalCtorShape(ctor) == nil {
		return "", nil, false
	}
	return id.Value, ctor, true
}

type ctorShape struct {
	fields map[string]*ctorShape
}

func literalCtorShape(e ast.Expr) *ctorShape {
	switch v := e.(type) {
	case *ast.ConstInt, *ast.ConstFloat, *ast.ConstString, *ast.ConstBool, *ast.ConstNil:
		return &ctorShape{}
	case *ast.Parens:
		return literalCtorShape(v.Inner)
	case *ast.TableConstructor:
		t := &ctorShape{fields: map[string]*ctorShape{}}
		for i, k := range v.Keys {
			key, ok := k.(*ast.ConstString)
			if !ok {
				return nil
			}
			val := literalCtorShape(v.Vals[i])
			if val == nil {
				return nil
			}
			if _, exists := t.fields[key.Value]; exists {
				return nil
			}
			t.fields[key.Value] = val
		}
		return t
	}
	return nil
}

func (s *ctorShape) field(path string) *ctorShape {
	if s == nil {
		return nil
	}
	cur := s
	for _, part := range strings.Split(path, ".") {
		if cur == nil || cur.fields == nil {
			return nil
		}
		cur = cur.fields[part]
	}
	return cur
}

func (s *ctorShape) isTable() bool {
	return s != nil && s.fields != nil
}

func (s *ctorShape) isScalar() bool {
	return s != nil && s.fields == nil
}

// loopCtorHoistable reports whether the loop-local literal at body[ctorIdx]
// has no escape, alias, mutation, or identity use in the rest of the loop.
func loopCtorHoistable(name string, ctor *ast.TableConstructor, body []ast.Stmt, ctorIdx int, tailExprs []ast.Expr) bool {
	root := literalCtorShape(ctor)
	if root == nil {
		return false
	}
	return loopCtorPrivate(name, root, ctor, body, ctorIdx, tailExprs)
}

// loopCtorPrivate reports whether the loop-local table at body[ctorIdx] stays
// private, immutable, and free of alias or identity use in the rest of the loop.
func loopCtorPrivate(name string, root *ctorShape, ctorExpr ast.Expr, body []ast.Stmt, ctorIdx int, tailExprs []ast.Expr) bool {
	if root == nil || !root.isTable() {
		return false
	}
	p := &ctorProof{root: root, name: name, env: map[string]*ctorShape{}}
	if ctorExpr != nil {
		p.analyze(ctorExpr)
		if p.failed {
			return false
		}
	}
	p.env[name] = root
	for _, stmt := range body[ctorIdx+1:] {
		p.walkStmt(stmt)
		if p.failed {
			return false
		}
	}
	for _, expr := range tailExprs {
		if p.isTable(p.analyze(expr)) {
			p.failed = true
		}
		if p.failed {
			return false
		}
	}
	return !p.failed
}

type ctorProof struct {
	root   *ctorShape
	name   string
	env    map[string]*ctorShape
	failed bool
}

func (p *ctorProof) isTable(s *ctorShape) bool {
	return s.isTable()
}

func (p *ctorProof) fail() {
	p.failed = true
}

func (p *ctorProof) analyze(e ast.Expr) *ctorShape {
	if p.failed || e == nil {
		return nil
	}
	switch v := e.(type) {
	case *ast.ConstInt, *ast.ConstFloat, *ast.ConstString, *ast.ConstBool, *ast.ConstNil, *ast.ConstVariadic:
		return nil
	case *ast.ConstIdent:
		return p.env[v.Value]
	case *ast.Parens:
		return p.analyze(v.Inner)
	case *ast.TableAccessor:
		obj := p.analyze(v.Obj)
		p.analyze(v.Key)
		key, ok := v.Key.(*ast.ConstString)
		if !ok {
			if obj != nil {
				p.fail()
			}
			return nil
		}
		if obj == nil {
			return nil
		}
		if obj.fields == nil {
			// A field of this private table is being used as a table.
			p.fail()
			return nil
		}
		return obj.fields[key.Value]
	case *ast.Operator:
		left := p.analyze(v.Left)
		right := p.analyze(v.Right)
		switch v.Op {
		case ast.OpNot:
			return nil
		default:
			if p.isTable(left) || p.isTable(right) {
				p.fail()
			}
			return nil
		}
	case *ast.FuncCall:
		if p.isTable(p.analyze(v.Receiver)) || p.isTable(p.analyze(v.Function)) {
			p.fail()
		}
		for _, arg := range v.Args {
			if p.isTable(p.analyze(arg)) {
				p.fail()
			}
		}
		return nil
	case *ast.TableConstructor:
		for i, k := range v.Keys {
			p.analyze(k)
			if i < len(v.Vals) && p.isTable(p.analyze(v.Vals[i])) {
				p.fail()
			}
		}
		return nil
	case *ast.FuncDecl:
		p.checkCaptures(v, nil)
		return nil
	default:
		p.fail()
		return nil
	}
}

func (p *ctorProof) walkStmt(stmt ast.Stmt) {
	if p.failed || stmt == nil {
		return
	}
	switch s := stmt.(type) {
	case *ast.Assign:
		if s.LocalFunc {
			for _, val := range s.Values {
				p.analyze(val)
			}
			for _, tgt := range s.Targets {
				if id, ok := tgt.(*ast.ConstIdent); ok && id.Value == p.name {
					p.fail()
					return
				}
			}
			return
		}
		vals := make([]*ctorShape, len(s.Values))
		for i, val := range s.Values {
			vals[i] = p.analyze(val)
		}
		if s.LocalDecl {
			for i, tgt := range s.Targets {
				id, ok := tgt.(*ast.ConstIdent)
				if !ok {
					p.fail()
					return
				}
				if id.Value == p.name {
					p.fail()
					return
				}
				var val *ctorShape
				if i < len(vals) {
					val = vals[i]
				}
				if p.isTable(val) {
					p.fail()
					return
				}
			}
			return
		}
		for i, tgt := range s.Targets {
			var val *ctorShape
			if i < len(vals) {
				val = vals[i]
			}
			switch dest := tgt.(type) {
			case *ast.ConstIdent:
				if dest.Value == p.name || p.env[dest.Value] != nil {
					p.fail()
					return
				}
				if p.isTable(val) {
					p.fail()
					return
				}
			case *ast.TableAccessor:
				obj := p.analyze(dest.Obj)
				p.analyze(dest.Key)
				if p.isTable(obj) || p.isTable(val) {
					p.fail()
					return
				}
			default:
				p.analyze(tgt)
				p.fail()
				return
			}
		}
	case *ast.FuncCall:
		p.analyze(s)
	case *ast.Return:
		for _, item := range s.Items {
			if p.isTable(p.analyze(item)) {
				p.fail()
				return
			}
		}
	case *ast.DoBlock:
		p.walkBlock(s.Block)
	case *ast.If:
		p.analyze(s.Cond)
		p.walkBlock(s.Then)
		p.walkBlock(s.Else)
	case *ast.WhileLoop:
		p.analyze(s.Cond)
		p.walkBlock(s.Block)
	case *ast.RepeatUntilLoop:
		p.walkBlock(s.Block)
		p.analyze(s.Cond)
	case *ast.ForLoopNumeric:
		p.analyze(s.Init)
		p.analyze(s.Limit)
		p.analyze(s.Step)
		if s.Counter == p.name {
			p.fail()
			return
		}
		p.walkBlock(s.Block)
	case *ast.ForLoopGeneric:
		for _, init := range s.Init {
			p.analyze(init)
		}
		for _, name := range s.Locals {
			if name == p.name {
				p.fail()
				return
			}
		}
		p.walkBlock(s.Block)
	case *ast.Goto, *ast.Label:
		p.fail()
	default:
		p.fail()
	}
}

func (p *ctorProof) walkBlock(stmts []ast.Stmt) {
	for _, stmt := range stmts {
		p.walkStmt(stmt)
		if p.failed {
			return
		}
	}
}

func (p *ctorProof) checkCaptures(fn *ast.FuncDecl, parentShadow map[string]bool) {
	if fn == nil || p.failed {
		return
	}
	shadowed := map[string]bool{}
	for name := range parentShadow {
		shadowed[name] = true
	}
	for _, param := range fn.Params {
		shadowed[param] = true
	}
	var walkExpr func(ast.Expr)
	var walkBlock func([]ast.Stmt)
	walkExpr = func(e ast.Expr) {
		if e == nil || p.failed {
			return
		}
		switch v := e.(type) {
		case *ast.ConstIdent:
			if v.Value == p.name && !shadowed[v.Value] {
				p.fail()
			}
		case *ast.Parens:
			walkExpr(v.Inner)
		case *ast.TableAccessor:
			walkExpr(v.Obj)
			walkExpr(v.Key)
		case *ast.Operator:
			walkExpr(v.Left)
			walkExpr(v.Right)
		case *ast.FuncCall:
			walkExpr(v.Receiver)
			walkExpr(v.Function)
			for _, arg := range v.Args {
				walkExpr(arg)
			}
		case *ast.TableConstructor:
			for i, k := range v.Keys {
				walkExpr(k)
				if i < len(v.Vals) {
					walkExpr(v.Vals[i])
				}
			}
		case *ast.FuncDecl:
			p.checkCaptures(v, shadowed)
		}
	}
	walkBlock = func(stmts []ast.Stmt) {
		saved := map[string]bool{}
		for name := range shadowed {
			saved[name] = true
		}
		defer func() { shadowed = saved }()
		for _, stmt := range stmts {
			if p.failed {
				return
			}
			switch s := stmt.(type) {
			case *ast.Assign:
				for _, val := range s.Values {
					walkExpr(val)
				}
				for _, tgt := range s.Targets {
					if id, ok := tgt.(*ast.ConstIdent); ok && (s.LocalDecl || s.LocalFunc) {
						shadowed[id.Value] = true
					} else {
						walkExpr(tgt)
					}
				}
			case *ast.FuncCall:
				walkExpr(s)
			case *ast.Return:
				for _, item := range s.Items {
					walkExpr(item)
				}
			case *ast.DoBlock:
				walkBlock(s.Block)
			case *ast.If:
				walkExpr(s.Cond)
				walkBlock(s.Then)
				walkBlock(s.Else)
			case *ast.WhileLoop:
				walkExpr(s.Cond)
				walkBlock(s.Block)
			case *ast.RepeatUntilLoop:
				walkBlock(s.Block)
				walkExpr(s.Cond)
			case *ast.ForLoopNumeric:
				walkExpr(s.Init)
				walkExpr(s.Limit)
				walkExpr(s.Step)
				prev := shadowed[s.Counter]
				shadowed[s.Counter] = true
				walkBlock(s.Block)
				if !prev {
					delete(shadowed, s.Counter)
				}
			case *ast.ForLoopGeneric:
				for _, init := range s.Init {
					walkExpr(init)
				}
				added := []string{}
				for _, name := range s.Locals {
					if !shadowed[name] {
						added = append(added, name)
					}
					shadowed[name] = true
				}
				walkBlock(s.Block)
				for _, name := range added {
					delete(shadowed, name)
				}
			}
		}
	}
	walkBlock(fn.Block)
}

func identReboundAfter(name string, stmts []ast.Stmt) bool {
	found := false
	var walkBlock func([]ast.Stmt)
	walkBlock = func(block []ast.Stmt) {
		for _, stmt := range block {
			if found {
				return
			}
			switch s := stmt.(type) {
			case *ast.Assign:
				if s.LocalDecl || s.LocalFunc {
					for _, tgt := range s.Targets {
						if id, ok := tgt.(*ast.ConstIdent); ok && id.Value == name {
							found = true
							return
						}
					}
				}
			case *ast.DoBlock:
				walkBlock(s.Block)
			case *ast.If:
				walkBlock(s.Then)
				walkBlock(s.Else)
			case *ast.WhileLoop:
				walkBlock(s.Block)
			case *ast.RepeatUntilLoop:
				walkBlock(s.Block)
			case *ast.ForLoopNumeric:
				if s.Counter == name {
					found = true
					return
				}
				walkBlock(s.Block)
			case *ast.ForLoopGeneric:
				for _, loc := range s.Locals {
					if loc == name {
						found = true
						return
					}
				}
				walkBlock(s.Block)
			}
		}
	}
	walkBlock(stmts)
	return found
}

func applyLoopCtorHoist(loopStmt ast.Stmt, body []ast.Stmt, ctorIdx int, name string, assign *ast.Assign, binders map[string]bool, func_decl *ast.FuncDecl, tailExprs []ast.Expr) bool {
	headerLine := loopStmt.Line()
	if headerLine < 1 || headerLine > len(gfilecontent) {
		return false
	}
	ctorLine, ctorEnd := stmtLineRangeIncludingRHS(assign)
	if ctorLine < 1 || ctorEnd != ctorLine {
		return false
	}
	rhs, ok := ctorAssignRHSSource(gfilecontent[ctorLine-1])
	if !ok || rhs == "" {
		rhs = expr_to_string(assign.Values[0])
	}
	if rhs == "" {
		return false
	}

	shape := literalCtorShape(assign.Values[0])
	paths := collectLoopCtorScalarReads(body[ctorIdx+1:], tailExprs, name, shape)
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], "."), strings.Count(paths[j], ".")
		if di != dj {
			return di > dj
		}
		return paths[i] < paths[j]
	})

	used := collectIdentifiers(func_decl.Block)
	keepName := !binders[name] && !identUsedOutsideLoop(func_decl, loopStmt, name) && !identUsedBeforeStmt(body[:ctorIdx], name)
	hoisted := name
	if !keepName {
		hoisted = uniqueIdent(used, name)
	}
	used[hoisted] = true

	type cache struct{ path, local string }
	var caches []cache
	needed := 1
	for _, path := range paths {
		base := table_access_to_local_name(hoisted + path[len(name):])
		local := uniqueIdent(used, base)
		used[local] = true
		caches = append(caches, cache{path: path, local: local})
		needed++
	}
	if countFunctionLocals(func_decl)+needed >= 190 {
		return false
	}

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
		if hoisted != name {
			line = replaceCodePath(line, name, hoisted)
		}
		return line
	}

	indent := get_content_space(gfilecontent[headerLine-1])
	inserts := []string{indent + "local " + hoisted + " = " + rhs + " -- opt by oLua"}
	for _, c := range caches {
		src := hoisted + c.path[len(name):]
		inserts = append(inserts, indent+"local "+c.local+" = "+src+" -- opt by oLua")
	}

	var out []string
	for ln := 1; ln <= len(gfilecontent); ln++ {
		if ln == headerLine {
			out = append(out, inserts...)
		}
		if ln == ctorLine {
			continue
		}
		line := gfilecontent[ln-1]
		if ln != headerLine && ln >= bodyMin && ln <= bodyMax && !lineInRanges(ln, nested) {
			line = rewriteLine(line)
		}
		out = append(out, line)
	}
	gfilecontent = out
	has_opt = true
	goptcount++
	log.Printf("opt licm ctor hoist at: %s:%d name=%s -> %s caches=%d", gfilename, headerLine, name, hoisted, len(caches))
	return true
}

func uniqueIdent(used map[string]bool, base string) string {
	if base != "" && !used[base] && !isLuaKeyword(base) {
		return base
	}
	for i := 1; ; i++ {
		candidate := base + "_" + strconv.Itoa(i)
		if !used[candidate] && !isLuaKeyword(candidate) {
			return candidate
		}
	}
}

func ctorAssignRHSSource(line string) (string, bool) {
	ts := luaSourceTokens(line)
	eq := -1
	for i, tok := range ts {
		if tok.text == "=" {
			eq = i
			break
		}
	}
	if eq < 0 || eq+1 >= len(ts) {
		return "", false
	}
	start := ts[eq].end
	end := ts[len(ts)-1].end
	if start < 0 || end <= start || end > len(line) {
		return "", false
	}
	rhs := strings.TrimSpace(line[start:end])
	return rhs, rhs != ""
}

func collectLoopCtorScalarReads(body []ast.Stmt, tailExprs []ast.Expr, name string, root *ctorShape) []string {
	seen := map[string]bool{}
	var walkExpr func(ast.Expr)
	walkExpr = func(expr ast.Expr) {
		if expr == nil {
			return
		}
		switch e := expr.(type) {
		case *ast.TableAccessor:
			if path, ok := getExprPath(e); ok && strings.HasPrefix(path, name+".") {
				if root.field(path[len(name)+1:]).isScalar() {
					seen[path] = true
				}
				return
			}
			walkExpr(e.Obj)
			walkExpr(e.Key)
		case *ast.Operator:
			walkExpr(e.Left)
			walkExpr(e.Right)
		case *ast.FuncCall:
			walkExpr(e.Receiver)
			walkExpr(e.Function)
			for _, arg := range e.Args {
				walkExpr(arg)
			}
		case *ast.TableConstructor:
			for i, key := range e.Keys {
				walkExpr(key)
				walkExpr(e.Vals[i])
			}
		case *ast.Parens:
			walkExpr(e.Inner)
		case *ast.FuncDecl:
			return
		}
	}
	var walkStmt func(ast.Stmt)
	walkStmt = func(stmt ast.Stmt) {
		if stmt == nil {
			return
		}
		switch s := stmt.(type) {
		case *ast.Assign:
			if s.LocalFunc {
				return
			}
			for _, t := range s.Targets {
				if _, ok := getExprPath(t); ok {
					continue
				}
				walkExpr(t)
			}
			for _, v := range s.Values {
				if _, isFunc := v.(*ast.FuncDecl); isFunc {
					continue
				}
				walkExpr(v)
			}
		case *ast.FuncCall:
			walkExpr(s)
		case *ast.DoBlock:
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.If:
			walkExpr(s.Cond)
			for _, b := range s.Then {
				walkStmt(b)
			}
			for _, b := range s.Else {
				walkStmt(b)
			}
		case *ast.WhileLoop:
			walkExpr(s.Cond)
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.RepeatUntilLoop:
			for _, b := range s.Block {
				walkStmt(b)
			}
			walkExpr(s.Cond)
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
				walkExpr(it)
			}
		}
	}
	for _, stmt := range body {
		walkStmt(stmt)
	}
	for _, expr := range tailExprs {
		walkExpr(expr)
	}
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	return out
}

func identUsedOutsideLoop(fd *ast.FuncDecl, loopStmt ast.Stmt, name string) bool {
	if fd == nil {
		return false
	}
	for _, p := range fd.Params {
		if p == name {
			return true
		}
	}
	found := false
	var walkStmt func(ast.Stmt)
	var walkExpr func(ast.Expr)
	walkExpr = func(e ast.Expr) {
		if e == nil || found {
			return
		}
		switch v := e.(type) {
		case *ast.ConstIdent:
			if v.Value == name {
				found = true
			}
		case *ast.Parens:
			walkExpr(v.Inner)
		case *ast.TableAccessor:
			walkExpr(v.Obj)
			walkExpr(v.Key)
		case *ast.Operator:
			walkExpr(v.Left)
			walkExpr(v.Right)
		case *ast.FuncCall:
			walkExpr(v.Receiver)
			walkExpr(v.Function)
			for _, arg := range v.Args {
				walkExpr(arg)
			}
		case *ast.TableConstructor:
			for i, k := range v.Keys {
				walkExpr(k)
				if i < len(v.Vals) {
					walkExpr(v.Vals[i])
				}
			}
		case *ast.FuncDecl:
			return
		}
	}
	walkStmt = func(stmt ast.Stmt) {
		if stmt == nil || found {
			return
		}
		if stmt == loopStmt {
			return
		}
		switch s := stmt.(type) {
		case *ast.Assign:
			for _, val := range s.Values {
				if _, isFunc := val.(*ast.FuncDecl); !isFunc {
					walkExpr(val)
				}
			}
			for _, tgt := range s.Targets {
				if id, ok := tgt.(*ast.ConstIdent); ok {
					if id.Value == name {
						found = true
						return
					}
					continue
				}
				walkExpr(tgt)
			}
		case *ast.FuncCall:
			walkExpr(s)
		case *ast.Return:
			for _, item := range s.Items {
				walkExpr(item)
			}
		case *ast.DoBlock:
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.If:
			walkExpr(s.Cond)
			for _, b := range s.Then {
				walkStmt(b)
			}
			for _, b := range s.Else {
				walkStmt(b)
			}
		case *ast.WhileLoop:
			walkExpr(s.Cond)
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.RepeatUntilLoop:
			for _, b := range s.Block {
				walkStmt(b)
			}
			walkExpr(s.Cond)
		case *ast.ForLoopNumeric:
			if s.Counter == name {
				found = true
				return
			}
			walkExpr(s.Init)
			walkExpr(s.Limit)
			walkExpr(s.Step)
			for _, b := range s.Block {
				walkStmt(b)
			}
		case *ast.ForLoopGeneric:
			for _, loc := range s.Locals {
				if loc == name {
					found = true
					return
				}
			}
			for _, init := range s.Init {
				walkExpr(init)
			}
			for _, b := range s.Block {
				walkStmt(b)
			}
		}
	}
	for _, stmt := range fd.Block {
		walkStmt(stmt)
	}
	return found
}

func identUsedBeforeStmt(stmts []ast.Stmt, name string) bool {
	found := false
	f := lua_visitor{f: func(n ast.Node, ok *bool) {
		if n == nil || found {
			return
		}
		if id, is := n.(*ast.ConstIdent); is && id.Value == name {
			found = true
			*ok = false
		}
		if _, is := n.(*ast.FuncDecl); is {
			*ok = false
		}
	}}
	for _, stmt := range stmts {
		ast.Walk(&f, stmt)
		if found {
			return true
		}
	}
	return found
}

func countFunctionLocals(fd *ast.FuncDecl) int {
	if fd == nil {
		return 0
	}
	used := map[string]bool{}
	for _, p := range fd.Params {
		used[p] = true
	}
	var walk func([]ast.Stmt)
	walk = func(stmts []ast.Stmt) {
		for _, stmt := range stmts {
			switch s := stmt.(type) {
			case *ast.Assign:
				if s.LocalDecl || s.LocalFunc {
					for _, tgt := range s.Targets {
						if id, ok := tgt.(*ast.ConstIdent); ok {
							used[id.Value] = true
						}
					}
				}
				for _, val := range s.Values {
					if inner, ok := val.(*ast.FuncDecl); ok {
						for _, p := range inner.Params {
							used[p] = true
						}
						walk(inner.Block)
					}
				}
			case *ast.DoBlock:
				walk(s.Block)
			case *ast.If:
				walk(s.Then)
				walk(s.Else)
			case *ast.WhileLoop:
				walk(s.Block)
			case *ast.RepeatUntilLoop:
				walk(s.Block)
			case *ast.ForLoopNumeric:
				used[s.Counter] = true
				walk(s.Block)
			case *ast.ForLoopGeneric:
				for _, name := range s.Locals {
					used[name] = true
				}
				walk(s.Block)
			case *ast.FuncCall:
				// method/args cannot introduce locals
			}
		}
	}
	walk(fd.Block)
	return len(used)
}

func sourceRangeHasMultilineLiteral(lo, hi int) bool {
	if lo < 1 || hi > len(gfilecontent) || lo > hi {
		return false
	}
	source := strings.Join(gfilecontent[lo-1:hi], "\n")
	for _, tok := range luaSourceTokens(source) {
		if tok.literal && strings.Contains(tok.text, "\n") {
			return true
		}
	}
	return false
}
