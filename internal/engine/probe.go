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

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

// ProbeOutput is the minimal JSON contract emitted by any custom probe on stdout.
type ProbeOutput struct {
	Metrics  map[string]float64            `json:"metrics,omitempty"`
	Items    map[string]map[string]float64 `json:"items,omitempty"`
	Findings []lang.Finding                `json:"findings,omitempty"`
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
	Samples      int                `json:"samples,omitempty"`
	SpreadPct    float64            `json:"spreadPct,omitempty"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
	ItemCount    int                `json:"itemCount,omitempty"`
	FindingCount int                `json:"findingCount"`
	Error        string             `json:"error,omitempty"`
}

// ProbeRunResult aggregates all metrics, per-entity items, and findings from configured probes.
type ProbeRunResult struct {
	Stage    string                        `json:"stage,omitempty"`
	Runs     []ProbeRunSummary             `json:"runs"`
	Metrics  map[string]float64            `json:"metrics"`
	Items    map[string]map[string]float64 `json:"items,omitempty"`
	Findings []lang.Finding                `json:"findings,omitempty"`
}

type irProbeStdinPayload struct {
	RootDir  string                `json:"rootDir"`
	Metrics  graph.SnapshotMetrics `json:"metrics"`
	Topology graph.OuterTopology   `json:"topology"`
	Files    []*lang.FileIR        `json:"files"`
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
	return runProbesInternal(rootDir, spec, mode, stage, nil, true)
}

func runProbesInternal(rootDir string, spec *RepoSpec, mode, stage string, scan *WorkspaceScan, includeIR bool) (*ProbeRunResult, error) {
	if stage == "" {
		stage = DetectStage(false, false)
	}
	res := &ProbeRunResult{
		Stage:   stage,
		Metrics: map[string]float64{},
		Items:   map[string]map[string]float64{},
	}
	if spec == nil || len(spec.Probes) == 0 {
		return res, nil
	}

	var cachedIRJSON []byte
	var cachedEdgesBiz, cachedEdgesAll []graph.FileImportEdge
	hasBizEdges, hasAllEdges := false, false
	ensureScan := func() (*WorkspaceScan, error) {
		if scan != nil {
			return scan, nil
		}
		var err error
		scan, err = ScanWorkspace(rootDir)
		return scan, err
	}
	getIRStdin := func() ([]byte, error) {
		if len(cachedIRJSON) > 0 {
			return cachedIRJSON, nil
		}
		sc, err := ensureScan()
		if err != nil {
			return nil, err
		}
		files := make([]*lang.FileIR, 0, len(sc.Files))
		for _, ir := range sc.Files {
			if ir != nil {
				files = append(files, ir)
			}
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		b, err := json.Marshal(irProbeStdinPayload{
			RootDir:  sc.RootDir,
			Metrics:  sc.Metrics,
			Topology: sc.OuterTopology,
			Files:    files,
		})
		if err != nil {
			return nil, err
		}
		cachedIRJSON = b
		return cachedIRJSON, nil
	}
	getEdges := func(includeTests bool) ([]graph.FileImportEdge, error) {
		sc, err := ensureScan()
		if err != nil {
			return nil, err
		}
		if includeTests {
			if !hasAllEdges {
				cachedEdgesAll = graph.CollectFileImportEdges(sc.Files, true)
				hasAllEdges = true
			}
			return cachedEdgesAll, nil
		}
		if !hasBizEdges {
			cachedEdgesBiz = graph.CollectFileImportEdges(sc.Files, false)
			hasBizEdges = true
		}
		return cachedEdgesBiz, nil
	}

	for _, p := range spec.Probes {
		if !includeIR && IsIRProbeKind(p.Kind) {
			continue
		}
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
		var out *ProbeOutput
		var skipped bool
		var skipReason string
		var samples int
		var spreadPct float64
		var err error

		switch p.Kind {
		case "ir_query":
			sc, scErr := ensureScan()
			if scErr != nil {
				err = scErr
			} else {
				out, err = evalIRQueryProbe(sc.Files, sc.OuterTopology, p)
			}
		case "dep_guard":
			edges, eErr := getEdges(p.Scope != "biz")
			if eErr != nil {
				err = eErr
			} else {
				out = evalDepGuardProbe(edges, p)
			}
		case "glob_size":
			out, skipped, skipReason, err = execGlobSizeProbe(rootDir, p)
		case "file_count":
			out, skipped, skipReason, err = execFileCountProbe(rootDir, p)
		case "web_entry_gzip":
			out, skipped, skipReason, err = execWebEntryGzipProbe(rootDir, p)
		default:
			var stdinData []byte
			if p.Input == "ir" {
				stdinData, err = getIRStdin()
			}
			if err == nil {
				out, skipped, skipReason, samples, spreadPct, err = execCmdProbeRepeated(rootDir, p, stdinData)
			}
		}

		summary.ElapsedMs = float64(time.Since(t0).Microseconds()) / 1000.0
		summary.Samples = samples
		summary.SpreadPct = spreadPct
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
		mergeProbeOutput(res, p, out)
		summary.Metrics = out.Metrics
		summary.FindingCount = len(out.Findings)
		for _, m := range out.Items {
			summary.ItemCount += len(m)
		}
		res.Runs = append(res.Runs, summary)
	}
	return res, nil
}

func mergeProbeOutput(res *ProbeRunResult, p ProbeSpec, out *ProbeOutput) {
	if out == nil {
		return
	}
	if res.Metrics == nil {
		res.Metrics = map[string]float64{}
	}
	if res.Items == nil {
		res.Items = map[string]map[string]float64{}
	}
	for k, v := range out.Metrics {
		res.Metrics[k] = v
	}
	for mk, entMap := range out.Items {
		if entMap == nil {
			continue
		}
		dst := res.Items[mk]
		if dst == nil {
			dst = make(map[string]float64, len(entMap))
			res.Items[mk] = dst
		}
		var maxV float64
		first := true
		for ek, ev := range entMap {
			dst[ek] = ev
			if first || ev > maxV {
				maxV = ev
				first = false
			}
		}
		// Ensure an items-only probe still produces a scalar series point for charts & summary.
		if _, hasScalar := res.Metrics[mk]; !hasScalar {
			val := 0.0
			if !first {
				val = math.Round(maxV*1000) / 1000
			}
			res.Metrics[mk] = val
			if out.Metrics == nil {
				out.Metrics = map[string]float64{}
			}
			out.Metrics[mk] = val
		}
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
	if !strings.Contains(pattern, "**") {
		ok, _ := path.Match(pattern, target)
		return ok
	}
	patSegs := strings.Split(pattern, "/")
	tgtSegs := strings.Split(target, "/")
	return matchSegs(patSegs, tgtSegs)
}

func matchSegs(pat, tgt []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			// Collapse consecutive "**" segments to keep matching linear.
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(tgt); i++ {
				if matchSegs(pat[1:], tgt[i:]) {
					return true
				}
			}
			return false
		}
		if len(tgt) == 0 {
			return false
		}
		if strings.Contains(pat[0], "**") {
			// Inline "**" inside a single segment (e.g. "a**b") behaves like wildcard across remaining path.
			rest := strings.Join(tgt, "/")
			pRest := strings.Join(pat, "/")
			parts := strings.Split(pRest, "**")
			pos := 0
			for i, seg := range parts {
				if seg == "" {
					continue
				}
				idx := strings.Index(rest[pos:], seg)
				if idx < 0 || (i == 0 && idx != 0) {
					return false
				}
				pos += idx + len(seg)
			}
			return parts[len(parts)-1] == "" || strings.HasSuffix(rest, parts[len(parts)-1])
		}
		ok, _ := path.Match(pat[0], tgt[0])
		if !ok {
			return false
		}
		pat = pat[1:]
		tgt = tgt[1:]
	}
	return len(tgt) == 0
}

func execCmdProbeRepeated(rootDir string, p ProbeSpec, stdinData []byte) (*ProbeOutput, bool, string, int, float64, error) {
	repeat := p.Repeat
	if repeat <= 1 {
		out, skipped, reason, err := execCmdProbe(rootDir, p, stdinData)
		return out, skipped, reason, 1, 0, err
	}
	metricSamples := map[string][]float64{}
	itemSamples := map[string]map[string][]float64{}
	var lastFindings []lang.Finding

	for i := 0; i < repeat; i++ {
		out, skipped, reason, err := execCmdProbe(rootDir, p, stdinData)
		if err != nil {
			return nil, false, "", i + 1, 0, err
		}
		if skipped {
			return nil, true, reason, i + 1, 0, nil
		}
		for k, v := range out.Metrics {
			metricSamples[k] = append(metricSamples[k], v)
		}
		for mk, em := range out.Items {
			if itemSamples[mk] == nil {
				itemSamples[mk] = map[string][]float64{}
			}
			for ek, ev := range em {
				itemSamples[mk][ek] = append(itemSamples[mk][ek], ev)
			}
		}
		lastFindings = out.Findings
	}

	agg := &ProbeOutput{
		Metrics:  make(map[string]float64, len(metricSamples)),
		Findings: lastFindings,
	}
	maxSpread := 0.0
	for k, vals := range metricSamples {
		med := medianFloat(vals)
		agg.Metrics[k] = math.Round(med*1000) / 1000
		if sp := sampleSpreadPct(vals, med); sp > maxSpread {
			maxSpread = sp
		}
	}
	if len(itemSamples) > 0 {
		agg.Items = make(map[string]map[string]float64, len(itemSamples))
		for mk, em := range itemSamples {
			agg.Items[mk] = make(map[string]float64, len(em))
			for ek, vals := range em {
				med := medianFloat(vals)
				agg.Items[mk][ek] = math.Round(med*1000) / 1000
				if sp := sampleSpreadPct(vals, med); sp > maxSpread {
					maxSpread = sp
				}
			}
		}
	}
	return agg, false, "", repeat, math.Round(maxSpread*100) / 100, nil
}

func sampleSpreadPct(vals []float64, med float64) float64 {
	if len(vals) < 2 {
		return 0
	}
	lo, hi := vals[0], vals[0]
	for _, v := range vals[1:] {
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	if hi-lo <= 1e-9 {
		return 0
	}
	denom := math.Abs(med)
	if denom < 1e-9 {
		denom = math.Max(math.Abs(hi), math.Abs(lo))
	}
	if denom < 1e-9 {
		return 0
	}
	return ((hi - lo) / denom) * 100.0
}

func execCmdProbe(rootDir string, p ProbeSpec, stdinData []byte) (*ProbeOutput, bool, string, error) {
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
	if len(stdinData) > 0 {
		cmd.Stdin = bytes.NewReader(stdinData)
		cmd.Env = append(os.Environ(), "CATSCOOP_INPUT=ir", "CATSCOOP_ROOT="+rootDir)
	}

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
		return nil, false, "", fmt.Errorf("输出不是合法 JSON（期望 {\"metrics\":{...},\"items\":{...},\"findings\":[...]}）：%w · stdout=%q", err, snippet)
	}
	return &out, false, "", nil
}

// ApplyWorkspaceSpec loads .catscoop.json, evaluates pure in-memory IR probes (always),
// optionally runs external probes (when runProbes is true), merges findings & items,
// and evaluates derived formulas into scan.CustomMetrics.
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
	if scan.CustomItems == nil {
		scan.CustomItems = map[string]map[string]float64{}
	}
	applyProbeResult := func(pr *ProbeRunResult) {
		if pr == nil {
			return
		}
		scan.ProbeRuns = append(scan.ProbeRuns, pr.Runs...)
		for k, v := range pr.Metrics {
			scan.CustomMetrics[k] = v
		}
		for mk, em := range pr.Items {
			if em == nil {
				continue
			}
			if scan.CustomItems[mk] == nil {
				scan.CustomItems[mk] = make(map[string]float64, len(em))
			}
			for ek, ev := range em {
				scan.CustomItems[mk][ek] = ev
			}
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

	// 1. Pure in-memory IR probes run unconditionally (so judge --against <ref> always compares them).
	if len(spec.Probes) > 0 && len(scan.Files) > 0 {
		applyProbeResult(EvalIRProbes(scan.Files, scan.OuterTopology, spec))
	}

	// 2. External/filesystem probes run only when requested.
	if runProbes && len(spec.Probes) > 0 {
		pr, err := runProbesInternal(scan.RootDir, spec, "check", stage, scan, false)
		if err != nil {
			return err
		}
		applyProbeResult(pr)
	}

	vars := BuiltinSnapshotMetricMap(scan.Metrics, scan.CustomMetrics)
	for k, v := range EvalDerivedMetrics(vars, spec.Metrics) {
		if _, exists := scan.CustomMetrics[k]; !exists {
			scan.CustomMetrics[k] = v
		}
	}
	return nil
}

func runScanHeadProbes(st *store.Store, repoID, absPath, headSHA string, headTS int64, scan *WorkspaceScan, findings *[]lang.Finding) {
	spec, _, err := LoadRepoSpec(absPath)
	if err != nil || spec == nil || len(spec.Probes) == 0 {
		return
	}
	pr, err := runProbesInternal(absPath, spec, "scan", DetectStage(false, false), scan, false)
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
