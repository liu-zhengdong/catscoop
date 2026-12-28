package tsreact

import (
	"bytes"
	"strings"
)

// ExtractVueScripts masks everything outside top-level <script ...>...</script> blocks
// with ASCII spaces while preserving every newline byte, so downstream TS/TSX AST parsing
// handles both <script> and <script setup> in one pass with exact 1-based line numbers.
func ExtractVueScripts(src []byte) (scriptSrc []byte, isTSX bool, hasScript bool) {
	n := len(src)
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		if src[i] == '\n' {
			out[i] = '\n'
		} else {
			out[i] = ' '
		}
	}

	i := 0
	for i < n {
		// Skip HTML comments
		if i+4 <= n && bytes.Equal(src[i:i+4], []byte("<!--")) {
			end := bytes.Index(src[i+4:], []byte("-->"))
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		if src[i] != '<' {
			i++
			continue
		}

		// Skip top-level <template>...</template> (handling nested <template> tags)
		if matchTagOpen(src, i, "template") {
			gt := findTagEnd(src, i)
			if gt < 0 {
				break
			}
			i = skipBalancedTag(src, gt+1, "template")
			continue
		}

		// Skip top-level <style>...</style>
		if matchTagOpen(src, i, "style") {
			gt := findTagEnd(src, i)
			if gt < 0 {
				break
			}
			i = skipUntilCloseTag(src, gt+1, "style")
			continue
		}

		// Extract top-level <script ...>...</script>
		if matchTagOpen(src, i, "script") {
			gt := findTagEnd(src, i)
			if gt < 0 {
				break
			}
			openTag := strings.ToLower(string(src[i : gt+1]))
			if strings.HasSuffix(strings.TrimSpace(openTag[:len(openTag)-1]), "/") {
				// Self-closing <script src="..." />
				i = gt + 1
				continue
			}
			if strings.Contains(openTag, `lang="tsx"`) || strings.Contains(openTag, `lang='tsx'`) ||
				strings.Contains(openTag, `lang="jsx"`) || strings.Contains(openTag, `lang='jsx'`) {
				isTSX = true
			}
			bodyStart := gt + 1
			closeStart, afterClose := findCloseTag(src, bodyStart, "script")
			if closeStart < 0 {
				closeStart = n
				afterClose = n
			}
			copy(out[bodyStart:closeStart], src[bodyStart:closeStart])
			hasScript = true
			i = afterClose
			continue
		}
		i++
	}
	return out, isTSX, hasScript
}

func matchTagOpen(src []byte, pos int, name string) bool {
	if pos+1+len(name) > len(src) || src[pos] != '<' {
		return false
	}
	if !strings.EqualFold(string(src[pos+1:pos+1+len(name)]), name) {
		return false
	}
	if pos+1+len(name) == len(src) {
		return true
	}
	next := src[pos+1+len(name)]
	return next == '>' || next == '/' || next == ' ' || next == '\t' || next == '\r' || next == '\n'
}

func matchTagClose(src []byte, pos int, name string) (int, bool) {
	if pos+2+len(name) > len(src) || src[pos] != '<' || src[pos+1] != '/' {
		return 0, false
	}
	if !strings.EqualFold(string(src[pos+2:pos+2+len(name)]), name) {
		return 0, false
	}
	j := pos + 2 + len(name)
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
		j++
	}
	if j < len(src) && src[j] == '>' {
		return j + 1, true
	}
	return 0, false
}

func findTagEnd(src []byte, start int) int {
	var quote byte
	for i := start; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func findCloseTag(src []byte, start int, name string) (closeStart, afterClose int) {
	for i := start; i < len(src); i++ {
		if src[i] == '<' {
			if end, ok := matchTagClose(src, i, name); ok {
				return i, end
			}
		}
	}
	return -1, len(src)
}

func skipUntilCloseTag(src []byte, start int, name string) int {
	_, after := findCloseTag(src, start, name)
	return after
}

func skipBalancedTag(src []byte, start int, name string) int {
	depth := 1
	i := start
	n := len(src)
	for i < n && depth > 0 {
		if i+4 <= n && bytes.Equal(src[i:i+4], []byte("<!--")) {
			end := bytes.Index(src[i+4:], []byte("-->"))
			if end < 0 {
				return n
			}
			i += 4 + end + 3
			continue
		}
		if src[i] == '<' {
			if end, ok := matchTagClose(src, i, name); ok {
				depth--
				i = end
				continue
			}
			if matchTagOpen(src, i, name) {
				gt := findTagEnd(src, i)
				if gt < 0 {
					return n
				}
				if gt > i && src[gt-1] != '/' {
					depth++
				}
				i = gt + 1
				continue
			}
		}
		i++
	}
	return i
}
