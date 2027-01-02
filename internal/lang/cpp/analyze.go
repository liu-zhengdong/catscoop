package cpp

import (
	"fmt"
	"path"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtscpp "github.com/odvcencio/gotreesitter/grammars/cpp"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	cppPool  *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		cppPool = gts.NewParserPool(gtscpp.Language())
	})
	return cppPool
}

var (
	branchNodes = map[string]bool{
		"if_statement":           true,
		"for_statement":          true,
		"for_range_loop":         true,
		"while_statement":        true,
		"do_statement":           true,
		"switch_statement":       true,
		"case_statement":         true,
		"catch_clause":           true,
		"conditional_expression": true,
	}
	deviceKernelQualifiers = map[string]bool{
		"__global__":      true,
		"__aicore__":      true,
		"__device__":      true,
		"__simd_vf__":     true,
		"__simd_callee__": true,
		"__simt_vf__":     true,
		"__simt_callee__": true,
		"__kernel":        true,
	}
	maskedQualifiers = map[string]bool{
		"__global__":      true,
		"__aicore__":      true,
		"__device__":      true,
		"__host__":        true,
		"__simd_vf__":     true,
		"__simd_callee__": true,
		"__simt_vf__":     true,
		"__simt_callee__": true,
		"__VEC_SCOPE__":   true,
		"__SIMT_SCOPE__":  true,
		"__kernel":        true,
		"__ubuf__":        true,
		"__gm__":          true,
		"__cbuf__":        true,
		"__ca__":          true,
		"__cb__":          true,
		"__cc__":          true,
		"__shared__":      true,
		"__constant__":    true,
		"__managed__":     true,
		"__forceinline__": true,
	}
	testMacroNames = map[string]bool{
		"TEST": true, "TEST_F": true, "TEST_P": true, "TYPED_TEST": true,
		"TYPED_TEST_P": true, "TEST_CASE": true, "SCENARIO": true,
	}
	dataDeclaratorNodes = map[string]bool{
		"field_identifier": true, "array_declarator": true, "pointer_declarator": true,
		"reference_declarator": true, "init_declarator": true, "bitfield_clause": true,
		"function_declarator": true,
	}
	nonFieldQuals = map[string]bool{"static": true, "constexpr": true, "typedef": true}
	skipFieldDeclNodes = map[string]bool{"virtual": true, "friend_declaration": true, "function_declarator": true}
	wrapperDeclarators = map[string]bool{
		"pointer_declarator": true, "reference_declarator": true,
		"parenthesized_declarator": true, "attributed_declarator": true,
	}
	leafNameNodes = map[string]bool{
		"identifier": true, "field_identifier": true, "destructor_name": true, "operator_name": true,
	}
)

// ModuleOf derives a logical C/C++/CUDA/AscendC module bucket from directory layout.
func ModuleOf(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	return dir
}

// Analyze parses a C/C++ source file with default "cpp" language tag.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	return AnalyzeWithTag(relPath, src, "cpp", isTest)
}

// AnalyzeWithTag parses a C / C++ / CUDA / AscendC file into canonical FileIR via gotreesitter/cpp.
func AnalyzeWithTag(relPath string, src []byte, langTag string, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, langTag, ModuleOf(relPath), src, isTest)
	if len(src) == 0 {
		return ir
	}
	masked, kernelMacros := maskDeviceQualifiers(src)
	tree, err := getPool().Parse(masked)
	if err != nil || tree == nil {
		if err != nil {
			ir.ParseError = err.Error()
		}
		return ir
	}
	defer tree.Release()

	w := cppWalker{
		ir:           &ir,
		l:            tree.Language(),
		origSrc:      src,
		masked:       masked,
		langTag:      langTag,
		relPath:      relPath,
		isTest:       isTest,
		allowed:      lang.AllowLines(src),
		kernelMacros: kernelMacros,
	}
	w.walk(tree.RootNode(), "")
	collectCppStateScope(tree.RootNode(), w.l, w.masked, w.relPath, &ir)
	return ir
}

// maskDeviceQualifiers collects object-like macro aliases of device qualifiers (e.g. `#define A5KIT_INLINE __aicore__ inline`),
// replaces non-standard GPU/NPU qualifiers with equal-length spaces outside `#define` lines, and normalizes
// unparenthesized macro conditions like `if ASCEND_IS_AIV {` to equal-length `if (1)           {` so
// gotreesitter/cpp parses standard C++ cleanly while preserving 1:1 byte offsets and line numbers.
func maskDeviceQualifiers(src []byte) ([]byte, map[string]bool) {
	kernelMacros := map[string]bool{}
	out := append([]byte(nil), src...)
	n := len(out)
	atLineStart := true
	prevWord := ""
	for i := 0; i < n; {
		ch := out[i]
		if ch == '\n' {
			atLineStart = true
			prevWord = ""
			i++
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			i++
			continue
		}
		if ch == '#' && atLineStart {
			i = scanDefineDirective(out, i, kernelMacros)
			atLineStart = true
			prevWord = ""
			continue
		}
		atLineStart = false
		if !isIdentStart(ch) {
			prevWord = ""
			i++
			continue
		}
		start := i
		for i++; i < n && isIdentCont(out[i]); i++ {
		}
		word := string(out[start:i])
		if maskedQualifiers[word] || kernelMacros[word] {
			blankSlice(out[start:i])
			continue
		}
		if prevWord == "if" && word != "constexpr" && len(word) >= 3 && nextNonSpaceIs(out, i, '{') {
			blankSlice(out[start:i])
			copy(out[start:], "(1)")
		}
		prevWord = word
	}
	return out, kernelMacros
}

func scanDefineDirective(buf []byte, start int, kernelMacros map[string]bool) int {
	n := len(buf)
	end := start
	for end < n {
		if buf[end] == '\n' {
			if end > start && buf[end-1] == '\\' {
				end++
				continue
			}
			end++
			break
		}
		end++
	}
	line := strings.TrimSpace(string(buf[start+1 : end]))
	if kw, rest := splitIdent(line); kw == "define" {
		name, body := splitIdent(strings.TrimSpace(rest))
		if name != "" && !strings.HasPrefix(body, "(") {
			for _, f := range strings.Fields(body) {
				if deviceKernelQualifiers[f] || kernelMacros[f] {
					kernelMacros[name] = true
					break
				}
			}
		}
	}
	return end
}

func blankSlice(b []byte) {
	for i := range b {
		b[i] = ' '
	}
}

func nextNonSpaceIs(b []byte, i int, want byte) bool {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	return i < len(b) && b[i] == want
}

type cppWalker struct {
	ir           *lang.FileIR
	l            *gts.Language
	origSrc      []byte
	masked       []byte
	langTag      string
	relPath      string
	isTest       bool
	allowed      map[int]bool
	kernelMacros map[string]bool
}

func (w *cppWalker) walk(n *gts.Node, curType string) {
	if n == nil {
		return
	}
	t := n.Type(w.l)
	if !w.isTest && branchNodes[t] {
		w.ir.Branches++
	}
	switch t {
	case "preproc_include":
		w.collectInclude(n)
		return
	case "struct_specifier", "class_specifier", "union_specifier":
		if body := n.ChildByFieldName("body", w.l); body != nil {
			w.inspectType(n, body, curType)
			return
		}
	case "enum_specifier":
		if body := n.ChildByFieldName("body", w.l); body != nil {
			if name := lang.FieldText(n, w.l, "name", w.masked); curType == "" && name != "" {
				w.ir.TopSymbols = append(w.ir.TopSymbols, name)
			}
			return
		}
	case "function_definition":
		w.inspectFunction(n, curType)
		return
	case "call_expression":
		if w.isTest && testMacroNames[lang.FieldText(n, w.l, "function", w.masked)] {
			w.ir.TestCases++
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), curType)
	}
}

func (w *cppWalker) collectInclude(n *gts.Node) {
	p := n.ChildByFieldName("path", w.l)
	if p == nil {
		return
	}
	raw := strings.TrimSpace(p.Text(w.origSrc))
	ln := int(n.StartPoint().Row) + 1
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		if spec := strings.TrimSpace(raw[1 : len(raw)-1]); spec != "" {
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: spec, Runtime: true})
		}
	} else if len(raw) >= 2 && raw[0] == '<' && raw[len(raw)-1] == '>' {
		if spec := strings.TrimSpace(raw[1 : len(raw)-1]); spec != "" {
			w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: "<" + spec + ">", Runtime: false})
		}
	}
}

func (w *cppWalker) inspectType(n, body *gts.Node, curType string) {
	name := lang.FieldText(n, w.l, "name", w.masked)
	if name != "" && curType == "" {
		w.ir.TopSymbols = append(w.ir.TopSymbols, name)
	}
	nextType := name
	if curType != "" && name != "" {
		nextType = curType + "::" + name
	} else if nextType == "" {
		nextType = curType
	}
	fields := 0
	for i := 0; i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		if ch.Type(w.l) == "field_declaration" {
			fields += countFieldDecl(ch, w.l, w.masked)
		}
	}
	ln := int(n.StartPoint().Row) + 1
	if name != "" && fields >= 20 {
		w.ir.ClassFields = append(w.ir.ClassFields, lang.ClassInfo{
			Name: name, Fields: fields, Line: ln,
		})
	}
	if !w.isTest && name != "" && fields >= 30 && !lang.IsAllowedLine(w.allowed, ln) {
		w.ir.Findings = append(w.ir.Findings, lang.Finding{
			Rule:     "cpp/wide-struct",
			Severity: lang.SeverityWarn,
			Lang:     w.langTag,
			File:     w.relPath,
			Line:     ln,
			Symbol:   name,
			Detail:   fmt.Sprintf("结构体/类 %s 含 %d 个数据成员（≥30），疑似状态过载或 God Struct", name, fields),
		})
	}
	for i := 0; i < body.ChildCount(); i++ {
		w.walk(body.Child(i), nextType)
	}
}

func countFieldDecl(n *gts.Node, l *gts.Language, src []byte) int {
	for i := 0; i < n.ChildCount(); i++ {
		ch := n.Child(i)
		t := ch.Type(l)
		if skipFieldDeclNodes[t] || ((t == "storage_class_specifier" || t == "type_qualifier") && nonFieldQuals[strings.TrimSpace(ch.Text(src))]) {
			return 0
		}
	}
	count := 0
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if isMethodProtoDeclarator(ch, l) {
			return 0
		}
		if dataDeclaratorNodes[ch.Type(l)] {
			count++
		}
	}
	return count
}

func isMethodProtoDeclarator(n *gts.Node, l *gts.Language) bool {
	if n == nil {
		return false
	}
	t := n.Type(l)
	if t == "function_declarator" {
		// Function pointer field `void (*cb)(int)` wraps `parenthesized_declarator` -> data field, not method.
		decl := n.ChildByFieldName("declarator", l)
		return decl == nil || decl.Type(l) != "parenthesized_declarator"
	}
	if t == "pointer_declarator" || t == "reference_declarator" {
		return isMethodProtoDeclarator(n.ChildByFieldName("declarator", l), l)
	}
	return false
}

func (w *cppWalker) inspectFunction(n *gts.Node, curType string) {
	decl := n.ChildByFieldName("declarator", w.l)
	body := n.ChildByFieldName("body", w.l)
	fnName, qualPrefix, paramList := extractDeclaratorInfo(decl, w.l, w.masked)
	if w.isTest && testMacroNames[fnName] {
		w.ir.TestCases++
		if body != nil {
			w.walk(body, curType)
		}
		return
	}
	if !w.isTest && fnName != "" {
		display := fnName
		if qualPrefix != "" {
			display = qualPrefix + "::" + fnName
		} else if curType != "" {
			display = curType + "::" + fnName
		}
		if curType == "" && qualPrefix == "" {
			w.ir.TopSymbols = append(w.ir.TopSymbols, fnName)
		}
		sigStart := expandLeadingMaskedStart(w.masked, int(n.StartByte()))
		bodyStart := int(n.EndByte())
		if body != nil {
			bodyStart = int(body.StartByte())
		}
		kernel := hasDeviceKernelQualifier(w.origSrc[sigStart:bodyStart], w.kernelMacros)
		startLn := int(n.StartPoint().Row) + 1
		endLn := int(n.EndPoint().Row) + 1
		w.ir.Functions = append(w.ir.Functions, lang.FuncInfo{
			Name:        fnName,
			DisplayName: display,
			Line:        startLn,
			EndLine:     endLn,
			LOC:         max(1, endLn-startLn+1),
			Branches:    lang.CountSubBranches(body, w.l, branchNodes),
			Kernel:      kernel,
		})
		if !kernel {
			lang.EmitFlagExplosion(w.ir, w.langTag, "cpp/flag-explosion", w.relPath, display, startLn, countBoolParams(paramList, w.l, w.masked), w.allowed)
		}
	}
	if body != nil {
		w.walk(body, curType)
	}
}

func extractDeclaratorInfo(n *gts.Node, l *gts.Language, src []byte) (name, qualPrefix string, params *gts.Node) {
	if n == nil {
		return "", "", nil
	}
	t := n.Type(l)
	if t == "function_declarator" {
		name, qualPrefix = extractDeclName(n.ChildByFieldName("declarator", l), l, src)
		return name, qualPrefix, n.ChildByFieldName("parameters", l)
	}
	if wrapperDeclarators[t] {
		return extractDeclaratorInfo(n.ChildByFieldName("declarator", l), l, src)
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		if nm, qp, pm := extractDeclaratorInfo(n.NamedChild(i), l, src); nm != "" {
			return nm, qp, pm
		}
	}
	return "", "", nil
}

func extractDeclName(n *gts.Node, l *gts.Language, src []byte) (name, qualPrefix string) {
	if n == nil {
		return "", ""
	}
	t := n.Type(l)
	if leafNameNodes[t] {
		return strings.TrimSpace(n.Text(src)), ""
	}
	if t == "template_function" {
		return extractDeclName(n.ChildByFieldName("name", l), l, src)
	}
	if t == "qualified_identifier" {
		scope := strings.TrimSpace(lang.FieldText(n, l, "scope", src))
		innerName, innerScope := extractDeclName(n.ChildByFieldName("name", l), l, src)
		return innerName, joinScope(scope, innerScope)
	}
	return strings.TrimSpace(n.Text(src)), ""
}

func joinScope(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "::" + b
}

// expandLeadingMaskedStart walks backwards across whitespace in the masked buffer
// so device qualifiers masked immediately before `function_definition` (e.g.
// `extern "C" __global__ __aicore__ void ...` or leading `__simd_vf__`) are included.
func expandLeadingMaskedStart(masked []byte, pos int) int {
	for pos > 0 {
		c := masked[pos-1]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			pos--
			continue
		}
		break
	}
	return pos
}

func hasDeviceKernelQualifier(sig []byte, kernelMacros map[string]bool) bool {
	for i := 0; i < len(sig); {
		if !isIdentStart(sig[i]) {
			i++
			continue
		}
		start := i
		i++
		for i < len(sig) && isIdentCont(sig[i]) {
			i++
		}
		word := string(sig[start:i])
		if deviceKernelQualifiers[word] || kernelMacros[word] {
			return true
		}
	}
	return false
}

func countBoolParams(params *gts.Node, l *gts.Language, src []byte) int {
	if params == nil {
		return 0
	}
	count := 0
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p.Type(l) != "parameter_declaration" && p.Type(l) != "optional_parameter_declaration" {
			continue
		}
		if ty := p.ChildByFieldName("type", l); ty != nil && strings.TrimSpace(ty.Text(src)) == "bool" {
			count++
		}
	}
	return count
}

func splitIdent(s string) (string, string) {
	i := 0
	for i < len(s) && isIdentCont(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
