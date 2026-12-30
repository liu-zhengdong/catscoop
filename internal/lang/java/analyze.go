package java

import (
	"fmt"
	"path"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtsjava "github.com/odvcencio/gotreesitter/grammars/java"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	javaPool *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		javaPool = gts.NewParserPool(gtsjava.Language())
	})
	return javaPool
}

var (
	branchNodes = map[string]bool{
		"if_statement": true, "for_statement": true, "enhanced_for_statement": true,
		"while_statement": true, "do_statement": true, "switch_expression": true,
		"switch_block_statement_group": true, "switch_rule": true, "catch_clause": true,
		"ternary_expression": true,
	}
	loopNodes = map[string]bool{
		"for_statement": true, "enhanced_for_statement": true,
		"while_statement": true, "do_statement": true,
	}
	routeAnnos = map[string]string{
		"RequestMapping": "ANY",
		"GetMapping":     "GET",
		"PostMapping":    "POST",
		"PutMapping":     "PUT",
		"DeleteMapping":  "DELETE",
		"PatchMapping":   "PATCH",
	}
	daoSuffixes       = []string{"Mapper", "Repository", "Dao", "DAO"}
	externalPkgPrefix = []string{"java.", "javax.", "jakarta.", "org.springframework.", "org.slf4j.", "org.apache.", "com.fasterxml.", "lombok.", "io.swagger.", "cn.hutool."}
)

func isExternalJavaImport(imp string) bool {
	for _, p := range externalPkgPrefix {
		if strings.HasPrefix(imp, p) {
			return true
		}
	}
	return false
}

func isDAOReceiver(name string) bool {
	for _, suf := range daoSuffixes {
		if strings.HasSuffix(name, suf) && len(name) > len(suf) {
			return true
		}
	}
	return false
}

// ModuleFromPackage normalizes Java package names to concise architectural modules
// (e.g. "com.macro.mall.service.impl" -> "com.macro.mall.service", falling back to path dir).
func ModuleFromPackage(pkg, relPath string) string {
	if pkg == "" {
		dir := path.Dir(relPath)
		if dir == "." || dir == "" {
			return "root"
		}
		return dir
	}
	// Group `.impl` subpackages into their owning service/domain package to keep topology clear.
	if strings.HasSuffix(pkg, ".impl") {
		return strings.TrimSuffix(pkg, ".impl")
	}
	return pkg
}

func isStaticFinalField(n *gts.Node, l *gts.Language, src []byte) bool {
	hasStatic, hasFinal := false, false
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.Type(l) != "modifiers" {
			continue
		}
		for j := 0; j < c.ChildCount(); j++ {
			switch c.Child(j).Text(src) {
			case "static":
				hasStatic = true
			case "final":
				hasFinal = true
			}
		}
	}
	return hasStatic && hasFinal
}

func sameSpan(a, b *gts.Node) bool {
	return a != nil && b != nil && a.StartByte() == b.StartByte() && a.EndByte() == b.EndByte()
}

func firstStringLit(n *gts.Node, l *gts.Language, src []byte) string {
	if n == nil {
		return ""
	}
	if n.Type(l) == "string_literal" {
		return strings.Trim(n.Text(src), `"`)
	}
	for i := 0; i < n.ChildCount(); i++ {
		if s := firstStringLit(n.Child(i), l, src); s != "" {
			return s
		}
	}
	return ""
}

type javaWalker struct {
	ir               *lang.FileIR
	l                *gts.Language
	src              []byte
	relPath          string
	isTest           bool
	allowed          map[int]bool
	imports          []string
	isController     bool
	classRoutePrefix string
	seenRef          map[string]bool
	state            lang.StateSurface
}

func (w *javaWalker) countSubBranches(n *gts.Node) int {
	if n == nil {
		return 0
	}
	c := 0
	if branchNodes[n.Type(w.l)] {
		c = 1
	}
	for i := 0; i < n.ChildCount(); i++ {
		c += w.countSubBranches(n.Child(i))
	}
	return c
}

func (w *javaWalker) walk(n *gts.Node, loopDepth int, inInterface bool, curClass string) {
	if n == nil {
		return
	}
	t := n.Type(w.l)
	if branchNodes[t] {
		w.ir.Branches++
	}
	switch t {
	case "package_declaration":
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Type(w.l) == "scoped_identifier" || c.Type(w.l) == "identifier" {
				pkgName := c.Text(w.src)
				w.ir.Package = pkgName
				w.ir.Module = ModuleFromPackage(pkgName, w.relPath)
				if strings.Contains(strings.ToLower(pkgName), ".controller") {
					w.isController = true
				}
			}
		}
	case "import_declaration":
		txt := strings.TrimSpace(n.Text(w.src))
		txt = strings.TrimPrefix(txt, "import ")
		txt = strings.TrimPrefix(txt, "static ")
		txt = strings.TrimSuffix(txt, ";")
		txt = strings.TrimSpace(txt)
		if txt != "" {
			w.imports = append(w.imports, txt)
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Spec: txt, Runtime: true, Line: int(n.StartPoint().Row) + 1})
		}
	case "type_identifier":
		name := n.Text(w.src)
		if len(name) > 1 && !w.seenRef[name] {
			w.seenRef[name] = true
			w.ir.RefSymbols = append(w.ir.RefSymbols, name)
		}
	case "interface_declaration":
		if nn := n.ChildByFieldName("name", w.l); nn != nil {
			w.ir.TopSymbols = append(w.ir.TopSymbols, nn.Text(w.src))
		}
		for i := 0; i < n.ChildCount(); i++ {
			w.walk(n.Child(i), loopDepth, true, curClass)
		}
		return
	case "enum_declaration", "record_declaration":
		if nn := n.ChildByFieldName("name", w.l); nn != nil {
			w.ir.TopSymbols = append(w.ir.TopSymbols, nn.Text(w.src))
		}
	case "class_declaration":
		w.walkClass(n, loopDepth)
		return
	case "method_declaration":
		w.inspectMethod(n, inInterface, curClass)
	case "catch_clause":
		if !w.isTest {
			body := n.ChildByFieldName("body", w.l)
			ln := int(n.StartPoint().Row) + 1
			if body != nil && body.NamedChildCount() == 0 && !lang.IsAllowedLine(w.allowed, ln) {
				w.ir.Findings = append(w.ir.Findings, lang.Finding{
					Rule:     "java/empty-catch",
					Severity: lang.SeverityWarn,
					Lang:     "java",
					File:     w.relPath,
					Line:     ln,
					Symbol:   curClass,
					Detail:   "空 catch 块静默吞掉异常，易掩盖线上故障",
				})
			}
		}
	case "method_invocation":
		if !w.isTest && loopDepth > 0 {
			w.inspectLoopCall(n)
		}
	case "enhanced_for_statement":
		// The iterable expression (value) is evaluated once before iteration; only the body runs per item.
		body := n.ChildByFieldName("body", w.l)
		for i := 0; i < n.ChildCount(); i++ {
			ch := n.Child(i)
			d := loopDepth
			if sameSpan(ch, body) {
				d = loopDepth + 1
			}
			w.walk(ch, d, inInterface, curClass)
		}
		return
	case "for_statement":
		// The initializer runs once; condition, update, and body execute in the loop.
		initNode := n.ChildByFieldName("init", w.l)
		for i := 0; i < n.ChildCount(); i++ {
			ch := n.Child(i)
			d := loopDepth + 1
			if sameSpan(ch, initNode) {
				d = loopDepth
			}
			w.walk(ch, d, inInterface, curClass)
		}
		return
	}

	nextDepth := loopDepth
	if loopNodes[t] {
		nextDepth++
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), nextDepth, inInterface, curClass)
	}
}

func (w *javaWalker) walkClass(n *gts.Node, loopDepth int) {
	clsName := ""
	if nn := n.ChildByFieldName("name", w.l); nn != nil {
		clsName = nn.Text(w.src)
		w.ir.TopSymbols = append(w.ir.TopSymbols, clsName)
	}
	localPrefix := ""
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.Type(w.l) != "modifiers" {
			continue
		}
		for j := 0; j < c.NamedChildCount(); j++ {
			mc := c.NamedChild(j)
			if mc.Type(w.l) != "marker_annotation" && mc.Type(w.l) != "annotation" {
				continue
			}
			an := annotationSimpleName(mc, w.l, w.src)
			if an == "Controller" || an == "RestController" {
				w.isController = true
			}
			if an == "RequestMapping" {
				localPrefix = firstStringLit(mc, w.l, w.src)
			}
			if an == "Table" || an == "Entity" {
				tbl := firstStringLit(mc, w.l, w.src)
				if tbl == "" {
					tbl = clsName
				}
				if tbl != "" {
					w.ir.Tables = append(w.ir.Tables, tbl)
				}
			}
		}
	}
	if body := n.ChildByFieldName("body", w.l); body != nil {
		fields := 0
		for i := 0; i < body.NamedChildCount(); i++ {
			ch := body.NamedChild(i)
			if ch.Type(w.l) == "field_declaration" {
				if !w.isTest {
					w.state.AddField(classifyJavaField(ch, w.l, w.src))
				}
				if !isStaticFinalField(ch, w.l, w.src) {
					fields++
				}
			}
		}
		ln := int(n.StartPoint().Row) + 1
		w.ir.ClassFields = append(w.ir.ClassFields, lang.ClassInfo{
			Name: clsName, Fields: fields, Line: ln,
		})
		if !w.isTest && fields >= 30 && !lang.IsAllowedLine(w.allowed, ln) {
			w.ir.Findings = append(w.ir.Findings, lang.Finding{
				Rule:     "java/wide-class",
				Severity: lang.SeverityWarn,
				Lang:     "java",
				File:     w.relPath,
				Line:     ln,
				Symbol:   clsName,
				Detail:   fmt.Sprintf("类 %s 含 %d 个字段（≥30），疑似超宽实体或 God DTO", clsName, fields),
			})
		}
	}
	prevPrefix := w.classRoutePrefix
	if localPrefix != "" {
		w.classRoutePrefix = localPrefix
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), loopDepth, false, clsName)
	}
	w.classRoutePrefix = prevPrefix
}

func (w *javaWalker) inspectMethod(n *gts.Node, inInterface bool, curClass string) {
	startLn := int(n.StartPoint().Row) + 1
	endLn := int(n.EndPoint().Row) + 1
	mLOC := endLn - startLn + 1
	mName := ""
	if nn := n.ChildByFieldName("name", w.l); nn != nil {
		mName = nn.Text(w.src)
	}
	display := mName
	if curClass != "" {
		display = curClass + "." + mName
	}
	body := n.ChildByFieldName("body", w.l)
	w.ir.Functions = append(w.ir.Functions, lang.FuncInfo{
		Name: mName, DisplayName: display, Line: startLn, EndLine: endLn, LOC: mLOC, Branches: w.countSubBranches(body),
	})
	hasTx, hasPublic, txRollback := false, false, false
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.Type(w.l) != "modifiers" {
			continue
		}
		for j := 0; j < c.ChildCount(); j++ {
			if c.Child(j).Text(w.src) == "public" {
				hasPublic = true
			}
		}
		for j := 0; j < c.NamedChildCount(); j++ {
			mc := c.NamedChild(j)
			if mc.Type(w.l) != "marker_annotation" && mc.Type(w.l) != "annotation" {
				continue
			}
			an := annotationSimpleName(mc, w.l, w.src)
			if an == "Test" || an == "ParameterizedTest" || an == "RepeatedTest" {
				w.ir.TestCases++
			}
			if method, ok := routeAnnos[an]; ok && !w.isTest {
				sub := firstStringLit(mc, w.l, w.src)
				full := strings.TrimRight(w.classRoutePrefix, "/") + "/" + strings.TrimLeft(sub, "/")
				if full == "/" && w.classRoutePrefix == "" && sub == "" {
					full = "/" + mName
				}
				w.ir.Routes = append(w.ir.Routes, method+" "+full)
			}
			if an == "Transactional" {
				hasTx = true
				if strings.Contains(mc.Text(w.src), "rollbackFor") {
					txRollback = true
				}
			}
			if javaAsyncAnnos[an] && !w.isTest {
				w.state.AsyncEntries++
			}
		}
	}
	lang.EmitFlagExplosion(w.ir, "java", "java/flag-explosion", w.relPath, display, startLn, countJavaBoolParams(n, w.l, w.src), w.allowed)
	w.inspectUnguardedClaim(body, display)
	if hasTx && !inInterface && !w.isTest && !lang.IsAllowedLine(w.allowed, startLn) {
		if !hasPublic {
			w.ir.Findings = append(w.ir.Findings, lang.Finding{
				Rule:     "java/tx-non-public",
				Severity: lang.SeverityHard,
				Lang:     "java",
				File:     w.relPath,
				Line:     startLn,
				Symbol:   display,
				Detail:   fmt.Sprintf("@Transactional 标在非 public 方法 %s() 上，Spring AOP 代理将静默失效", display),
			})
		} else if !txRollback {
			w.ir.Findings = append(w.ir.Findings, lang.Finding{
				Rule:     "java/tx-no-rollback",
				Severity: lang.SeverityWarn,
				Lang:     "java",
				File:     w.relPath,
				Line:     startLn,
				Symbol:   display,
				Detail:   "@Transactional 未显式声明 rollbackFor（受检异常不会自动回滚）",
			})
		}
	}
}

func (w *javaWalker) inspectLoopCall(n *gts.Node) {
	obj := n.ChildByFieldName("object", w.l)
	meth := n.ChildByFieldName("name", w.l)
	if obj == nil || meth == nil {
		return
	}
	recv := obj.Text(w.src)
	if idx := strings.LastIndex(recv, "."); idx >= 0 {
		recv = recv[idx+1:]
	}
	ln := int(n.StartPoint().Row) + 1
	if isDAOReceiver(recv) && !lang.IsAllowedLine(w.allowed, ln) {
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "java/loop-dao-call",
			Severity: lang.SeverityHard,
			Lang:     "java",
			File:     w.relPath,
			Line:     ln,
			Symbol:   recv + "." + meth.Text(w.src),
			Detail:   fmt.Sprintf("循环内调用 %s.%s()（N+1 数据库读写放大风险，建议改用批量操作）", recv, meth.Text(w.src)),
		})
	}
}

func annotationSimpleName(mc *gts.Node, l *gts.Language, src []byte) string {
	anNode := mc.ChildByFieldName("name", l)
	if anNode == nil {
		return ""
	}
	an := anNode.Text(src)
	if idx := strings.LastIndex(an, "."); idx >= 0 {
		return an[idx+1:]
	}
	return an
}

func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.FileIR{
		Path:   relPath,
		Lang:   "java",
		Module: ModuleFromPackage("", relPath),
		IsTest: isTest,
		LOC:    lang.CountLOC(src),
		Bytes:  lang.LFByteLen(src),
	}
	ir.DebtMarkers, ir.TestSkips = lang.CountDebtMarkers(src, isTest)
	if !isTest {
		ir.Dup = lang.ExtractDupFingerprint(src)
	}

	pp := getPool()
	l := pp.Language()
	tree, err := pp.ParseStrict(src)
	if err != nil {
		ir.ParseError = err.Error()
		return ir
	}
	defer tree.Release()

	root := tree.RootNode()
	if root == nil {
		return ir
	}
	if root.HasError() {
		ir.ParseError = "syntax error in AST"
	}

	w := &javaWalker{
		ir:      &ir,
		l:       l,
		src:     src,
		relPath: relPath,
		isTest:  isTest,
		allowed: lang.AllowLines(src),
		seenRef: map[string]bool{},
	}
	w.walk(root, 0, false, "")
	lang.RecordStateSurface(&ir, w.state.MutableFields, w.state.RemoteStores, w.state.AsyncEntries)
	lang.EmitDualStateFinding(&ir, "java", "java/dual-state-fallback", relPath, w.allowed)

	if w.isController && !isTest && !lang.IsAllowedLine(w.allowed, 1) {
		for _, imp := range w.imports {
			if isExternalJavaImport(imp) {
				continue
			}
			low := strings.ToLower(imp)
			if strings.Contains(low, ".mapper.") || strings.Contains(low, ".dao.") || strings.Contains(low, ".repository.") {
				ir.Findings = append(ir.Findings, lang.Finding{
					Rule:     "java/controller-direct-dao",
					Severity: lang.SeverityHard,
					Lang:     "java",
					File:     relPath,
					Line:     1,
					Symbol:   path.Base(relPath),
					Detail:   fmt.Sprintf("Controller 直接依赖持久层 %s，越过 Service 分层边界", imp),
				})
			}
		}
	}

	return ir
}
