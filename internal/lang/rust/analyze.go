package rust

import (
	"fmt"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtsrust "github.com/odvcencio/gotreesitter/grammars/rust"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	rustPool *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		rustPool = gts.NewParserPool(gtsrust.Language())
	})
	return rustPool
}

var branchNodes = map[string]bool{
	"if_expression":    true,
	"for_expression":   true,
	"while_expression": true,
	"loop_expression":  true,
	"match_expression": true,
	"match_arm":        true,
}

// ModuleOf derives a logical Rust module bucket anchored at `src/` (e.g. `src-tauri/src/higo_surface`).
func ModuleOf(relPath string) string {
	return lang.SrcAnchorModule(relPath)
}

type rustWalker struct {
	ir      *lang.FileIR
	l       *gts.Language
	src     []byte
	relPath string
	isTest  bool
	allowed map[int]bool
	state   lang.StateSurface
}

func (w *rustWalker) walk(n *gts.Node, curType string, inTestMod bool) {
	if n == nil {
		return
	}
	t := n.Type(w.l)
	if !inTestMod && branchNodes[t] {
		w.ir.Branches++
	}
	switch t {
	case "source_file", "declaration_list":
		w.walkItemList(n, curType, inTestMod)
		return
	case "use_declaration":
		if !inTestMod {
			if arg := n.ChildByFieldName("argument", w.l); arg != nil {
				w.collectUseTree(arg, "", int(n.StartPoint().Row)+1)
			}
		}
		return
	case "struct_item":
		w.inspectStruct(n, inTestMod)
		return
	case "enum_item", "trait_item":
		if name := lang.FieldText(n, w.l, "name", w.src); !inTestMod && name != "" {
			w.ir.TopSymbols = append(w.ir.TopSymbols, name)
		}
	case "impl_item":
		implType := extractImplType(n, w.l, w.src)
		if body := n.ChildByFieldName("body", w.l); body != nil {
			w.walkItemList(body, implType, inTestMod)
		}
		return
	case "macro_invocation":
		if !w.isTest && !inTestMod {
			w.inspectMacro(n, curType)
		}
	case "static_item":
		if !w.isTest && !inTestMod {
			w.state.AddField(classifyRustTypeText(n.Text(w.src)))
		}
	case "call_expression":
		if !w.isTest && !inTestMod && isRustAsyncSpawn(n.Text(w.src)) {
			w.state.AsyncEntries++
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), curType, inTestMod)
	}
}

func (w *rustWalker) walkItemList(list *gts.Node, curType string, inTestMod bool) {
	var pendingAttrs []string
	for i := 0; i < list.ChildCount(); i++ {
		ch := list.Child(i)
		ct := ch.Type(w.l)
		if ct == "attribute_item" {
			pendingAttrs = append(pendingAttrs, strings.TrimSpace(ch.Text(w.src)))
			continue
		}
		if ct == "line_comment" || ct == "block_comment" || !ch.IsNamed() {
			continue
		}
		attrs := pendingAttrs
		pendingAttrs = nil
		switch ct {
		case "mod_item":
			modTest := inTestMod || hasCfgTest(attrs)
			if body := ch.ChildByFieldName("body", w.l); body != nil {
				w.walkItemList(body, curType, modTest)
			}
		case "function_item":
			w.inspectFunction(ch, curType, inTestMod, attrs)
		default:
			w.walk(ch, curType, inTestMod)
		}
	}
}

func hasCfgTest(attrs []string) bool {
	for _, a := range attrs {
		compact := strings.ReplaceAll(a, " ", "")
		if strings.Contains(compact, "cfg(test)") || strings.Contains(compact, "cfg(all(test,") {
			return true
		}
	}
	return false
}

func hasTestAttr(attrs []string) bool {
	for _, a := range attrs {
		compact := strings.ReplaceAll(a, " ", "")
		if compact == "#[test]" || strings.Contains(compact, "::test]") || strings.Contains(compact, "::test(") || strings.HasPrefix(compact, "#[rstest") {
			return true
		}
	}
	return false
}

func extractRouteAttr(attrs []string, fnName string) string {
	for _, a := range attrs {
		compact := strings.ReplaceAll(a, " ", "")
		if strings.Contains(compact, "tauri::command") {
			return "CMD " + fnName
		}
		for _, verb := range []string{"get", "post", "put", "delete", "patch"} {
			prefix := "#[" + verb + `("`
			if idx := strings.Index(strings.ToLower(compact), prefix); idx >= 0 {
				rest := compact[idx+len(prefix):]
				if end := strings.IndexByte(rest, '"'); end > 0 {
					return strings.ToUpper(verb) + " " + rest[:end]
				}
			}
		}
	}
	return ""
}

func (w *rustWalker) inspectFunction(n *gts.Node, curType string, inTestMod bool, attrs []string) {
	fnName := lang.FieldText(n, w.l, "name", w.src)
	isTestFn := w.isTest || inTestMod || hasTestAttr(attrs)
	if hasTestAttr(attrs) {
		w.ir.TestCases++
	}
	if !isTestFn {
		if curType == "" && fnName != "" {
			w.ir.TopSymbols = append(w.ir.TopSymbols, fnName)
		}
		if rt := extractRouteAttr(attrs, fnName); rt != "" {
			w.ir.Routes = append(w.ir.Routes, rt)
		}
		startLn := int(n.StartPoint().Row) + 1
		endLn := int(n.EndPoint().Row) + 1
		fLOC := endLn - startLn + 1
		display := fnName
		if curType != "" {
			display = curType + "::" + fnName
		}
		body := n.ChildByFieldName("body", w.l)
		w.ir.Functions = append(w.ir.Functions, lang.FuncInfo{
			Name: fnName, DisplayName: display, Line: startLn, EndLine: endLn, LOC: fLOC, Branches: lang.CountSubBranches(body, w.l, branchNodes),
		})
		lang.EmitFlagExplosion(w.ir, "rust", "rust/flag-explosion", w.relPath, display, startLn, countRustBoolParams(n, w.l, w.src), w.allowed)
	}
	if body := n.ChildByFieldName("body", w.l); body != nil {
		w.walk(body, curType, isTestFn)
	}
}

func (w *rustWalker) inspectStruct(n *gts.Node, inTestMod bool) {
	if inTestMod {
		return
	}
	name := lang.FieldText(n, w.l, "name", w.src)
	if name != "" {
		w.ir.TopSymbols = append(w.ir.TopSymbols, name)
	}
	body := n.ChildByFieldName("body", w.l)
	if body == nil || body.Type(w.l) != "field_declaration_list" {
		return
	}
	fields := 0
	for i := 0; i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		if ch.Type(w.l) == "field_declaration" {
			fields++
			if !w.isTest {
				w.state.AddField(classifyRustTypeText(ch.Text(w.src)))
			}
		}
	}
	ln := int(n.StartPoint().Row) + 1
	if fields >= 20 {
		w.ir.ClassFields = append(w.ir.ClassFields, lang.ClassInfo{
			Name: name, Fields: fields, Line: ln,
		})
	}
	if !w.isTest && fields >= 30 && !lang.IsAllowedLine(w.allowed, ln) {
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "rust/wide-struct",
			Severity: lang.SeverityWarn,
			Lang:     "rust",
			File:     w.relPath,
			Line:     ln,
			Symbol:   name,
			Detail:   fmt.Sprintf("结构体 %s 含 %d 个字段（≥30），疑似状态过载或 God Struct", name, fields),
		})
	}
}

func (w *rustWalker) inspectMacro(n *gts.Node, curType string) {
	name := lang.FieldText(n, w.l, "macro", w.src)
	if name != "todo" && name != "unimplemented" {
		return
	}
	ln := int(n.StartPoint().Row) + 1
	if lang.IsAllowedLine(w.allowed, ln) {
		return
	}
	w.ir.Findings = append(w.ir.Findings, lang.Finding{
		Rule:     "rust/todo-macro",
		Severity: lang.SeverityWarn,
		Lang:     "rust",
		File:     w.relPath,
		Line:     ln,
		Symbol:   curType,
		Detail:   fmt.Sprintf("生产代码含 %s!() 宏，执行到该分支将直接 panic", name),
	})
}

func (w *rustWalker) collectUseTree(n *gts.Node, prefix string, ln int) {
	if n == nil {
		return
	}
	join := func(a, b string) string {
		if a == "" {
			return b
		}
		if b == "" || b == "self" {
			return a
		}
		return a + "::" + b
	}
	switch n.Type(w.l) {
	case "scoped_identifier", "identifier", "crate", "super", "self":
		full := join(prefix, strings.TrimSpace(n.Text(w.src)))
		if full != "" {
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: full, Runtime: true})
			if !w.isTest {
				_, rem := classifyRustTypeText(full)
				w.state.AddField(false, rem)
			}
		}
	case "use_as_clause":
		w.collectUseTree(n.ChildByFieldName("path", w.l), prefix, ln)
	case "use_wildcard":
		if n.NamedChildCount() > 0 {
			w.collectUseTree(n.NamedChild(0), prefix, ln)
		} else if prefix != "" {
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: prefix, Runtime: true})
		}
	case "scoped_use_list":
		subPrefix := prefix
		if p := n.ChildByFieldName("path", w.l); p != nil {
			subPrefix = join(prefix, strings.TrimSpace(p.Text(w.src)))
		}
		if list := n.ChildByFieldName("list", w.l); list != nil {
			for i := 0; i < list.NamedChildCount(); i++ {
				w.collectUseTree(list.NamedChild(i), subPrefix, ln)
			}
		}
	case "use_list":
		for i := 0; i < n.NamedChildCount(); i++ {
			w.collectUseTree(n.NamedChild(i), prefix, ln)
		}
	}
}

func extractImplType(n *gts.Node, l *gts.Language, src []byte) string {
	ty := n.ChildByFieldName("type", l)
	if ty == nil {
		return ""
	}
	txt := strings.TrimSpace(ty.Text(src))
	if idx := strings.IndexByte(txt, '<'); idx > 0 {
		txt = txt[:idx]
	}
	return strings.TrimSpace(txt)
}

// Analyze parses a Rust source file into canonical FileIR.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, "rust", ModuleOf(relPath), src, isTest)
	tree, err := getPool().Parse(src)
	if err != nil || tree == nil {
		if err != nil {
			ir.ParseError = err.Error()
		}
		return ir
	}
	defer tree.Release()

	w := &rustWalker{ir: &ir, l: tree.Language(), src: src, relPath: relPath, isTest: isTest, allowed: lang.AllowLines(src)}
	w.walk(tree.RootNode(), "", false)
	lang.RecordStateSurface(&ir, w.state.MutableFields, w.state.RemoteStores, w.state.AsyncEntries)
	lang.EmitDualStateFinding(&ir, "rust", "rust/dual-state-fallback", relPath, w.allowed)
	return ir
}
