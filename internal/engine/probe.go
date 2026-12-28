package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

// ProbeOutput is the minimal JSON contract emitted by any custom probe on stdout.
type ProbeOutput struct {
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	Findings []lang.Finding     `json:"findings,omitempty"`
}

// ProbeRunSummary captures the execution metadata for a single probe.
type ProbeRunSummary struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	ElapsedMs    float64            `json:"elapsedMs"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
	FindingCount int                `json:"findingCount"`
	Error        string             `json:"error,omitempty"`
}

// ProbeRunResult aggregates all metrics and findings from configured probes.
type ProbeRunResult struct {
	Runs     []ProbeRunSummary  `json:"runs"`
	Metrics  map[string]float64 `json:"metrics"`
	Findings []lang.Finding     `json:"findings,omitempty"`
}

// RunProbes executes matching probes in rootDir (mode: "check", "scan", or "all").
func RunProbes(rootDir string, spec *RepoSpec, mode string) (*ProbeRunResult, error) {
	res := &ProbeRunResult{Metrics: map[string]float64{}}
	if spec == nil || len(spec.Probes) == 0 {
		return res, nil
	}
	for _, p := range spec.Probes {
		if mode != "" && mode != "all" && p.RunOn != "both" && p.RunOn != mode {
			continue
		}
		if strings.TrimSpace(p.Cmd) == "" {
			continue
		}
		t0 := time.Now()
		out, err := execSingleProbe(rootDir, p)
		elapsed := float64(time.Since(t0).Microseconds()) / 1000.0
		summary := ProbeRunSummary{
			ID:        p.ID,
			Name:      p.Name,
			ElapsedMs: elapsed,
		}
		if err != nil {
			summary.Error = err.Error()
			res.Runs = append(res.Runs, summary)
			return res, fmt.Errorf("探针 %s 执行失败：%w", p.ID, err)
		}
		summary.Metrics = out.Metrics
		summary.FindingCount = len(out.Findings)
		res.Runs = append(res.Runs, summary)
		for k, v := range out.Metrics {
			res.Metrics[k] = v
		}
		for _, f := range out.Findings {
			if f.Rule == "" {
				f.Rule = "probe/" + p.ID
			}
			if f.Severity == "" {
				f.Severity = lang.SeverityWarn
			}
			if f.Lang == "" {
				f.Lang = "custom"
			}
			res.Findings = append(res.Findings, f)
		}
	}
	return res, nil
}

func execSingleProbe(rootDir string, p ProbeSpec) (*ProbeOutput, error) {
	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", p.Cmd)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", p.Cmd)
	}
	cmd.Dir = rootDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 240 {
			msg = msg[:240]
		}
		if msg != "" {
			return nil, fmt.Errorf("%w (%s)", err, msg)
		}
		return nil, err
	}
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return &ProbeOutput{}, nil
	}
	var out ProbeOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		snippet := string(raw)
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		return nil, fmt.Errorf("输出不是合法 JSON（期望 {\"metrics\":{...},\"findings\":[...]}）：%w · stdout=%q", err, snippet)
	}
	return &out, nil
}

// ApplyWorkspaceSpec loads .catscoop.json, runs configured probes (when runProbes is true),
// merges probe findings into scan.Findings, and evaluates derived formulas into scan.CustomMetrics.
func ApplyWorkspaceSpec(scan *WorkspaceScan, runProbes bool) error {
	spec, hasSpec, err := LoadRepoSpec(scan.RootDir)
	if err != nil {
		return err
	}
	scan.Spec = spec
	scan.HasSpec = hasSpec
	if scan.CustomMetrics == nil {
		scan.CustomMetrics = map[string]float64{}
	}
	if runProbes && len(spec.Probes) > 0 {
		pr, err := RunProbes(scan.RootDir, spec, "check")
		if err != nil {
			return err
		}
		scan.ProbeRuns = pr.Runs
		for k, v := range pr.Metrics {
			scan.CustomMetrics[k] = v
		}
		if len(pr.Findings) > 0 {
			scan.Findings = append(scan.Findings, pr.Findings...)
			sortFindingsInPlace(scan.Findings)
			hard, warn, info := CountFindingsBySeverity(scan.Findings)
			scan.Metrics.HardFindings = hard
			scan.Metrics.WarnFindings = warn
			scan.Metrics.InfoFindings = info
		}
	}
	vars := BuiltinSnapshotMetricMap(scan.Metrics, scan.CustomMetrics)
	for k, v := range EvalDerivedMetrics(vars, spec.Metrics) {
		if _, exists := scan.CustomMetrics[k]; !exists {
			scan.CustomMetrics[k] = v
		}
	}
	return nil
}

func runScanHeadProbes(st *store.Store, repoID, absPath, headSHA string, headTS int64, findings *[]lang.Finding) {
	spec, _, err := LoadRepoSpec(absPath)
	if err != nil || spec == nil || len(spec.Probes) == 0 {
		return
	}
	pr, err := RunProbes(absPath, spec, "scan")
	if err != nil {
		return
	}
	if len(pr.Metrics) > 0 {
		_ = st.UpsertCustomMetrics(repoID, headSHA, headTS, pr.Metrics)
	}
	if len(pr.Findings) > 0 {
		*findings = append(*findings, pr.Findings...)
		sortFindingsInPlace(*findings)
	}
}

func sortFindingsInPlace(findings []lang.Finding) {
	sevRank := map[lang.Severity]int{lang.SeverityHard: 0, lang.SeverityWarn: 1, lang.SeverityInfo: 2}
	sort.Slice(findings, func(i, j int) bool {
		if sevRank[findings[i].Severity] != sevRank[findings[j].Severity] {
			return sevRank[findings[i].Severity] < sevRank[findings[j].Severity]
		}
		if findings[i].Rule != findings[j].Rule {
			return findings[i].Rule < findings[j].Rule
		}
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		return findings[i].Line < findings[j].Line
	})
}
