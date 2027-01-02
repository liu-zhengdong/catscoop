package lang

import (
	"bytes"
	"regexp"
	"strings"
)

const (
	DupWindowSize     = 12
	DupMinWindowChars = 220
	DupMaxIdiomFiles  = 8
)

var (
	strLitRe   = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|` + "`" + `(?:\\.|[^` + "`" + `\\])*` + "`")
	numLitRe   = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	wsRe       = regexp.MustCompile(`\s+`)
	trivialRe  = regexp.MustCompile(`^(?:[{}\[\](),;:]+|(?:package|import|#include)\b.*|#pragma\s+once\b.*|\}\s*else\s*\{|if\s+err\s*!=\s*nil\s*\{|return(?:\s+(?:nil|err|null|false|true))?;?)$`)
	codeDebtRe = regexp.MustCompile(`\b(?:TODO|FIXME|HACK)\b|@ts-ignore|@ts-expect-error|eslint-disable|oxlint-disable|@SuppressWarnings|#\s*(?:type:\s*ignore|noqa\b)`)
	testSkipRe = regexp.MustCompile(`\bt\.Skip(?:f|Now)?\s*\(|\b(?:it|test|describe)\.skip\s*\(|@Disabled\b|@Ignore\b|@pytest\.mark\.skip\b|@unittest\.skip\b|#\[ignore\b|\bXCTSkip\s*\(|\bGTEST_SKIP\s*\(`)
	allowRe    = regexp.MustCompile(`(?:catscoop|perf):allow\s+\S`)
)

func CountLOC(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	n := bytes.Count(src, []byte{'\n'}) + 1
	if src[len(src)-1] == '\n' {
		n--
	}
	return n
}

// LFByteLen returns the byte length of src with CRLF ("\r\n") normalized to LF ("\n"),
// keeping byte metrics consistent across Windows autocrlf checkouts and LF git blobs.
func LFByteLen(src []byte) int {
	return len(src) - bytes.Count(src, []byte{'\r', '\n'})
}

func CountDebtMarkers(src []byte, isTest bool) (debt int, skips int) {
	if isTest {
		return 0, len(testSkipRe.FindAllIndex(src, -1))
	}
	return len(codeDebtRe.FindAllIndex(src, -1)), 0
}

// AllowLines returns 1-based line numbers containing `// catscoop:allow <reason>`
// or `// perf:allow <reason>` suppression markers.
func AllowLines(src []byte) map[int]bool {
	if !bytes.Contains(src, []byte(":allow")) {
		return nil
	}
	allowed := map[int]bool{}
	lines := bytes.Split(src, []byte{'\n'})
	for i, line := range lines {
		if allowRe.Match(line) {
			allowed[i+1] = true
		}
	}
	return allowed
}

func IsAllowedLine(allowed map[int]bool, line int) bool {
	if len(allowed) == 0 {
		return false
	}
	return allowed[line] || allowed[line-1]
}

func isCommentLine(trimmed string) bool {
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
		return true
	}
	// Python comments start with `#`, but avoid stripping Rust attributes (`#[`, `#![`) or Swift directives (`#if`, `#else`, `#endif`, `#selector`).
	if strings.HasPrefix(trimmed, "#") {
		if len(trimmed) == 1 || trimmed[1] == ' ' || trimmed[1] == '\t' || trimmed[1] == '-' || trimmed[1] == '=' || trimmed[1] == '#' {
			return true
		}
	}
	return false
}

func normalizeLine(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if isCommentLine(trimmed) {
		return ""
	}
	s := strLitRe.ReplaceAllString(trimmed, "STR")
	if idx := strings.Index(s, "//"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.Index(s, " #"); idx >= 0 {
		s = s[:idx]
	}
	s = numLitRe.ReplaceAllString(s, "NUM")
	s = strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
	if s == "" || trivialRe.MatchString(s) {
		return ""
	}
	return s
}

func hash64(s string) uint64 {
	var h1 uint32 = 0x811c9dc5
	var h2 uint32 = 0x9e3779b9
	for i := 0; i < len(s); i++ {
		c := uint32(s[i])
		h1 = (h1 ^ c) * 0x01000193
		h2 = (h2 ^ ((c + uint32(i)) & 0xffff)) * 0x85ebca6b
	}
	h1 ^= h1 >> 16
	h2 ^= h2 >> 13
	return (uint64(h1) << 32) | uint64(h2)
}

func IsLocaleDataPath(relPath string) bool {
	norm := "/" + strings.ToLower(strings.ReplaceAll(relPath, "\\", "/"))
	for _, seg := range []string{"/i18n/", "/locales/", "/locale/"} {
		if strings.Contains(norm, seg) {
			return true
		}
	}
	return false
}

func ExtractDupFingerprint(src []byte) *DupFingerprint {
	type normLine struct {
		text string
		line int
	}
	rawLines := strings.Split(string(src), "\n")
	norm := make([]normLine, 0, len(rawLines)/2)
	for i, raw := range rawLines {
		if n := normalizeLine(raw); n != "" {
			norm = append(norm, normLine{text: n, line: i + 1})
		}
	}
	if len(norm) == 0 {
		return nil
	}
	fp := &DupFingerprint{NormLines: len(norm)}
	if len(norm) < DupWindowSize {
		return fp
	}
	winCount := len(norm) - DupWindowSize + 1
	fp.Windows = make([]DupWindow, 0, winCount)
	var sb strings.Builder
	for i := 0; i < winCount; i++ {
		sb.Reset()
		sb.WriteString(norm[i].text)
		for j := 1; j < DupWindowSize; j++ {
			sb.WriteByte('\n')
			sb.WriteString(norm[i+j].text)
		}
		joined := sb.String()
		if len(joined) >= DupMinWindowChars {
			fp.Windows = append(fp.Windows, DupWindow{
				Hash:   hash64(joined),
				Offset: i,
				Start:  norm[i].line,
				End:    norm[i+DupWindowSize-1].line,
			})
		}
	}
	return fp
}
