package engine

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

func TestIRQueryAndDepGuardEndToEnd(t *testing.T) {
	t.Parallel()
	dir, runGitCmd, writeF := newMetricRepo(t)
	writeF("go.mod", "module example.com/demo\n\ngo 1.24\n")
	writeF("internal/server/srv.go", "package server\nfunc Handle() int { return 1 }\n")
	// Commit 1: domain illegally imports server; long helper function with branches
	writeF("internal/domain/core.go", `package domain
import "example.com/demo/internal/server"
func Calc(x int) int {
	if x > 1 { return server.Handle() }
	if x < 0 { return -1 }
	return 0
}
`)
	writeF(".catscoop.json", `{
  "version": 1,
  "metrics": [
    {"key": "domainBranches", "name": "领域分支", "direction": "lower", "ratchet": true},
    {"key": "domainViolations", "name": "领域越权依赖", "direction": "lower", "ratchet": true},
    {"key": "maxModFanOut", "name": "模块最大出度", "direction": "lower"},
    {"key": "branchDelta1", "name": "领域分支单步变化", "direction": "lower", "expr": "delta(domainBranches, 1)"}
  ],
  "probes": [
    {"id": "dom-br", "kind": "ir_query", "metric": "domainBranches", "paths": ["internal/domain/**"], "field": "branches", "agg": "sum", "groupBy": "file"},
    {"id": "dom-dep", "kind": "dep_guard", "metric": "domainViolations", "from": ["internal/domain/**"], "forbid": ["internal/server"], "rule": "arch/domain-no-server", "severity": "hard", "groupBy": "file"},
    {"id": "mod-out", "kind": "ir_query", "metric": "maxModFanOut", "field": "modFanOut", "agg": "max"}
  ]
}`)
	runGitCmd("add", ".")
	runGitCmd("commit", "-m", "feat: baseline with domain->server violation")

	// Commit 2: remove illegal import and reduce branches
	writeF("internal/domain/core.go", `package domain
func Calc(x int) int {
	if x > 1 { return 2 }
	return 0
}
`)
	runGitCmd("add", ".")
	runGitCmd("commit", "-m", "refactor: decouple domain from server")

	// 1. ScanRepoHistory must backfill ir_query & dep_guard across ALL commits
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := ScanRepoHistory(st, dir, ScanOptions{Limit: 10, Force: true}); err != nil {
		t.Fatal(err)
	}
	repos, err := st.ListRepos()
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos=%v err=%v", repos, err)
	}
	commits, err := st.GetCommits(repos[0].ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 {
		t.Fatalf("expected 2 commits, got %d", len(commits))
	}
	spec, _, _ := LoadRepoSpec(dir)
	ApplySpecToCommits(commits, spec)
	if commits[0].Metrics.Custom["domainViolations"] != 1 || commits[1].Metrics.Custom["domainViolations"] != 0 {
		t.Fatalf("expected dep_guard backfill 1 -> 0, got %+v / %+v", commits[0].Metrics.Custom, commits[1].Metrics.Custom)
	}
	if commits[0].Metrics.Custom["domainBranches"] != 2 || commits[1].Metrics.Custom["domainBranches"] != 1 {
		t.Fatalf("expected ir_query backfill 2 -> 1, got %+v / %+v", commits[0].Metrics.Custom, commits[1].Metrics.Custom)
	}
	if commits[0].Metrics.Custom["maxModFanOut"] != 1 || commits[1].Metrics.Custom["maxModFanOut"] != 0 {
		t.Fatalf("expected modFanOut backfill 1 -> 0, got %+v / %+v", commits[0].Metrics.Custom, commits[1].Metrics.Custom)
	}
	if commits[1].Metrics.Custom["branchDelta1"] != -1 {
		t.Fatalf("expected window delta(domainBranches,1)=-1, got %+v", commits[1].Metrics.Custom)
	}
	// Summary must mark ir_query/dep_guard/formula metrics as Dense
	sum := spec.Summary(true)
	for _, m := range sum.Metrics {
		if !m.Dense {
			t.Fatalf("expected metric %q to be marked dense", m.Key)
		}
	}

	// 2. JudgeWorkspace with RunProbes=false MUST still compare IR probes against base commit in memory
	repImprove, err := JudgeWorkspace(dir, JudgeOptions{BaseRef: "HEAD~1", RunProbes: false})
	if err != nil {
		t.Fatal(err)
	}
	if cached, err := ScanRepoHistory(st, dir, ScanOptions{Limit: 10}); err != nil || !cached.SkippedNoDiff {
		t.Fatalf("cache miss: %+v err=%v", cached, err)
	}
	if repImprove.Verdict != VerdictPromote {
		t.Fatalf("expected PROMOTE vs HEAD~1 via pure in-memory IR probes, got %+v", repImprove)
	}

	// Re-introduce violation in working tree -> Judge vs HEAD must REJECT even with RunProbes=false
	writeF("internal/domain/core.go", "package domain\nimport \"example.com/demo/internal/server\"\nfunc Calc(x int) int { return server.Handle() }\n")
	repRegress, err := JudgeWorkspace(dir, JudgeOptions{BaseRef: "HEAD", RunProbes: false})
	if err != nil {
		t.Fatal(err)
	}
	if repRegress.Verdict != VerdictReject || len(repRegress.Regressions) == 0 {
		t.Fatalf("expected REJECT on dep_guard violation, got %+v", repRegress)
	}
	// Only the uncommitted spec changes. Reuse blobs but refresh every history point.
	writeF(DefaultSpecFile, `{"probes":[{"id":"maxFn","kind":"ir_query","field":"funcLoc","agg":"max"}]}`)
	stats, err := ScanRepoHistory(st, dir, ScanOptions{Limit: 10})
	if err != nil || stats.SkippedNoDiff || stats.BlobsParsed != 0 {
		t.Fatalf("spec change: %+v err=%v", stats, err)
	}
	rows, err := st.GetCommits(stats.RepoID, 0)
	if err != nil || len(rows) != 2 || rows[0].Metrics.Custom["maxFn"] != 5 || rows[1].Metrics.Custom["maxFn"] != 4 {
		t.Fatalf("short functions: %+v err=%v", rows, err)
	}
}

func TestCmdProbeIRStdinRepeatAndItemRatchet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Test cmd probe receiving FileIR JSON on stdin + repeat median denoising
	if runtime.GOOS != "windows" {
		for _, cmd := range []string{
			`echo '{"metrics":{"v":null}}'`, `echo '{"items":{"v":null}}'`,
			`if test -f flag; then echo '{"items":{"v":{}}}'; else touch flag; echo '{"items":{"v":{"a":1}}}'; fi`,
		} {
			if _, _, _, _, _, err := execCmdProbeRepeated(dir, ProbeSpec{Cmd: cmd, Repeat: 2}, nil); err == nil {
				t.Fatalf("invalid sample accepted: %s", cmd)
			}
		}
		counter := filepath.Join(dir, "n.txt")
		// Reads stdin to verify CATSCOOP_INPUT=ir & non-empty JSON, emits values 100, 120, 102 across 3 repeats -> median 102
		script := `test "$CATSCOOP_INPUT" = ir || exit 1; cat > "` + filepath.Join(dir, "stdin.json") + `"; n=$(cat "` + counter + `" 2>/dev/null || echo 0); n=$((n+1)); echo "$n" > "` + counter + `"; case $n in 1) v=100;; 2) v=120;; *) v=102;; esac; printf '{"metrics":{"latMs":%s},"items":{"pkgKB":{"a":50,"b":10}}}' "$v"`
		spec := &RepoSpec{
			Probes: []ProbeSpec{
				{ID: "noisy", Kind: "cmd", Cmd: script, Input: "ir", Repeat: 3, TimeoutSec: 5, RunOn: "both", Stage: "both"},
			},
		}
		normalizeSpec(spec)
		pr, err := RunProbes(dir, spec, "check", "local")
		if err != nil {
			t.Fatalf("RunProbes repeat+ir error: %v", err)
		}
		if pr.Metrics["latMs"] != 102 || pr.Runs[0].Samples != 3 || pr.Runs[0].SpreadPct <= 0 {
			t.Fatalf("expected median=102 with 3 samples & positive spread, got metrics=%+v run=%+v", pr.Metrics, pr.Runs[0])
		}
		// Items-only metric "pkgKB" auto-populates scalar max=50
		if pr.Metrics["pkgKB"] != 50 || pr.Items["pkgKB"]["a"] != 50 || pr.Items["pkgKB"]["b"] != 10 {
			t.Fatalf("unexpected items output: metrics=%+v items=%+v", pr.Metrics, pr.Items)
		}
		stdinRaw, err := os.ReadFile(filepath.Join(dir, "stdin.json"))
		var input irProbeStdinPayload
		if err != nil || json.Unmarshal(stdinRaw, &input) != nil || len(input.Files) != 1 || input.Files[0].Path != "main.go" || len(input.Topology.Modules) != 1 || input.Metrics.BizFiles != 1 {
			t.Fatalf("expected FileIR JSON on stdin, got err=%v raw=%q", err, string(stdinRaw))
		}
	}

	// 2. Test per-entity item ratchet + relative BufferPct noise protection
	th := 30.0
	spec := &RepoSpec{
		Metrics: []MetricSpec{
			{Key: "pkgKB", Direction: "lower", Threshold: &th, Ratchet: true, RatchetBufferPct: 5},
			{Key: "latMs", Direction: "lower", Ratchet: true, RatchetBufferPct: 10},
		},
	}
	scan := &WorkspaceScan{
		RootDir:       dir,
		Files:         map[string]*lang.FileIR{},
		Spec:          spec,
		CustomMetrics: map[string]float64{"pkgKB": 40, "latMs": 100},
		CustomItems:   map[string]map[string]float64{"pkgKB": {"legacy": 40, "clean": 20}},
	}
	r := BuildInitialRatchet(scan)
	// Only "legacy" (>30 threshold) should be seeded into Items; "clean" (<=30) is already compliant
	if r.Custom["pkgKB"].ItemLimit == nil || *r.Custom["pkgKB"].ItemLimit != 30 || len(r.Custom["pkgKB"].Items) != 1 || r.Custom["pkgKB"].Items["legacy"] != 40 {
		t.Fatalf("unexpected seeded item ratchet: %+v", r.Custom["pkgKB"])
	}

	// Noise within 10% buffer (latMs=108) must PASS; small drop (96, within 10% noise band) must NOT over-tighten!
	scan.CustomMetrics["latMs"] = 108
	if res := EvaluateRatchet(scan, &r); !res.Passed {
		t.Fatalf("expected latMs=108 within 10%% buffer to pass, got %+v", res)
	}
	scan.CustomMetrics["latMs"] = 96
	tightNoisy, cnt := TightenRatchet(scan, &r)
	if cnt != 0 || tightNoisy.Custom["latMs"].Limit != 100 {
		t.Fatalf("noisy improvement within BufferPct must not tighten: cnt=%d cap=%+v", cnt, tightNoisy.Custom["latMs"])
	}

	// Real optimization (latMs=85, >10% better) MUST tighten
	scan.CustomMetrics["latMs"] = 85
	tightReal, cnt := TightenRatchet(scan, &r)
	if cnt != 1 || tightReal.Custom["latMs"].Limit != 85 {
		t.Fatalf("real improvement must tighten to 85: cnt=%d cap=%+v", cnt, tightReal.Custom["latMs"])
	}

	// New entity exceeding ItemLimit (35 > 30) and legacy growing beyond 5% buffer (43 > 42) must FAIL
	scan.CustomItems["pkgKB"] = map[string]float64{"legacy": 43, "clean": 20, "newbad": 35}
	res := EvaluateRatchet(scan, &r)
	if res.Passed || len(res.Violations) < 2 {
		t.Fatalf("expected item ratchet violations for legacy growth + newbad, got %+v", res)
	}

	// Legacy slimmed down to 28 (<=30) graduates out of Items on TightenRatchet
	scan.CustomMetrics["pkgKB"] = 28
	scan.CustomItems["pkgKB"] = map[string]float64{"legacy": 28, "clean": 20}
	tightGrad, _ := TightenRatchet(scan, &r)
	if len(tightGrad.Custom["pkgKB"].Items) != 0 {
		t.Fatalf("expected legacy entity to graduate out of Items, got %+v", tightGrad.Custom["pkgKB"].Items)
	}

	// Empty items map (probe ran and reported 0 entities, e.g. dep_guard cleared to 0) must clear legacy exemptions,
	// whereas missing key (probe skipped) must keep them intact.
	scanCleared := &WorkspaceScan{
		RootDir:       dir,
		Files:         map[string]*lang.FileIR{},
		Spec:          spec,
		CustomMetrics: map[string]float64{"pkgKB": 0},
		CustomItems:   map[string]map[string]float64{"pkgKB": {}},
	}
	resCleared := EvaluateRatchet(scanCleared, &r)
	if !resCleared.Passed || len(resCleared.Improvements) < 2 {
		t.Fatalf("expected cleared empty items map to report removable legacy entity, got %+v", resCleared)
	}
	tightCleared, _ := TightenRatchet(scanCleared, &r)
	if len(tightCleared.Custom["pkgKB"].Items) != 0 {
		t.Fatalf("expected cleared empty items map to graduate all legacy items, got %+v", tightCleared.Custom["pkgKB"].Items)
	}
	scanSkipped := &WorkspaceScan{
		RootDir: dir, Files: map[string]*lang.FileIR{}, Spec: spec,
		CustomMetrics: map[string]float64{}, CustomItems: map[string]map[string]float64{},
	}
	tightSkipped, _ := TightenRatchet(scanSkipped, &r)
	if len(tightSkipped.Custom["pkgKB"].Items) != 1 {
		t.Fatalf("skipped probe (missing items key) must preserve legacy exemptions, got %+v", tightSkipped.Custom["pkgKB"].Items)
	}

	// Multi-doublestar glob matching check (e.g. **/*cgo*/** and **/internal/**/*.go)
	if !matchDoublestar("**/*cgo*/**", "github.com/foo/cgo/bar.go") || !matchDoublestar("**/internal/**/*.go", "a/internal/b/c.go") || matchDoublestar("**/internal/**/*.go", "a/pkg/b/c.go") {
		t.Fatal("multi-doublestar glob matching failed")
	}

	// 3. Test 3-way commutative merge on CustomRatchetCap.Items / BufferPct / ItemLimit
	lim30, lim25 := 30.0, 25.0
	base := &Ratchet{Version: 1, Custom: map[string]CustomRatchetCap{
		"pkgKB": {Direction: "lower", Limit: 50, BufferPct: 5, ItemLimit: &lim30, Items: map[string]float64{"a": 50, "b": 40}},
	}}
	ours := &Ratchet{Version: 1, Custom: map[string]CustomRatchetCap{
		"pkgKB": {Direction: "lower", Limit: 45, BufferPct: 5, ItemLimit: &lim30, Items: map[string]float64{"a": 45}}, // b graduated
	}}
	theirs := &Ratchet{Version: 1, Custom: map[string]CustomRatchetCap{
		"pkgKB": {Direction: "lower", Limit: 42, BufferPct: 3, ItemLimit: &lim25, Items: map[string]float64{"a": 42, "b": 40}},
	}}
	m1, _ := MergeRatchets(base, ours, theirs)
	m2, _ := MergeRatchets(base, theirs, ours)
	if !customCapEq(m1.Custom["pkgKB"], m2.Custom["pkgKB"]) {
		t.Fatalf("custom item merge not commutative: %+v vs %+v", m1.Custom["pkgKB"], m2.Custom["pkgKB"])
	}
	got := m1.Custom["pkgKB"]
	if got.Limit != 42 || got.BufferPct != 3 || *got.ItemLimit != 25 || got.Items["a"] != 42 || len(got.Items) != 1 {
		t.Fatalf("unexpected merged custom item cap: %+v", got)
	}
	// Without a fallback limit, deleting one entity cannot erase a concurrent tightening.
	for _, r := range []*Ratchet{base, ours, theirs} {
		c := r.Custom["pkgKB"]
		c.ItemLimit = nil
		r.Custom["pkgKB"] = c
	}
	theirs.Custom["pkgKB"].Items["b"] = 35
	for _, pair := range [][2]*Ratchet{{ours, theirs}, {theirs, ours}} {
		m, _ := MergeRatchets(base, pair[0], pair[1])
		if m.Custom["pkgKB"].Items["b"] != 35 {
			t.Fatalf("lost concurrent cap: %+v", m.Custom)
		}
	}
}

func TestWindowFormulasInspectSchemaAndVerify(t *testing.T) {
	t.Parallel()

	// 1. Window functions prev/base/delta/avg including sparse gaps & chained pass
	commits := []store.CommitRow{
		{Seq: 1, Metrics: store.CommitMetrics{BizLOC: 100, Custom: map[string]float64{"kb": 10}}},
		{Seq: 2, Metrics: store.CommitMetrics{BizLOC: 120}}, // sparse gap for kb
		{Seq: 3, Metrics: store.CommitMetrics{BizLOC: 150, Custom: map[string]float64{"kb": 16}}},
		{Seq: 4, Metrics: store.CommitMetrics{BizLOC: 190, Custom: map[string]float64{"kb": 22}}},
	}
	spec := &RepoSpec{
		Metrics: []MetricSpec{
			{Key: "locDelta2", Expr: "delta(bizLoc, 2)"},
			{Key: "locAvg3", Expr: "avg(bizLoc, 3)"},
			{Key: "kbRatio", Expr: "kb / max(base(kb), 1)"},
			{Key: "kbPrevDiff", Expr: "kb - prev(kb)"},
			{Key: "deltaAvg", Expr: "avg(locDelta2, 2)"}, // chained on window metric
		},
	}
	ApplySpecToCommits(commits, spec)
	if commits[3].Metrics.Custom["locDelta2"] != 70 { // 190 - 120
		t.Fatalf("expected locDelta2=70, got %+v", commits[3].Metrics.Custom)
	}
	if math.Abs(commits[3].Metrics.Custom["locAvg3"]-153.333) > 0.01 { // (120+150+190)/3
		t.Fatalf("expected locAvg3=153.333, got %+v", commits[3].Metrics.Custom)
	}
	if commits[2].Metrics.Custom["kbRatio"] != 1.6 || commits[2].Metrics.Custom["kbPrevDiff"] != 6 {
		t.Fatalf("expected sparse kbRatio=1.6 & kbPrevDiff=6, got %+v", commits[2].Metrics.Custom)
	}
	if commits[3].Metrics.Custom["deltaAvg"] != 60 { // avg(50, 70)
		t.Fatalf("expected chained deltaAvg=60, got %+v", commits[3].Metrics.Custom)
	}

	// Single-point EvalFormula rejects window funcs safely; InspectFormula extracts vars & window flag
	// Reversed chains have no arbitrary pass limit, and stored formula values cannot shadow a recomputation.
	chain := []MetricSpec{{Key: "a", Expr: "avg(b,2)"}, {Key: "b", Expr: "c+1"}, {Key: "c", Expr: "d+1"}, {Key: "d", Expr: "e+1"}, {Key: "e", Expr: "bizLoc"}}
	commits[0].Metrics.Custom["b"] = 900
	ApplySpecToCommits(commits, &RepoSpec{Metrics: chain})
	if commits[1].Metrics.Custom["a"] != 113 {
		t.Fatal(commits[1].Metrics.Custom)
	}
	for _, expr := range []string{"delta(bizLoc,0)", "avg(bizLoc,-1)", "avg(bizLoc,1.2)", "base(bizLoc,1)", "prev()"} {
		if _, _, err := InspectFormula(expr); err == nil {
			t.Errorf("accepted %s", expr)
		}
	}
	if _, err := EvalFormula("delta(bizLoc, 5)", map[string]float64{"bizLoc": 100}); err == nil {
		t.Fatal("expected single-point EvalFormula to reject window function")
	}
	vars, usesWin, err := InspectFormula("delta(bizLoc, 20) / max(base(bizLoc), 1)")
	if err != nil || !usesWin || len(vars) != 1 || vars[0] != "bizLoc" {
		t.Fatalf("unexpected InspectFormula result: vars=%v usesWin=%v err=%v", vars, usesWin, err)
	}

	// 2. BuildRepoSchema & VerifyRepoSpec (clean + error + noisy drift warning)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\nfunc Hi() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	specJSON := `{
  "version": 1,
  "metrics": [
    {"key": "goLoc", "name": "Go行数", "direction": "lower", "ratchet": true},
    {"key": "badFormula", "name": "坏公式", "direction": "lower", "expr": "noSuchVar + 1"},
    {"key": "neutralRatchet", "name": "中性棘轮", "direction": "neutral", "ratchet": true}
  ],
  "probes": [
    {"id": "go-loc", "kind": "ir_query", "metric": "goLoc", "lang": "go", "field": "loc", "agg": "sum"}
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	schema, err := BuildRepoSchema(dir)
	if err != nil || len(schema.IRFields) == 0 || len(schema.ProbeKinds) < 6 {
		t.Fatalf("unexpected schema: err=%v schema=%+v", err, schema)
	}
	rep, err := VerifyRepoSpec(dir, VerifyOptions{Runs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || rep.ErrorCount < 2 {
		t.Fatalf("expected verify to catch badFormula + neutralRatchet errors, got %+v", rep)
	}
	if len(rep.Probes) != 1 || rep.Probes[0].Status != "ok" || !rep.Probes[0].Deterministic {
		t.Fatalf("expected ir_query probe to verify deterministic ok, got %+v", rep.Probes)
	}

	// Stable scalar maximum must not hide item drift.
	if missing, err := VerifyRepoSpec(dir, VerifyOptions{ProbeID: "missing"}); err != nil || missing.ErrorCount != rep.ErrorCount+1 {
		t.Fatalf("unknown id: %+v %v", missing, err)
	}
	if runtime.GOOS != "windows" {
		flagFile := filepath.Join(dir, "flip.txt")
		driftCmd := `if [ -f "` + flagFile + `" ]; then echo '{"items":{"v":{"fixed":200,"moving":80}}}'; else touch "` + flagFile + `"; echo '{"items":{"v":{"fixed":200,"moving":1}}}'; fi`
		spec2 := `{
  "version": 1,
  "metrics":[{"key":"v","name":"v","unit":"s","direction":"lower"},{"key":"x","expr":"y+1"},{"key":"y","expr":"x+1"}],
  "probes": [{"id": "drift", "kind": "cmd", "cmd": "` + strings.ReplaceAll(driftCmd, `"`, `\"`) + `"}]
}`
		if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(spec2), 0o644); err != nil {
			t.Fatal(err)
		}
		rep2, err := VerifyRepoSpec(dir, VerifyOptions{Runs: 2})
		if err != nil {
			t.Fatal(err)
		}
		if rep2.Passed || rep2.ErrorCount != 1 || rep2.WarnCount == 0 || rep2.Probes[0].Deterministic || rep2.Probes[0].MaxDriftPct <= 0 {
			t.Fatalf("expected item drift warning and formula cycle error, got %+v", rep2)
		}
	}
}

func TestIRScopeAndLineNumbers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for path, src := range map[string]string{
		"foo.go":      "package foo\nimport \"os\"\n",
		"foo_test.go": "package foo\n\nimport \"fmt\"\n",
		"app.ts":      "\nimport 'react';\n",
		"App.java":    "package demo;\nimport java.util.List;\nclass App {int n;}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	scan, err := ScanWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	spec := &RepoSpec{Probes: []ProbeSpec{
		{ID: "deps", Kind: "dep_guard", Scope: "test", Forbid: []string{"**"}},
		{ID: "fields", Kind: "ir_query", Field: "classFields"},
		{ID: "ci", Kind: "ir_query", Stage: "ci"},
	}}
	if err := normalizeSpec(spec); err != nil {
		t.Fatal(err)
	}
	run := func() *ProbeRunResult {
		pr, err := runProbesInternal(dir, spec, "check", "local", scan, irOnly)
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	pr := run()
	for _, n := range []int{0, 1, 19, 20, 21} {
		vals := make([]float64, n)
		for i := range vals {
			vals[i] = float64(n - i)
		}
		if got := aggregateSamples(vals, "p95"); got != math.Ceil(float64(n)*.95) {
			t.Fatalf("p95 n=%d got=%v", n, got)
		}
	}
	if len(pr.Findings) != 1 || pr.Findings[0].File != "foo_test.go" || pr.Findings[0].Line != 3 || pr.Metrics["fields"] != 1 || !pr.Runs[2].Skipped {
		t.Fatalf("scope=test: %+v", pr)
	}
	spec.Probes[0].Scope = "biz"
	pr = run()
	if len(pr.Findings) != 3 {
		t.Fatal(pr.Findings)
	}
	for _, f := range pr.Findings {
		if f.Line != 2 {
			t.Fatal(f)
		}
	}
	for _, cfg := range []string{`{"kind":"ir_query","field":"typo"}`, `{"kind":"dep_guard","forbid":[]}`, `{"kind":"ir_query","agg":"mx"}`} {
		if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(`{"probes":[`+cfg+`]}`), 0644); err != nil {
			t.Fatal(err)
		}
		if current, err := ScanWorkspace(dir); err == nil && ApplyWorkspaceSpec(current, false, "local") == nil {
			t.Error("accepted", cfg)
		}
	}
}

func TestSourceScopeAcrossWorkspaceAndHistory(t *testing.T) {
	t.Parallel()
	dir, git, write := newMetricRepo(t)
	write("src/prototypes/live.js", "export const live = true\n")
	write("docs/prototypes/mock.ts", "app.get('/mock', handler)\n")
	write("demo/main.go", "package demo\n")
	git("add", ".")
	git("commit", "-m", "first")
	write("src/lib/a.gen.ts", "app.get('/generated', handler)\n")
	git("add", ".")
	git("commit", "-m", "generate")
	st, err := store.Open(filepath.Join(dir, "scan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if first, err := ScanRepoHistory(st, dir, ScanOptions{}); err != nil || first.BlobsTotal != 3 {
		t.Fatalf("default scope: %+v err=%v", first, err)
	}
	write(DefaultSpecFile, `{"exclude":["demo/", "**/*.gen.ts"]}`)
	live, err := ScanWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	base, _, err := live.scanGitRef("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, scan := range []*WorkspaceScan{live, base} {
		if len(scan.Files) != 1 || scan.Files["src/prototypes/live.js"] == nil {
			t.Fatal(scan.Files)
		}
	}
	stats, err := ScanRepoHistory(st, dir, ScanOptions{})
	if err != nil || stats.SkippedNoDiff || stats.BlobsTotal != 1 || stats.BlobsCached != 1 {
		t.Fatalf("exclude changed at same HEAD: %+v err=%v", stats, err)
	}
	rows, err := st.GetCommits(stats.RepoID, 0)
	if err != nil || len(rows) != 2 || rows[0].Metrics.BizLOC != 1 || rows[1].Metrics.BizLOC != 1 || rows[1].BizNet != 0 {
		t.Fatalf("scope leaked into snapshot or churn: %+v err=%v", rows, err)
	}
	write(DefaultSpecFile, `{"exclude":["["]}`)
	if _, err := ScanWorkspace(dir); err == nil {
		t.Fatal("accepted invalid exclude")
	}
}

func TestItemThresholdAndJudgeBoundary(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"lower", "higher"} {
		sign := 1.
		if dir == "higher" {
			sign = -1
		}
		th := 30.
		spec := &RepoSpec{Metrics: []MetricSpec{{Key: "v", Ratchet: true, Direction: dir, Threshold: &th, RatchetBufferPct: 5}}}
		scan := func(v float64, items map[string]float64) *WorkspaceScan {
			return &WorkspaceScan{Spec: spec, CustomMetrics: map[string]float64{"v": v}, CustomItems: map[string]map[string]float64{"v": items}}
		}
		base := scan(100, map[string]float64{})
		r := BuildInitialRatchet(base)
		if EvaluateRatchet(scan(100, map[string]float64{"new": th + sign}), &r).Passed {
			t.Fatal("empty initial items lost threshold", dir)
		}
		base = scan(100, map[string]float64{"old": th + sign*10})
		r = BuildInitialRatchet(base)
		for _, d := range []float64{5, 5.01} {
			cur := scan(100+sign*d, map[string]float64{"old": (th + sign*10) * (1 + sign*d/100)})
			gate := EvaluateRatchet(cur, &r)
			judge := EvaluateJudge(base, cur, nil, JudgeOptions{}, "", nil)
			if gate.Passed != (d == 5) || (judge.Verdict == VerdictReject) == gate.Passed {
				t.Fatalf("%s d=%v gate=%+v judge=%+v", dir, d, gate, judge)
			}
		}
	}
}
