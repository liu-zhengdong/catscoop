package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestCheckHintsSilenceAndDeduplication(t *testing.T) {
	t.Parallel()

	// 1. Clean PASS with no actionable diff findings & no custom guides -> zero hints.
	cleanScan := &WorkspaceScan{
		RootDir: ".",
		Metrics: graph.SnapshotMetrics{BizFiles: 5, BizLOC: 500},
		Findings: []lang.Finding{
			{Rule: "ts/explicit-any-cluster", Severity: lang.SeverityInfo, File: "a.ts", Line: 1},
		},
	}
	passRep := BuildCheckReport(cleanScan, GateResult{Passed: true}, "local", "origin/main", []string{"a.ts"})
	if len(passRep.Hints) != 0 {
		t.Fatalf("expected 0 hints on clean pass, got %+v", passRep.Hints)
	}
	txt, err := FormatCheckReport(passRep, "text")
	if err != nil || strings.Contains(txt, "HINT") {
		t.Fatalf("unexpected HINT in clean pass text:\n%s", txt)
	}

	// 2. Multiple violations across families -> deduplicated & capped at 3, custom guide prioritized.
	spec := &RepoSpec{
		Metrics: []MetricSpec{
			{Key: "webBundleKB", Name: "JS 包体", Short: "JS 包体", Guide: "优先剔除重依赖与死代码，避免手写分包补丁。"},
		},
		Probes: []ProbeSpec{
			{ID: "core-guard", Kind: "dep_guard", Rule: "arch/core-no-upper", Guide: "把共用类型下沉到 internal/lang，不要从底座反向引入上层。"},
		},
	}
	failScan := &WorkspaceScan{
		RootDir: ".",
		Spec:    spec,
		Findings: []lang.Finding{
			{Rule: "arch/core-no-upper", Severity: lang.SeverityHard, File: "internal/lang/x.go", Line: 3},
			{Rule: "go/dual-state-fallback", Severity: lang.SeverityWarn, File: "internal/engine/s.go", Line: 1},
		},
	}
	gate := GateResult{
		Passed: false,
		Violations: []GateViolation{
			{Rule: "legacy-file-growth", Target: "a.go", Message: "grown"},
			{Rule: "new-long-func", Target: "a.go:10", Message: "long"},
			{Rule: "custom-metric:webBundleKB", Target: "webBundleKB", Message: "oversize"},
			{Rule: "dup-lines", Target: "dup", Message: "dup"},
		},
	}
	failRep := BuildCheckReport(failScan, gate, "local", "origin/main", []string{"internal/lang/x.go", "internal/engine/s.go"})
	if len(failRep.Hints) != maxBuiltinHints {
		t.Fatalf("expected %d capped hints, got %d: %+v", maxBuiltinHints, len(failRep.Hints), failRep.Hints)
	}
	if !strings.HasPrefix(failRep.Hints[0].Category, "custom:") || !strings.HasPrefix(failRep.Hints[1].Category, "custom:") {
		t.Fatalf("expected custom repo guides first, got %+v", failRep.Hints)
	}
	failTxt, _ := FormatCheckReport(failRep, "text")
	failMd, _ := FormatCheckReport(failRep, "markdown")
	if !strings.Contains(failTxt, "HINT [JS 包体]") || !strings.Contains(failMd, "### 减法与重构引导") {
		t.Fatalf("missing guidance in formatted outputs:\nTEXT:\n%s\nMD:\n%s", failTxt, failMd)
	}

	// 3. Same-family violations collapse into a single hint with sorted triggers.
	sameFam := BuildCheckHints(nil, GateResult{
		Passed: false,
		Violations: []GateViolation{
			{Rule: "new-long-func"},
			{Rule: "legacy-file-growth"},
		},
	}, nil, nil)
	if len(sameFam) != 1 || sameFam[0].Category != "size-bloat" || len(sameFam[0].Triggers) != 2 {
		t.Fatalf("expected 1 deduped size-bloat hint, got %+v", sameFam)
	}
}

func TestJudgeHintsPrecisionAndSilence(t *testing.T) {
	t.Parallel()

	base := &WorkspaceScan{
		Metrics: graph.SnapshotMetrics{BizLOC: 1000, TestCases: 10, NetCouplingEdges: 2, WarnFindings: 0},
	}

	// PROMOTE & NOOP produce zero hints when no custom path/when guide applies.
	curProm := &WorkspaceScan{
		Metrics: graph.SnapshotMetrics{BizLOC: 920, TestCases: 10, NetCouplingEdges: 2, WarnFindings: 0},
	}
	if rep := EvaluateJudge(base, curProm, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil); len(rep.Hints) != 0 {
		t.Fatalf("expected no hints on PROMOTE, got %+v", rep.Hints)
	}
	if rep := EvaluateJudge(base, base, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil); len(rep.Hints) != 0 {
		t.Fatalf("expected no hints on NOOP, got %+v", rep.Hints)
	}

	// REJECT due to added dual-state-fallback finding + dropped test -> state-sprawl & test-guard.
	curBad := &WorkspaceScan{
		Metrics: graph.SnapshotMetrics{BizLOC: 950, TestCases: 9, NetCouplingEdges: 2, WarnFindings: 1},
		Findings: []lang.Finding{
			{Rule: "go/dual-state-fallback", Severity: lang.SeverityWarn, File: "internal/x.go", Line: 1},
		},
	}
	rep := EvaluateJudge(base, curBad, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil)
	if rep.Verdict != VerdictReject || len(rep.Hints) != 2 {
		t.Fatalf("expected REJECT with 2 targeted hints, got %+v", rep)
	}
	if rep.Hints[0].Category != "state-sprawl" || rep.Hints[1].Category != "test-guard" {
		t.Fatalf("unexpected judge hint categories: %+v", rep.Hints)
	}
	txt, _ := FormatJudgeReport(&rep, "text")
	md, _ := FormatJudgeReport(&rep, "markdown")
	if !strings.Contains(txt, "HINT [收拢状态源]") || !strings.Contains(md, "### 减法与重构引导") {
		t.Fatalf("missing judge hints in output:\n%s\n%s", txt, md)
	}
}

func TestTargetsSeverityFilterAndPrompt(t *testing.T) {
	t.Parallel()

	scan := &WorkspaceScan{
		RootDir: "/tmp/demo",
		Findings: []lang.Finding{
			{Rule: "go/dual-state-fallback", Severity: lang.SeverityWarn, Lang: "go", File: "internal/state.go", Line: 1, Detail: "dual state"},
		},
		Hotspots: []HotspotItem{
			{Kind: "state-sprawl", Lang: "go", Path: "internal/mod/a.go", Line: 1, Symbol: "internal/mod", Metric: "状态面 5", Score: 120},
			{Kind: "func", Lang: "go", Path: "internal/big.go", Line: 20, Symbol: "Run()", Metric: "210 行", Score: 260},
		},
	}
	rep := CollectTargets(scan, nil, "local", 10)
	if len(rep.Targets) != 3 || rep.Targets[1].Kind != "state-sprawl" {
		t.Fatalf("expected state-sprawl kind preserved, got %+v", rep.Targets)
	}
	prompt := FormatTargetsPrompt(rep, nil)
	for _, want := range []string{"# CatScoop 防腐化治理任务", "internal/state.go:1", "收拢状态源", "先减法再拆分", "catscoop judge --against main"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}

	if err := FilterTargetsBySeverity(&rep, nil, "warn"); err != nil {
		t.Fatal(err)
	}
	if rep.Total != 1 || len(rep.Hints) != 1 || rep.Hints[0].Category != "state-sprawl" {
		t.Fatalf("unexpected warn-filtered report: %+v", rep)
	}

	if err := FilterTargetsBySeverity(&rep, nil, "hard"); err != nil {
		t.Fatal(err)
	}
	if rep.Total != 0 || len(rep.Hints) != 0 || FormatTargetsPrompt(rep, nil) != "" {
		t.Fatalf("expected empty hard-filtered report & prompt, got %+v", rep)
	}

	if err := FilterTargetsBySeverity(&rep, nil, "bogus"); err == nil {
		t.Fatalf("expected error on invalid min-severity")
	}
}

func TestDeclarativeGuidesOverridesConditionsAndPromptTemplates(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeF := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeF(".catscoop/guides/repo-rules.md", "- 禁止改动 legacy 兼容目录\n- 测试优先复用 internal/testkit")
	writeF(".catscoop/guides/custom-tpl.md", "ROOT={{root}}\nTARGETS:\n{{targets}}\nHINTS:\n{{hints}}\nRULES:\n{{rules}}")
	writeF(".catscoop/guides/desktop.json", `{
  "title": "桌面真机护栏",
  "on": ["check", "judge", "targets"],
  "paths": ["desktop/**"],
  "hint": "改动涉及桌面宿主，须真机局域网实测。"
}`)
	writeF(".catscoop.json", `{
  "version": 1,
  "metrics": [
    {"key": "branchDensity", "name": "分支密度", "direction": "lower", "expr": "branches / max(bizLoc / 100, 1)"}
  ],
  "guides": [
    {"id": "size-bloat", "title": "本仓减法铁律", "hint": "先删旧代码再用表驱动合并，禁机械拆文件。"},
    {"id": "dup-rework", "disabled": true},
    {"id": "density-watch", "title": "密度预警", "on": ["check"], "when": "branchDensity > 15 && bizLoc >= 500", "hint": "控制流偏密，优先收敛条件分支。"},
    {"id": "sql-match", "title": "SQL 批量化", "match": ["go/loop-*"], "hint": "改用 IN 批量查询。"},
    {"id": "repo-rules", "on": ["prompt"], "hintFile": ".catscoop/guides/repo-rules.md"}
  ]
}`)

	spec, found, err := LoadRepoSpec(dir)
	if err != nil || !found {
		t.Fatalf("LoadRepoSpec failed: found=%v err=%v", found, err)
	}

	// 1. PASS check still fires user-declared path + when guards, while built-ins stay silent.
	scan := &WorkspaceScan{
		RootDir:       dir,
		Spec:          spec,
		Metrics:       graph.SnapshotMetrics{BizLOC: 1000, Branches: 160},
		CustomMetrics: map[string]float64{"branchDensity": 16.0},
	}
	passRep := BuildCheckReport(scan, GateResult{Passed: true}, "local", "origin/main", []string{"desktop/app.go"})
	if len(passRep.Hints) != 2 {
		t.Fatalf("expected 2 custom path+when hints on PASS, got %+v", passRep.Hints)
	}

	// 2. Built-in override (size-bloat), built-in disable (dup-rework), and glob match (go/loop-*).
	failRep := BuildCheckReport(scan, GateResult{
		Passed: false,
		Violations: []GateViolation{
			{Rule: "legacy-file-growth", Target: "a.go"},
			{Rule: "dup-lines", Target: "dup"},
			{Rule: "go/loop-sql-query", Target: "db.go:10"},
		},
	}, "local", "", nil)
	cats := map[string]string{}
	for _, h := range failRep.Hints {
		cats[h.Category] = h.Title + ":" + h.Hint
	}
	if _, suppressed := cats["dup-rework"]; suppressed {
		t.Fatalf("expected dup-rework to be disabled, got %+v", failRep.Hints)
	}
	if !strings.Contains(cats["size-bloat"], "本仓减法铁律") {
		t.Fatalf("expected size-bloat override, got %+v", failRep.Hints)
	}
	if !strings.Contains(cats["guide:sql-match"], "IN 批量查询") {
		t.Fatalf("expected go/loop-* match guide, got %+v", failRep.Hints)
	}

	// 3. Prompt custom rules appended automatically via on:["prompt"] + hintFile.
	scan.Findings = []lang.Finding{
		{Rule: "go/loop-sql-query", Severity: lang.SeverityHard, Lang: "go", File: "desktop/db.go", Line: 8, Detail: "N+1"},
	}
	tRep := CollectTargets(scan, nil, "local", 5)
	p := FormatTargetsPrompt(tRep, spec)
	for _, want := range []string{"## 项目自定义约束", "internal/testkit", "桌面真机护栏"} {
		if !strings.Contains(p, want) {
			t.Fatalf("default prompt missing %q:\n%s", want, p)
		}
	}

	// 4. Full prompt template override via id:"targets-prompt" + hintFile.
	spec.Guides = append(spec.Guides, GuideSpec{
		ID:           targetsPromptGuide,
		HintFile:     ".catscoop/guides/custom-tpl.md",
		ResolvedHint: "ROOT={{root}}\nTARGETS:\n{{targets}}\nHINTS:\n{{hints}}\nRULES:\n{{rules}}",
	})
	customPrompt := FormatTargetsPrompt(tRep, spec)
	for _, want := range []string{"ROOT=" + dir, "TARGETS:\n1.", "HINTS:\n-", "RULES:\n- 禁止改动"} {
		if !strings.Contains(customPrompt, want) {
			t.Fatalf("custom template prompt missing %q:\n%s", want, customPrompt)
		}
	}

	// 5. Path traversal in hintFile must fail fast.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, DefaultSpecFile), []byte(`{"guides":[{"id":"esc","hintFile":"../secret.md"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadRepoSpec(badDir); err == nil {
		t.Fatalf("expected path traversal hintFile to fail")
	}
}

func TestVerifyGuidesAndConditionEval(t *testing.T) {
	t.Parallel()

	// Condition evaluator table tests
	vars := map[string]float64{"branchDensity": 16.0, "bizLoc": 1000, "testCases": 5}
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"branchDensity > 15.5", true},
		{"branchDensity <= 16 && bizLoc == 1000", true},
		{"testCases / max(bizLoc / 1000, 0.1) < 6", true},
		{"branchDensity < 15", false},
		{"bizLoc != 1000", false},
	} {
		got, err := EvalCondition(tc.expr, vars)
		if err != nil || got != tc.want {
			t.Fatalf("EvalCondition(%q) = (%v, %v), want %v", tc.expr, got, err, tc.want)
		}
	}

	// probe verify catches unknown metrics, window functions in when, and dead conditionless guides.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main(){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(`{
  "version": 1,
  "guides": [
    {"id": "dead-guide", "hint": "never triggered"},
    {"id": "bad-var", "when": "ghostMetric > 1", "hint": "x"},
    {"id": "bad-win", "when": "delta(bizLoc, 5) > 10", "hint": "y"}
  ]
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	vrep, err := VerifyRepoSpec(dir, VerifyOptions{Runs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if vrep.Passed || vrep.ErrorCount < 2 || vrep.WarnCount < 1 {
		t.Fatalf("expected verify to flag guide errors and warning, got %+v", vrep)
	}
	sc, err := BuildRepoSchema(dir)
	if err != nil || len(sc.GuideCategories) < 7 || sc.Configured.GuidesCount != 3 {
		t.Fatalf("unexpected schema guide metadata: err=%v cats=%d count=%d", err, len(sc.GuideCategories), sc.Configured.GuidesCount)
	}
}
