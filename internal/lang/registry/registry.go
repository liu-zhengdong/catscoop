package registry

import (
	"path"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/cpp"
	"github.com/liu-zhengdong/catscoop/internal/lang/css"
	"github.com/liu-zhengdong/catscoop/internal/lang/golang"
	"github.com/liu-zhengdong/catscoop/internal/lang/java"
	"github.com/liu-zhengdong/catscoop/internal/lang/python"
	"github.com/liu-zhengdong/catscoop/internal/lang/rust"
	"github.com/liu-zhengdong/catscoop/internal/lang/swift"
	"github.com/liu-zhengdong/catscoop/internal/lang/tsreact"
)

var ignoredPathSegments = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	"third_party":  true,
	"dist":         true,
	"webdist":      true,
	"build":        true,
	"out":          true,
	"target":       true,
	"__pycache__":  true,
	"venv":         true,
	"Pods":         true,
	"DerivedData":  true,
	"testdata":     true,
	"fixtures":     true,
	"__fixtures__": true,
}

func ShouldIgnorePath(relPath string) bool {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	parts := strings.Split(norm, "/")
	for i, seg := range parts {
		// Skip hidden dot-prefixed dirs/files (.git, .skills, .agents, .claude, .venv, .next, ...)
		// while preserving relative traversal segments "." and "..", and ignore docs/prototype(s)
		// while keeping production packages named "prototype" in scope.
		if (len(seg) > 1 && seg[0] == '.' && seg != "..") || ignoredPathSegments[seg] ||
			(i > 0 && parts[i-1] == "docs" && (seg == "prototype" || seg == "prototypes")) {
			return true
		}
	}
	return false
}

var extLangMap = map[string]string{
	".go":    "go",
	".ts":    "ts",
	".mts":   "ts",
	".cts":   "ts",
	".tsx":   "tsx",
	".js":    "js",
	".mjs":   "js",
	".cjs":   "js",
	".jsx":   "jsx",
	".vue":   "vue",
	".ets":   "ets",
	".java":  "java",
	".py":    "python",
	".rs":    "rust",
	".swift": "swift",
	".c":     "c",
	".cc":    "cpp",
	".cpp":   "cpp",
	".cxx":   "cpp",
	".h":     "cpp",
	".hh":    "cpp",
	".hpp":   "cpp",
	".hxx":   "cpp",
	".cu":    "cuda",
	".cuh":   "cuda",
	".asc":   "ascendc",
	".css":   "css",
}

var ignoredFileSuffixes = []string{".d.ts", ".d.mts", ".d.cts", ".min.js", ".bundle.js", ".min.css", ".bundle.css"}

// DetectLanguage returns canonical language id or "".
func DetectLanguage(relPath string) string {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	if ShouldIgnorePath(norm) {
		return ""
	}
	low := strings.ToLower(norm)
	for _, suf := range ignoredFileSuffixes {
		if strings.HasSuffix(low, suf) {
			return ""
		}
	}
	return extLangMap[strings.ToLower(path.Ext(norm))]
}

func IsTestFile(relPath string) bool {
	norm := strings.ToLower(strings.ReplaceAll(relPath, "\\", "/"))
	if strings.HasSuffix(norm, "_test.go") || strings.HasSuffix(norm, "_test.rs") || strings.HasSuffix(norm, "_tests.rs") ||
		isCppTestSuffix(norm) {
		return true
	}
	if strings.Contains(norm, "/src/test/") || strings.HasPrefix(norm, "src/test/") ||
		strings.Contains(norm, "/__tests__/") || strings.Contains(norm, "/tests/") ||
		strings.HasPrefix(norm, "tests/") {
		return true
	}
	// Match Xcode test target dirs (*tests/, e.g. CoLinkTests/, UITests/) and Rust *_tests/ dirs.
	for _, seg := range strings.Split(path.Dir(norm), "/") {
		if strings.HasSuffix(seg, "tests") && seg != "tests" {
			return true
		}
	}
	base := path.Base(norm)
	if strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") || strings.HasPrefix(base, "test-") ||
		strings.HasSuffix(base, "test.java") || strings.HasSuffix(base, "tests.java") ||
		strings.HasSuffix(base, "test.swift") || strings.HasSuffix(base, "tests.swift") ||
		strings.HasSuffix(base, "_test.py") {
		return true
	}
	return false
}

var langAnalyzers = map[string]func(string, []byte, bool) lang.FileIR{
	"go":     golang.Analyze,
	"ts":     func(p string, s []byte, t bool) lang.FileIR { return tsreact.Analyze(p, s, false, t) },
	"tsx":    func(p string, s []byte, t bool) lang.FileIR { return tsreact.Analyze(p, s, true, t) },
	"js":     func(p string, s []byte, t bool) lang.FileIR { return tsreact.AnalyzeWithTag(p, s, "js", false, t) },
	"jsx":    func(p string, s []byte, t bool) lang.FileIR { return tsreact.AnalyzeWithTag(p, s, "jsx", true, t) },
	"vue":    tsreact.AnalyzeVue,
	"ets":    func(p string, s []byte, t bool) lang.FileIR { return tsreact.AnalyzeWithTag(p, s, "ets", false, t) },
	"java":   java.Analyze,
	"python": python.Analyze,
	"rust":    rust.Analyze,
	"swift":   swift.Analyze,
	"c":       func(p string, s []byte, t bool) lang.FileIR { return cpp.AnalyzeWithTag(p, s, "c", t) },
	"cpp":     cpp.Analyze,
	"cuda":    func(p string, s []byte, t bool) lang.FileIR { return cpp.AnalyzeWithTag(p, s, "cuda", t) },
	"ascendc": func(p string, s []byte, t bool) lang.FileIR { return cpp.AnalyzeWithTag(p, s, "ascendc", t) },
	"css":     css.Analyze,
}

func isCppTestSuffix(norm string) bool {
	for _, suf := range []string{
		"_test.c", "_test.cc", "_test.cpp", "_test.cxx", "_test.cu", "_test.asc",
		"_tests.c", "_tests.cc", "_tests.cpp", "_tests.cxx", "_tests.cu", "_tests.asc",
	} {
		if strings.HasSuffix(norm, suf) {
			return true
		}
	}
	return false
}

// Analyze dispatches a source file to the registered AST analyzer.
func Analyze(relPath string, src []byte) (lang.FileIR, bool) {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	fn := langAnalyzers[DetectLanguage(norm)]
	if fn == nil {
		return lang.FileIR{}, false
	}
	return fn(norm, src, IsTestFile(norm)), true
}
