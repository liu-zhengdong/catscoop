package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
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
	Kind         string             `json:"kind,omitempty"`
	Stage        string             `json:"stage,omitempty"`
	Skipped      bool               `json:"skipped,omitempty"`
	SkipReason   string             `json:"skipReason,omitempty"`
	ElapsedMs    float64            `json:"elapsedMs"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
	FindingCount int                `json:"findingCount"`
	Error        string             `json:"error,omitempty"`
}

// ProbeRunResult aggregates all metrics and findings from configured probes.
type ProbeRunResult struct {
	Stage    string             `json:"stage,omitempty"`
	Runs     []ProbeRunSummary  `json:"runs"`
	Metrics  map[string]float64 `json:"metrics"`
	Findings []lang.Finding     `json:"findings,omitempty"`
}

// DetectStage determines whether we are running in local or ci mode.
func DetectStage(forceCI, forceLocal bool) string {
	if forceCI {
		return "ci"
	}
	if forceLocal {
		return "local"
	}
	if v := strings.TrimSpace(os.Getenv("CI")); v != "" && v != "0" && strings.ToLower(v) != "false" {
		return "ci"
	}
	return "local"
}

// RunProbes executes matching probes in rootDir (mode: "check"|"scan"|"all", stage: "local"|"ci"|"all").
func RunProbes(rootDir string, spec *RepoSpec, mode, stage string) (*ProbeRunResult, error) {
	if stage == "" {
		stage = DetectStage(false, false)
	}
	res := &ProbeRunResult{Stage: stage, Metrics: map[string]float64{}}
	if spec == nil || len(spec.Probes) == 0 {
		return res, nil
	}
	for _, p := range spec.Probes {
		if mode != "" && mode != "all" && p.RunOn != "both" && p.RunOn != mode {
			continue
		}
		summary := ProbeRunSummary{
			ID:    p.ID,
			Name:  p.Name,
			Kind:  p.Kind,
			Stage: p.Stage,
		}
		if stage != "all" && p.Stage != "both" && p.Stage != stage {
			summary.Skipped = true
			summary.SkipReason = fmt.Sprintf("stage=%s (current=%s)", p.Stage, stage)
			res.Runs = append(res.Runs, summary)
			continue
		}
		t0 := time.Now()
		out, skipped, skipReason, err := execSingleProbe(rootDir, p)
		summary.ElapsedMs = float64(time.Since(t0).Microseconds()) / 1000.0
		if err != nil {
			summary.Error = err.Error()
			res.Runs = append(res.Runs, summary)
			return res, fmt.Errorf("探针 %s 执行失败：%w", p.ID, err)
		}
		if skipped {
			summary.Skipped = true
			summary.SkipReason = skipReason
			res.Runs = append(res.Runs, summary)
			continue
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

func execSingleProbe(rootDir string, p ProbeSpec) (*ProbeOutput, bool, string, error) {
	switch p.Kind {
	case "glob_size":
		return execGlobSizeProbe(rootDir, p)
	case "file_count":
		return execFileCountProbe(rootDir, p)
	case "web_entry_gzip":
		return execWebEntryGzipProbe(rootDir, p)
	default:
		return execCmdProbe(rootDir, p)
	}
}

var htmlEntryAssetRe = regexp.MustCompile(`(?:src|href)=["'](\.?/assets/[^"']+)["']`)

// execWebEntryGzipProbe parses index.html entry JS/CSS assets and computes exact gzipped KB
// (ignoring lazy chunks), cross-platform in pure Go.
func execWebEntryGzipProbe(rootDir string, p ProbeSpec) (*ProbeOutput, bool, string, error) {
	htmlRel := "web/dist/index.html"
	if len(p.Paths) > 0 && strings.TrimSpace(p.Paths[0]) != "" {
		htmlRel = strings.TrimSpace(p.Paths[0])
	}
	htmlPath := filepath.Join(rootDir, filepath.FromSlash(htmlRel))
	rawHTML, err := os.ReadFile(htmlPath)
	if err != nil {
		if os.IsNotExist(err) && !p.MissingOK {
			return nil, true, "index.html not built yet", nil
		}
		return nil, false, "", err
	}
	distDir := filepath.Dir(htmlPath)
	matches := htmlEntryAssetRe.FindAllStringSubmatch(string(rawHTML), -1)
	seen := map[string]bool{}
	var jsGz, cssGz int
	for _, m := range matches {
		assetRel := strings.TrimLeft(m[1], "./")
		if seen[assetRel] {
			continue
		}
		seen[assetRel] = true
		raw, err := os.ReadFile(filepath.Join(distDir, filepath.FromSlash(assetRel)))
		if err != nil {
			return nil, false, "", fmt.Errorf("missing entry asset %s: %w", assetRel, err)
		}
		var gzBuf bytes.Buffer
		zw := gzip.NewWriter(&gzBuf)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		switch {
		case strings.HasSuffix(assetRel, ".js"):
			jsGz += gzBuf.Len()
		case strings.HasSuffix(assetRel, ".css"):
			cssGz += gzBuf.Len()
		}
	}
	metrics := map[string]float64{}
	jsKey := strings.TrimSpace(p.Metric)
	if jsKey == "" {
		jsKey = "entryJsGzipKB"
	}
	metrics[jsKey] = math.Round(float64(jsGz)/1024.0*10) / 10
	if cssKey := strings.TrimSpace(p.CSSMetric); cssKey != "" {
		metrics[cssKey] = math.Round(float64(cssGz)/1024.0*10) / 10
	}
	return &ProbeOutput{Metrics: metrics}, false, "", nil
}

func execGlobSizeProbe(rootDir string, p ProbeSpec) (*ProbeOutput, bool, string, error) {
	if strings.TrimSpace(p.Metric) == "" || len(p.Paths) == 0 {
		return nil, true, "missing metric or paths", nil
	}
	matches, totalBytes, err := matchGlobFiles(rootDir, p.Paths)
	if err != nil {
		return nil, false, "", err
	}
	if len(matches) == 0 && !p.MissingOK {
		return nil, true, "no matching files (skipping until built)", nil
	}
	val := float64(totalBytes)
	switch p.Unit {
	case "bytes":
		// keep raw bytes
	case "mb":
		val = math.Round(val/(1024*1024)*100) / 100
	default:
		val = math.Round(val/1024*10) / 10
	}
	return &ProbeOutput{Metrics: map[string]float64{p.Metric: val}}, false, "", nil
}

func execFileCountProbe(rootDir string, p ProbeSpec) (*ProbeOutput, bool, string, error) {
	if strings.TrimSpace(p.Metric) == "" || len(p.Paths) == 0 {
		return nil, true, "missing metric or paths", nil
	}
	matches, _, err := matchGlobFiles(rootDir, p.Paths)
	if err != nil {
		return nil, false, "", err
	}
	return &ProbeOutput{Metrics: map[string]float64{p.Metric: float64(len(matches))}}, false, "", nil
}

// matchGlobFiles resolves relative glob patterns (supporting both * and **).
func matchGlobFiles(rootDir string, patterns []string) ([]string, int64, error) {
	seen := map[string]int64{}
	var walkPatterns []string
	for _, raw := range patterns {
		pat := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./")
		if pat == "" {
			continue
		}
		if strings.Contains(pat, "**") {
			walkPatterns = append(walkPatterns, pat)
			continue
		}
		hits, err := filepath.Glob(filepath.Join(rootDir, filepath.FromSlash(pat)))
		if err != nil {
			return nil, 0, fmt.Errorf("invalid glob %q: %w", pat, err)
		}
		for _, h := range hits {
			info, err := os.Stat(h)
			if err != nil || info.IsDir() {
				continue
			}
			rel, err := filepath.Rel(rootDir, h)
			if err != nil {
				continue
			}
			seen[filepath.ToSlash(rel)] = info.Size()
		}
	}
	if len(walkPatterns) > 0 {
		_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(rootDir, p)
			if err != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			for _, pat := range walkPatterns {
				if matchDoublestar(pat, relSlash) {
					if info, err := d.Info(); err == nil {
						seen[relSlash] = info.Size()
					}
					break
				}
			}
			return nil
		})
	}
	var names []string
	var total int64
	for rel, sz := range seen {
		names = append(names, rel)
		total += sz
	}
	sort.Strings(names)
	return names, total, nil
}

func matchDoublestar(pattern, target string) bool {
	parts := strings.Split(pattern, "**")
	if len(parts) == 2 {
		prefix := strings.TrimSuffix(parts[0], "/")
		suffix := strings.TrimPrefix(parts[1], "/")
		if prefix != "" && target != prefix && !strings.HasPrefix(target, prefix+"/") {
			return false
		}
		rest := target
		if prefix != "" {
			rest = strings.TrimPrefix(target, prefix+"/")
		}
		if suffix == "" {
			return true
		}
		if ok, _ := path.Match(suffix, path.Base(rest)); ok && !strings.Contains(suffix, "/") {
			return true
		}
		if ok, _ := path.Match(suffix, rest); ok {
			return true
		}
		segs := strings.Split(rest, "/")
		for i := range segs {
			if ok, _ := path.Match(suffix, strings.Join(segs[i:], "/")); ok {
				return true
			}
		}
		return false
	}
	ok, _ := path.Match(pattern, target)
	return ok
}

func execCmdProbe(rootDir string, p ProbeSpec) (*ProbeOutput, bool, string, error) {
	cmdLine := strings.TrimSpace(p.Cmd)
	if runtime.GOOS == "windows" && strings.TrimSpace(p.CmdWin) != "" {
		cmdLine = strings.TrimSpace(p.CmdWin)
	}
	if cmdLine == "" {
		return nil, true, "empty command", nil
	}
	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", cmdLine)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cmdLine)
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
			return nil, false, "", fmt.Errorf("%w (%s)", err, msg)
		}
		return nil, false, "", err
	}
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return &ProbeOutput{}, false, "", nil
	}
	var out ProbeOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		snippet := string(raw)
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		return nil, false, "", fmt.Errorf("输出不是合法 JSON（期望 {\"metrics\":{...},\"findings\":[...]}）：%w · stdout=%q", err, snippet)
	}
	return &out, false, "", nil
}

// ApplyWorkspaceSpec loads .catscoop.json, runs configured probes (when runProbes is true),
// merges probe findings into scan.Findings, and evaluates derived formulas into scan.CustomMetrics.
func ApplyWorkspaceSpec(scan *WorkspaceScan, runProbes bool, stage string) error {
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
		pr, err := RunProbes(scan.RootDir, spec, "check", stage)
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
	pr, err := RunProbes(absPath, spec, "scan", DetectStage(false, false))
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
