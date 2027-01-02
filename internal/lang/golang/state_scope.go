package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	goIdentTypeKinds = map[string]string{
		"bool": "mut", "string": "mut", "byte": "mut", "rune": "mut",
		"int": "mut", "int8": "mut", "int16": "mut", "int32": "mut", "int64": "mut",
		"uint": "mut", "uint8": "mut", "uint16": "mut", "uint32": "mut", "uint64": "mut", "uintptr": "mut",
		"float32": "mut", "float64": "mut", "complex64": "mut", "complex128": "mut",
		"error": "dep", "any": "dep", "comparable": "dep",
	}
	goQualifiedTypeKinds = map[string]string{
		"sync.Mutex":     "lock",
		"sync.RWMutex":   "lock",
		"sync.Map":       "sync",
		"sync.Once":      "sync",
		"sync.WaitGroup": "sync",
		"sync.Cond":      "sync",
		"time.Time":      "mut",
		"time.Duration":  "mut",
	}
	goMutatingMethods = map[string]bool{
		"Lock": true, "RLock": true, "Unlock": true, "RUnlock": true, "TryLock": true, "TryRLock": true,
		"Store": true, "Swap": true, "CompareAndSwap": true, "Add": true,
		"Delete": true, "LoadOrStore": true, "LoadAndDelete": true, "Clear": true, "Do": true,
	}
	goLockAction = map[string]int{"Lock": 1, "RLock": 1, "TryLock": 1, "TryRLock": 1, "Unlock": -1, "RUnlock": -1}
)

// collectGoStateScope extracts per-file struct field skeletons, field/package-var
// accesses (read vs write/lock), and receiver method counts for package-level
// shared mutable state and host spread aggregation.
func collectGoStateScope(file *ast.File, ir *lang.FileIR) {
	if ir.IsTest {
		return
	}
	var decls []lang.StateFieldDecl
	refs := map[string]bool{}
	hostMethods := map[string]int{}
	hostPtrMethods := map[string]int{}
	var lockProxies []lang.LockProxyDecl
	proxyCalls := map[string]bool{}

	for _, decl := range file.Decls {
		if gd, ok := decl.(*ast.GenDecl); ok {
			decls = append(decls, collectGoDeclFields(gd)...)
			continue
		}
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		recvType := ""
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			rtExpr := fn.Recv.List[0].Type
			if rt := extractLocalTypeName(rtExpr); rt != "" {
				recvType = rt
				hostMethods[rt]++
				if _, isPtr := rtExpr.(*ast.StarExpr); isPtr {
					hostPtrMethods[rt]++
				}
			}
		}
		if fn.Body != nil {
			cbParams := collectGoFuncStateRefs(fn, refs, proxyCalls)
			if lp, ok := collectGoLockProxy(fn, recvType, cbParams); ok {
				lockProxies = append(lockProxies, lp)
			}
		}
	}
	if len(decls) == 0 && len(refs) == 0 && len(hostMethods) == 0 {
		return
	}

	scope := &lang.StateScope{
		Decls:       decls,
		LockProxies: lockProxies,
		ProxyCalls:  slices.Sorted(maps.Keys(proxyCalls)),
	}
	for _, k := range slices.Sorted(maps.Keys(refs)) {
		scope.Refs = append(scope.Refs, lang.StateRef{Target: k, Write: refs[k]})
	}
	for _, t := range slices.Sorted(maps.Keys(hostMethods)) {
		scope.Hosts = append(scope.Hosts, lang.HostSpan{Type: t, Methods: hostMethods[t], PtrMethods: hostPtrMethods[t]})
	}
	ir.StateScope = scope
}

func collectGoDeclFields(gd *ast.GenDecl) []lang.StateFieldDecl {
	var out []lang.StateFieldDecl
	for _, spec := range gd.Specs {
		if ts, ok := spec.(*ast.TypeSpec); ok {
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			for _, f := range st.Fields.List {
				kind := classifyGoFieldKind(f.Type)
				for _, name := range fieldDeclNames(f) {
					out = append(out, lang.StateFieldDecl{Owner: ts.Name.Name, Name: name, Kind: kind})
				}
			}
			continue
		}
		vs, ok := spec.(*ast.ValueSpec)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		kind := classifyGoPkgVarKind(vs)
		for _, n := range vs.Names {
			if n.Name != "_" {
				out = append(out, lang.StateFieldDecl{Name: n.Name, Kind: kind})
			}
		}
	}
	return out
}

func fieldDeclNames(f *ast.Field) []string {
	if len(f.Names) == 0 {
		if name := embeddedFieldName(f.Type); name != "" {
			return []string{name}
		}
		return nil
	}
	out := make([]string, 0, len(f.Names))
	for _, n := range f.Names {
		if n.Name != "_" {
			out = append(out, n.Name)
		}
	}
	return out
}

func classifyGoFieldKind(expr ast.Expr) string {
	if expr == nil {
		return "dep"
	}
	_, isPtr := expr.(*ast.StarExpr)
	base := unwrapStarExpr(expr)
	switch b := base.(type) {
	case *ast.ChanType:
		return "sync"
	case *ast.MapType, *ast.ArrayType, *ast.FuncType:
		return "mut"
	case *ast.Ident:
		if k, found := goIdentTypeKinds[b.Name]; found {
			return k
		}
		if isPtr {
			return "ptr:" + b.Name
		}
		return "sub:" + b.Name
	}
	s := strings.TrimPrefix(types.ExprString(base), "*")
	if k, found := goQualifiedTypeKinds[s]; found {
		return k
	}
	if strings.HasPrefix(s, "atomic.") {
		return "sync"
	}
	return "dep"
}

func classifyGoPkgVarKind(s *ast.ValueSpec) string {
	if s.Type != nil {
		k := classifyGoFieldKind(s.Type)
		if k == "lock" || k == "sync" || k == "mut" {
			return k
		}
		return "dep"
	}
	for _, val := range s.Values {
		if cl, ok := val.(*ast.CompositeLit); ok {
			_, isMap := cl.Type.(*ast.MapType)
			_, isArr := cl.Type.(*ast.ArrayType)
			if (isMap || isArr) && len(cl.Elts) == 0 {
				return "mut"
			}
			return "dep"
		}
		txt := types.ExprString(val)
		if strings.Contains(txt, "sync.Mutex") || strings.Contains(txt, "sync.RWMutex") {
			return "lock"
		}
		if lang.ContainsAny(txt, goVarMutTokens) {
			return "mut"
		}
	}
	return "dep"
}

func unwrapStarExpr(expr ast.Expr) ast.Expr {
	for star, ok := expr.(*ast.StarExpr); ok; star, ok = expr.(*ast.StarExpr) {
		expr = star.X
	}
	return expr
}

func extractLocalTypeName(expr ast.Expr) string {
	base := unwrapStarExpr(expr)
	if idx, ok := base.(*ast.IndexExpr); ok {
		return extractLocalTypeName(idx.X)
	}
	if idx, ok := base.(*ast.IndexListExpr); ok {
		return extractLocalTypeName(idx.X)
	}
	if id, ok := base.(*ast.Ident); ok && goIdentTypeKinds[id.Name] == "" {
		return id.Name
	}
	return ""
}

func embeddedFieldName(expr ast.Expr) string {
	base := unwrapStarExpr(expr)
	if id, ok := base.(*ast.Ident); ok {
		return id.Name
	}
	if sel, ok := base.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	return ""
}

func selectorChain(expr ast.Expr) (string, []string) {
	var rev []string
	cur := expr
	for sel, ok := cur.(*ast.SelectorExpr); ok; sel, ok = cur.(*ast.SelectorExpr) {
		rev = append(rev, sel.Sel.Name)
		cur = sel.X
	}
	id, ok := cur.(*ast.Ident)
	if !ok || len(rev) == 0 {
		return "", nil
	}
	slices.Reverse(rev)
	return id.Name, rev
}

func collectGoFuncStateRefs(fn *ast.FuncDecl, refs map[string]bool, proxyCalls map[string]bool) map[string]bool {
	prefixes := map[string]string{}
	ptrVars := map[string]bool{}
	locals := map[string]bool{}
	cbParams := map[string]bool{}
	bindFieldList := func(fl *ast.FieldList, typed, collectFuncs bool) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			tName := ""
			_, isPtr := f.Type.(*ast.StarExpr)
			_, isFunc := f.Type.(*ast.FuncType)
			if typed {
				tName = extractLocalTypeName(f.Type)
			}
			for _, n := range f.Names {
				locals[n.Name] = true
				if tName != "" && n.Name != "_" {
					prefixes[n.Name] = tName
					ptrVars[n.Name] = isPtr
				}
				if collectFuncs && isFunc && n.Name != "_" {
					cbParams[n.Name] = true
				}
			}
		}
	}
	bindFieldList(fn.Recv, true, false)
	bindFieldList(fn.Type.Params, true, true)
	bindFieldList(fn.Type.Results, false, false)

	written, indirectWrite, callFuns := collectFuncWritesAndCalls(fn.Body, locals, prefixes, ptrVars, proxyCalls)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if !locals[id.Name] && written[id] {
				refs[id.Name] = true
			}
			return true
		}
		v, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		root, chain := selectorChain(v)
		if pref, ok := prefixes[root]; ok {
			isMutCall := callFuns[v] && goMutatingMethods[chain[len(chain)-1]]
			if callFuns[v] {
				chain = chain[:len(chain)-1]
			}
			if len(chain) > 0 {
				write := isMutCall || indirectWrite[v] || ((ptrVars[root] || len(chain) > 1) && written[v])
				target := pref + "." + strings.Join(chain, ".")
				refs[target] = refs[target] || write
			}
			return false
		}
		if !locals[root] && written[v.X] {
			refs[root] = true
		}
		return true
	})
	return cbParams
}

func collectFuncWritesAndCalls(body *ast.BlockStmt, locals map[string]bool, prefixes map[string]string, ptrVars map[string]bool, proxyCalls map[string]bool) (map[ast.Node]bool, map[ast.Node]bool, map[ast.Node]bool) {
	written := map[ast.Node]bool{}
	indirectWrite := map[ast.Node]bool{}
	callFuns := map[ast.Node]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			collectAssignTargets(s, locals, prefixes, ptrVars, written, indirectWrite)
		case *ast.RangeStmt:
			if s.Tok == token.DEFINE {
				markIdentLocal(s.Key, locals)
				markIdentLocal(s.Value, locals)
			}
		case *ast.ValueSpec:
			for _, id := range s.Names {
				locals[id.Name] = true
			}
		case *ast.IncDecStmt:
			markWriteTarget(s.X, written, indirectWrite, false)
		case *ast.SendStmt:
			markWriteTarget(s.Chan, written, indirectWrite, true)
		case *ast.CallExpr:
			callFuns[s.Fun] = true
			if id, ok := s.Fun.(*ast.Ident); ok && id.Name == "delete" && len(s.Args) >= 1 {
				markWriteTarget(s.Args[0], written, indirectWrite, true)
			}
			if sel, ok := s.Fun.(*ast.SelectorExpr); ok {
				if goMutatingMethods[sel.Sel.Name] {
					markWriteTarget(sel.X, written, indirectWrite, true)
				} else if root, chain := selectorChain(sel); len(s.Args) > 0 && len(chain) >= 1 && prefixes[root] != "" {
					proxyCalls[prefixes[root]+"."+strings.Join(chain, ".")] = true
				}
			}
		}
		return true
	})
	return written, indirectWrite, callFuns
}

func anyArgRefsParam(args []ast.Expr, cbParams map[string]bool) bool {
	return slices.ContainsFunc(args, func(arg ast.Expr) bool {
		found := false
		ast.Inspect(arg, func(n ast.Node) bool {
			if _, isGo := n.(*ast.GoStmt); isGo {
				return false
			}
			if id, ok := n.(*ast.Ident); ok && cbParams[id.Name] {
				found = true
			}
			return !found
		})
		return found
	})
}

// collectGoLockProxy detects methods that acquire a receiver lock and synchronously invoke
// a caller-supplied callback parameter while that lock is held, or forward the callback to
// another method on the same receiver.
func collectGoLockProxy(fn *ast.FuncDecl, recvType string, cbParams map[string]bool) (lang.LockProxyDecl, bool) {
	if recvType == "" || len(cbParams) == 0 || len(fn.Recv.List[0].Names) == 0 || fn.Recv.List[0].Names[0].Name == "_" {
		return lang.LockProxyDecl{}, false
	}
	recvName := fn.Recv.List[0].Names[0].Name

	proxiedLocks, forwards, deferredLocks := map[string]bool{}, map[string]bool{}, map[string]bool{}
	recvSel := func(expr ast.Expr) (string, string, bool) {
		r, chain := selectorChain(expr)
		if r != recvName {
			return "", "", false
		}
		return recvType + "." + strings.Join(chain[:len(chain)-1], "."), chain[len(chain)-1], len(chain) >= 2
	}

	var walk func(ast.Node, map[string]bool)
	walk = func(root ast.Node, held map[string]bool) {
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.GoStmt, *ast.FuncLit:
				return false
			case *ast.BlockStmt:
				if x != root {
					walk(x, maps.Clone(held))
					return false
				}
			case *ast.DeferStmt:
				path, meth, hasField := recvSel(x.Call.Fun)
				if hasField && goLockAction[meth] < 0 && held[path] {
					deferredLocks[path] = true
					return false
				}
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && cbParams[id.Name] {
					maps.Copy(proxiedLocks, held)
					maps.Copy(proxiedLocks, deferredLocks)
					return true
				}
				path, meth, hasField := recvSel(x.Fun)
				act := goLockAction[meth]
				if hasField && act > 0 {
					held[path] = true
					return false
				}
				if hasField && act < 0 {
					delete(held, path)
					return false
				}
				if meth != "" && anyArgRefsParam(x.Args, cbParams) {
					forwards[strings.TrimSuffix(path, ".")+"."+meth] = true
				}
			}
			return true
		})
	}
	walk(fn.Body, map[string]bool{})

	if len(proxiedLocks)+len(forwards) == 0 {
		return lang.LockProxyDecl{}, false
	}
	return lang.LockProxyDecl{
		Method:   recvType + "." + fn.Name.Name,
		Locks:    slices.Sorted(maps.Keys(proxiedLocks)),
		Forwards: slices.Sorted(maps.Keys(forwards)),
	}, true
}

func collectAssignTargets(s *ast.AssignStmt, locals map[string]bool, prefixes map[string]string, ptrVars map[string]bool, written, indirectWrite map[ast.Node]bool) {
	for i, lhs := range s.Lhs {
		if s.Tok != token.DEFINE {
			markWriteTarget(lhs, written, indirectWrite, false)
			continue
		}
		id, ok := lhs.(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		locals[id.Name] = true
		if i >= len(s.Rhs) {
			continue
		}
		rhs := s.Rhs[i]
		if root, chain := selectorChain(rhs); len(chain) > 0 && prefixes[root] != "" {
			prefixes[id.Name] = prefixes[root] + "." + strings.Join(chain, ".")
			ptrVars[id.Name] = true
		}
	}
}

func markIdentLocal(expr ast.Expr, locals map[string]bool) {
	if id, ok := expr.(*ast.Ident); ok && id.Name != "_" {
		locals[id.Name] = true
	}
}

func markWriteTarget(expr ast.Expr, written, indirectWrite map[ast.Node]bool, indirect bool) {
	for expr != nil {
		if idx, ok := expr.(*ast.IndexExpr); ok {
			expr, indirect = idx.X, true
			continue
		}
		if par, ok := expr.(*ast.ParenExpr); ok {
			expr = par.X
			continue
		}
		if star, ok := expr.(*ast.StarExpr); ok {
			expr, indirect = star.X, true
			continue
		}
		written[expr] = true
		indirectWrite[expr] = indirectWrite[expr] || indirect
		return
	}
}
