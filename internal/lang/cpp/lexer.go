package cpp

import (
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type tokKind uint8

const (
	tokIdent tokKind = iota + 1
	tokNumber
	tokString
	tokLParen
	tokRParen
	tokLBrace
	tokRBrace
	tokLBracket
	tokRBracket
	tokSemi
	tokColon
	tokColonColon
	tokQuestion
	tokLT
	tokGT
	tokComma
	tokAssign
	tokTilde
	tokOp
	tokPreproc
)

type ppKind uint8

const (
	ppNone ppKind = iota
	ppIf
	ppElif
	ppElse
	ppEndif
)

type token struct {
	kind tokKind
	pp   ppKind
	line int
	text string
}

type lexResult struct {
	tokens       []token
	imports      []lang.ImportRef
	kernelMacros map[string]bool
}

var (
	deviceKernelQualifiers = map[string]bool{
		"__global__":      true,
		"__aicore__":      true,
		"__device__":      true,
		"__simd_vf__":     true,
		"__simd_callee__": true,
		"__kernel":        true,
	}
	singleCharTok = [256]tokKind{
		'(': tokLParen, ')': tokRParen,
		'{': tokLBrace, '}': tokRBrace,
		'[': tokLBracket, ']': tokRBracket,
		';': tokSemi, ',': tokComma,
		'?': tokQuestion, '~': tokTilde,
		':': tokColon, '<': tokLT, '>': tokGT, '=': tokAssign,
	}
	ppKeywords = map[string]ppKind{
		"if": ppIf, "ifdef": ppIf, "ifndef": ppIf,
		"elif": ppElif, "elifdef": ppElif, "elifndef": ppElif,
		"else": ppElse, "endif": ppEndif,
	}
	threeCharOps = map[string]bool{"<<<": true, "<<=": true, "<=>": true}
	includeClose = map[byte]byte{'"': '"', '<': '>'}
	stringPrefixes = map[string]bool{
		"u8": true, "u": true, "U": true, "L": true,
	}
	rawStringPrefixes = map[string]bool{
		"R": true, "u8R": true, "uR": true, "UR": true, "LR": true,
	}
	twoCharOps = map[string]tokKind{
		"::": tokColonColon,
		"==": tokOp, "!=": tokOp, "<=": tokOp, ">=": tokOp,
		"->": tokOp, "<<": tokOp, "+=": tokOp, "-=": tokOp,
		"*=": tokOp, "/=": tokOp, "%=": tokOp, "&=": tokOp,
		"|=": tokOp, "^=": tokOp, "++": tokOp, "--": tokOp,
		"&&": tokOp, "||": tokOp,
	}
)

type cppLexer struct {
	src  []byte
	i    int
	line int
	res  lexResult
}

func lex(src []byte) lexResult {
	lx := cppLexer{
		src:  src,
		line: 1,
		res: lexResult{
			tokens:       make([]token, 0, len(src)/8),
			kernelMacros: map[string]bool{},
		},
	}
	lx.scanAll()
	return lx.res
}

func (lx *cppLexer) advance() byte {
	ch := lx.src[lx.i]
	lx.i++
	if ch == '\n' {
		lx.line++
	}
	return ch
}

func (lx *cppLexer) scanAll() {
	n := len(lx.src)
	atLineStart := true
	for lx.i < n {
		ch := lx.src[lx.i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\f' || ch == '\v' {
			lx.i++
			continue
		}
		if ch == '\n' {
			lx.advance()
			atLineStart = true
			continue
		}
		if ch == '/' && lx.i+1 < n && (lx.src[lx.i+1] == '/' || lx.src[lx.i+1] == '*') {
			if lx.src[lx.i+1] == '/' {
				lx.i += 2
				lx.skipLineComment()
				atLineStart = true
			} else {
				beforeLine := lx.line
				lx.i += 2
				lx.skipBlockComment()
				if lx.line > beforeLine {
					atLineStart = true
				}
			}
			continue
		}
		if ch == '#' && atLineStart {
			lx.scanPreproc()
			atLineStart = true
			continue
		}
		atLineStart = false
		lx.scanToken(ch)
	}
}

func (lx *cppLexer) scanToken(ch byte) {
	tokLine := lx.line
	if isIdentStart(ch) {
		lx.scanIdentOrPrefixedLiteral(tokLine)
		return
	}
	if isDigit(ch) || (ch == '.' && lx.i+1 < len(lx.src) && isDigit(lx.src[lx.i+1])) {
		lx.scanNumber(tokLine)
		return
	}
	if ch == '"' || ch == '\'' {
		lx.skipQuoted(lx.advance())
		lx.res.tokens = append(lx.res.tokens, token{kind: tokString, line: tokLine})
		return
	}
	lx.scanOperator(tokLine)
}

func (lx *cppLexer) scanIdentOrPrefixedLiteral(tokLine int) {
	start := lx.i
	lx.i++
	for lx.i < len(lx.src) && isIdentCont(lx.src[lx.i]) {
		lx.i++
	}
	ident := string(lx.src[start:lx.i])
	if lx.i < len(lx.src) {
		next := lx.src[lx.i]
		if next == '"' && rawStringPrefixes[ident] {
			lx.skipRawString()
			lx.res.tokens = append(lx.res.tokens, token{kind: tokString, line: tokLine})
			return
		}
		if (next == '"' || next == '\'') && stringPrefixes[ident] {
			lx.skipQuoted(lx.advance())
			lx.res.tokens = append(lx.res.tokens, token{kind: tokString, line: tokLine})
			return
		}
	}
	lx.res.tokens = append(lx.res.tokens, token{kind: tokIdent, line: tokLine, text: ident})
}

func (lx *cppLexer) scanNumber(tokLine int) {
	n := len(lx.src)
	lx.i++
	for lx.i < n {
		c := lx.src[lx.i]
		if isIdentCont(c) || c == '.' {
			if (c == 'e' || c == 'E' || c == 'p' || c == 'P') && lx.i+1 < n && (lx.src[lx.i+1] == '+' || lx.src[lx.i+1] == '-') {
				lx.i += 2
				continue
			}
			lx.i++
			continue
		}
		if c == '\'' && lx.i+1 < n && isHexOrDigit(lx.src[lx.i+1]) {
			lx.i += 2
			continue
		}
		break
	}
	lx.res.tokens = append(lx.res.tokens, token{kind: tokNumber, line: tokLine})
}

func (lx *cppLexer) scanOperator(tokLine int) {
	n := len(lx.src)
	if lx.i+2 < n {
		if s3 := string(lx.src[lx.i : lx.i+3]); threeCharOps[s3] {
			lx.i += 3
			lx.res.tokens = append(lx.res.tokens, token{kind: tokOp, line: tokLine, text: s3})
			return
		}
	}
	if lx.i+1 < n {
		if s2 := string(lx.src[lx.i : lx.i+2]); twoCharOps[s2] != 0 {
			lx.i += 2
			lx.res.tokens = append(lx.res.tokens, token{kind: twoCharOps[s2], line: tokLine, text: s2})
			return
		}
	}
	ch := lx.src[lx.i]
	lx.i++
	k := singleCharTok[ch]
	if k == 0 {
		k = tokOp
	}
	// Keep single '>' as tokGT so nested templates like Foo<Bar<int>> close cleanly.
	lx.res.tokens = append(lx.res.tokens, token{kind: k, line: tokLine, text: string(ch)})
}

func (lx *cppLexer) scanPreproc() {
	startLine := lx.line
	n := len(lx.src)
	lx.i++ // skip '#'
	var sb strings.Builder
	for lx.i < n {
		c := lx.src[lx.i]
		if c == '"' || c == '\'' {
			lx.copyPreprocQuoted(c, &sb)
			continue
		}
		if c == '/' && lx.i+1 < n && lx.src[lx.i+1] == '/' {
			lx.i += 2
			lx.skipLineComment()
			break
		}
		if c == '/' && lx.i+1 < n && lx.src[lx.i+1] == '*' {
			lx.i += 2
			lx.skipBlockComment()
			sb.WriteByte(' ')
			continue
		}
		if c == '\\' && lx.skipLineContinuation() {
			sb.WriteByte(' ')
			continue
		}
		if c == '\n' {
			lx.advance()
			break
		}
		sb.WriteByte(c)
		lx.i++
	}
	if pk := parsePreproc(strings.TrimSpace(sb.String()), startLine, &lx.res); pk != ppNone {
		lx.res.tokens = append(lx.res.tokens, token{kind: tokPreproc, pp: pk, line: startLine})
	}
}

func (lx *cppLexer) copyPreprocQuoted(quote byte, sb *strings.Builder) {
	sb.WriteByte(lx.advance())
	for lx.i < len(lx.src) && lx.src[lx.i] != '\n' {
		c := lx.src[lx.i]
		if c == '\\' && lx.skipLineContinuation() {
			continue
		}
		sb.WriteByte(lx.advance())
		if c == '\\' && lx.i < len(lx.src) && lx.src[lx.i] != '\n' {
			sb.WriteByte(lx.advance())
			continue
		}
		if c == quote {
			return
		}
	}
}

func (lx *cppLexer) skipLineContinuation() bool {
	next := lx.i + 1
	if next < len(lx.src) && lx.src[next] == '\r' {
		next++
	}
	if next < len(lx.src) && lx.src[next] == '\n' {
		lx.i = next + 1
		lx.line++
		return true
	}
	return false
}

func (lx *cppLexer) skipLineComment() {
	for lx.i < len(lx.src) {
		if lx.src[lx.i] == '\\' && lx.skipLineContinuation() {
			continue
		}
		if lx.advance() == '\n' {
			return
		}
	}
}

func (lx *cppLexer) skipBlockComment() {
	for lx.i < len(lx.src) {
		if lx.src[lx.i] == '*' && lx.i+1 < len(lx.src) && lx.src[lx.i+1] == '/' {
			lx.i += 2
			return
		}
		lx.advance()
	}
}

func (lx *cppLexer) skipQuoted(quote byte) {
	for lx.i < len(lx.src) {
		ch := lx.advance()
		if ch == '\\' && lx.i < len(lx.src) {
			lx.advance()
			continue
		}
		if ch == quote || ch == '\n' {
			return
		}
	}
}

// skipRawString scans C++11 R"delim(...)delim" starting with lx.src[lx.i] == '"'.
func (lx *cppLexer) skipRawString() {
	n := len(lx.src)
	lx.i++ // skip '"'
	delimStart := lx.i
	for lx.i < n && lx.src[lx.i] != '(' && lx.src[lx.i] != '\n' && lx.i-delimStart <= 16 {
		lx.i++
	}
	if lx.i >= n || lx.src[lx.i] != '(' {
		return
	}
	delim := string(lx.src[delimStart:lx.i])
	lx.i++ // skip '('
	for lx.i < n {
		if lx.src[lx.i] == ')' {
			end := lx.i + 1 + len(delim)
			if end < n && string(lx.src[lx.i+1:end]) == delim && lx.src[end] == '"' {
				lx.i = end + 1
				return
			}
		}
		lx.advance()
	}
}

func parsePreproc(raw string, line int, res *lexResult) ppKind {
	kw, rest := splitFirstWord(raw)
	if pk := ppKeywords[kw]; pk != ppNone {
		return pk
	}
	if kw == "include" || kw == "include_next" {
		extractInclude(strings.TrimSpace(rest), line, res)
	} else if kw == "define" {
		name, body := splitFirstWord(strings.TrimSpace(rest))
		if name != "" && !strings.HasPrefix(body, "(") {
			for _, f := range strings.Fields(body) {
				if deviceKernelQualifiers[f] || res.kernelMacros[f] {
					res.kernelMacros[name] = true
					break
				}
			}
		}
	}
	return ppNone
}

func extractInclude(rest string, line int, res *lexResult) {
	if len(rest) < 2 {
		return
	}
	closeCh := includeClose[rest[0]]
	if closeCh == 0 {
		return
	}
	if end := strings.IndexByte(rest[1:], closeCh); end > 0 {
		spec := strings.TrimSpace(rest[1 : 1+end])
		if spec == "" {
			return
		}
		local := rest[0] == '"'
		if !local {
			spec = "<" + spec + ">"
		}
		res.imports = append(res.imports, lang.ImportRef{Line: line, Spec: spec, Runtime: local})
	}
}

func splitFirstWord(s string) (word, rest string) {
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
	return isIdentStart(c) || isDigit(c)
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isHexOrDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
