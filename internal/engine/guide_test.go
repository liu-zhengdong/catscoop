package engine

import (
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestCheckHintsSilenceAndDeduplication(t *testing.T) {
	t.Parallel()

	// 1. Clean PASS with no actionable diff findings -> zero hints.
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
	if len(failRep.Hints) != maxGuidanceHints {
		t.Fatalf("expected %d capped hints, got %d: %+v", maxGuidanceHints, len(failRep.Hints), failRep.Hints)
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
	}, nil)
	if len(sameFam) != 1 || sameFam[0].Category != "size-bloat" || len(sameFam[0].Triggers) != 2 {
		t.Fatalf("expected 1 deduped size-bloat hint, got %+v", sameFam)
	}
}

func TestJudgeHintsPrecisionAndSilence(t *testing.T) {
	t.Parallel()

	base := &WorkspaceScan{
		Metrics: graph.SnapshotMetrics{BizLOC: 1000, TestCases: 10, NetCouplingEdges: 2, WarnFindings: 0},
	}

	// PROMOTE & NOOP produce zero hints.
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
	prompt := FormatTargetsPrompt(rep)
	for _, want := range []string{"# CatScoop 防腐化治理任务", "internal/state.go:1", "收拢状态源", "先减法再拆分", "catscoop judge --against main"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}

	// Filter to warn -> keeps only warn-ast & refreshes hints to state-sprawl only.
	if err := FilterTargetsBySeverity(&rep, nil, "warn"); err != nil {
		t.Fatal(err)
	}
	if rep.Total != 1 || len(rep.Hints) != 1 || rep.Hints[0].Category != "state-sprawl" {
		t.Fatalf("unexpected warn-filtered report: %+v", rep)
	}

	// Filter to hard -> empty targets & empty prompt.
	if err := FilterTargetsBySeverity(&rep, nil, "hard"); err != nil {
		t.Fatal(err)
	}
	if rep.Total != 0 || len(rep.Hints) != 0 || FormatTargetsPrompt(rep) != "" {
		t.Fatalf("expected empty hard-filtered report & prompt, got %+v", rep)
	}

	if err := FilterTargetsBySeverity(&rep, nil, "bogus"); err == nil {
		t.Fatalf("expected error on invalid min-severity")
	}
}
