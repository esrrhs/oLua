package main

import (
	"log"
	"sort"
	"strings"

	"github.com/milochristiansen/lua/ast"
)

// privateTablePaths proves a deliberately small closed subset, rather than
// trusting dotted spelling or a function-name purity whitelist. Tables must be
// freshly constructed in the function's outer block from literals and stay
// immutable. Escape is statement-local: break, scalar operations, and calls
// that never receive or capture those tables are allowed. A table that is
// passed, stored, written, captured, or used in a metamethod-capable operation
// is unproven; unknown statements unprove every remaining root. Real goto/label
// (including non-break continue) still skip the whole function. The result
// maps existing paths to dominating declaration lines. This is not a general
// Lua effect/type analysis.
func privateTablePaths(fd *ast.FuncDecl) map[string]int {
	if fd == nil || len(fd.Block) == 0 || fd.Block[0].Line() <= fd.Line() {
		return nil
	}
	type shape struct {
		fields map[string]*shape
		root   *shape
	}
	type exprVal struct {
		shape *shape
		maybe []*shape
	}
	scal := func() *shape { return &shape{} }
	rootOf := func(s *shape) *shape {
		if s == nil || s.fields == nil {
			return nil
		}
		if s.root != nil {
			return s.root
		}
		return s
	}
	var markRoot func(*shape, *shape)
	markRoot = func(s, r *shape) {
		if s == nil || s.fields == nil {
			return
		}
		s.root = r
		for _, child := range s.fields {
			markRoot(child, r)
		}
	}
	env := map[string]*shape{}
	used := map[string]bool{}
	for _, p := range fd.Params {
		used[p] = true
	}
	paths := map[string]int{}
	pathRoot := map[string]*shape{}
	escaped := map[*shape]bool{}
	stmtLines := map[int]bool{}

	unprove := func(s *shape) {
		if r := rootOf(s); r != nil {
			escaped[r] = true
		}
	}
	unproveAll := func() {
		for _, r := range pathRoot {
			escaped[r] = true
		}
		for _, s := range env {
			unprove(s)
		}
	}
	addMaybe := func(v *exprVal, s *shape) {
		r := rootOf(s)
		if r == nil {
			return
		}
		for _, existing := range v.maybe {
			if existing == r {
				return
			}
		}
		v.maybe = append(v.maybe, r)
	}
	unproveMaybe := func(v exprVal) {
		for _, r := range v.maybe {
			escaped[r] = true
		}
		unprove(v.shape)
	}

	var literal func(ast.Expr) *shape
	literal = func(e ast.Expr) *shape {
		switch v := e.(type) {
		case *ast.ConstInt, *ast.ConstFloat, *ast.ConstString, *ast.ConstBool, *ast.ConstNil:
			return scal()
		case *ast.Parens:
			return literal(v.Inner)
		case *ast.Operator:
			// Negative numeric literal only; no runtime coercions or metamethods.
			if v.Op == ast.OpUMinus {
				r := v.Right
				if r == nil {
					r = v.Left
				}
				if _, ok := r.(*ast.ConstInt); ok {
					return scal()
				}
				if _, ok := r.(*ast.ConstFloat); ok {
					return scal()
				}
			}
		case *ast.TableConstructor:
			t := &shape{fields: map[string]*shape{}}
			for i, k := range v.Keys {
				key, ok := k.(*ast.ConstString)
				if !ok {
					return nil
				}
				value := literal(v.Vals[i])
				if value == nil {
					return nil
				}
				// Duplicate keys and constructors with sequence fields are not proven.
				if _, exists := t.fields[key.Value]; exists {
					return nil
				}
				t.fields[key.Value] = value
			}
			markRoot(t, t)
			return t
		}
		return nil
	}

	isStaticKey := func(k ast.Expr) (string, bool) {
		key, ok := k.(*ast.ConstString)
		if !ok || key == nil {
			return "", false
		}
		return key.Value, true
	}

	var analyze func(ast.Expr) exprVal
	var checkFuncCaptures func(*ast.FuncDecl, map[string]bool)

	analyze = func(e ast.Expr) exprVal {
		if e == nil {
			return exprVal{shape: scal()}
		}
		switch v := e.(type) {
		case *ast.ConstInt, *ast.ConstFloat, *ast.ConstString, *ast.ConstBool, *ast.ConstNil:
			return exprVal{shape: scal()}
		case *ast.ConstVariadic:
			return exprVal{}
		case *ast.ConstIdent:
			s := env[v.Value]
			out := exprVal{shape: s}
			addMaybe(&out, s)
			return out
		case *ast.Parens:
			return analyze(v.Inner)
		case *ast.TableAccessor:
			obj := analyze(v.Obj)
			key := analyze(v.Key)
			_ = key
			name, ok := isStaticKey(v.Key)
			if !ok || obj.shape == nil || obj.shape.fields == nil {
				return exprVal{}
			}
			field := obj.shape.fields[name]
			out := exprVal{shape: field}
			addMaybe(&out, field)
			return out
		case *ast.Operator:
			left := analyze(v.Left)
			right := analyze(v.Right)
			switch v.Op {
			case ast.OpAnd, ast.OpOr:
				out := exprVal{}
				for _, r := range left.maybe {
					addMaybe(&out, r)
				}
				for _, r := range right.maybe {
					addMaybe(&out, r)
				}
				return out
			case ast.OpNot:
				return exprVal{shape: scal()}
			default:
				unproveMaybe(left)
				unproveMaybe(right)
				if left.shape != nil && right.shape != nil && left.shape.fields == nil && right.shape.fields == nil {
					return exprVal{shape: scal()}
				}
				// Unary operators have a nil side, already analyzed as a scalar.
				if (v.Left == nil && right.shape != nil && right.shape.fields == nil) ||
					(v.Right == nil && left.shape != nil && left.shape.fields == nil) {
					return exprVal{shape: scal()}
				}
				return exprVal{}
			}
		case *ast.FuncCall:
			recv := analyze(v.Receiver)
			fn := analyze(v.Function)
			unproveMaybe(recv)
			unproveMaybe(fn)
			for _, arg := range v.Args {
				unproveMaybe(analyze(arg))
			}
			return exprVal{}
		case *ast.TableConstructor:
			if lit := literal(v); lit != nil {
				out := exprVal{shape: lit}
				addMaybe(&out, lit)
				return out
			}
			for i, k := range v.Keys {
				unproveMaybe(analyze(k))
				if i < len(v.Vals) {
					unproveMaybe(analyze(v.Vals[i]))
				}
			}
			return exprVal{}
		case *ast.FuncDecl:
			checkFuncCaptures(v, nil)
			return exprVal{}
		default:
			unproveAll()
			return exprVal{}
		}
	}

	checkFuncCaptures = func(fn *ast.FuncDecl, parentShadow map[string]bool) {
		if fn == nil {
			return
		}
		shadowed := map[string]bool{}
		for name := range parentShadow {
			shadowed[name] = true
		}
		for _, p := range fn.Params {
			shadowed[p] = true
		}
		var walkExpr func(ast.Expr)
		var walkBlock func([]ast.Stmt)
		walkExpr = func(e ast.Expr) {
			if e == nil {
				return
			}
			switch v := e.(type) {
			case *ast.ConstIdent:
				if !shadowed[v.Value] {
					unprove(env[v.Value])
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
				checkFuncCaptures(v, shadowed)
			}
		}
		walkBlock = func(stmts []ast.Stmt) {
			saved := map[string]bool{}
			for name := range shadowed {
				saved[name] = true
			}
			defer func() { shadowed = saved }()
			bindLocal := func(name string) {
				shadowed[name] = true
			}
			for _, stmt := range stmts {
				switch s := stmt.(type) {
				case *ast.Assign:
					for _, val := range s.Values {
						walkExpr(val)
					}
					for _, tgt := range s.Targets {
						if id, ok := tgt.(*ast.ConstIdent); ok && (s.LocalDecl || s.LocalFunc) {
							bindLocal(id.Value)
						} else {
							walkExpr(tgt)
						}
					}
					if s.LocalFunc {
						for _, val := range s.Values {
							if inner, ok := val.(*ast.FuncDecl); ok {
								checkFuncCaptures(inner, shadowed)
							}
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
					bindLocal(s.Counter)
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
						bindLocal(name)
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

	isIdentKey := func(s string) bool {
		if s == "" || !isLuaIdentStart(s[0]) || isLuaKeyword(s) {
			return false
		}
		for i := 1; i < len(s); i++ {
			if !isLuaIdentPart(s[i]) {
				return false
			}
		}
		return true
	}
	var addPaths func(string, *shape, int, *shape)
	addPaths = func(path string, t *shape, line int, root *shape) {
		if t == nil {
			return
		}
		if root == nil {
			root = rootOf(t)
		}
		paths[path] = line
		if root != nil {
			pathRoot[path] = root
		}
		if t.fields == nil {
			return
		}
		for key, child := range t.fields {
			if isIdentKey(key) {
				addPaths(path+"."+key, child, line, root)
			}
		}
	}
	dropName := func(name string) {
		for path := range paths {
			if path == name || strings.HasPrefix(path, name+".") {
				delete(paths, path)
				delete(pathRoot, path)
			}
		}
	}
	bindName := func(name string, val exprVal, outer bool, line int) {
		if val.shape != nil && val.shape.fields != nil {
			if outer {
				addPaths(name, val.shape, line, rootOf(val.shape))
			}
			env[name] = val.shape
			return
		}
		if val.shape != nil {
			env[name] = val.shape
			return
		}
		delete(env, name)
	}

	var block func([]ast.Stmt, bool) bool
	block = func(stmts []ast.Stmt, outer bool) bool {
		if !outer {
			saved := make(map[string]*shape, len(env))
			for name, value := range env {
				saved[name] = value
			}
			defer func() { env = saved }()
		}
		for _, stmt := range stmts {
			// The legacy access rewriter inserts whole lines. Reject inline statements
			// and tokens spanning lines, which cannot be edited with that granularity.
			line := stmt.Line()
			if line <= fd.Line() || stmtLines[line] {
				return false
			}
			stmtLines[line] = true
			switch s := stmt.(type) {
			case *ast.Assign:
				if s.LocalFunc {
					if len(s.Targets) != 1 {
						unproveAll()
						continue
					}
					id, ok := s.Targets[0].(*ast.ConstIdent)
					if !ok {
						unproveAll()
						continue
					}
					if used[id.Value] {
						return false
					}
					used[id.Value] = true
					delete(env, id.Value)
					for _, val := range s.Values {
						analyze(val)
					}
					continue
				}
				vals := make([]exprVal, len(s.Values))
				for i, val := range s.Values {
					vals[i] = analyze(val)
				}
				if s.LocalDecl {
					if len(s.Targets) != len(s.Values) {
						for _, tgt := range s.Targets {
							id, ok := tgt.(*ast.ConstIdent)
							if !ok {
								unproveAll()
								continue
							}
							if used[id.Value] {
								return false
							}
							used[id.Value] = true
							delete(env, id.Value)
						}
						continue
					}
					for i, tgt := range s.Targets {
						id, ok := tgt.(*ast.ConstIdent)
						if !ok {
							unproveAll()
							continue
						}
						if used[id.Value] {
							return false
						}
						used[id.Value] = true
						bindName(id.Value, vals[i], outer, line)
					}
					continue
				}
				for i, tgt := range s.Targets {
					var val exprVal
					if i < len(vals) {
						val = vals[i]
					}
					switch dest := tgt.(type) {
					case *ast.ConstIdent:
						if !used[dest.Value] {
							unproveMaybe(val)
							continue
						}
						if old := env[dest.Value]; old != nil && old.fields != nil {
							dropName(dest.Value)
						}
						bindName(dest.Value, val, outer, line)
					case *ast.TableAccessor:
						obj := analyze(dest.Obj)
						analyze(dest.Key)
						unproveMaybe(obj)
						unproveMaybe(val)
					default:
						analyze(tgt)
						unproveAll()
					}
				}
			case *ast.Return:
				// Returning a proven table at exit cannot invalidate earlier reads.
				// Calls or captures in the expression are still classified by analyze.
				for _, item := range s.Items {
					analyze(item)
				}
			case *ast.FuncCall:
				analyze(s)
			case *ast.ForLoopNumeric:
				if used[s.Counter] {
					return false
				}
				analyze(s.Init)
				analyze(s.Limit)
				analyze(s.Step)
				used[s.Counter] = true
				env[s.Counter] = scal()
				if !block(s.Block, false) {
					return false
				}
				delete(env, s.Counter)
			case *ast.WhileLoop:
				analyze(s.Cond)
				if !block(s.Block, false) {
					return false
				}
			case *ast.RepeatUntilLoop:
				if !block(s.Block, false) {
					return false
				}
				analyze(s.Cond)
			case *ast.If:
				analyze(s.Cond)
				if !block(s.Then, false) || !block(s.Else, false) {
					return false
				}
			case *ast.DoBlock:
				if !block(s.Block, false) {
					return false
				}
			case *ast.ForLoopGeneric:
				for _, init := range s.Init {
					unproveMaybe(analyze(init))
				}
				added := []string{}
				for _, name := range s.Locals {
					if used[name] {
						return false
					}
					used[name] = true
					added = append(added, name)
					delete(env, name)
				}
				if !block(s.Block, false) {
					return false
				}
				for _, name := range added {
					delete(env, name)
				}
			case *ast.Goto:
				if s.IsBreak && s.Label == "break" {
					continue
				}
				return false
			case *ast.Label:
				return false
			default:
				unproveAll()
			}
		}
		return true
	}
	// Lua limits simultaneous locals to 200; keep headroom for cache aliases.
	if !block(fd.Block, true) || len(used) >= 190 {
		return nil
	}
	// Block-local scalars cannot affect table safety, but raw multiline source
	// editing can. Until the rewriter is fully token-span based, reject it.
	lo, hi := funcBodyLineRange(fd)
	if lo < 1 || hi > len(gfilecontent) {
		return nil
	}
	source := strings.Join(gfilecontent[lo-1:hi], "\n")
	for _, tok := range luaSourceTokens(source) {
		if tok.literal && strings.Contains(tok.text, "\n") {
			return nil
		}
	}
	out := map[string]int{}
	for path, line := range paths {
		if escaped[pathRoot[path]] {
			continue
		}
		out[path] = line
	}
	return out
}

// In the proven immutable subset there are no invalidation groups. Insert once
// in the outer function scope, after the root declaration and before the first
// containing statement. Never introduce a branch-local alias used elsewhere.
func optimizePrivateTableAccess(fd *ast.FuncDecl) {
	if has_opt {
		return
	}
	proven := privateTablePaths(fd)
	if proven == nil {
		return
	}
	threshold := *opt_table_access_threshold
	if threshold < 2 {
		threshold = 2
	}
	counts := countLicmBodyReads(fd.Block, nil)
	var candidates []string
	for path, count := range counts {
		if count >= threshold && strings.Contains(path, ".") && proven[path] > 0 && !isOluaGeneratedName(strings.Split(path, ".")[0]) {
			candidates = append(candidates, path)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if strings.Count(a, ".") != strings.Count(b, ".") {
			return strings.Count(a, ".") > strings.Count(b, ".")
		}
		if counts[a] != counts[b] {
			return counts[a] > counts[b]
		}
		return a < b
	})
	for _, path := range candidates {
		first := 0
		for _, stmt := range fd.Block {
			if stmtContainsRead(stmt, path) {
				first = stmt.Line()
				break
			}
		}
		if first <= proven[path] {
			continue
		}
		_, last := funcBodyLineRange(fd)
		name := getUniqueLocalName(fd.Block, table_access_to_local_name(path))
		changed := false
		for line := first; line <= last; line++ {
			if !strings.Contains(gfilecontent[line-1], "-- opt by oLua") {
				before := gfilecontent[line-1]
				gfilecontent[line-1] = replace_table_access(before, path, name)
				changed = changed || before != gfilecontent[line-1]
			}
		}
		if !changed {
			continue
		}
		insertion := get_content_space(gfilecontent[first-1]) + "local " + name + " = " + path + " -- opt by oLua"
		lines := append([]string{}, gfilecontent[:first-1]...)
		lines = append(lines, insertion)
		lines = append(lines, gfilecontent[first-1:]...)
		gfilecontent = lines
		goptcount++
		has_opt = true
		log.Printf("opt private table_access at: %s:%d path=%s", gfilename, first, path)
		return
	}
}
