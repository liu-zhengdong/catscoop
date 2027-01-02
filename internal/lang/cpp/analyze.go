package cpp

import (
	"fmt"
	"path"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// ModuleOf derives a logical C/C++/CUDA/AscendC module bucket from directory layout.
func ModuleOf(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	return dir
}

type scopeKind uint8

const (
	scopeNamespace scopeKind = iota + 1
	scopeType
	scopeExtern
	scopeEnum
	scopeFunc
	scopeOther
)

type scopeFrame struct {
	kind       scopeKind
	name       string
	display    string
	line       int
	fields     int
	branches   int
	kernel     bool
	braceDepth int
}

type ppFrame struct {
	baseScopeLen   int
	baseBraceDepth int
	branchSaved    bool
	branchScopes   []scopeFrame
	branchDepth    int
}

type nestDepth struct {
	paren, bracket, angle int
}

var (
	parenDelta   = [tokPreproc + 1]int{tokLParen: 1, tokRParen: -1}
	bracketDelta = [tokPreproc + 1]int{tokLBracket: 1, tokRBracket: -1}
	angleDelta   = [tokPreproc + 1]int{tokLT: 1, tokGT: -1}
	braceDelta   = [tokPreproc + 1]int{tokLBrace: 1, tokRBrace: -1}
)

func (d *nestDepth) step(k tokKind) bool {
	d.paren = max(0, d.paren+parenDelta[k])
	d.bracket = max(0, d.bracket+bracketDelta[k])
	if d.paren == 0 && d.bracket == 0 {
		d.angle = max(0, d.angle+angleDelta[k])
	}
	return d.paren == 0 && d.bracket == 0 && d.angle == 0
}

var (
	nonFuncKeywords = map[string]bool{
		"if": true, "for": true, "while": true, "switch": true, "catch": true,
		"return": true, "co_return": true, "sizeof": true, "alignof": true,
		"decltype": true, "static_assert": true, "typedef": true, "using": true,
		"else": true, "do": true, "goto": true, "delete": true, "new": true,
		"case": true, "default": true, "throw": true, "co_await": true,
		"alignas": true, "__attribute__": true, "__declspec": true, "noexcept": true,
	}
	branchKeywords = map[string]bool{
		"if": true, "for": true, "while": true, "switch": true, "case": true, "catch": true,
	}
	testMacroNames = map[string]bool{
		"TEST": true, "TEST_F": true, "TEST_P": true, "TYPED_TEST": true,
		"TYPED_TEST_P": true, "TEST_CASE": true, "SCENARIO": true,
	}
	attrMacrosWithParens = map[string]bool{
		"alignas": true, "__attribute__": true, "__declspec": true, "__launch_bounds__": true,
	}
	nonFieldKeywords = map[string]bool{
		"typedef": true, "using": true, "static_assert": true, "friend": true,
		"static": true, "constexpr": true, "enum": true, "template": true, "virtual": true,
	}
	trailingFuncQuals = map[string]bool{
		"const": true, "volatile": true, "override": true, "final": true,
		"mutable": true, "noexcept": true, "try": true,
	}
)

// Analyze parses a C/C++ source file with default "cpp" language tag.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	return AnalyzeWithTag(relPath, src, "cpp", isTest)
}

// AnalyzeWithTag parses a C / C++ / CUDA / AscendC file into canonical FileIR
// using a pure-Go zero-CGO lexical and structural scanner.
func AnalyzeWithTag(relPath string, src []byte, langTag string, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, langTag, ModuleOf(relPath), src, isTest)
	if len(src) == 0 {
		return ir
	}
	lr := lex(src)
	ir.Imports = lr.imports
	p := cppParser{
		ir:           &ir,
		langTag:      langTag,
		relPath:      relPath,
		isTest:       isTest,
		allowed:      lang.AllowLines(src),
		kernelMacros: lr.kernelMacros,
	}
	p.run(lr.tokens)
	return ir
}

type cppParser struct {
	ir           *lang.FileIR
	langTag      string
	relPath      string
	isTest       bool
	allowed      map[int]bool
	kernelMacros map[string]bool
	scopes       []scopeFrame
	ppStack      []ppFrame
}

func (p *cppParser) topScope() *scopeFrame {
	if len(p.scopes) == 0 {
		return nil
	}
	return &p.scopes[len(p.scopes)-1]
}

func (p *cppParser) activeFunc() *scopeFrame {
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if p.scopes[i].kind == scopeFunc {
			return &p.scopes[i]
		}
	}
	return nil
}

func (p *cppParser) activeType() string {
	var parts []string
	for i := range p.scopes {
		if p.scopes[i].kind == scopeType && p.scopes[i].name != "" {
			parts = append(parts, p.scopes[i].name)
		}
	}
	return strings.Join(parts, "::")
}

func (p *cppParser) run(tokens []token) {
	var stmt []token
	var depth nestDepth
	initBraceDepth := 0
	for _, tok := range tokens {
		if tok.kind == tokPreproc {
			p.handlePreproc(tok.pp, &stmt, &depth)
			continue
		}
		if fn := p.activeFunc(); fn != nil {
			p.stepFuncBody(fn, tok)
			continue
		}
		if top := p.topScope(); top != nil && (top.kind == scopeEnum || top.kind == scopeOther) {
			top.braceDepth += braceDelta[tok.kind]
			if top.braceDepth == 0 {
				p.scopes = p.scopes[:len(p.scopes)-1]
			}
			continue
		}
		if initBraceDepth > 0 {
			initBraceDepth += braceDelta[tok.kind]
			stmt = append(stmt, tok)
			continue
		}
		if parenDelta[tok.kind] != 0 || bracketDelta[tok.kind] != 0 {
			depth.step(tok.kind)
			stmt = append(stmt, tok)
			continue
		}
		if depth.paren > 0 || depth.bracket > 0 {
			stmt = append(stmt, tok)
			continue
		}
		switch tok.kind {
		case tokSemi:
			if top := p.topScope(); top != nil && top.kind == scopeType {
				top.fields += countStructFields(stmt)
			}
			stmt = stmt[:0]
		case tokLBrace:
			clean := stripAccessLabels(stmt)
			if isCtorInitBrace(clean) {
				initBraceDepth = 1
				stmt = append(stmt, tok)
				continue
			}
			stmt = stmt[:0]
			p.openBlock(clean, tok.line)
		case tokRBrace:
			stmt = stmt[:0]
			p.closeScope()
		default:
			if tok.kind == tokColon && len(stmt) == 1 && isAccessKeyword(stmt[0]) {
				stmt = stmt[:0]
				continue
			}
			stmt = append(stmt, tok)
		}
	}
}

func (p *cppParser) stepFuncBody(fn *scopeFrame, tok token) {
	if d := braceDelta[tok.kind]; d != 0 {
		fn.braceDepth += d
		if fn.braceDepth == 0 {
			if !p.isTest {
				p.ir.Functions = append(p.ir.Functions, lang.FuncInfo{
					Name:        fn.name,
					DisplayName: fn.display,
					Line:        fn.line,
					EndLine:     tok.line,
					LOC:         max(1, tok.line-fn.line+1),
					Branches:    fn.branches,
					Kernel:      fn.kernel,
				})
			}
			p.scopes = p.scopes[:len(p.scopes)-1]
		}
		return
	}
	if !p.isTest && (tok.kind == tokQuestion || (tok.kind == tokIdent && branchKeywords[tok.text])) {
		fn.branches++
		p.ir.Branches++
	}
}

func (p *cppParser) closeScope() {
	top := p.topScope()
	if top == nil {
		return
	}
	if top.kind == scopeType {
		if top.fields >= 20 {
			p.ir.ClassFields = append(p.ir.ClassFields, lang.ClassInfo{
				Name: top.name, Fields: top.fields, Line: top.line,
			})
		}
		if !p.isTest && top.fields >= 30 && !lang.IsAllowedLine(p.allowed, top.line) {
			p.ir.Findings = append(p.ir.Findings, lang.Finding{
				Rule:     "cpp/wide-struct",
				Severity: lang.SeverityWarn,
				Lang:     p.langTag,
				File:     p.relPath,
				Line:     top.line,
				Symbol:   top.name,
				Detail:   fmt.Sprintf("结构体/类 %s 含 %d 个数据成员（≥30），疑似状态过载或 God Struct", top.name, top.fields),
			})
		}
	}
	p.scopes = p.scopes[:len(p.scopes)-1]
}

// handlePreproc protects scope and brace balance across split-brace #if/#else/#endif blocks
// (both inside functions and across conditional function/block headers) without dropping
// complete definitions from alternate preprocessor branches.
func (p *cppParser) handlePreproc(pk ppKind, stmt *[]token, depth *nestDepth) {
	topDepth := func() int {
		if len(p.scopes) == 0 {
			return 0
		}
		return p.scopes[len(p.scopes)-1].braceDepth
	}
	switch pk {
	case ppIf:
		p.ppStack = append(p.ppStack, ppFrame{
			baseScopeLen:   len(p.scopes),
			baseBraceDepth: topDepth(),
		})
	case ppElif, ppElse:
		if len(p.ppStack) == 0 {
			return
		}
		top := &p.ppStack[len(p.ppStack)-1]
		if len(p.scopes) > top.baseScopeLen || (len(p.scopes) == top.baseScopeLen && topDepth() != top.baseBraceDepth) {
			if !top.branchSaved {
				top.branchSaved = true
				top.branchDepth = topDepth()
				if len(p.scopes) > top.baseScopeLen {
					top.branchScopes = append([]scopeFrame(nil), p.scopes[top.baseScopeLen:]...)
				}
			}
			p.scopes = p.scopes[:top.baseScopeLen]
			if len(p.scopes) > 0 {
				p.scopes[len(p.scopes)-1].braceDepth = top.baseBraceDepth
			}
			*stmt = (*stmt)[:0]
			*depth = nestDepth{}
		}
	case ppEndif:
		if len(p.ppStack) == 0 {
			return
		}
		top := p.ppStack[len(p.ppStack)-1]
		p.ppStack = p.ppStack[:len(p.ppStack)-1]
		if top.branchSaved && len(p.scopes) == top.baseScopeLen && topDepth() == top.baseBraceDepth {
			if len(top.branchScopes) > 0 {
				p.scopes = append(p.scopes, top.branchScopes...)
			} else if len(p.scopes) > 0 {
				p.scopes[len(p.scopes)-1].braceDepth = top.branchDepth
			}
		}
	}
}

// isCtorInitBrace reports whether an upcoming `{` opens a C++11 brace member initializer
// inside a constructor initializer list (e.g. `Task(int n) : x{n} { ... }`).
func isCtorInitBrace(hdr []token) bool {
	if len(hdr) < 4 || (hdr[len(hdr)-1].kind != tokIdent && hdr[len(hdr)-1].kind != tokGT) {
		return false
	}
	if _, _, isType := matchTypeDecl(hdr); isType {
		return false
	}
	return findPostParamClause(hdr, true) >= 0
}

func findPostParamClause(hdr []token, colonOnly bool) int {
	var d nestDepth
	seenParamClose := false
	for i, t := range hdr {
		top := d.step(t.kind)
		seenParamClose = seenParamClose || (t.kind == tokRParen && top)
		if seenParamClose && top && (t.kind == tokColon || (!colonOnly && ((t.kind == tokOp && t.text == "->") || (t.kind == tokIdent && t.text == "requires")))) {
			return i
		}
	}
	return -1
}

func (p *cppParser) openBlock(hdr []token, braceLine int) {
	if len(hdr) == 0 || hasTopLevelAssign(hdr) {
		p.scopes = append(p.scopes, scopeFrame{kind: scopeOther, line: braceLine, braceDepth: 1})
		return
	}
	if len(hdr) == 2 && hdr[0].kind == tokIdent && hdr[0].text == "extern" && hdr[1].kind == tokString {
		p.scopes = append(p.scopes, scopeFrame{kind: scopeExtern})
		return
	}
	if nsName, ok := matchNamespace(hdr); ok {
		p.scopes = append(p.scopes, scopeFrame{kind: scopeNamespace, name: nsName})
		return
	}
	curType := p.activeType()
	if enumName, ok := matchEnum(hdr); ok {
		if enumName != "" && curType == "" {
			p.ir.TopSymbols = append(p.ir.TopSymbols, enumName)
		}
		p.scopes = append(p.scopes, scopeFrame{kind: scopeEnum, name: enumName, braceDepth: 1})
		return
	}
	if typeName, typeLine, ok := matchTypeDecl(hdr); ok {
		if typeName != "" && curType == "" {
			p.ir.TopSymbols = append(p.ir.TopSymbols, typeName)
		}
		p.scopes = append(p.scopes, scopeFrame{kind: scopeType, name: typeName, line: typeLine})
		return
	}
	if p.isTest && len(hdr) >= 3 && hdr[0].kind == tokIdent && testMacroNames[hdr[0].text] && hdr[1].kind == tokLParen {
		p.ir.TestCases++
		p.scopes = append(p.scopes, scopeFrame{
			kind: scopeFunc, name: hdr[0].text, display: hdr[0].text, line: hdr[0].line, braceDepth: 1,
		})
		return
	}
	if fnName, dispName, startLine, params, kernel, ok := matchFuncDef(hdr, curType, p.kernelMacros); ok {
		if !p.isTest && curType == "" && !strings.Contains(dispName, "::") && fnName != "" {
			p.ir.TopSymbols = append(p.ir.TopSymbols, fnName)
		}
		if !p.isTest && !kernel {
			lang.EmitFlagExplosion(p.ir, p.langTag, "cpp/flag-explosion", p.relPath, dispName, startLine, countCppBoolParams(params), p.allowed)
		}
		p.scopes = append(p.scopes, scopeFrame{
			kind: scopeFunc, name: fnName, display: dispName, line: startLine, kernel: kernel, braceDepth: 1,
		})
		return
	}
	p.scopes = append(p.scopes, scopeFrame{kind: scopeOther, line: braceLine, braceDepth: 1})
}

func stripAccessLabels(toks []token) []token {
	for len(toks) >= 2 && isAccessKeyword(toks[0]) && toks[1].kind == tokColon {
		toks = toks[2:]
	}
	return toks
}

func isAccessKeyword(t token) bool {
	return t.kind == tokIdent && (t.text == "public" || t.text == "private" || t.text == "protected")
}

func matchNamespace(hdr []token) (string, bool) {
	i := 0
	if i < len(hdr) && hdr[i].kind == tokIdent && hdr[i].text == "inline" {
		i++
	}
	if i >= len(hdr) || hdr[i].kind != tokIdent || hdr[i].text != "namespace" {
		return "", false
	}
	var parts []string
	for _, t := range hdr[i+1:] {
		if t.kind == tokIdent {
			parts = append(parts, t.text)
		}
	}
	return strings.Join(parts, "::"), true
}

func matchEnum(hdr []token) (string, bool) {
	i := skipTemplatePrefix(hdr, 0)
	if i >= len(hdr) || hdr[i].kind != tokIdent || hdr[i].text != "enum" || hasNonAttrParens(hdr[i+1:], false) {
		return "", false
	}
	i++
	if i < len(hdr) && hdr[i].kind == tokIdent && (hdr[i].text == "class" || hdr[i].text == "struct") {
		i++
	}
	i = skipAttrs(hdr, i)
	if i < len(hdr) && hdr[i].kind == tokIdent {
		return hdr[i].text, true
	}
	return "", true
}

func matchTypeDecl(hdr []token) (name string, line int, ok bool) {
	i := skipTemplatePrefix(hdr, 0)
	for i < len(hdr) {
		if hdr[i].kind == tokIdent && (hdr[i].text == "typedef" || hdr[i].text == "static") {
			i++
			continue
		}
		if next := skipAttrs(hdr, i); next != i {
			i = next
			continue
		}
		break
	}
	if i >= len(hdr) || hdr[i].kind != tokIdent || (hdr[i].text != "struct" && hdr[i].text != "class" && hdr[i].text != "union") {
		return "", 0, false
	}
	rest := hdr[i+1:]
	if hasNonAttrParens(rest, true) {
		return "", 0, false
	}
	lastIdent := ""
	for j := 0; j < len(rest) && rest[j].kind != tokColon; {
		if next := skipAttrs(rest, j); next != j {
			j = next
			continue
		}
		if rest[j].kind == tokLT {
			j = skipBalanced(rest, j, tokLT, tokGT)
			continue
		}
		if rest[j].kind == tokIdent {
			if rest[j].text != "final" {
				lastIdent = rest[j].text
			}
			j++
			continue
		}
		if rest[j].kind == tokColonColon {
			j++
			continue
		}
		return "", 0, false
	}
	return lastIdent, hdr[i].line, true
}

func matchFuncDef(
	hdr []token,
	curType string,
	kernelMacros map[string]bool,
) (name, display string, startLine int, params []token, kernel bool, ok bool) {
	end := trimTrailingFuncClauses(hdr)
	if end < 3 || hdr[end-1].kind != tokRParen {
		return "", "", 0, nil, false, false
	}
	openIdx := matchBack(hdr, end-1, tokLParen, tokRParen)
	if openIdx <= 0 {
		return "", "", 0, nil, false, false
	}
	before := hdr[:openIdx]
	fnName, qualPrefix, okName := extractFuncName(before)
	if !okName || fnName == "" || nonFuncKeywords[fnName] {
		return "", "", 0, nil, false, false
	}
	display = fnName
	if qualPrefix != "" {
		display = qualPrefix + "::" + fnName
	} else if curType != "" {
		display = curType + "::" + fnName
	}
	for _, t := range before {
		if t.kind == tokIdent && (deviceKernelQualifiers[t.text] || kernelMacros[t.text]) {
			kernel = true
			break
		}
	}
	return fnName, display, hdr[0].line, hdr[openIdx+1 : end-1], kernel, true
}

func trimTrailingFuncClauses(hdr []token) int {
	limit := len(hdr)
	if idx := findPostParamClause(hdr, false); idx >= 0 {
		limit = idx
	}
	end := limit
	for end > 0 {
		t := hdr[end-1]
		if (t.kind == tokIdent && trailingFuncQuals[t.text]) || (t.kind == tokOp && (t.text == "&" || t.text == "&&")) {
			end--
			continue
		}
		if t.kind == tokRParen {
			if open := matchBack(hdr, end-1, tokLParen, tokRParen); open > 0 && hdr[open-1].kind == tokIdent &&
				(hdr[open-1].text == "noexcept" || attrMacrosWithParens[hdr[open-1].text]) {
				end = open - 1
				continue
			}
		}
		if t.kind == tokRBracket {
			if open := matchBack(hdr, end-1, tokLBracket, tokRBracket); open >= 0 {
				end = open
				continue
			}
		}
		break
	}
	return end
}

func extractFuncName(before []token) (name, qualPrefix string, ok bool) {
	i := len(before) - 1
	if i < 0 {
		return "", "", false
	}
	for k := max(0, i-3); k <= i; k++ {
		if before[k].kind == tokIdent && before[k].text == "operator" {
			var op strings.Builder
			op.WriteString("operator")
			for j := k + 1; j <= i; j++ {
				op.WriteString(before[j].text)
			}
			return op.String(), collectQualPrefix(before, k), true
		}
	}
	if before[i].kind == tokGT {
		open := matchBack(before, i, tokLT, tokGT)
		if open <= 0 {
			return "", "", false
		}
		i = open - 1
	}
	if i < 0 || before[i].kind != tokIdent {
		return "", "", false
	}
	name, nameIdx := before[i].text, i
	if nameIdx > 0 && before[nameIdx-1].kind == tokTilde {
		name = "~" + name
		nameIdx--
	}
	return name, collectQualPrefix(before, nameIdx), true
}

func collectQualPrefix(toks []token, nameIdx int) string {
	var parts []string
	for j := nameIdx - 1; j >= 1 && toks[j].kind == tokColonColon; {
		j--
		if j >= 0 && toks[j].kind == tokGT {
			open := matchBack(toks, j, tokLT, tokGT)
			if open <= 0 {
				break
			}
			j = open - 1
		}
		if j < 0 || toks[j].kind != tokIdent {
			break
		}
		parts = append(parts, toks[j].text)
		j--
	}
	for l, r := 0, len(parts)-1; l < r; l, r = l+1, r-1 {
		parts[l], parts[r] = parts[r], parts[l]
	}
	return strings.Join(parts, "::")
}

func countCppBoolParams(params []token) int {
	if len(params) == 0 {
		return 0
	}
	var d nestDepth
	count, start := 0, 0
	checkParam := func(seg []token) {
		for _, t := range seg {
			if t.kind == tokAssign || t.kind == tokLT {
				return
			}
			if t.kind == tokIdent && t.text == "bool" {
				count++
				return
			}
		}
	}
	for i, t := range params {
		if d.step(t.kind) && t.kind == tokComma {
			checkParam(params[start:i])
			start = i + 1
		}
	}
	checkParam(params[start:])
	return count
}

func countStructFields(stmt []token) int {
	clean := stripAccessLabels(stmt)
	if len(clean) < 2 {
		return 0
	}
	var d nestDepth
	commas := 0
	hasIdent := false
	for i := 0; i < len(clean); i++ {
		t := clean[i]
		topBefore := d.paren == 0 && d.bracket == 0 && d.angle == 0
		if topBefore && t.kind == tokIdent && nonFieldKeywords[t.text] {
			return 0
		}
		if topBefore {
			if next := skipAttrs(clean, i); next != i {
				i = next - 1
				continue
			}
			if t.kind == tokLParen && !(i+1 < len(clean) && clean[i+1].kind == tokOp && clean[i+1].text == "*") {
				return 0
			}
		}
		if d.step(t.kind) && t.kind == tokComma {
			commas++
		}
		if t.kind == tokIdent {
			hasIdent = true
		}
	}
	if !hasIdent {
		return 0
	}
	return commas + 1
}

func hasTopLevelAssign(hdr []token) bool {
	var d nestDepth
	for i, t := range hdr {
		if d.step(t.kind) && t.kind == tokAssign {
			if i > 0 && hdr[i-1].kind == tokIdent && hdr[i-1].text == "operator" {
				continue
			}
			return true
		}
	}
	return false
}

func skipTemplatePrefix(toks []token, i int) int {
	for i < len(toks) && toks[i].kind == tokIdent && toks[i].text == "template" {
		i++
		if i < len(toks) && toks[i].kind == tokLT {
			i = skipBalanced(toks, i, tokLT, tokGT)
		}
	}
	return i
}

func skipAttrs(toks []token, i int) int {
	for i < len(toks) {
		if toks[i].kind == tokLBracket && i+1 < len(toks) && toks[i+1].kind == tokLBracket {
			i = skipBalanced(toks, i, tokLBracket, tokRBracket)
			continue
		}
		if toks[i].kind == tokIdent && attrMacrosWithParens[toks[i].text] && i+1 < len(toks) && toks[i+1].kind == tokLParen {
			i = skipBalanced(toks, i+1, tokLParen, tokRParen)
			continue
		}
		break
	}
	return i
}

func skipBalanced(toks []token, open int, openK, closeK tokKind) int {
	if end := matchBalanced(toks, open, 1, openK, closeK); end >= 0 {
		return end + 1
	}
	return len(toks)
}

func matchBack(toks []token, closeIdx int, openK, closeK tokKind) int {
	return matchBalanced(toks, closeIdx, -1, closeK, openK)
}

func matchBalanced(toks []token, start, step int, enterK, leaveK tokKind) int {
	depth := 0
	for i := start; i >= 0 && i < len(toks); i += step {
		if toks[i].kind == enterK {
			depth++
		} else if toks[i].kind == leaveK {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func hasNonAttrParens(toks []token, stopAtColon bool) bool {
	for i := 0; i < len(toks) && !(stopAtColon && toks[i].kind == tokColon); i++ {
		if next := skipAttrs(toks, i); next != i {
			i = next - 1
			continue
		}
		if toks[i].kind == tokLParen {
			return true
		}
	}
	return false
}
