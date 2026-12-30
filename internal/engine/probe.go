package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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
	return runProbesInternal(rootDir, spec, mode, stage, nil, allProbes)
}

type probeSelection int

const (
	allProbes probeSelection = iota
	irOnly
	externalOnly
)

func runProbesInternal(rootDir string, spec *RepoSpec, mode, stage string, scan *WorkspaceScan, selection probeSelection) (*ProbeRunResult, error) {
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
	var edges []graph.FileImportEdge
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
	for _, p := range spec.Probes {
		if (selection == externalOnly && IsIRProbeKind(p.Kind)) || (selection == irOnly && !IsIRProbeKind(p.Kind)) {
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
		case "ir_query", "dep_guard":
			var sc *WorkspaceScan
			sc, err = ensureScan()
			if err != nil {
				break
			}
			if p.Kind == "ir_query" {
				out, err = evalIRQueryProbe(sc.Files, sc.OuterTopology, p)
			} else {
				if edges == nil {
					edges = graph.CollectFileImportEdges(sc.Files)
				}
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
		if err := mergeProbeOutput(res, p, out); err != nil {
			return res, err
		}
		summary.Metrics = out.Metrics
		summary.FindingCount = len(out.Findings)
		for _, m := range out.Items {
			summary.ItemCount += len(m)
		}
		res.Runs = append(res.Runs, summary)
	}
	return res, nil
}

func mergeProbeOutput(res *ProbeRunResult, p ProbeSpec, out *ProbeOutput) error {
	// Items-only probes expose their maximum as a chart point.
	for k, entities := range out.Items {
		if _, ok := out.Metrics[k]; !ok {
			var peak float64
			first := true
			for _, v := range entities {
				if first || v > peak {
					peak, first = v, false
				}
			}
			out.Metrics[k] = peak
		}
	}
	for k, v := range out.Metrics {
		if _, exists := res.Metrics[k]; exists {
			return fmt.Errorf("探针 %s 重复产出指标 %q", p.ID, k)
		}
		res.Metrics[k] = v
	}
	maps.Copy(res.Items, out.Items)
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
	return nil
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
	matches, err := matchGlobFiles(rootDir, p.Paths)
	if err != nil {
		return nil, false, "", err
	}
	if len(matches) == 0 && !p.MissingOK {
		return nil, true, "no matching files (skipping until built)", nil
	}
	var totalBytes int64
	for _, rel := range matches {
		sz, err := lfFileSize(filepath.Join(rootDir, filepath.FromSlash(rel)))
		if err != nil {
			return nil, false, "", err
		}
		totalBytes += sz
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
	matches, err := matchGlobFiles(rootDir, p.Paths)
	if err != nil {
		return nil, false, "", err
	}
	return &ProbeOutput{Metrics: map[string]float64{p.Metric: float64(len(matches))}}, false, "", nil
}

var crlfBytes = []byte{'\r', '\n'}

// lfFileSize returns a file's byte length with CRLF ("\r\n") normalized to LF ("\n")
// for text files, while preserving raw byte size for binary files (containing NUL).
func lfFileSize(p string) (int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	rawSize := info.Size()
	if rawSize == 0 {
		return 0, nil
	}
	var buf [32 * 1024]byte
	var total, crlf int64
	prevCR := false
	for {
		n, readErr := f.Read(buf[:])
		if n > 0 {
			chunk := buf[:n]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return rawSize, nil
			}
			if prevCR && chunk[0] == '\n' {
				crlf++
			}
			crlf += int64(bytes.Count(chunk, crlfBytes))
			prevCR = chunk[n-1] == '\r'
			total += int64(n)
		}
		if readErr == io.EOF {
			return total - crlf, nil
		}
		if readErr != nil {
			return 0, readErr
		}
	}
}

// matchGlobFiles resolves relative glob patterns (supporting both * and **).
func matchGlobFiles(rootDir string, patterns []string) ([]string, error) {
	seen := map[string]struct{}{}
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
			return nil, fmt.Errorf("invalid glob %q: %w", pat, err)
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
			seen[filepath.ToSlash(rel)] = struct{}{}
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
					seen[relSlash] = struct{}{}
					break
				}
			}
			return nil
		})
	}
	names := make([]string, 0, len(seen))
	for rel := range seen {
		names = append(names, rel)
	}
	sort.Strings(names)
	return names, nil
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

func sameOutputShape(am map[string]float64, ai map[string]map[string]float64, af []lang.Finding, bm map[string]float64, bi map[string]map[string]float64, bf []lang.Finding) bool {
	equalKeys := func(a, b map[string]float64) bool {
		return maps.EqualFunc(a, b, func(float64, float64) bool { return true })
	}
	return equalKeys(am, bm) && maps.EqualFunc(ai, bi, equalKeys) && slices.Equal(af, bf)
}

func execCmdProbeRepeated(rootDir string, p ProbeSpec, stdinData []byte) (*ProbeOutput, bool, string, int, float64, error) {
	repeat := p.Repeat
	if repeat <= 1 {
		out, skipped, reason, err := execCmdProbe(rootDir, p, stdinData)
		return out, skipped, reason, 1, 0, err
	}
	metricSamples := map[string][]float64{}
	itemSamples := map[string]map[string][]float64{}
	var first *ProbeOutput

	for i := 0; i < repeat; i++ {
		out, skipped, reason, err := execCmdProbe(rootDir, p, stdinData)
		if err != nil {
			return nil, false, "", i + 1, 0, err
		}
		if skipped {
			return nil, true, reason, i + 1, 0, nil
		}
		if first == nil {
			first = out
		} else if !sameOutputShape(first.Metrics, first.Items, first.Findings, out.Metrics, out.Items, out.Findings) {
			return nil, false, "", i + 1, 0, fmt.Errorf("第 %d 次采样的指标、实体集合或发现发生变化", i+1)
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
	}

	agg := &ProbeOutput{
		Metrics:  make(map[string]float64, len(metricSamples)),
		Findings: first.Findings,
	}
	maxSpread := 0.0
	for k, vals := range metricSamples {
		med := medianFloat(vals)
		agg.Metrics[k] = med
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
				agg.Items[mk][ek] = med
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
		if p.CmdWin != "" {
			return nil, true, "仅配置了 Windows 命令", nil
		}
		return nil, false, "", fmt.Errorf("未配置当前平台可执行的命令")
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
	cmd.WaitDelay = time.Second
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
		return nil, false, "", fmt.Errorf("探针没有输出 JSON")
	}
	var decoded struct {
		Metrics  map[string]*float64            `json:"metrics"`
		Items    map[string]map[string]*float64 `json:"items"`
		Findings []lang.Finding                 `json:"findings"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		snippet := string(raw)
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		return nil, false, "", fmt.Errorf("输出不是合法 JSON（期望 {\"metrics\":{...},\"items\":{...},\"findings\":[...]}）：%w · stdout=%q", err, snippet)
	}
	if decoded.Metrics == nil && decoded.Items == nil && decoded.Findings == nil {
		return nil, false, "", fmt.Errorf("缺少 metrics、items 或 findings")
	}
	out := ProbeOutput{Metrics: map[string]float64{}, Items: map[string]map[string]float64{}, Findings: decoded.Findings}
	for k, v := range decoded.Metrics {
		if v == nil || strings.TrimSpace(k) == "" {
			return nil, false, "", fmt.Errorf("无效指标 %q", k)
		}
		out.Metrics[k] = *v
	}
	for k, em := range decoded.Items {
		if em == nil || strings.TrimSpace(k) == "" {
			return nil, false, "", fmt.Errorf("无效实体集合 %q", k)
		}
		out.Items[k] = map[string]float64{}
		for ent, v := range em {
			if v == nil || strings.TrimSpace(ent) == "" {
				return nil, false, "", fmt.Errorf("无效实体 %s[%s]", k, ent)
			}
			out.Items[k][ent] = *v
		}
	}
	return &out, false, "", nil
}

// ApplyWorkspaceSpec always evaluates applicable IR probes, including on judge's base ref.
func ApplyWorkspaceSpec(scan *WorkspaceScan, runProbes bool, stage string) error {
	spec := scan.Spec
	if _, err := orderedFormulas(spec.Metrics); err != nil {
		return err
	}
	selection := irOnly
	if runProbes {
		selection = allProbes
	}
	pr, err := runProbesInternal(scan.RootDir, spec, "check", stage, scan, selection)
	if err != nil {
		return err
	}
	scan.ProbeRuns = pr.Runs
	scan.CustomItems = pr.Items
	if scan.CustomMetrics == nil {
		scan.CustomMetrics = map[string]float64{}
	}
	for k, v := range pr.Metrics {
		scan.CustomMetrics[k] = v
	}
	if len(pr.Findings) > 0 {
		scan.Findings = append(scan.Findings, pr.Findings...)
		sortFindingsInPlace(scan.Findings)
		scan.Metrics.HardFindings, scan.Metrics.WarnFindings, scan.Metrics.InfoFindings = CountFindingsBySeverity(scan.Findings)
	}
	for _, m := range spec.Metrics {
		if m.Expr != "" {
			delete(scan.CustomMetrics, m.Key)
		}
	}
	vars := BuiltinSnapshotMetricMap(scan.Metrics, scan.CustomMetrics)
	maps.Copy(scan.CustomMetrics, EvalDerivedMetrics(vars, spec.Metrics))
	return nil
}

func runScanHeadProbes(st *store.Store, repoID, absPath, headSHA string, headTS int64, scan *WorkspaceScan, findings *[]lang.Finding) error {
	pr, err := runProbesInternal(absPath, scan.Spec, "scan", DetectStage(false, false), scan, externalOnly)
	if err != nil {
		return err
	}
	if len(pr.Metrics) > 0 {
		if err := st.UpsertCustomMetrics(repoID, headSHA, headTS, pr.Metrics); err != nil {
			return err
		}
	}
	if len(pr.Findings) > 0 {
		*findings = append(*findings, pr.Findings...)
		sortFindingsInPlace(*findings)
	}
	return nil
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
