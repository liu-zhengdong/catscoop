package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestEvaluateJudgeVerdictsAndAntiGaming(t *testing.T) {
	t.Parallel()
	spec := &RepoSpec{
		Metrics: []MetricSpec{
			{Key: "bundleKB", Name: "包体", Direction: "lower", Ratchet: true},
		},
	}
	base := &WorkspaceScan{
		Spec: spec,
		Metrics: graph.SnapshotMetrics{
			BizLOC: 1000, WeightedFileLOC: 500, LongFuncs: 2, NetCouplingEdges: 3,
			DupLines: 20, TestCases: 10, HardFindings: 0, WarnFindings: 1,
		},
		CustomMetrics: map[string]float64{"bundleKB": 310},
	}

	// 1. Clean slim-down -> PROMOTE
	curGood := &WorkspaceScan{
		Spec: spec,
		Metrics: graph.SnapshotMetrics{
			BizLOC: 960, WeightedFileLOC: 440, LongFuncs: 1, NetCouplingEdges: 3,
			DupLines: 20, TestCases: 10, HardFindings: 0, WarnFindings: 1,
		},
		CustomMetrics: map[string]float64{"bundleKB": 295},
	}
	rep := EvaluateJudge(base, curGood, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil)
	if rep.Verdict != VerdictPromote || len(rep.Improvements) < 3 {
		t.Fatalf("expected PROMOTE, got %+v", rep)
	}

	// 2. Gaming by deleting unit tests -> REJECT even though LOC shrunk
	curDropTest := &WorkspaceScan{
		Spec: spec,
		Metrics: graph.SnapshotMetrics{
			BizLOC: 900, WeightedFileLOC: 420, LongFuncs: 1, NetCouplingEdges: 3,
			DupLines: 20, TestCases: 9, HardFindings: 0, WarnFindings: 1,
		},
		CustomMetrics: map[string]float64{"bundleKB": 310},
	}
	rep = EvaluateJudge(base, curDropTest, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil)
	if rep.Verdict != VerdictReject || len(rep.Regressions) == 0 {
		t.Fatalf("expected REJECT on test drop, got %+v", rep)
	}

	// 3. Split file but blew up coupling & custom ratchet -> REJECT
	curTradeoff := &WorkspaceScan{
		Spec: spec,
		Metrics: graph.SnapshotMetrics{
			BizLOC: 1000, WeightedFileLOC: 400, LongFuncs: 1, NetCouplingEdges: 5,
			DupLines: 20, TestCases: 10, HardFindings: 0, WarnFindings: 1,
		},
		CustomMetrics: map[string]float64{"bundleKB": 320},
	}
	rep = EvaluateJudge(base, curTradeoff, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil)
	if rep.Verdict != VerdictReject || len(rep.Regressions) != 2 {
		t.Fatalf("expected REJECT with 2 regressions (coupling + bundleKB), got %+v", rep)
	}

	// 4. Tiny cosmetic churn -> NOOP
	curNoop := &WorkspaceScan{
		Spec: spec,
		Metrics: graph.SnapshotMetrics{
			BizLOC: 998, WeightedFileLOC: 499, LongFuncs: 2, NetCouplingEdges: 3,
			DupLines: 20, TestCases: 10, HardFindings: 0, WarnFindings: 1,
		},
		CustomMetrics: map[string]float64{"bundleKB": 310},
	}
	rep = EvaluateJudge(base, curNoop, nil, JudgeOptions{BaseRef: "main"}, "abc1234", nil)
	if rep.Verdict != VerdictNoop {
		t.Fatalf("expected NOOP, got %+v", rep)
	}
}

func TestJudgeWorkspaceEndToEndGitMemoryScan(t *testing.T) {
	t.Parallel()
	dir, runGitCmd, writeF := newMetricRepo(t)
	writeF("app.go", "package demo\nimport \"regexp\"\nfunc Run(xs []string) {\n\tfor _, x := range xs {\n\t\t_ = regexp.MustCompile(x)\n\t}\n}\n")
	writeF("app_test.go", "package demo\nimport \"testing\"\nfunc TestRun(t *testing.T) { t.Parallel() }\n")
	runGitCmd("add", ".")
	runGitCmd("commit", "-m", "feat: baseline with loop regex")

	// Unchanged working tree vs HEAD -> NOOP
	repNoop, err := JudgeWorkspace(dir, JudgeOptions{BaseRef: "HEAD", Stage: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if repNoop.Verdict != VerdictNoop {
		t.Fatalf("expected NOOP on clean tree, got %+v", repNoop)
	}

	// Fix the loop-regexp-compile hard finding in dirty workspace -> PROMOTE
	writeF("app.go", "package demo\nimport \"regexp\"\nvar re = regexp.MustCompile(\"^a$\")\nfunc Run(xs []string) {\n\tfor _, x := range xs {\n\t\t_ = re.MatchString(x)\n\t}\n}\n")
	repProm, err := JudgeWorkspace(dir, JudgeOptions{BaseRef: "HEAD", Stage: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if repProm.Verdict != VerdictPromote {
		t.Fatalf("expected PROMOTE after fixing hard AST finding, got %+v", repProm)
	}
	md, err := FormatJudgeReport(repProm, "markdown")
	if err != nil || !strings.Contains(md, "PROMOTE") {
		t.Fatalf("unexpected markdown judge report: %v\n%s", err, md)
	}

	// Now delete the unit test -> REJECT even though hard finding was fixed
	writeF("app_test.go", "package demo\n")
	repRej, err := JudgeWorkspace(dir, JudgeOptions{BaseRef: "HEAD", Stage: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if repRej.Verdict != VerdictReject {
		t.Fatalf("expected REJECT after dropping test, got %+v", repRej)
	}
}

func TestCollectTargetsPriorityOrdering(t *testing.T) {
	t.Parallel()
	scan := &WorkspaceScan{
		RootDir: ".",
		Files: map[string]*lang.FileIR{
			"internal/big.go": {Path: "internal/big.go", Lang: "go", LOC: 845},
		},
		Findings: []lang.Finding{
			{Rule: "go/loop-sql-query", Severity: lang.SeverityHard, Lang: "go", File: "internal/db.go", Line: 22, Detail: "N+1"},
			{Rule: "go/loop-string-concat", Severity: lang.SeverityWarn, Lang: "go", File: "internal/fmt.go", Line: 9, Detail: "concat"},
		},
		OuterTopology: graph.OuterTopology{
			Cycles: [][]string{{"internal/a", "internal/b"}},
		},
		Hotspots: []HotspotItem{
			{Kind: "func", Lang: "go", Path: "internal/x.go", Line: 5, Symbol: "Huge()", Metric: "210 行 · 30 分支", Score: 330},
		},
	}
	r := &Ratchet{
		Limits: RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50},
		Files:  map[string]int{"internal/big.go": 800},
	}
	rep := CollectTargets(scan, r, "local", 10)
	if len(rep.Targets) < 5 {
		t.Fatalf("expected >=5 targets, got %+v", rep.Targets)
	}
	wantKinds := []string{"hard-ast", "cycle-module", "ratchet-tight", "warn-ast", "hotspot"}
	for i, wk := range wantKinds {
		if rep.Targets[i].Kind != wk {
			t.Fatalf("target[%d].Kind = %q, want %q (all=%+v)", i, rep.Targets[i].Kind, wk, rep.Targets)
		}
	}
}

func TestCollectTargetsBalancesNoisyWarnRule(t *testing.T) {
	t.Parallel()
	var findings []lang.Finding
	for i := 1; i <= 20; i++ {
		findings = append(findings, lang.Finding{
			Rule: "python/empty-except", Severity: lang.SeverityWarn, Lang: "python",
			File: "src/a.py", Line: i, Detail: "empty",
		})
	}
	findings = append(findings, lang.Finding{
		Rule: "python/wide-class", Severity: lang.SeverityWarn, Lang: "python",
		File: "src/b.py", Line: 10, Detail: "wide",
	})
	scan := &WorkspaceScan{
		RootDir:  ".",
		Findings: findings,
		Duplicates: []graph.DupPair{
			{FileA: "src/c.py", FileB: "src/d.py", DupLines: 80, ShortFilePct: 40, SampleLineA: 1, SampleLineB: 1},
		},
		Hotspots: []HotspotItem{
			{Kind: "func", Lang: "python", Path: "src/e.py", Line: 20, Symbol: "Big()", Metric: "700 行 · 150 分支", Score: 1300},
		},
	}
	rep := CollectTargets(scan, nil, "local", 10)
	hasRule := map[string]bool{}
	hasKind := map[string]bool{}
	for _, item := range rep.Targets {
		hasKind[item.Kind] = true
		if item.Rule != "" {
			hasRule[item.Rule] = true
		}
	}
	if !hasRule["python/wide-class"] || !hasKind["duplicate"] || !hasKind["hotspot"] {
		t.Fatalf("noisy warn rule starved other targets: %+v", rep.Targets)
	}
}

func newMetricRepo(t *testing.T) (string, func(...string), func(string, string)) {
	t.Helper()
	dir := t.TempDir()
	runGitCmd := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=t@example.com",
		)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	writeF := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runGitCmd("init", "-b", "main")
	return dir, runGitCmd, writeF
}
