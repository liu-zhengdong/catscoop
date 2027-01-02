package tsreact

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtstsx "github.com/odvcencio/gotreesitter/grammars/tsx"
	gtsts "github.com/odvcencio/gotreesitter/grammars/typescript"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	tsPool   *gts.ParserPool
	tsxPool  *gts.ParserPool
)

func getPool(isTSX bool) *gts.ParserPool {
	initOnce.Do(func() {
		tsPool = gts.NewParserPool(gtsts.Language())
		tsxPool = gts.NewParserPool(gtstsx.Language())
	})
	if isTSX {
		return tsxPool
	}
	return tsPool
}

var (
	branchNodeTypes = map[string]bool{
		"if_statement": true, "for_statement": true, "for_in_statement": true,
		"while_statement": true, "do_statement": true, "switch_statement": true,
		"switch_case": true, "catch_clause": true, "ternary_expression": true,
	}
	funcNodeTypes = map[string]bool{
		"function_declaration": true, "generator_function_declaration": true,
		"function_expression": true, "generator_function": true,
		"arrow_function": true, "method_definition": true,
	}
	// High-confidence leak sources inside useEffect (intentionally omits short setTimeout focus ticks).
	hardEffectLeakSignals = map[string]bool{
		"addEventListener":     true,
		"setInterval":          true,
		"ResizeObserver":       true,
		"IntersectionObserver": true,
		"MutationObserver":     true,
		"subscribe":            true,
	}
)

// ModuleOf derives a logical frontend module bucket from any TS/React layout.
func ModuleOf(relPath string) string {
	parts := strings.Split(relPath, "/")
	// Look for a "src" anchor (e.g. src/..., web/src/..., apps/web/src/...)
	for i, p := range parts {
		if p == "src" && i+1 < len(parts) {
			prefix := strings.Join(parts[:i+1], "/")
			if i+2 >= len(parts) {
				return prefix
			}
			next := parts[i+1]
			if next == "components" && i+3 < len(parts) {
				return prefix + "/components/" + parts[i+2]
			}
			return prefix + "/" + next
		}
	}
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	return dir
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"' || s[0] == '`') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

func inferFuncName(n *gts.Node, l *gts.Language, src []byte) string {
	if nameN := n.ChildByFieldName("name", l); nameN != nil {
		return nameN.Text(src)
	}
	p := n.Parent()
	if p == nil {
		return "fn"
	}
	switch p.Type(l) {
	case "variable_declarator":
		if id := p.ChildByFieldName("name", l); id != nil {
			return id.Text(src)
		}
	case "pair", "property_assignment":
		if key := p.ChildByFieldName("key", l); key != nil {
			return unquote(key.Text(src))
		}
	case "assignment_expression":
		if left := p.ChildByFieldName("left", l); left != nil {
			return left.Text(src)
		}
	case "arguments":
		if call := p.Parent(); call != nil && call.Type(l) == "call_expression" {
			if fn := call.ChildByFieldName("function", l); fn != nil {
				return fn.Text(src) + "()"
			}
		}
	}
	return fmt.Sprintf("fn@%d", n.StartPoint().Row+1)
}

func Analyze(relPath string, src []byte, isTSX bool, isTest bool) lang.FileIR {
	langTag := "ts"
	if isTSX {
		langTag = "tsx"
	}
	return AnalyzeWithTag(relPath, src, langTag, isTSX, isTest)
}

func AnalyzeVue(relPath string, src []byte, isTest bool) lang.FileIR {
	scriptSrc, isTSX, hasScript := ExtractVueScripts(src)
	if !hasScript {
		return lang.InitFileIR(relPath, "vue", ModuleOf(relPath), src, isTest)
	}
	return analyzeSource(relPath, src, scriptSrc, "vue", isTSX, isTest)
}

func AnalyzeWithTag(relPath string, src []byte, langTag string, isTSX bool, isTest bool) lang.FileIR {
	return analyzeSource(relPath, src, src, langTag, isTSX, isTest)
}

type vueLeakCand struct {
	ln     int
	symbol string
	sig    string
}

type tsImportedBinding struct {
	spec string
	orig string
}

type tsAnalyzer struct {
	ir               *lang.FileIR
	l                *gts.Language
	src              []byte
	relPath          string
	langTag          string
	isTest           bool
	isVueFile        bool
	hasVueCleanup    bool
	allowed          map[int]bool
	hookAliases      map[string]string
	vueHookKinds     map[string]string
	importIndex      map[string]int
	vueLeakCands     []vueLeakCand
	starExports      int
	anyTypeCount     int
	containers       lang.ContainerTracker
	remStores        int
	asyncEntries     int
	exportedMutDecls map[string]bool
	exportedStatic   map[string]bool
	importedBindings map[string]tsImportedBinding
	mutatedIdents    map[string]bool
}

func (a *tsAnalyzer) addImport(spec string, runtime bool, n *gts.Node) {
	if spec == "" {
		return
	}
	if idx, ok := a.importIndex[spec]; ok {
		a.ir.Imports[idx].Runtime = a.ir.Imports[idx].Runtime || runtime
		return
	}
	a.importIndex[spec] = len(a.ir.Imports)
	a.ir.Imports = append(a.ir.Imports, lang.ImportRef{Spec: spec, Runtime: runtime, Line: int(n.StartPoint().Row) + 1})
}

func (a *tsAnalyzer) walkImports(n *gts.Node) {
	if n == nil {
		return
	}
	switch n.Type(a.l) {
	case "import_statement":
		a.collectImportStmt(n)
	case "export_statement":
		a.collectExportStmt(n)
	}
	for i := 0; i < n.ChildCount(); i++ {
		a.walkImports(n.Child(i))
	}
}

func (a *tsAnalyzer) collectImportStmt(n *gts.Node) {
	srcN := n.ChildByFieldName("source", a.l)
	if srcN == nil {
		return
	}
	spec := unquote(srcN.Text(a.src))
	if spec == "vue" || strings.HasPrefix(spec, "@vue/") {
		a.isVueFile = true
	}
	if !a.isTest && isTSRemoteStoreImport(spec) {
		a.remStores++
	}
	isTypeOnly, hasRuntime := false, false
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		ct := c.Type(a.l)
		if ct == "type" && i <= 2 {
			isTypeOnly = true
		}
		if ct == "import_clause" {
			hasRuntime = a.inspectImportClause(c, spec, isTypeOnly) || hasRuntime
		}
	}
	a.addImport(spec, !isTypeOnly && (hasRuntime || n.NamedChildCount() == 1), n)
}

func (a *tsAnalyzer) inspectImportClause(clause *gts.Node, spec string, isTypeOnly bool) bool {
	hasRuntime := false
	localSpec := !isTypeOnly && !a.isTest && isLocalImportSpec(spec)
	for j := 0; j < clause.ChildCount(); j++ {
		cc := clause.Child(j)
		switch cc.Type(a.l) {
		case "identifier", "namespace_import":
			hasRuntime = true
		case "named_imports":
			for k := 0; k < cc.NamedChildCount(); k++ {
				sp := cc.NamedChild(k)
				if sp.Type(a.l) != "import_specifier" || hasTypeToken(sp, a.l) {
					continue
				}
				hasRuntime = true
				name, alias := lang.FieldText(sp, a.l, "name", a.src), lang.FieldText(sp, a.l, "alias", a.src)
				if name != "" && alias != "" {
					if kind, ok := a.hookAliases[name]; ok {
						a.hookAliases[alias] = kind
					}
					if kind, ok := a.vueHookKinds[name]; ok {
						a.vueHookKinds[alias] = kind
					}
				}
				if localSpec && name != "" {
					local := alias
					if local == "" {
						local = name
					}
					a.importedBindings[local] = tsImportedBinding{spec: spec, orig: name}
				}
			}
		}
	}
	return hasRuntime
}

func hasTypeToken(sp *gts.Node, l *gts.Language) bool {
	for m := 0; m < sp.ChildCount(); m++ {
		if sp.Child(m).Type(l) == "type" {
			return true
		}
	}
	return false
}

func (a *tsAnalyzer) collectExportStmt(n *gts.Node) {
	srcN := n.ChildByFieldName("source", a.l)
	if srcN == nil {
		return
	}
	isTypeOnly, hasStar := false, false
	hasExportClause, hasRuntimeSpecifier := false, false
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		ct := c.Type(a.l)
		if i <= 2 && (ct == "type" || (ct == "ERROR" && strings.TrimSpace(c.Text(a.src)) == "type")) {
			isTypeOnly = true
		}
		if ct == "*" {
			hasStar = true
		}
		if ct == "export_clause" {
			hasExportClause = true
			for k := 0; k < c.NamedChildCount(); k++ {
				sp := c.NamedChild(k)
				if sp.Type(a.l) == "export_specifier" && !hasTypeToken(sp, a.l) {
					hasRuntimeSpecifier = true
				}
			}
		}
	}
	if hasExportClause && !hasRuntimeSpecifier {
		isTypeOnly = true
	}
	if hasStar && !isTypeOnly {
		a.starExports++
	}
	a.addImport(unquote(srcN.Text(a.src)), !isTypeOnly, n)
}

func (a *tsAnalyzer) hasReturnInCallback(n *gts.Node) bool {
	if n == nil {
		return false
	}
	t := n.Type(a.l)
	if t == "return_statement" && n.NamedChildCount() > 0 {
		return true
	}
	if funcNodeTypes[t] {
		return false
	}
	for i := 0; i < n.ChildCount(); i++ {
		if a.hasReturnInCallback(n.Child(i)) {
			return true
		}
	}
	return false
}

func (a *tsAnalyzer) findLeakSignal(n *gts.Node) string {
	if n == nil {
		return ""
	}
	t := n.Type(a.l)
	if t == "call_expression" || t == "new_expression" {
		fn := n.ChildByFieldName("function", a.l)
		if fn == nil {
			fn = n.ChildByFieldName("constructor", a.l)
		}
		if fn != nil {
			txt := fn.Text(a.src)
			if idx := strings.LastIndex(txt, "."); idx >= 0 {
				txt = txt[idx+1:]
			}
			if hardEffectLeakSignals[txt] {
				return txt
			}
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		if s := a.findLeakSignal(n.Child(i)); s != "" {
			return s
		}
	}
	return ""
}

func firstCallbackBlock(call *gts.Node, l *gts.Language) *gts.Node {
	args := call.ChildByFieldName("arguments", l)
	if args == nil || args.NamedChildCount() == 0 {
		return nil
	}
	cb := args.NamedChild(0)
	if cb.Type(l) != "arrow_function" && cb.Type(l) != "function_expression" {
		return nil
	}
	body := cb.ChildByFieldName("body", l)
	if body != nil && body.Type(l) == "statement_block" {
		return body
	}
	return nil
}

var (
	vueCleanupCalls = map[string]bool{
		"onUnmounted": true, "onBeforeUnmount": true, "onScopeDispose": true,
		"removeEventListener": true, "clearInterval": true, "disconnect": true, "unsubscribe": true,
	}
	tsTestCalls = map[string]bool{"it": true, "test": true, "it.only": true, "test.only": true}
)

func (a *tsAnalyzer) walkNode(n *gts.Node) {
	if n == nil {
		return
	}
	t := n.Type(a.l)
	if branchNodeTypes[t] {
		a.ir.Branches++
	}
	if t == "predefined_type" && n.Text(a.src) == "any" {
		a.anyTypeCount++
	}
	if funcNodeTypes[t] {
		startLn, endLn := int(n.StartPoint().Row)+1, int(n.EndPoint().Row)+1
		name := inferFuncName(n, a.l, a.src)
		idx, before := len(a.ir.Functions), a.ir.Branches
		a.ir.Functions = append(a.ir.Functions, lang.FuncInfo{Name: name, DisplayName: name, Line: startLn, EndLine: endLn, LOC: endLn - startLn + 1})
		defer func() { a.ir.Functions[idx].Branches = a.ir.Branches - before }()
		lang.EmitFlagExplosion(a.ir, a.langTag, "ts/flag-explosion", a.relPath, name, startLn, countTSBoolParams(n, a.l, a.src), a.allowed)
	}
	if t == "new_expression" && !a.isTest && isTSModuleOrClassScope(n, a.l) {
		if isContainer, staticCand := classifyTSContainerAlloc(n, a.l, a.src); isContainer {
			name := tsContainerBindingName(n, a.l, a.src)
			a.containers.Record(name, staticCand)
			if name != "" && isExportedDeclNode(n, a.l) {
				if staticCand {
					a.exportedStatic[name] = true
				} else {
					a.exportedMutDecls[name] = true
				}
			}
		}
	}
	if !a.isTest && (t == "lexical_declaration" || t == "variable_declaration") && isExportedDeclNode(n, a.l) {
		first := strings.TrimSpace(n.Text(a.src))
		if strings.HasPrefix(first, "let ") || strings.HasPrefix(first, "var ") {
			for i := 0; i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c.Type(a.l) == "variable_declarator" {
					if name := lang.FieldText(c, a.l, "name", a.src); name != "" {
						a.exportedMutDecls[name] = true
					}
				}
			}
		}
	}
	if !a.isTest && (t == "assignment_expression" || t == "augmented_assignment_expression") {
		if left := n.ChildByFieldName("left", a.l); left != nil {
			if id := rootIdentText(left, a.l, a.src); id != "" {
				a.mutatedIdents[id] = true
			}
		}
	}
	if !a.isTest && t == "update_expression" {
		if arg := n.ChildByFieldName("argument", a.l); arg != nil {
			if id := rootIdentText(arg, a.l, a.src); id != "" {
				a.mutatedIdents[id] = true
			}
		}
	}
	if t == "call_expression" {
		a.inspectCall(n)
	}
	if !a.isTest && (t == "string" || t == "template_string") {
		literal := n.Text(a.src)
		sql := unquote(literal)
		if strings.HasPrefix(literal, `"`) && strings.Contains(sql, `\`) {
			if decoded, err := strconv.Unquote(literal); err == nil {
				sql = decoded
			}
		}
		a.ir.CollectTables(sql)
	}
	for i := 0; i < n.ChildCount(); i++ {
		a.walkNode(n.Child(i))
	}
}

func (a *tsAnalyzer) inspectCall(n *gts.Node) {
	fn := n.ChildByFieldName("function", a.l)
	if fn == nil {
		return
	}
	if fn.Type(a.l) == "import" {
		args := n.ChildByFieldName("arguments", a.l)
		if args != nil && args.NamedChildCount() > 0 && args.NamedChild(0).Type(a.l) == "string" {
			a.addImport(unquote(args.NamedChild(0).Text(a.src)), true, n)
		}
		return
	}
	full := fn.Text(a.src)
	short := full
	if idx := strings.LastIndex(short, "."); idx >= 0 {
		short = short[idx+1:]
	}
	if a.isTest && tsTestCalls[full] {
		a.ir.TestCases++
	}
	if a.isVueFile && vueCleanupCalls[short] {
		a.hasVueCleanup = true
	}
	if !a.isTest && tsAsyncSignals[short] {
		a.asyncEntries++
	}
	if !a.isTest && fn.Type(a.l) == "member_expression" {
		if rec := lang.MutatedReceiverIdent(fn, a.l, "member_expression", "property", tsMutatorMethods, a.src); rec != "" {
			a.containers.MarkMutated(rec)
			a.mutatedIdents[rec] = true
		}
		a.collectRoute(n, fn)
	}
	ln := int(n.StartPoint().Row) + 1
	if kind, ok := a.hookAliases[short]; ok {
		a.recordReactHook(kind, n, ln)
	} else if a.isVueFile {
		a.recordVueHook(short, n, ln)
	}
}

func (a *tsAnalyzer) recordReactHook(kind string, n *gts.Node, ln int) {
	switch kind {
	case "states":
		a.ir.HookStates++
	case "refs":
		a.ir.HookRefs++
	case "effects":
		a.ir.HookEffects++
		if a.isTest || lang.IsAllowedLine(a.allowed, ln) {
			return
		}
		if body := firstCallbackBlock(n, a.l); body != nil {
			if sig := a.findLeakSignal(body); sig != "" && !a.hasReturnInCallback(body) {
				a.ir.Findings = append(a.ir.Findings, lang.Finding{
					Rule:     "react/effect-no-cleanup",
					Severity: lang.SeverityHard,
					Lang:     a.langTag,
					File:     a.relPath,
					Line:     ln,
					Symbol:   "useEffect",
					Detail:   fmt.Sprintf("useEffect 注册了 %s 但缺少清理 return，存在监听/订阅泄漏风险", sig),
				})
			}
		}
	}
}

func (a *tsAnalyzer) recordVueHook(short string, n *gts.Node, ln int) {
	switch a.vueHookKinds[short] {
	case "vue-state":
		a.ir.HookStates++
	case "vue-effect":
		a.ir.HookEffects++
	case "vue-mounted":
		a.ir.HookEffects++
		if a.isTest || lang.IsAllowedLine(a.allowed, ln) {
			return
		}
		if body := firstCallbackBlock(n, a.l); body != nil {
			if sig := a.findLeakSignal(body); sig != "" {
				a.vueLeakCands = append(a.vueLeakCands, vueLeakCand{ln: ln, symbol: short, sig: sig})
			}
		}
	}
}

func (a *tsAnalyzer) emitSummaryFindings() {
	lang.RecordStateSurface(a.ir, a.containers.Count(), a.remStores, a.asyncEntries)
	lang.EmitDualStateFinding(a.ir, a.langTag, "ts/dual-state-fallback", a.relPath, a.allowed)
	a.attachStateScope()
	if !a.hasVueCleanup {
		for _, c := range a.vueLeakCands {
			a.ir.Findings = append(a.ir.Findings, lang.Finding{
				Rule:     "vue/lifecycle-no-cleanup",
				Severity: lang.SeverityHard,
				Lang:     a.langTag,
				File:     a.relPath,
				Line:     c.ln,
				Symbol:   c.symbol,
				Detail:   fmt.Sprintf("%s 注册了 %s 但同文件未见 onUnmounted/清理调用，存在监听/订阅泄漏风险", c.symbol, c.sig),
			})
		}
	}
	if totalStates := a.ir.HookStates + a.ir.HookRefs; totalStates >= 25 {
		rule, detail := "react/state-overload", fmt.Sprintf("组件/Hook 含 %d 个状态钩子（%d useState + %d useRef），建议拆子组件或自定义 Hook", totalStates, a.ir.HookStates, a.ir.HookRefs)
		if a.isVueFile {
			rule, detail = "vue/state-overload", fmt.Sprintf("Vue 组件/Composable 含 %d 个响应式状态（ref/reactive/computed），建议拆子组件或 composable", totalStates)
		}
		a.ir.Findings = append(a.ir.Findings, lang.Finding{
			Rule: rule, Severity: lang.SeverityWarn, Lang: a.langTag, File: a.relPath, Line: 1, Symbol: path.Base(a.relPath), Detail: detail,
		})
	}
	if a.starExports >= 3 && !lang.IsAllowedLine(a.allowed, 1) {
		a.ir.Findings = append(a.ir.Findings, lang.Finding{
			Rule:     "ts/barrel-star-reexport",
			Severity: lang.SeverityWarn,
			Lang:     a.langTag,
			File:     a.relPath,
			Line:     1,
			Symbol:   path.Base(a.relPath),
			Detail:   fmt.Sprintf("桶文件包含 %d 条 export * 再导出，易引入循环依赖与 Tree-shaking 退化", a.starExports),
		})
	}
	if a.anyTypeCount >= 6 {
		a.ir.Findings = append(a.ir.Findings, lang.Finding{
			Rule:     "ts/explicit-any-cluster",
			Severity: lang.SeverityInfo,
			Lang:     a.langTag,
			File:     a.relPath,
			Line:     1,
			Symbol:   path.Base(a.relPath),
			Detail:   fmt.Sprintf("单文件含 %d 处显式 any 类型，类型护栏退化", a.anyTypeCount),
		})
	}
}

func analyzeSource(relPath string, fullSrc []byte, parseSrc []byte, langTag string, isTSX bool, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, langTag, ModuleOf(relPath), fullSrc, isTest)
	pp := getPool(isTSX)
	tree, err := pp.ParseStrict(parseSrc)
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

	a := &tsAnalyzer{
		ir:        &ir,
		l:         pp.Language(),
		src:       parseSrc,
		relPath:   relPath,
		langTag:   langTag,
		isTest:    isTest,
		isVueFile: langTag == "vue",
		allowed:   lang.AllowLines(fullSrc),
		hookAliases: map[string]string{
			"useState": "states", "useRef": "refs", "useEffect": "effects",
		},
		vueHookKinds: map[string]string{
			"ref": "vue-state", "shallowRef": "vue-state", "reactive": "vue-state", "shallowReactive": "vue-state",
			"computed": "vue-state", "watch": "vue-effect", "watchEffect": "vue-effect", "onMounted": "vue-mounted",
		},
		importIndex:      map[string]int{},
		exportedMutDecls: map[string]bool{},
		exportedStatic:   map[string]bool{},
		importedBindings: map[string]tsImportedBinding{},
		mutatedIdents:    map[string]bool{},
	}
	a.walkImports(root)
	a.walkNode(root)
	if !isTest {
		ir.DeduplicateSurface()
		a.emitSummaryFindings()
	}
	return ir
}

func (a *tsAnalyzer) attachStateScope() {
	for name := range a.exportedStatic {
		if a.mutatedIdents[name] {
			a.exportedMutDecls[name] = true
		}
	}
	var decls []lang.StateFieldDecl
	for _, n := range slices.Sorted(maps.Keys(a.exportedMutDecls)) {
		decls = append(decls, lang.StateFieldDecl{Name: n, Kind: "mut"})
	}
	seen := map[string]bool{}
	for name := range a.exportedMutDecls {
		if a.mutatedIdents[name] {
			seen[name] = true
		}
	}
	for local, b := range a.importedBindings {
		target := b.spec + "::" + b.orig
		seen[target] = seen[target] || a.mutatedIdents[local]
	}
	var refs []lang.StateRef
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		refs = append(refs, lang.StateRef{Target: k, Write: seen[k]})
	}
	if len(decls) > 0 || len(refs) > 0 {
		a.ir.StateScope = &lang.StateScope{Decls: decls, Refs: refs}
	}
}
