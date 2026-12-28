package registry

import (
	"path"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/golang"
	"github.com/liu-zhengdong/catscoop/internal/lang/java"
	"github.com/liu-zhengdong/catscoop/internal/lang/tsreact"
)

var ignoredPathSegments = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"webdist":      true,
	"build":        true,
	"out":          true,
	"target":       true,
	".next":        true,
	"testdata":     true,
	"fixtures":     true,
	"__fixtures__": true,
}

func ShouldIgnorePath(relPath string) bool {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if ignoredPathSegments[seg] {
			return true
		}
	}
	return false
}

// DetectLanguage returns canonical language id ("go"|"ts"|"tsx"|"js"|"jsx"|"vue"|"java") or "".
func DetectLanguage(relPath string) string {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	if ShouldIgnorePath(norm) {
		return ""
	}
	low := strings.ToLower(norm)
	switch strings.ToLower(path.Ext(norm)) {
	case ".go":
		return "go"
	case ".ts", ".mts", ".cts":
		if strings.HasSuffix(low, ".d.ts") {
			return ""
		}
		return "ts"
	case ".tsx":
		return "tsx"
	case ".js", ".mjs", ".cjs":
		if strings.HasSuffix(low, ".min.js") || strings.HasSuffix(low, ".bundle.js") {
			return ""
		}
		return "js"
	case ".jsx":
		return "jsx"
	case ".vue":
		return "vue"
	case ".java":
		return "java"
	default:
		return ""
	}
}

func IsTestFile(relPath string) bool {
	norm := strings.ToLower(strings.ReplaceAll(relPath, "\\", "/"))
	if strings.HasSuffix(norm, "_test.go") {
		return true
	}
	if strings.Contains(norm, "/src/test/") || strings.HasPrefix(norm, "src/test/") ||
		strings.Contains(norm, "/__tests__/") || strings.Contains(norm, "/tests/") ||
		strings.HasPrefix(norm, "tests/") {
		return true
	}
	base := path.Base(norm)
	if strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasSuffix(base, "test.java") || strings.HasSuffix(base, "tests.java") {
		return true
	}
	return false
}

// Analyze dispatches a source file to the registered AST analyzer.
func Analyze(relPath string, src []byte) (lang.FileIR, bool) {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	l := DetectLanguage(norm)
	if l == "" {
		return lang.FileIR{}, false
	}
	isTest := IsTestFile(norm)
	switch l {
	case "go":
		return golang.Analyze(norm, src, isTest), true
	case "ts":
		return tsreact.Analyze(norm, src, false, isTest), true
	case "tsx":
		return tsreact.Analyze(norm, src, true, isTest), true
	case "js":
		return tsreact.AnalyzeWithTag(norm, src, "js", false, isTest), true
	case "jsx":
		return tsreact.AnalyzeWithTag(norm, src, "jsx", true, isTest), true
	case "vue":
		return tsreact.AnalyzeVue(norm, src, isTest), true
	case "java":
		return java.Analyze(norm, src, isTest), true
	default:
		return lang.FileIR{}, false
	}
}
