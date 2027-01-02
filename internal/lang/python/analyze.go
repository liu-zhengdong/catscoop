package python

import (
	"fmt"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtspy "github.com/odvcencio/gotreesitter/grammars/python"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	pyPool   *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		pyPool = gts.NewParserPool(gtspy.Language())
	})
	return pyPool
}

var (
	branchNodes = map[string]bool{
		"if_statement":           true,
		"elif_clause":            true,
		"for_statement":          true,
		"while_statement":        true,
		"except_clause":          true,
		"match_statement":        true,
		"case_clause":            true,
		"conditional_expression": true,
		"if_clause":              true,
	}
	httpRouteMethods = map[string]string{
		"get":     "GET",
		"post":    "POST",
		"put":     "PUT",
		"delete":  "DELETE",
		"patch":   "PATCH",
		"route":   "ANY",
		"api_route": "ANY",
	}
	mutableDefaultNodes = map[string]bool{
		"list":       true,
		"dictionary": true,
		"set":        true,
	}
)

// ModuleOf maps a Python source file path to a concise architectural module bucket.
// PEP 517 src-layout packages nest layers under `src/<pkg>/<layer>/...`; keep one
// segment beneath `<pkg>` so architectural layers do not collapse into one bucket.
func ModuleOf(relPath string) string {
	parts := strings.Split(relPath, "/")
	for i, p := range parts {
		if p == "src" && i+3 < len(parts) {
			return strings.Join(parts[:i+3], "/")
		}
	}
	return lang.SrcAnchorModule(relPath)
}

type pyWalker struct {
	ir           *lang.FileIR
	l            *gts.Language
	src          []byte
	relPath      string
	isTest       bool
	allowed      map[int]bool
	containers   lang.ContainerTracker
	remStores    int
	asyncEntries int
}

func (w *pyWalker) walk(n *gts.Node, curClass string, decorators []*gts.Node) {
	if n == nil {
		return
	}
	t := n.Type(w.l)
	if branchNodes[t] {
		if t == "if_statement" && isTypeCheckingGuard(n, w.l, w.src) {
			// Python `if TYPE_CHECKING:` blocks hold static-typing-only imports/aliases
			// that never execute at runtime and must not create false runtime cycles.
			return
		}
		w.ir.Branches++
	}
	switch t {
	case "import_statement":
		w.collectImportStmt(n)
		return
	case "import_from_statement":
		w.collectImportFromStmt(n)
		return
	case "decorated_definition":
		var decs []*gts.Node
		for i := 0; i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch.Type(w.l) == "decorator" {
				decs = append(decs, ch)
			} else {
				w.walk(ch, curClass, decs)
			}
		}
		return
	case "class_definition":
		w.walkClass(n)
		return
	case "function_definition":
		w.inspectFunction(n, curClass, decorators)
	case "except_clause":
		if !w.isTest {
			w.inspectExcept(n, curClass)
		}
	case "assignment":
		if !w.isTest {
			lhs := n.ChildByFieldName("left", w.l)
			w.containers.MarkMutated(pySubscriptBaseIdent(lhs, w.l, w.src))
			if isPyTopOrClassAssign(n, w.l) {
				if isContainer, staticCand := classifyPyContainerValue(n.ChildByFieldName("right", w.l), w.l, w.src); isContainer {
					w.containers.Record(lang.MemberLeafIdent(lhs, w.l, "attribute", "attribute", w.src), staticCand)
				}
			}
		}
	case "augmented_assignment", "delete_statement":
		if !w.isTest && n.NamedChildCount() > 0 {
			w.containers.MarkMutated(pySubscriptBaseIdent(n.NamedChild(0), w.l, w.src))
		}
	case "call":
		if !w.isTest {
			w.containers.MarkMutated(lang.MutatedReceiverIdent(n.ChildByFieldName("function", w.l), w.l, "attribute", "attribute", pyMutatorMethods, w.src))
			if isPyAsyncSpawnCall(n.Text(w.src)) {
				w.asyncEntries++
			}
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), curClass, nil)
	}
}

func (w *pyWalker) collectImportStmt(n *gts.Node) {
	ln := int(n.StartPoint().Row) + 1
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		spec := ""
		if ch.Type(w.l) == "dotted_name" {
			spec = strings.TrimSpace(ch.Text(w.src))
		} else if ch.Type(w.l) == "aliased_import" {
			spec = lang.FieldText(ch, w.l, "name", w.src)
		}
		if spec != "" {
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: spec, Runtime: true})
			if !w.isTest && isPyRemoteStoreImport(spec) {
				w.remStores++
			}
		}
	}
}

func (w *pyWalker) collectImportFromStmt(n *gts.Node) {
	modNode := n.ChildByFieldName("module_name", w.l)
	if modNode == nil {
		return
	}
	base := strings.TrimSpace(modNode.Text(w.src))
	if base == "" {
		return
	}
	ln := int(n.StartPoint().Row) + 1
	w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: base, Runtime: true})
	if !w.isTest && isPyRemoteStoreImport(base) {
		w.remStores++
	}
	// For relative `from . import foo` where module_name is only dots, also emit `.foo`.
	if strings.Trim(base, ".") == "" {
		for i := 0; i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch == modNode {
				continue
			}
			var sub string
			switch ch.Type(w.l) {
			case "dotted_name":
				sub = strings.TrimSpace(ch.Text(w.src))
			case "aliased_import":
				if nm := ch.ChildByFieldName("name", w.l); nm != nil {
					sub = strings.TrimSpace(nm.Text(w.src))
				}
			}
			if sub != "" {
				w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: base + sub, Runtime: true})
			}
		}
	}
}

func (w *pyWalker) walkClass(n *gts.Node) {
	clsName := lang.FieldText(n, w.l, "name", w.src)
	if clsName != "" {
		w.ir.TopSymbols = append(w.ir.TopSymbols, clsName)
	}
	if body := n.ChildByFieldName("body", w.l); body != nil {
		fields := countClassFields(body, w.l, w.src)
		ln := int(n.StartPoint().Row) + 1
		if fields >= 20 {
			w.ir.ClassFields = append(w.ir.ClassFields, lang.ClassInfo{
				Name: clsName, Fields: fields, Line: ln,
			})
		}
		if !w.isTest && fields >= 30 && !lang.IsAllowedLine(w.allowed, ln) {
			w.ir.Findings = append(w.ir.Findings, lang.Finding{
				Rule:     "python/wide-class",
				Severity: lang.SeverityWarn,
				Lang:     "python",
				File:     w.relPath,
				Line:     ln,
				Symbol:   clsName,
				Detail:   fmt.Sprintf("类 %s 含 %d 个属性（≥30），疑似超宽模型或 God Class", clsName, fields),
			})
		}
		for i := 0; i < body.ChildCount(); i++ {
			w.walk(body.Child(i), clsName, nil)
		}
	}
}

func countClassFields(body *gts.Node, l *gts.Language, src []byte) int {
	seen := map[string]bool{}
	for i := 0; i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		switch ch.Type(l) {
		case "expression_statement":
			if ch.NamedChildCount() > 0 && ch.NamedChild(0).Type(l) == "assignment" {
				if left := ch.NamedChild(0).ChildByFieldName("left", l); left != nil && left.Type(l) == "identifier" {
					name := left.Text(src)
					if name != "" && !strings.HasPrefix(name, "__") {
						seen[name] = true
					}
				}
			}
		case "function_definition":
			if nm := ch.ChildByFieldName("name", l); nm != nil && nm.Text(src) == "__init__" {
				collectSelfAttrs(ch.ChildByFieldName("body", l), l, src, seen)
			}
		}
	}
	return len(seen)
}

func collectSelfAttrs(n *gts.Node, l *gts.Language, src []byte, seen map[string]bool) {
	if n == nil {
		return
	}
	if n.Type(l) == "assignment" {
		if left := n.ChildByFieldName("left", l); left != nil && left.Type(l) == "attribute" {
			obj := left.ChildByFieldName("object", l)
			attr := left.ChildByFieldName("attribute", l)
			if obj != nil && attr != nil && obj.Text(src) == "self" {
				seen[attr.Text(src)] = true
			}
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectSelfAttrs(n.Child(i), l, src, seen)
	}
}

func (w *pyWalker) inspectFunction(n *gts.Node, curClass string, decorators []*gts.Node) {
	fnName := lang.FieldText(n, w.l, "name", w.src)
	if curClass == "" && fnName != "" && !strings.HasPrefix(fnName, "_") {
		w.ir.TopSymbols = append(w.ir.TopSymbols, fnName)
	}
	if w.isTest && strings.HasPrefix(fnName, "test_") {
		w.ir.TestCases++
	}
	startLn := int(n.StartPoint().Row) + 1
	endLn := int(n.EndPoint().Row) + 1
	fLOC := endLn - startLn + 1
	display := fnName
	if curClass != "" {
		display = curClass + "." + fnName
	}
	if !w.isTest {
		body := n.ChildByFieldName("body", w.l)
		w.ir.Functions = append(w.ir.Functions, lang.FuncInfo{
			Name: fnName, DisplayName: display, Line: startLn, EndLine: endLn, LOC: fLOC, Branches: lang.CountSubBranches(body, w.l, branchNodes),
		})
	}
	for _, dec := range decorators {
		if rt := extractRouteFromDecorator(dec, w.l, w.src); rt != "" {
			w.ir.Routes = append(w.ir.Routes, rt)
		}
		if !w.isTest && isPyAsyncDecorator(dec.Text(w.src)) {
			w.asyncEntries++
		}
	}
	if !w.isTest {
		w.checkMutableDefaults(n.ChildByFieldName("parameters", w.l), display)
		lang.EmitFlagExplosion(w.ir, "python", "python/flag-explosion", w.relPath, display, startLn, countPyBoolParams(n, w.l, w.src), w.allowed)
	}
}

func extractRouteFromDecorator(dec *gts.Node, l *gts.Language, src []byte) string {
	for i := 0; i < dec.NamedChildCount(); i++ {
		call := dec.NamedChild(i)
		if call.Type(l) != "call" {
			continue
		}
		fn := call.ChildByFieldName("function", l)
		if fn == nil || fn.Type(l) != "attribute" {
			continue
		}
		attr := fn.ChildByFieldName("attribute", l)
		if attr == nil {
			continue
		}
		verb, ok := httpRouteMethods[strings.ToLower(attr.Text(src))]
		if !ok {
			continue
		}
		args := call.ChildByFieldName("arguments", l)
		if args == nil {
			continue
		}
		for j := 0; j < args.NamedChildCount(); j++ {
			a := args.NamedChild(j)
			if a.Type(l) == "string" {
				raw := strings.Trim(strings.TrimSpace(a.Text(src)), `"'`)
				if strings.HasPrefix(raw, "/") {
					return verb + " " + raw
				}
			}
		}
	}
	return ""
}

func (w *pyWalker) checkMutableDefaults(params *gts.Node, symbol string) {
	if params == nil {
		return
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		pt := p.Type(w.l)
		if pt != "default_parameter" && pt != "typed_default_parameter" {
			continue
		}
		val := p.ChildByFieldName("value", w.l)
		if val == nil || !mutableDefaultNodes[val.Type(w.l)] {
			continue
		}
		ln := int(p.StartPoint().Row) + 1
		if lang.IsAllowedLine(w.allowed, ln) {
			continue
		}
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "python/mutable-default-arg",
			Severity: lang.SeverityWarn,
			Lang:     "python",
			File:     w.relPath,
			Line:     ln,
			Symbol:   symbol,
			Detail:   "函数使用可变对象（list/dict/set）作为默认参数，跨调用会共享状态",
		})
	}
}

func (w *pyWalker) inspectExcept(n *gts.Node, curClass string) {
	ln := int(n.StartPoint().Row) + 1
	if lang.IsAllowedLine(w.allowed, ln) {
		return
	}
	var body *gts.Node
	hasType := false
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		ct := ch.Type(w.l)
		if ct == "block" {
			body = ch
		} else if ct != "comment" {
			hasType = true
		}
	}
	if !hasType {
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "python/bare-except",
			Severity: lang.SeverityWarn,
			Lang:     "python",
			File:     w.relPath,
			Line:     ln,
			Symbol:   curClass,
			Detail:   "裸 except: 会捕获 KeyboardInterrupt/SystemExit 并掩盖异常类型",
		})
		return
	}
	if body != nil && isSilentExceptBlock(body, w.l) {
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "python/empty-except",
			Severity: lang.SeverityWarn,
			Lang:     "python",
			File:     w.relPath,
			Line:     ln,
			Symbol:   curClass,
			Detail:   "except 块仅含 pass/... 静默吞掉异常，易掩盖线上故障",
		})
	}
}

func isSilentExceptBlock(body *gts.Node, l *gts.Language) bool {
	stmts := 0
	for i := 0; i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		ct := ch.Type(l)
		if ct == "comment" {
			continue
		}
		stmts++
		if stmts > 1 {
			return false
		}
		if ct == "pass_statement" {
			continue
		}
		if ct == "expression_statement" && ch.NamedChildCount() == 1 && ch.NamedChild(0).Type(l) == "ellipsis" {
			continue
		}
		return false
	}
	return stmts == 1
}

// Analyze parses a Python source file into canonical FileIR.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, "python", ModuleOf(relPath), src, isTest)
	tree, err := getPool().Parse(src)
	if err != nil || tree == nil {
		if err != nil {
			ir.ParseError = err.Error()
		}
		return ir
	}
	defer tree.Release()

	w := &pyWalker{ir: &ir, l: tree.Language(), src: src, relPath: relPath, isTest: isTest, allowed: lang.AllowLines(src)}
	w.walk(tree.RootNode(), "", nil)
	lang.RecordStateSurface(&ir, w.containers.Count(), w.remStores, w.asyncEntries)
	lang.EmitDualStateFinding(&ir, "python", "python/dual-state-fallback", relPath, w.allowed)
	collectPyStateScope(tree.RootNode(), tree.Language(), src, &ir)
	return ir
}

func isTypeCheckingGuard(n *gts.Node, l *gts.Language, src []byte) bool {
	cond := n.ChildByFieldName("condition", l)
	if cond == nil {
		return false
	}
	txt := strings.TrimSpace(cond.Text(src))
	return txt == "TYPE_CHECKING" || strings.HasSuffix(txt, ".TYPE_CHECKING")
}

func isPyTopOrClassAssign(n *gts.Node, l *gts.Language) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	if p.Type(l) == "expression_statement" {
		p = p.Parent()
		if p == nil {
			return false
		}
	}
	if p.Type(l) == "module" {
		return true
	}
	return p.Type(l) == "block" && p.Parent() != nil && p.Parent().Type(l) == "class_definition"
}
