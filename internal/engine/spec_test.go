package engine

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

func TestEvalFormulaAndDerivedMetrics(t *testing.T) {
	t.Parallel()
	vars := map[string]float64{
		"bizLoc":    10000,
		"totalLoc":  12500,
		"testCases": 45,
		"branches":  1200,
	}
	cases := []struct {
		expr string
		want float64
	}{
		{"testCases / max(bizLoc / 1000, 0.1)", 4.5},
		{"totalLoc-bizLoc", 2500},
		{"(branches + 300) / 15", 100},
		{"10 / 0", 0},
		{"abs(-7.5) + min(4, 2, 9)", 9.5},
		{"round(12.3456, 2)", 12.35},
		{"test_cases / (biz_loc / 1000)", 4.5},
	}
	for _, tc := range cases {
		got, err := EvalFormula(tc.expr, vars)
		if err != nil {
			t.Fatalf("EvalFormula(%q) error: %v", tc.expr, err)
		}
		if math.Abs(got-tc.want) > 1e-6 {
			t.Fatalf("EvalFormula(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}

	// Chained derived metrics
	specs := []MetricSpec{
		{Key: "testDensity", Expr: "testCases / max(bizLoc / 1000, 0.1)"},
		{Key: "doubleDensity", Expr: "testDensity * 2"},
	}
	derived := EvalDerivedMetrics(vars, specs)
	if math.Abs(derived["testDensity"]-4.5) > 1e-6 || math.Abs(derived["doubleDensity"]-9.0) > 1e-6 {
		t.Fatalf("unexpected chained derived metrics: %+v", derived)
	}

	// ApplySpecToCommits backfills historical commits cleanly
	commits := []store.CommitRow{
		{Seq: 1, Metrics: store.CommitMetrics{BizLOC: 5000, TestCases: 20}},
		{Seq: 2, Metrics: store.CommitMetrics{BizLOC: 10000, TestCases: 50}},
	}
	ApplySpecToCommits(commits, &RepoSpec{Metrics: specs})
	if commits[0].Metrics.Custom["testDensity"] != 4 || commits[1].Metrics.Custom["doubleDensity"] != 10 {
		t.Fatalf("unexpected commit backfill: %+v / %+v", commits[0].Metrics.Custom, commits[1].Metrics.Custom)
	}
}

func TestLoadRepoSpecAndSplitViews(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	specJSON := `{
  "version": 1,
  "metrics": [{"key": "density", "name": "密度", "direction": "higher", "expr": "testCases / max(bizLoc/1000, 1)"}],
  "views": [
    {"id": "struct", "title": "should-be-ignored", "blocks": []},
    {"id": "custom1", "title": "自定义一", "blocks": [{"type": "kpi_strip", "metrics": ["density"]}]}
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	viewsDir := filepath.Join(dir, filepath.FromSlash(DefaultViewsDir))
	if err := os.MkdirAll(viewsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	viewJSON := `{"title": "发版体检", "blocks": [{"type": "findings", "rulePrefix": "probe/"}]}`
	if err := os.WriteFile(filepath.Join(viewsDir, "release.json"), []byte(viewJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	spec, found, err := LoadRepoSpec(dir)
	if err != nil || !found {
		t.Fatalf("LoadRepoSpec failed: found=%v err=%v", found, err)
	}
	if len(spec.Views) != 2 {
		t.Fatalf("expected 2 non-reserved views, got %+v", spec.Views)
	}
	if spec.Views[0].ID != "custom1" || spec.Views[1].ID != "release" {
		t.Fatalf("unexpected view IDs: %+v", spec.Views)
	}
}

func TestRunProbesAndCustomRatchet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := `printf '{"metrics":{"bundleKB":310.5,"score":88},"findings":[{"file":"a.go","line":7,"severity":"hard","detail":"demo"}]}'`
	if runtime.GOOS == "windows" {
		cmd = `echo {"metrics":{"bundleKB":310.5,"score":88},"findings":[{"file":"a.go","line":7,"severity":"hard","detail":"demo"}]}`
	}
	spec := &RepoSpec{
		Metrics: []MetricSpec{
			{Key: "bundleKB", Direction: "lower", Ratchet: true, RatchetBuffer: 10},
			{Key: "score", Direction: "higher", Ratchet: true},
		},
		Probes: []ProbeSpec{
			{ID: "demo", Cmd: cmd, TimeoutSec: 5, RunOn: "both"},
		},
	}
	pr, err := RunProbes(dir, spec, "check", "all")
	if err != nil {
		t.Fatalf("RunProbes error: %v", err)
	}
	if pr.Metrics["bundleKB"] != 310.5 || len(pr.Findings) != 1 || pr.Findings[0].Rule != "probe/demo" {
		t.Fatalf("unexpected probe result: %+v", pr)
	}

	scan := &WorkspaceScan{
		RootDir:       dir,
		Files:         map[string]*lang.FileIR{},
		Metrics:       graph.SnapshotMetrics{},
		Spec:          spec,
		CustomMetrics: map[string]float64{"bundleKB": 310.5, "score": 88},
	}
	r := BuildInitialRatchet(scan)
	if len(r.Custom) != 2 {
		t.Fatalf("expected 2 seeded custom ratchets, got %+v", r.Custom)
	}

	// Regression on both lower & higher metrics must fail
	scan.CustomMetrics["bundleKB"] = 325 // > 310.5 + 10
	scan.CustomMetrics["score"] = 80     // < 88
	res := EvaluateRatchet(scan, &r)
	if res.Passed || len(res.Violations) != 2 {
		t.Fatalf("expected 2 custom ratchet violations, got %+v", res)
	}

	// Improvement on both metrics must pass and monotonically tighten
	scan.CustomMetrics["bundleKB"] = 295.0
	scan.CustomMetrics["score"] = 92.5
	res = EvaluateRatchet(scan, &r)
	if !res.Passed || len(res.Improvements) != 2 {
		t.Fatalf("expected pass + 2 improvements, got %+v", res)
	}
	tight, count := TightenRatchet(scan, &r)
	if count != 2 || tight.Custom["bundleKB"].Limit != 295.0 || tight.Custom["score"].Limit != 92.5 {
		t.Fatalf("unexpected tightened ratchet: count=%d custom=%+v", count, tight.Custom)
	}
}

func TestNativeCrossPlatformProbesAndStages(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "dist", "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.js"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "vendor.js"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := &RepoSpec{
		Probes: []ProbeSpec{
			{ID: "bundle", Kind: "glob_size", Metric: "bundleKB", Paths: []string{"dist/**/*.js"}, Unit: "kb", Stage: "both", RunOn: "both"},
			{ID: "ci-only", Kind: "file_count", Metric: "jsCount", Paths: []string{"dist/assets/*.js"}, Stage: "ci", RunOn: "both"},
			{ID: "missing-skip", Kind: "glob_size", Metric: "apkMB", Paths: []string{"build/*.apk"}, Unit: "mb", MissingOK: false, Stage: "both", RunOn: "both"},
		},
	}
	normalizeSpec(spec)

	// In local stage: bundle runs (3.0 KB), ci-only is skipped, missing-skip is skipped cleanly.
	locRes, err := RunProbes(dir, spec, "check", "local")
	if err != nil {
		t.Fatalf("local RunProbes error: %v", err)
	}
	if locRes.Metrics["bundleKB"] != 3.0 {
		t.Fatalf("expected bundleKB=3.0, got %+v", locRes.Metrics)
	}
	if _, ok := locRes.Metrics["jsCount"]; ok {
		t.Fatalf("expected ci-only probe skipped in local stage, got %+v", locRes.Metrics)
	}
	if _, ok := locRes.Metrics["apkMB"]; ok {
		t.Fatalf("expected missing artifact skipped cleanly, got %+v", locRes.Metrics)
	}

	// In ci stage: both bundle and ci-only run.
	ciRes, err := RunProbes(dir, spec, "check", "ci")
	if err != nil {
		t.Fatalf("ci RunProbes error: %v", err)
	}
	if ciRes.Metrics["bundleKB"] != 3.0 || ciRes.Metrics["jsCount"] != 2 {
		t.Fatalf("unexpected ci probe metrics: %+v", ciRes.Metrics)
	}
}

func TestFormatCheckReportMarkdownAndGitHub(t *testing.T) {
	t.Parallel()
	scan := &WorkspaceScan{
		RootDir: ".",
		Metrics: graph.SnapshotMetrics{BizFiles: 10, BizLOC: 1200, HardFindings: 1},
		Findings: []lang.Finding{
			{Rule: "go/loop-sql-query", Severity: lang.SeverityHard, Lang: "go", File: "internal/a.go", Line: 42, Detail: "N+1 query"},
		},
		CustomMetrics: map[string]float64{"webBundleKB": 305.5},
	}
	gate := GateResult{
		Passed: false,
		Violations: []GateViolation{
			{Rule: "new-long-func", Target: "internal/a.go:42", Message: "func too long"},
		},
		Improvements: []string{"dup-lines 下降 20 -> 0"},
	}
	rep := BuildCheckReport(scan, gate, "ci", "origin/main", []string{"internal/a.go"})

	md, err := FormatCheckReport(rep, "markdown")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "## CatScoop Check · FAIL (`ci`)") || !strings.Contains(md, "webBundleKB") || !strings.Contains(md, "origin/main") {
		t.Fatalf("unexpected markdown output:\n%s", md)
	}

	gh, err := FormatCheckReport(rep, "github")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gh, "::error file=internal/a.go,line=42,title=CatScoop new-long-func::") ||
		!strings.Contains(gh, "::error file=internal/a.go,line=42,title=CatScoop go/loop-sql-query::") ||
		!strings.Contains(gh, "::notice title=CatScoop Ratchet::") {
		t.Fatalf("unexpected github annotations:\n%s", gh)
	}
}

func TestWebEntryGzipProbeAndExtendedRatchets(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	distDir := filepath.Join(dir, "web", "dist", "assets")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	html := `<!doctype html><html><head><script type="module" src="./assets/index.js"></script><link rel="stylesheet" href="./assets/index.css"></head></html>`
	if err := os.WriteFile(filepath.Join(dir, "web", "dist", "index.html"), []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.js"), []byte(strings.Repeat("console.log(1);", 400)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.css"), []byte(strings.Repeat("body{color:red}", 200)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Lazy chunk must be ignored by web_entry_gzip
	if err := os.WriteFile(filepath.Join(distDir, "mermaid-lazy.js"), make([]byte, 500000), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := &RepoSpec{
		Probes: []ProbeSpec{
			{ID: "entry", Kind: "web_entry_gzip", Paths: []string{"web/dist/index.html"}, Metric: "entryJsGzipKB", CSSMetric: "entryCssGzipKB", Stage: "both", RunOn: "both"},
		},
	}
	normalizeSpec(spec)
	pr, err := RunProbes(dir, spec, "check", "ci")
	if err != nil {
		t.Fatalf("web_entry_gzip error: %v", err)
	}
	if pr.Metrics["entryJsGzipKB"] <= 0 || pr.Metrics["entryJsGzipKB"] > 10 || pr.Metrics["entryCssGzipKB"] <= 0 {
		t.Fatalf("unexpected entry gzip metrics (lazy chunk should be ignored): %+v", pr.Metrics)
	}

	// Extended ratchets: byte size, React state hooks, Go serial tests
	serialCap := 1
	r := Ratchet{
		Limits: RatchetLimits{
			NewFileMaxLOC: 800, NewFuncMaxLOC: 200,
			NewFileMaxKB: 32, FileKBBuffer: 2,
			NewComponentMaxStates: 25, StateBuffer: 3,
			MaxGoSerialTests: &serialCap,
		},
		Files: map[string]int{}, Funcs: map[string]int{},
		FileBytesKB: map[string]float64{"internal/big.go": 34.0},
		WebStates:   map[string]int{"web/src/Heavy.tsx": 27},
	}
	scan := &WorkspaceScan{
		Files: map[string]*lang.FileIR{
			"internal/big.go":   {Path: "internal/big.go", Lang: "go", LOC: 400, Bytes: 38 * 1024},
			"web/src/Heavy.tsx": {Path: "web/src/Heavy.tsx", Lang: "tsx", LOC: 200, HookStates: 20, HookRefs: 12},
		},
		Findings: []lang.Finding{
			{Rule: "go/serial-test", Severity: lang.SeverityInfo, Lang: "go", File: "a_test.go", Line: 5},
			{Rule: "go/serial-test", Severity: lang.SeverityInfo, Lang: "go", File: "b_test.go", Line: 8},
		},
	}
	res := EvaluateRatchet(scan, &r)
	if res.Passed || len(res.Violations) != 3 {
		t.Fatalf("expected 3 extended ratchet violations, got %+v", res)
	}

	// Slim all 3 -> must pass & tighten
	scan.Files["internal/big.go"].Bytes = 28 * 1024
	scan.Files["web/src/Heavy.tsx"].HookStates = 10
	scan.Files["web/src/Heavy.tsx"].HookRefs = 5
	scan.Findings = nil
	res = EvaluateRatchet(scan, &r)
	if !res.Passed || len(res.Improvements) != 3 {
		t.Fatalf("expected pass + 3 improvements, got %+v", res)
	}
	tight, cnt := TightenRatchet(scan, &r)
	if cnt != 3 || len(tight.FileBytesKB) != 0 || len(tight.WebStates) != 0 || *tight.Limits.MaxGoSerialTests != 0 {
		t.Fatalf("unexpected tightened extended ratchet: cnt=%d tight=%+v", cnt, tight)
	}
}

func TestCRLFGlobSizeAndWorkspaceRatchet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Text file spanning the 32 KiB read chunk boundary with "\r" at byte 32767 and "\n" at byte 32768.
	lfDoc := strings.Repeat("a", 32*1024-1) + "\n" + strings.Repeat("line\n", 100)
	crlfDoc := strings.ReplaceAll(lfDoc, "\n", "\r\n")
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(crlfDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	// Binary file containing both NUL and CRLF (PNG signature) must preserve raw byte size.
	binPayload := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), []byte("payload\r\n")...)
	if err := os.WriteFile(filepath.Join(dir, "icon.png"), binPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	// Source file right below 32 KB in LF, but >32 KB if CRLF bytes were counted.
	lfGo := "package demo\n" + strings.Repeat("// xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n", 950)
	crlfGo := strings.ReplaceAll(lfGo, "\n", "\r\n")
	if len(lfGo) >= 32*1024 || len(crlfGo) <= 32*1024 {
		t.Fatalf("test fixture sizes out of bracket: lf=%d crlf=%d", len(lfGo), len(crlfGo))
	}
	if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(crlfGo), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := &RepoSpec{
		Probes: []ProbeSpec{
			{ID: "doc-bytes", Kind: "glob_size", Metric: "docB", Paths: []string{"AGENTS.md"}, Unit: "bytes", Stage: "both", RunOn: "both"},
			{ID: "bin-bytes", Kind: "glob_size", Metric: "binB", Paths: []string{"icon.png"}, Unit: "bytes", Stage: "both", RunOn: "both"},
		},
	}
	normalizeSpec(spec)
	pr, err := RunProbes(dir, spec, "check", "ci")
	if err != nil {
		t.Fatalf("RunProbes error: %v", err)
	}
	if int(pr.Metrics["docB"]) != len(lfDoc) {
		t.Fatalf("glob_size CRLF text = %.0f, want LF len %d (raw %d)", pr.Metrics["docB"], len(lfDoc), len(crlfDoc))
	}
	if int(pr.Metrics["binB"]) != len(binPayload) {
		t.Fatalf("glob_size binary = %.0f, want raw len %d", pr.Metrics["binB"], len(binPayload))
	}

	scan, err := ScanWorkspace(dir)
	if err != nil {
		t.Fatalf("ScanWorkspace error: %v", err)
	}
	if got := scan.Files["big.go"].Bytes; got != len(lfGo) {
		t.Fatalf("ScanWorkspace big.go Bytes = %d, want LF len %d (raw %d)", got, len(lfGo), len(crlfGo))
	}
	r := Ratchet{Limits: RatchetLimits{NewFileMaxLOC: 2000, NewFileMaxKB: 32}}
	if res := EvaluateRatchet(scan, &r); !res.Passed {
		t.Fatalf("CRLF file under 32 KB LF must pass ratchet, got %+v", res.Violations)
	}
}
