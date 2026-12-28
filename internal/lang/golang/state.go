package golang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	goRemoteStoreTokens = []string{
		"redis.Client", "redis.UniversalClient", "redis.ClusterClient", "redis.Script",
		"clientv3.Client", "memcache.Client",
	}
	goMutableTokens = []string{"sync.Mutex", "sync.RWMutex", "sync.Map", "atomic."}
	goVarMutTokens  = []string{"make(map[", "make(chan", "sync.Map", "sync.Mutex", "sync.RWMutex", "atomic."}
	goLockHelpers   = map[string]bool{"Lock": true, "Acquire": true, "RLock": true}
	goLockPairs     = map[string]string{"Lock": "Unlock", "RLock": "RUnlock"}
)

func collectGoStateSurface(file *ast.File, ir *lang.FileIR, relPath string, allowed map[int]bool) {
	if ir.IsTest {
		return
	}
	mut, rem, asyncCnt := 0, 0, 0
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		dm, dr := scanGoGenDeclState(gd)
		mut += dm
		rem += dr
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if _, ok := n.(*ast.GoStmt); ok {
			asyncCnt++
		} else if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "NewTicker" || sel.Sel.Name == "AfterFunc") {
				asyncCnt++
			}
		}
		return true
	})
	lang.RecordStateSurface(ir, mut, rem, asyncCnt)
	lang.EmitDualStateFinding(ir, "go", "go/dual-state-fallback", relPath, allowed)
}

func scanGoGenDeclState(gd *ast.GenDecl) (mut, rem int) {
	for _, spec := range gd.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			st, ok := s.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			sm, sr := scanGoStructState(st)
			mut += sm
			rem += sr
		case *ast.ValueSpec:
			if gd.Tok != token.VAR {
				continue
			}
			m, r := classifyGoVarSpec(s)
			if m {
				mut += len(s.Names)
			}
			if r {
				rem += len(s.Names)
			}
		}
	}
	return mut, rem
}

func scanGoStructState(st *ast.StructType) (mut, rem int) {
	syncOrChan, maps := 0, 0
	for _, f := range st.Fields.List {
		n := max(1, len(f.Names))
		s := types.ExprString(f.Type)
		if lang.ContainsAny(s, goRemoteStoreTokens) {
			rem += n
		} else if _, isChan := f.Type.(*ast.ChanType); isChan || lang.ContainsAny(s, goMutableTokens) {
			syncOrChan += n
		} else if _, isMap := f.Type.(*ast.MapType); isMap {
			maps += n
		}
	}
	// Plain DTO/config structs with maps but no locks, channels, or remote stores are not state machines.
	if syncOrChan > 0 || rem > 0 {
		return syncOrChan + maps, rem
	}
	return 0, 0
}

func classifyGoTypeExpr(e ast.Expr) (mutable bool, remote bool) {
	if e == nil {
		return false, false
	}
	s := types.ExprString(e)
	if lang.ContainsAny(s, goRemoteStoreTokens) {
		return false, true
	}
	_, isChan := e.(*ast.ChanType)
	return isChan || lang.ContainsAny(s, goMutableTokens), false
}

func classifyGoVarSpec(s *ast.ValueSpec) (mutable bool, remote bool) {
	if s.Type != nil {
		return classifyGoTypeExpr(s.Type)
	}
	for _, val := range s.Values {
		if cl, ok := val.(*ast.CompositeLit); ok {
			if _, isMap := cl.Type.(*ast.MapType); isMap && len(cl.Elts) == 0 {
				return true, false
			}
		}
		txt := types.ExprString(val)
		if lang.ContainsAny(txt, goRemoteStoreTokens) {
			return false, true
		}
		if lang.ContainsAny(txt, goVarMutTokens) {
			return true, false
		}
	}
	return false, false
}

func countGoBoolParams(params *ast.FieldList) int {
	if params == nil {
		return 0
	}
	count := 0
	for _, f := range params.List {
		if id, ok := f.Type.(*ast.Ident); ok && id.Name == "bool" {
			count += max(1, len(f.Names))
		}
	}
	return count
}

// inspectGoUnguardedLock flags manual mu.Lock()/RLock() without defer Unlock() when
// an early return exists between Lock and Unlock without unlocking first.
func inspectGoUnguardedLock(relPath, fnName, display string, body *ast.BlockStmt, allowed map[int]bool, lineOf func(token.Pos) int) []lang.Finding {
	if body == nil || goLockHelpers[fnName] {
		return nil
	}
	var out []lang.Finding
	for i, stmt := range body.List {
		recv, lockMeth, unlockMeth, lockLn := extractLockStmt(stmt, lineOf)
		if recv == "" || lang.IsAllowedLine(allowed, lockLn) {
			continue
		}
		rest := body.List[i+1:]
		if !hasDeferUnlock(rest, recv, unlockMeth) && hasEarlyReturnWithoutUnlock(rest, recv, unlockMeth) {
			out = append(out, lang.Finding{
				Rule:     "go/unguarded-claim",
				Severity: lang.SeverityWarn,
				Lang:     "go",
				File:     relPath,
				Line:     lockLn,
				Symbol:   display,
				Detail: fmt.Sprintf(
					"函数 %s() 手动调用 %s.%s() 未使用 defer %s() 且中间存在未解锁的早退 return，存在死锁/占位泄漏风险",
					display, recv, lockMeth, unlockMeth),
			})
		}
	}
	return out
}

func extractLockStmt(stmt ast.Stmt, lineOf func(token.Pos) int) (recv, lockMeth, unlockMeth string, ln int) {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return "", "", "", 0
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", "", "", 0
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", "", 0
	}
	if unlock, ok := goLockPairs[sel.Sel.Name]; ok {
		return types.ExprString(sel.X), sel.Sel.Name, unlock, lineOf(call.Pos())
	}
	return "", "", "", 0
}

func isUnlockCall(stmt ast.Stmt, recv, unlockMeth string) bool {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == unlockMeth && types.ExprString(sel.X) == recv
}

func hasDeferUnlock(stmts []ast.Stmt, recv, unlockMeth string) bool {
	for _, st := range stmts {
		ds, ok := st.(*ast.DeferStmt)
		if !ok {
			continue
		}
		if sel, ok := ds.Call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == unlockMeth && types.ExprString(sel.X) == recv {
			return true
		}
	}
	return false
}

func hasEarlyReturnWithoutUnlock(stmts []ast.Stmt, recv, unlockMeth string) bool {
	for _, st := range stmts {
		if isUnlockCall(st, recv, unlockMeth) {
			return false
		}
		if blockHasLeakyReturn(st, recv, unlockMeth) {
			return true
		}
	}
	return false
}

func blockHasLeakyReturn(st ast.Stmt, recv, unlockMeth string) bool {
	switch v := st.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.IfStmt:
		return hasReturnWithoutPriorUnlock(v.Body, recv, unlockMeth) || (v.Else != nil && blockHasLeakyReturn(v.Else, recv, unlockMeth))
	case *ast.BlockStmt:
		return hasReturnWithoutPriorUnlock(v, recv, unlockMeth)
	}
	return false
}

func hasReturnWithoutPriorUnlock(blk *ast.BlockStmt, recv, unlockMeth string) bool {
	if blk == nil {
		return false
	}
	unlocked := false
	for _, st := range blk.List {
		if isUnlockCall(st, recv, unlockMeth) {
			unlocked = true
		} else if _, isRet := st.(*ast.ReturnStmt); isRet && !unlocked {
			return true
		}
	}
	return false
}
