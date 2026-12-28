package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	httpRouteRe   = regexp.MustCompile(`"(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/[^"\r\n]*)"`)
	createTableRe = regexp.MustCompile(`(?i)(?:^|[\n;])[ \t]*CREATE\s+(?:(?:TEMP|TEMPORARY|VIRTUAL)\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([` + "`" + `"\[]?[A-Za-z_][A-Za-z0-9_]*[` + "`" + `"\]]?)`)
)

type importAliases struct {
	regexpNames map[string]bool
	timeNames   map[string]bool
	execNames   map[string]bool
}

// ModuleOf maps a Go relative path to its package/module grouping.
func ModuleOf(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	parts := strings.Split(dir, "/")
	if len(parts) >= 2 && (parts[0] == "internal" || parts[0] == "cmd" || parts[0] == "pkg") {
		return parts[0] + "/" + parts[1]
	}
	return dir
}

// Analyze parses a Go source file with the standard library go/parser & go/ast.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.FileIR{
		Path:   relPath,
		Lang:   "go",
		Module: ModuleOf(relPath),
		IsTest: isTest,
		LOC:    lang.CountLOC(src),
		Bytes:  len(src),
	}
	ir.DebtMarkers, ir.TestSkips = lang.CountDebtMarkers(src, isTest)
	if !isTest {
		ir.Dup = lang.ExtractDupFingerprint(src)
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		ir.ParseError = err.Error()
	}
	if file == nil {
		return ir
	}
	ir.Package = file.Name.Name

	allowed := lang.AllowLines(src)
	imports, aliases := collectImports(file, fset)
	ir.Imports = imports
	lineOf := func(p token.Pos) int { return fset.PositionFor(p, false).Line }

	if isTest {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
				ir.TestCases++
			}
		}
		for _, st := range scanSerialTests(file, fset) {
			ir.Findings = append(ir.Findings, lang.Finding{
				Rule:     "go/serial-test",
				Severity: lang.SeverityInfo,
				Lang:     "go",
				File:     relPath,
				Line:     st.line,
				Symbol:   st.name,
				Detail:   "可并行测试缺少 t.Parallel()（或补 // serial: <原因>）",
			})
		}
	} else {
		ir.TopSymbols, ir.RefSymbols = collectFileSymbols(file)
		ir.Routes, ir.Tables = extractRoutesAndTables(file)
		collectGoStateSurface(file, &ir, relPath, allowed)
	}
	pkgInitLits := collectPkgInitFuncLits(file)

	ast.Inspect(file, func(n ast.Node) bool {
		var body *ast.BlockStmt
		var results *ast.FieldList
		var name, display string
		var isPkgInit bool
		switch f := n.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.CaseClause, *ast.SwitchStmt, *ast.TypeSwitchStmt:
			ir.Branches++
			return true
		case *ast.FuncDecl:
			body, results, name, display = f.Body, f.Type.Results, f.Name.Name, f.Name.Name
			if f.Recv != nil && len(f.Recv.List) > 0 {
				recv := strings.TrimPrefix(types.ExprString(f.Recv.List[0].Type), "*")
				display = recv + "." + name
			} else if name == "init" {
				isPkgInit = true
			}
		case *ast.FuncLit:
			body, results, name, display = f.Body, f.Type.Results, "func", "func@"+strconv.Itoa(lineOf(f.Pos()))
			isPkgInit = pkgInitLits[f]
		default:
			return true
		}
		if body == nil {
			return false
		}
		if !isTest {
			ir.Findings = append(ir.Findings, scanFuncPerf(relPath, display, n, body, results, aliases, allowed, isPkgInit, lineOf)...)
			if fd, ok := n.(*ast.FuncDecl); ok {
				lang.EmitFlagExplosion(&ir, "go", "go/flag-explosion", relPath, display, lineOf(fd.Pos()), countGoBoolParams(fd.Type.Params), allowed)
				ir.Findings = append(ir.Findings, inspectGoUnguardedLock(relPath, name, display, body, allowed, lineOf)...)
			}
		}
		startLn, endLn := lineOf(n.Pos()), lineOf(body.End())
		fnLOC := endLn - startLn + 1

		br := 0
		ast.Inspect(body, func(stmt ast.Node) bool {
			switch stmt.(type) {
			case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.CaseClause, *ast.SwitchStmt, *ast.TypeSwitchStmt:
				br++
			}
			return true
		})
		ir.Functions = append(ir.Functions, lang.FuncInfo{
			Name: name, DisplayName: display, Line: startLn, EndLine: endLn, LOC: fnLOC, Branches: br,
		})
		return true
	})

	return ir
}

func collectImports(file *ast.File, fset *token.FileSet) ([]lang.ImportRef, importAliases) {
	var refs []lang.ImportRef
	seen := map[string]bool{}
	aliases := importAliases{
		regexpNames: map[string]bool{},
		timeNames:   map[string]bool{},
		execNames:   map[string]bool{},
	}
	for _, spec := range file.Imports {
		impPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if !seen[impPath] {
			seen[impPath] = true
			refs = append(refs, lang.ImportRef{Spec: impPath, Runtime: true, Line: fset.PositionFor(spec.Path.Pos(), false).Line})
		}
		name := path.Base(impPath)
		if spec.Name != nil {
			if spec.Name.Name == "_" || spec.Name.Name == "." {
				continue
			}
			name = spec.Name.Name
		}
		switch {
		case impPath == "regexp":
			aliases.regexpNames[name] = true
		case impPath == "time":
			aliases.timeNames[name] = true
		case impPath == "os/exec" || strings.HasSuffix(impPath, "/internal/procutil"):
			aliases.execNames[name] = true
		}
	}
	return refs, aliases
}

func extractRoutesAndTables(file *ast.File) ([]string, []string) {
	routeSet := map[string]bool{}
	tableSet := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if m := httpRouteRe.FindStringSubmatch(lit.Value); len(m) == 3 {
			routeSet[m[1]+" "+m[2]] = true
		}
		unq, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if strings.Contains(strings.ToUpper(unq), "CREATE") && strings.Contains(strings.ToUpper(unq), "TABLE") {
			for _, m := range createTableRe.FindAllStringSubmatch(unq, -1) {
				if len(m) >= 2 {
					tbl := strings.ToLower(strings.Trim(m[1], "\"`[]"))
					if tbl != "" {
						tableSet[tbl] = true
					}
				}
			}
		}
		return true
	})
	return sortedKeys(routeSet), sortedKeys(tableSet)
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isStringExpr(e ast.Expr, strVars map[string]bool) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return v.Kind == token.STRING
	case *ast.Ident:
		return strVars[v.Name]
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			return isStringExpr(v.X, strVars) || isStringExpr(v.Y, strVars)
		}
	case *ast.CallExpr:
		if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "string" {
			return true
		}
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok {
				if x.Name == "fmt" && strings.HasPrefix(sel.Sel.Name, "Sprint") {
					return true
				}
				if x.Name == "strings" && (sel.Sel.Name == "TrimSpace" || sel.Sel.Name == "Join" ||
					sel.Sel.Name == "Repeat" || sel.Sel.Name == "Replace" || sel.Sel.Name == "ReplaceAll") {
					return true
				}
			}
		}
	}
	return false
}

func collectStrVars(fn ast.Node) map[string]bool {
	m := map[string]bool{}
	strSlices := map[string]bool{}
	var params *ast.FieldList
	switch f := fn.(type) {
	case *ast.FuncDecl:
		params = f.Type.Params
	case *ast.FuncLit:
		params = f.Type.Params
	}
	if params != nil {
		for _, fl := range params.List {
			if id, ok := fl.Type.(*ast.Ident); ok && id.Name == "string" {
				for _, n := range fl.Names {
					m[n.Name] = true
				}
			} else if arr, ok := fl.Type.(*ast.ArrayType); ok {
				if elt, ok := arr.Elt.(*ast.Ident); ok && elt.Name == "string" {
					for _, n := range fl.Names {
						strSlices[n.Name] = true
					}
				}
			}
		}
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.RangeStmt:
			if x, ok := s.X.(*ast.Ident); ok && strSlices[x.Name] {
				if v, ok := s.Value.(*ast.Ident); ok && v.Name != "_" {
					m[v.Name] = true
				}
			}
		case *ast.ValueSpec:
			isStrType := false
			if id, ok := s.Type.(*ast.Ident); ok && id.Name == "string" {
				isStrType = true
			}
			for i, name := range s.Names {
				if isStrType || (i < len(s.Values) && isStringExpr(s.Values[i], m)) {
					m[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				for i, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && i < len(s.Rhs) && isStringExpr(s.Rhs[i], m) {
						m[id.Name] = true
					}
				}
			}
		}
		return true
	})
	return m
}

func blockExitsAfter(block *ast.BlockStmt, stmt ast.Stmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	idx := -1
	for i, s := range block.List {
		if s == stmt {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	last := block.List[len(block.List)-1]
	switch b := last.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return b.Tok == token.BREAK
	}
	return false
}

func returnsTimeTicker(results *ast.FieldList, timeNames map[string]bool) bool {
	if results == nil {
		return false
	}
	for _, r := range results.List {
		star, ok := r.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Ticker" {
			continue
		}
		if x, ok := sel.X.(*ast.Ident); ok && timeNames[x.Name] {
			return true
		}
	}
	return false
}

func scanTickerLeaks(relPath, fnSym string, body *ast.BlockStmt, results *ast.FieldList, aliases importAliases, allowed map[int]bool, lineOf func(token.Pos) int) []lang.Finding {
	if len(aliases.timeNames) == 0 || returnsTimeTicker(results, aliases.timeNames) {
		return nil
	}
	isNewTickerCall := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "NewTicker" {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && aliases.timeNames[x.Name]
	}

	type tickerDecl struct {
		name string
		line int
	}
	var decls []tickerDecl
	seenCallPos := map[token.Pos]bool{}
	stoppedVars := map[string]bool{}
	escapedVars := map[string]bool{}

	ast.Inspect(body, func(cn ast.Node) bool {
		switch node := cn.(type) {
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if !isNewTickerCall(rhs) {
					continue
				}
				seenCallPos[rhs.Pos()] = true
				if i < len(node.Lhs) {
					if lhs, ok := node.Lhs[i].(*ast.Ident); ok {
						decls = append(decls, tickerDecl{name: lhs.Name, line: lineOf(rhs.Pos())})
					}
				} else {
					decls = append(decls, tickerDecl{name: "_", line: lineOf(rhs.Pos())})
				}
			}
		case *ast.ValueSpec:
			for i, rhs := range node.Values {
				if !isNewTickerCall(rhs) {
					continue
				}
				seenCallPos[rhs.Pos()] = true
				if i < len(node.Names) {
					decls = append(decls, tickerDecl{name: node.Names[i].Name, line: lineOf(rhs.Pos())})
				} else {
					decls = append(decls, tickerDecl{name: "_", line: lineOf(rhs.Pos())})
				}
			}
		case *ast.CallExpr:
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Stop" {
				if id, ok := sel.X.(*ast.Ident); ok {
					stoppedVars[id.Name] = true
				}
			}
		case *ast.ReturnStmt:
			for _, res := range node.Results {
				if id, ok := res.(*ast.Ident); ok {
					escapedVars[id.Name] = true
				}
			}
		}
		return true
	})

	ast.Inspect(body, func(cn ast.Node) bool {
		if call, ok := cn.(*ast.CallExpr); ok && isNewTickerCall(call) && !seenCallPos[call.Pos()] {
			decls = append(decls, tickerDecl{name: "_", line: lineOf(call.Pos())})
		}
		return true
	})

	var out []lang.Finding
	for _, d := range decls {
		if d.name != "_" && (stoppedVars[d.name] || escapedVars[d.name]) {
			continue
		}
		if !lang.IsAllowedLine(allowed, d.line) {
			out = append(out, lang.Finding{
				Rule:     "go/ticker-no-stop",
				Severity: lang.SeverityHard,
				Lang:     "go",
				File:     relPath,
				Line:     d.line,
				Symbol:   fnSym,
				Detail:   "time.NewTicker 缺少配对的 Stop() 释放，存在定时器泄漏风险",
			})
		}
	}
	return out
}

func collectPkgInitFuncLits(file *ast.File) map[*ast.FuncLit]bool {
	m := map[*ast.FuncLit]bool{}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, val := range vs.Values {
				if call, ok := val.(*ast.CallExpr); ok {
					if lit, ok := call.Fun.(*ast.FuncLit); ok {
						m[lit] = true
					}
				}
			}
		}
	}
	return m
}

func scanFuncPerf(relPath, fnSym string, fnNode ast.Node, body *ast.BlockStmt, results *ast.FieldList, aliases importAliases, allowed map[int]bool, isPkgInit bool, lineOf func(token.Pos) int) []lang.Finding {
	out := scanTickerLeaks(relPath, fnSym, body, results, aliases, allowed, lineOf)
	strVars := collectStrVars(fnNode)

	var walk func(node ast.Node, loopDepth int, parentBlock *ast.BlockStmt, declDepth map[string]int)
	walk = func(node ast.Node, loopDepth int, parentBlock *ast.BlockStmt, declDepth map[string]int) {
		if node == nil {
			return
		}
		switch cur := node.(type) {
		case *ast.FuncLit:
			if cur != fnNode {
				return
			}
		case *ast.BlockStmt:
			localDepth := declDepth
			if loopDepth > 0 {
				localDepth = make(map[string]int, len(declDepth)+4)
				for k, v := range declDepth {
					localDepth[k] = v
				}
			}
			for _, st := range cur.List {
				recordLocalDeclDepth(st, loopDepth, localDepth)
				walk(st, loopDepth, cur, localDepth)
			}
			return
		case *ast.ForStmt:
			walk(cur.Init, loopDepth, parentBlock, declDepth)
			walk(cur.Cond, loopDepth, parentBlock, declDepth)
			walk(cur.Post, loopDepth, parentBlock, declDepth)
			walk(cur.Body, loopDepth+1, nil, declDepth)
			return
		case *ast.RangeStmt:
			walk(cur.X, loopDepth, parentBlock, declDepth)
			walk(cur.Body, loopDepth+1, nil, declDepth)
			return
		case *ast.AssignStmt:
			if loopDepth > 0 && cur.Tok == token.ADD_ASSIGN && len(cur.Lhs) == 1 && len(cur.Rhs) == 1 {
				lhsId, isId := cur.Lhs[0].(*ast.Ident)
				if isId {
					if d, ok := declDepth[lhsId.Name]; ok && d >= loopDepth {
						break
					}
				}
				if ((isId && strVars[lhsId.Name]) || isStringExpr(cur.Rhs[0], strVars)) && !blockExitsAfter(parentBlock, cur) {
					ln := lineOf(cur.Pos())
					if !lang.IsAllowedLine(allowed, ln) {
						out = append(out, lang.Finding{
							Rule:     "go/loop-string-concat",
							Severity: lang.SeverityWarn,
							Lang:     "go",
							File:     relPath,
							Line:     ln,
							Symbol:   fnSym,
							Detail:   "循环内 string += 拼接（建议改用 strings.Builder）",
						})
					}
				}
			}
		case *ast.CallExpr:
			if loopDepth > 0 {
				if sel, ok := cur.Fun.(*ast.SelectorExpr); ok {
					ln := lineOf(cur.Pos())
					if x, ok := sel.X.(*ast.Ident); ok {
						if !isPkgInit && aliases.regexpNames[x.Name] && (sel.Sel.Name == "Compile" || sel.Sel.Name == "MustCompile" ||
							sel.Sel.Name == "CompilePOSIX" || sel.Sel.Name == "MustCompilePOSIX") {
							if !lang.IsAllowedLine(allowed, ln) {
								out = append(out, lang.Finding{
									Rule:     "go/loop-regexp-compile",
									Severity: lang.SeverityHard,
									Lang:     "go",
									File:     relPath,
									Line:     ln,
									Symbol:   fnSym,
									Detail:   x.Name + "." + sel.Sel.Name + " 位于循环内（请提升到包级变量）",
								})
							}
						}
						if aliases.execNames[x.Name] && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
							if !lang.IsAllowedLine(allowed, ln) {
								out = append(out, lang.Finding{
									Rule:     "go/loop-subprocess",
									Severity: lang.SeverityHard,
									Lang:     "go",
									File:     relPath,
									Line:     ln,
									Symbol:   fnSym,
									Detail:   x.Name + "." + sel.Sel.Name + " 位于循环内（请批处理或加 // catscoop:allow 说明）",
								})
							}
						}
					}
					if len(cur.Args) >= 1 && (sel.Sel.Name == "Query" || sel.Sel.Name == "QueryContext" ||
						sel.Sel.Name == "QueryRow" || sel.Sel.Name == "QueryRowContext") {
						if !lang.IsAllowedLine(allowed, ln) {
							out = append(out, lang.Finding{
								Rule:     "go/loop-sql-query",
								Severity: lang.SeverityHard,
								Lang:     "go",
								File:     relPath,
								Line:     ln,
								Symbol:   fnSym,
								Detail:   "." + sel.Sel.Name + "() 位于循环内（N+1 查询风险，请改用批量查询）",
							})
						}
					}
				}
			}
		}
		ast.Inspect(node, func(child ast.Node) bool {
			if child == node {
				return true
			}
			walk(child, loopDepth, parentBlock, declDepth)
			return false
		})
	}
	walk(body, 0, nil, map[string]int{})
	return out
}

func recordLocalDeclDepth(st ast.Stmt, loopDepth int, declDepth map[string]int) {
	if loopDepth <= 0 {
		return
	}
	switch s := st.(type) {
	case *ast.AssignStmt:
		if s.Tok == token.DEFINE {
			for _, lhs := range s.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
					declDepth[id.Name] = loopDepth
				}
			}
		}
	case *ast.DeclStmt:
		if gd, ok := s.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
			for _, sp := range gd.Specs {
				if vs, ok := sp.(*ast.ValueSpec); ok {
					for _, nm := range vs.Names {
						if nm.Name != "_" {
							declDepth[nm.Name] = loopDepth
						}
					}
				}
			}
		}
	}
}

type serialTest struct {
	name string
	line int
}

func scanSerialTests(file *ast.File, fset *token.FileSet) []serialTest {
	var serial []serialTest
	var allowLines map[int]bool
	lineOf := func(p token.Pos) int { return fset.PositionFor(p, false).Line }

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		if !strings.HasPrefix(name, "Test") || name == "TestMain" || strings.Contains(name, "Helper") {
			continue
		}
		if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 || len(fn.Type.Params.List[0].Names) != 1 {
			continue
		}
		star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "T" {
			continue
		}
		tName := fn.Type.Params.List[0].Names[0].Name
		hasParallel := false
		mutatesGlobal := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			s, ok := ce.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := s.X.(*ast.Ident); ok && id.Name == tName && s.Sel.Name == "Parallel" {
				hasParallel = true
				return false
			}
			switch s.Sel.Name {
			case "Setenv", "Unsetenv", "Chdir", "IsolateTestHome":
				mutatesGlobal = true
				return false
			}
			return true
		})
		if hasParallel || mutatesGlobal {
			continue
		}
		if allowLines == nil {
			allowLines = map[int]bool{}
			for _, cg := range file.Comments {
				for _, c := range cg.List {
					if idx := strings.Index(strings.ToLower(c.Text), "serial:"); idx >= 0 {
						rest := strings.TrimSpace(strings.TrimSuffix(c.Text[idx+len("serial:"):], "*/"))
						if rest != "" {
							for ln := lineOf(c.Pos()); ln <= lineOf(c.End()); ln++ {
								allowLines[ln] = true
							}
						}
					}
				}
			}
		}
		declLine := lineOf(fn.Pos())
		bodyLine := lineOf(fn.Body.Lbrace)
		exempt := false
		for ln := declLine - 1; ln <= bodyLine+2; ln++ {
			if allowLines[ln] {
				exempt = true
				break
			}
		}
		if fn.Doc != nil && !exempt {
			for ln := lineOf(fn.Doc.Pos()); ln <= lineOf(fn.Doc.End()); ln++ {
				if allowLines[ln] {
					exempt = true
					break
				}
			}
		}
		if !exempt {
			serial = append(serial, serialTest{name: name, line: declLine})
		}
	}
	return serial
}

func collectFileSymbols(file *ast.File) ([]string, []string) {
	var topFuncs, idents []string
	seen := map[string]bool{}
	skip := map[ast.Node]bool{}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name != "init" && fn.Name.Name != "_" {
			topFuncs = append(topFuncs, fn.Name.Name)
		}
		var roots []ast.Node
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				roots = append(roots, d.Body)
			}
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				if vs, ok := sp.(*ast.ValueSpec); ok {
					for _, val := range vs.Values {
						roots = append(roots, val)
					}
				}
			}
		}
		for _, r := range roots {
			ast.Inspect(r, func(n ast.Node) bool {
				if skip[n] {
					return false
				}
				switch v := n.(type) {
				case *ast.SelectorExpr:
					skip[v.Sel] = true
				case *ast.KeyValueExpr:
					skip[v.Key] = true
				case *ast.Ident:
					if len(v.Name) > 1 && !seen[v.Name] {
						seen[v.Name] = true
						idents = append(idents, v.Name)
					}
				}
				return true
			})
		}
	}
	return topFuncs, idents
}
