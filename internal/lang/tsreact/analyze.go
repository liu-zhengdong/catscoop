package tsreact

import (
	"fmt"
	"path"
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
		ir := lang.FileIR{
			Path:   relPath,
			Lang:   "vue",
			Module: ModuleOf(relPath),
			IsTest: isTest,
			LOC:    lang.CountLOC(src),
			Bytes:  len(src),
		}
		ir.DebtMarkers, ir.TestSkips = lang.CountDebtMarkers(src, isTest)
		if !isTest && !lang.IsLocaleDataPath(relPath) {
			ir.Dup = lang.ExtractDupFingerprint(src)
		}
		return ir
	}
	return analyzeSource(relPath, src, scriptSrc, "vue", isTSX, isTest)
}

func AnalyzeWithTag(relPath string, src []byte, langTag string, isTSX bool, isTest bool) lang.FileIR {
	return analyzeSource(relPath, src, src, langTag, isTSX, isTest)
}

func analyzeSource(relPath string, fullSrc []byte, parseSrc []byte, langTag string, isTSX bool, isTest bool) lang.FileIR {
	ir := lang.FileIR{
		Path:   relPath,
		Lang:   langTag,
		Module: ModuleOf(relPath),
		IsTest: isTest,
		LOC:    lang.CountLOC(fullSrc),
		Bytes:  len(fullSrc),
	}
	ir.DebtMarkers, ir.TestSkips = lang.CountDebtMarkers(fullSrc, isTest)
	if !isTest && !lang.IsLocaleDataPath(relPath) {
		ir.Dup = lang.ExtractDupFingerprint(fullSrc)
	}

	src := parseSrc
	pp := getPool(isTSX)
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

	allowed := lang.AllowLines(fullSrc)
	hookAliases := map[string]string{
		"useState":  "states",
		"useRef":    "refs",
		"useEffect": "effects",
	}
	vueHookKinds := map[string]string{
		"ref":             "vue-state",
		"shallowRef":      "vue-state",
		"reactive":        "vue-state",
		"shallowReactive": "vue-state",
		"computed":        "vue-state",
		"watch":           "vue-effect",
		"watchEffect":     "vue-effect",
		"onMounted":       "vue-mounted",
	}
	isVueFile := langTag == "vue"
	hasVueCleanup := false
	type vueLeakCand struct {
		ln     int
		symbol string
		sig    string
	}
	var vueLeakCands []vueLeakCand
	importIndex := map[string]int{}
	addImport := func(spec string, runtime bool, n *gts.Node) {
		if spec == "" {
			return
		}
		if idx, ok := importIndex[spec]; ok {
			ir.Imports[idx].Runtime = ir.Imports[idx].Runtime || runtime
			return
		}
		importIndex[spec] = len(ir.Imports)
		ir.Imports = append(ir.Imports, lang.ImportRef{Spec: spec, Runtime: runtime, Line: int(n.StartPoint().Row) + 1})
	}
	starExports := 0
	anyTypeCount := 0

	// Pass 1: collect imports/exports & hook import aliases
	var walkImports func(n *gts.Node)
	walkImports = func(n *gts.Node) {
		if n == nil {
			return
		}
		switch n.Type(l) {
		case "import_statement":
			srcN := n.ChildByFieldName("source", l)
			if srcN != nil {
				spec := unquote(srcN.Text(src))
				if spec == "vue" || strings.HasPrefix(spec, "@vue/") {
					isVueFile = true
				}
				isTypeOnly := false
				hasRuntime := false
				for i := 0; i < n.ChildCount(); i++ {
					c := n.Child(i)
					ct := c.Type(l)
					if ct == "type" && i <= 2 {
						isTypeOnly = true
					}
					if ct == "import_clause" {
						for j := 0; j < c.ChildCount(); j++ {
							cc := c.Child(j)
							switch cc.Type(l) {
							case "identifier", "namespace_import":
								hasRuntime = true
							case "named_imports":
								for k := 0; k < cc.NamedChildCount(); k++ {
									sp := cc.NamedChild(k)
									if sp.Type(l) != "import_specifier" {
										continue
									}
									spType := false
									for m := 0; m < sp.ChildCount(); m++ {
										if sp.Child(m).Type(l) == "type" {
											spType = true
										}
									}
									if !spType {
										hasRuntime = true
										nameN := sp.ChildByFieldName("name", l)
										aliasN := sp.ChildByFieldName("alias", l)
										if nameN != nil && aliasN != nil {
											if kind, ok := hookAliases[nameN.Text(src)]; ok {
												hookAliases[aliasN.Text(src)] = kind
											}
											if kind, ok := vueHookKinds[nameN.Text(src)]; ok {
												vueHookKinds[aliasN.Text(src)] = kind
											}
										}
									}
								}
							}
						}
					}
				}
				// Side-effect import (`import "./foo"`) has only source named child.
				addImport(spec, !isTypeOnly && (hasRuntime || n.NamedChildCount() == 1), n)
			}
		case "export_statement":
			srcN := n.ChildByFieldName("source", l)
			if srcN != nil {
				spec := unquote(srcN.Text(src))
				isTypeOnly := false
				hasStar := false
				for i := 0; i < n.ChildCount(); i++ {
					ct := n.Child(i).Type(l)
					if ct == "type" && i <= 2 {
						isTypeOnly = true
					}
					if ct == "*" {
						hasStar = true
					}
				}
				if hasStar && !isTypeOnly {
					starExports++
				}
				addImport(spec, !isTypeOnly, n)
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walkImports(n.Child(i))
		}
	}
	walkImports(root)

	var hasReturnInCallback func(n *gts.Node) bool
	hasReturnInCallback = func(n *gts.Node) bool {
		if n == nil {
			return false
		}
		t := n.Type(l)
		if t == "return_statement" && n.NamedChildCount() > 0 {
			return true
		}
		if funcNodeTypes[t] {
			return false
		}
		for i := 0; i < n.ChildCount(); i++ {
			if hasReturnInCallback(n.Child(i)) {
				return true
			}
		}
		return false
	}

	var findLeakSignal func(n *gts.Node) string
	findLeakSignal = func(n *gts.Node) string {
		if n == nil {
			return ""
		}
		t := n.Type(l)
		if t == "call_expression" || t == "new_expression" {
			fn := n.ChildByFieldName("function", l)
			if fn == nil {
				fn = n.ChildByFieldName("constructor", l)
			}
			if fn != nil {
				txt := fn.Text(src)
				if idx := strings.LastIndex(txt, "."); idx >= 0 {
					txt = txt[idx+1:]
				}
				if hardEffectLeakSignals[txt] {
					return txt
				}
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			if s := findLeakSignal(n.Child(i)); s != "" {
				return s
			}
		}
		return ""
	}

	// Pass 2: branches, functions, hooks, dynamic imports, AST probes
	var walk func(n *gts.Node)
	walk = func(n *gts.Node) {
		if n == nil {
			return
		}
		t := n.Type(l)
		if branchNodeTypes[t] {
			ir.Branches++
		}
		if t == "predefined_type" && n.Text(src) == "any" {
			anyTypeCount++
		}
		if funcNodeTypes[t] {
			startLn, endLn := int(n.StartPoint().Row)+1, int(n.EndPoint().Row)+1
			name := inferFuncName(n, l, src)
			idx, before := len(ir.Functions), ir.Branches
			ir.Functions = append(ir.Functions, lang.FuncInfo{Name: name, DisplayName: name, Line: startLn, EndLine: endLn, LOC: endLn - startLn + 1})
			defer func() { ir.Functions[idx].Branches = ir.Branches - before }()
		}
		if t == "call_expression" {
			fn := n.ChildByFieldName("function", l)
			if fn != nil {
				if fn.Type(l) == "import" {
					args := n.ChildByFieldName("arguments", l)
					if args != nil && args.NamedChildCount() > 0 {
						arg0 := args.NamedChild(0)
						if arg0.Type(l) == "string" {
							addImport(unquote(arg0.Text(src)), true, n)
						}
					}
				} else {
					short := fn.Text(src)
					if idx := strings.LastIndex(short, "."); idx >= 0 {
						short = short[idx+1:]
					}
					if isTest && (fn.Text(src) == "it" || fn.Text(src) == "test" || fn.Text(src) == "it.only" || fn.Text(src) == "test.only") {
						ir.TestCases++
					}
					if isVueFile {
						switch short {
						case "onUnmounted", "onBeforeUnmount", "onScopeDispose",
							"removeEventListener", "clearInterval", "disconnect", "unsubscribe":
							hasVueCleanup = true
						}
					}
					if kind, ok := hookAliases[short]; ok {
						switch kind {
						case "states":
							ir.HookStates++
						case "refs":
							ir.HookRefs++
						case "effects":
							ir.HookEffects++
							ln := int(n.StartPoint().Row) + 1
							if !isTest && !lang.IsAllowedLine(allowed, ln) {
								args := n.ChildByFieldName("arguments", l)
								if args != nil && args.NamedChildCount() > 0 {
									cb := args.NamedChild(0)
									if cb.Type(l) == "arrow_function" || cb.Type(l) == "function_expression" {
										body := cb.ChildByFieldName("body", l)
										if body != nil && body.Type(l) == "statement_block" {
											if sig := findLeakSignal(body); sig != "" && !hasReturnInCallback(body) {
												ir.Findings = append(ir.Findings, lang.Finding{
													Rule:     "react/effect-no-cleanup",
													Severity: lang.SeverityHard,
													Lang:     langTag,
													File:     relPath,
													Line:     ln,
													Symbol:   "useEffect",
													Detail:   fmt.Sprintf("useEffect 注册了 %s 但缺少清理 return，存在监听/订阅泄漏风险", sig),
												})
											}
										}
									}
								}
							}
						}
					} else if isVueFile {
						if vkind, ok := vueHookKinds[short]; ok {
							switch vkind {
							case "vue-state":
								ir.HookStates++
							case "vue-effect":
								ir.HookEffects++
							case "vue-mounted":
								ir.HookEffects++
								ln := int(n.StartPoint().Row) + 1
								if !isTest && !lang.IsAllowedLine(allowed, ln) {
									args := n.ChildByFieldName("arguments", l)
									if args != nil && args.NamedChildCount() > 0 {
										cb := args.NamedChild(0)
										if cb.Type(l) == "arrow_function" || cb.Type(l) == "function_expression" {
											body := cb.ChildByFieldName("body", l)
											if body != nil && body.Type(l) == "statement_block" {
												if sig := findLeakSignal(body); sig != "" {
													vueLeakCands = append(vueLeakCands, vueLeakCand{ln: ln, symbol: short, sig: sig})
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(root)

	if isTest {
		return ir
	}
	if !hasVueCleanup {
		for _, c := range vueLeakCands {
			ir.Findings = append(ir.Findings, lang.Finding{
				Rule:     "vue/lifecycle-no-cleanup",
				Severity: lang.SeverityHard,
				Lang:     langTag,
				File:     relPath,
				Line:     c.ln,
				Symbol:   c.symbol,
				Detail:   fmt.Sprintf("%s 注册了 %s 但同文件未见 onUnmounted/清理调用，存在监听/订阅泄漏风险", c.symbol, c.sig),
			})
		}
	}
	if totalStates := ir.HookStates + ir.HookRefs; totalStates >= 25 {
		if isVueFile {
			ir.Findings = append(ir.Findings, lang.Finding{
				Rule:     "vue/state-overload",
				Severity: lang.SeverityWarn,
				Lang:     langTag,
				File:     relPath,
				Line:     1,
				Symbol:   path.Base(relPath),
				Detail:   fmt.Sprintf("Vue 组件/Composable 含 %d 个响应式状态（ref/reactive/computed），建议拆子组件或 composable", totalStates),
			})
		} else {
			ir.Findings = append(ir.Findings, lang.Finding{
				Rule:     "react/state-overload",
				Severity: lang.SeverityWarn,
				Lang:     langTag,
				File:     relPath,
				Line:     1,
				Symbol:   path.Base(relPath),
				Detail:   fmt.Sprintf("组件/Hook 含 %d 个状态钩子（%d useState + %d useRef），建议拆子组件或自定义 Hook", totalStates, ir.HookStates, ir.HookRefs),
			})
		}
	}
	if starExports >= 3 && !lang.IsAllowedLine(allowed, 1) {
		ir.Findings = append(ir.Findings, lang.Finding{
			Rule:     "ts/barrel-star-reexport",
			Severity: lang.SeverityWarn,
			Lang:     langTag,
			File:     relPath,
			Line:     1,
			Symbol:   path.Base(relPath),
			Detail:   fmt.Sprintf("桶文件包含 %d 条 export * 再导出，易引入循环依赖与 Tree-shaking 退化", starExports),
		})
	}
	if anyTypeCount >= 6 {
		ir.Findings = append(ir.Findings, lang.Finding{
			Rule:     "ts/explicit-any-cluster",
			Severity: lang.SeverityInfo,
			Lang:     langTag,
			File:     relPath,
			Line:     1,
			Symbol:   path.Base(relPath),
			Detail:   fmt.Sprintf("单文件含 %d 处显式 any 类型，类型护栏退化", anyTypeCount),
		})
	}

	return ir
}
