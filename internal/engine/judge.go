package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/store"
)

type JudgeVerdict string

const (
	VerdictPromote JudgeVerdict = "PROMOTE"
	VerdictReject  JudgeVerdict = "REJECT"
	VerdictNoop    JudgeVerdict = "NOOP"
)

type JudgeDelta struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	Direction string  `json:"direction"` // lower | higher
	Guard     bool    `json:"guard,omitempty"`
	Base      float64 `json:"base"`
	Current   float64 `json:"current"`
	Delta     float64 `json:"delta"`
	Status    string  `json:"status"` // improved | regressed | unchanged
}

type JudgeOptions struct {
	BaseRef       string
	Stage         string
	RunProbes     bool
	AllowTestDrop bool
	RatchetPath   string
	DBPath        string
}

type JudgeReport struct {
	Verdict       JudgeVerdict   `json:"verdict"`
	BaseRef       string         `json:"baseRef"`
	BaseSHA       string         `json:"baseSha"`
	Stage         string         `json:"stage"`
	ElapsedMs     float64        `json:"elapsedMs"`
	Summary       string         `json:"summary"`
	Regressions   []string       `json:"regressions,omitempty"`
	Improvements  []string       `json:"improvements,omitempty"`
	Ratchet       *GateResult    `json:"ratchet,omitempty"`
	Deltas        []JudgeDelta   `json:"deltas"`
	ChangedFiles  []string       `json:"changedFiles,omitempty"`
	NewHardIssues int            `json:"newHardIssues,omitempty"`
	Hints         []GuidanceHint `json:"hints,omitempty"`
}

// Compare the ref in memory under the same source filters and probes as the workspace.
func (current *WorkspaceScan) scanGitRef(ref string) (*WorkspaceScan, string, error) {
	t0 := time.Now()
	absRoot, spec := current.RootDir, current.Spec
	shaOut, err := runGit(absRoot, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return nil, "", fmt.Errorf("无法解析基线引用 %q：%w", ref, err)
	}
	baseSHA := strings.TrimSpace(string(shaOut))
	entries, err := listTreeBlobs(absRoot, baseSHA)
	if err != nil {
		return nil, "", err
	}

	paths := make([]string, 0, len(entries))
	shaByPath := make(map[string]string, len(entries))
	shas := make([]string, 0, len(entries))
	for _, te := range entries {
		if spec.includesSource(te.Path) {
			paths = append(paths, te.Path)
			shaByPath[te.Path] = te.BlobSHA
			shas = append(shas, te.BlobSHA)
		}
	}
	blobs, err := batchReadBlobs(absRoot, shas)
	if err != nil {
		return nil, "", err
	}
	scan := buildWorkspaceScan(absRoot, spec, current.HasSpec, paths, func(rel string) []byte {
		return blobs[shaByPath[rel]]
	}, t0)
	return scan, baseSHA, nil
}

// JudgeWorkspace objectively compares the current workspace against a baseline git ref
// and emits a deterministic PROMOTE / REJECT / NOOP verdict.
func JudgeWorkspace(rootDir string, opts JudgeOptions) (*JudgeReport, error) {
	t0 := time.Now()
	if strings.TrimSpace(opts.BaseRef) == "" {
		opts.BaseRef = "HEAD"
	}
	if opts.Stage == "" {
		opts.Stage = DetectStage(false, false)
	}
	curScan, err := ScanWorkspace(rootDir)
	if err != nil {
		return nil, err
	}
	if err := ApplyWorkspaceSpec(curScan, opts.RunProbes, opts.Stage); err != nil {
		return nil, err
	}

	baseScan, baseSHA, err := curScan.scanGitRef(opts.BaseRef)
	if err != nil {
		return nil, err
	}
	// Overlay stored probe measurements for baseSHA from local SQLite if present.
	overlayStoredBaseMetrics(opts.DBPath, curScan.RootDir, baseSHA, baseScan)
	if err := ApplyWorkspaceSpec(baseScan, false, opts.Stage); err != nil {
		return nil, err
	}

	var ratchetRes *GateResult
	if opts.RatchetPath != "" {
		if r, err := LoadRatchet(opts.RatchetPath); err == nil {
			res := EvaluateRatchet(curScan, r)
			ratchetRes = &res
		}
	}
	changed, _ := DiffFilesAgainstBase(curScan.RootDir, baseSHA)

	rep := EvaluateJudge(baseScan, curScan, ratchetRes, opts, baseSHA, changed)
	rep.ElapsedMs = math.Round(float64(time.Since(t0).Microseconds())/100) / 10
	return &rep, nil
}

func overlayStoredBaseMetrics(dbPath, absRoot, baseSHA string, baseScan *WorkspaceScan) {
	if strings.TrimSpace(dbPath) == "" || baseSHA == "" {
		return
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return
	}
	defer st.Close()
	repoID := RepoIDForPath(absRoot)
	if existing, err := st.GetRepoByPath(absRoot); err == nil && existing != nil {
		repoID = existing.ID
	}
	cm, err := st.ListCustomMetrics(repoID)
	if err != nil {
		return
	}
	vals, ok := cm[baseSHA]
	if !ok && len(baseSHA) >= 7 {
		vals, ok = cm[baseSHA[:7]]
	}
	if !ok {
		return
	}
	for k, v := range vals {
		baseScan.CustomMetrics[k] = v
	}
}

// EvaluateJudge computes the deterministic PROMOTE / REJECT / NOOP verdict from two scans.
func EvaluateJudge(
	baseScan, curScan *WorkspaceScan,
	ratchetRes *GateResult,
	opts JudgeOptions,
	baseSHA string,
	changed []string,
) JudgeReport {
	rep := JudgeReport{
		BaseRef:      opts.BaseRef,
		BaseSHA:      baseSHA,
		Stage:        opts.Stage,
		Ratchet:      ratchetRes,
		ChangedFiles: changed,
	}
	bm, cm := baseScan.Metrics, curScan.Metrics
	if cm.HardFindings > bm.HardFindings {
		rep.NewHardIssues = cm.HardFindings - bm.HardFindings
	}

	type metricSpecRow struct {
		key, name, dir         string
		guard                  bool
		minImprove, minRegress float64
		base, cur              float64
	}
	const eps = 1e-6
	rows := []metricSpecRow{
		{"hardFindings", "AST 红线", "lower", true, 1, 1, float64(bm.HardFindings), float64(cm.HardFindings)},
		{"cycleNodes", "循环依赖节点", "lower", true, 1, 1, float64(bm.CycleNodes), float64(cm.CycleNodes)},
		{"layerViolations", "分层反向依赖", "lower", true, 1, 1, float64(bm.LayerViolations), float64(cm.LayerViolations)},
		{"testCases", "AST 测试用例数", "higher", !opts.AllowTestDrop, 1, 1, float64(bm.TestCases), float64(cm.TestCases)},
		{"testSkips", "跳过测试数", "lower", true, 1, 1, float64(bm.TestSkips), float64(cm.TestSkips)},
		{"couplingEdges", "净跨模块耦合边", "lower", true, 1, 1, float64(bm.NetCouplingEdges), float64(cm.NetCouplingEdges)},
		{"sharedStateSpread", "同包状态共享税", "lower", false, 2, 1, float64(bm.SharedStateSpread), float64(cm.SharedStateSpread)},
		{"maxStateFileSpread", "最大状态扩散文件数", "lower", false, 1, 1, float64(bm.MaxStateFileSpread), float64(cm.MaxStateFileSpread)},
		{"maxHostFileSpread", "最大宿主跨文件数", "lower", false, 1, 1, float64(bm.MaxHostFileSpread), float64(cm.MaxHostFileSpread)},
		{"dupLines", "跨文件重复行", "lower", true, 5, 1, float64(bm.DupLines), float64(cm.DupLines)},
		{"warnFindings", "AST 警告发现", "lower", true, 1, 1, float64(bm.WarnFindings), float64(cm.WarnFindings)},
		{"debtMarkers", "代码债务标记", "lower", true, 1, 1, float64(bm.DebtMarkers), float64(cm.DebtMarkers)},
		{"monolithFiles", "巨石文件 (>800行)", "lower", false, 1, 1, float64(bm.MonolithFiles), float64(cm.MonolithFiles)},
		{"longFuncs", "超长函数 (≥200行)", "lower", false, 1, 1, float64(bm.LongFuncs), float64(cm.LongFuncs)},
		{"wFileLoc", "加权文件长", "lower", false, 5, 1, float64(bm.WeightedFileLOC), float64(cm.WeightedFileLOC)},
		{"branches", "控制流分支数", "lower", false, 3, 1, float64(bm.Branches), float64(cm.Branches)},
		{"depEdges", "细粒度依赖边", "lower", false, 1, 1, float64(bm.DepEdges), float64(cm.DepEdges)},
		{"bizLoc", "业务代码行数", "lower", false, 10, 1, float64(bm.BizLOC), float64(cm.BizLOC)},
	}

	// Append custom metrics present in both base and current scans.
	specByKey := map[string]MetricSpec{}
	if curScan.Spec != nil {
		for _, ms := range curScan.Spec.Metrics {
			specByKey[ms.Key] = ms
		}
	}
	var customKeys []string
	for k := range curScan.CustomMetrics {
		if _, ok := baseScan.CustomMetrics[k]; ok {
			customKeys = append(customKeys, k)
		}
	}
	sort.Strings(customKeys)
	for _, k := range customKeys {
		ms := specByKey[k]
		dir := ms.Direction
		if dir == "neutral" {
			continue
		}
		if dir != "higher" {
			dir = "lower"
		}
		name := ms.Name
		if name == "" {
			name = k
		}
		bv := baseScan.CustomMetrics[k]
		cv := curScan.CustomMetrics[k]
		minBand := math.Max(0.01, math.Abs(bv)*0.005)
		// The tolerance is inclusive, while the minimum meaningful change is inclusive in the opposite direction.
		if math.Abs(cv-bv) <= effectiveCustomBuffer(bv, ms.RatchetBuffer, ms.RatchetBufferPct)+eps {
			minBand = math.Inf(1)
		}
		rows = append(rows, metricSpecRow{
			key: k, name: name, dir: dir, guard: ms.Ratchet,
			minImprove: minBand, minRegress: minBand, base: bv, cur: cv,
		})
		// Compare entities only when the base probe produced a breakdown.
		// Stored cmd measurements contain scalars only. The persisted ratchet guards their items.
		if items, ok := baseScan.CustomItems[k]; ms.Ratchet && ok {
			cap := CustomRatchetCap{Direction: dir, Buffer: ms.RatchetBuffer, BufferPct: ms.RatchetBufferPct}
			cap.seedItems(ms.Threshold, items)
			var result GateResult
			evaluateCustomItemRatchet(k, cap, curScan.CustomItems[k], &result)
			for _, v := range result.Violations {
				rep.Regressions = append(rep.Regressions, v.Message)
			}
		}
	}

	if ratchetRes != nil && !ratchetRes.Passed {
		for _, v := range ratchetRes.Violations {
			rep.Regressions = append(rep.Regressions, fmt.Sprintf("棘轮拦截 [%s] %s", v.Rule, v.Message))
		}
	}

	for _, r := range rows {
		delta := math.Round((r.cur-r.base)*1000) / 1000
		status := "unchanged"
		if r.dir == "higher" {
			if -delta >= r.minRegress-eps {
				status = "regressed"
				if r.guard {
					rep.Regressions = append(rep.Regressions, fmt.Sprintf("%s 下降 %s -> %s", r.name, fmtNum(r.base), fmtNum(r.cur)))
				}
			} else if delta >= r.minImprove-eps {
				status = "improved"
				rep.Improvements = append(rep.Improvements, fmt.Sprintf("%s 提升 %s -> %s (+%s)", r.name, fmtNum(r.base), fmtNum(r.cur), fmtNum(delta)))
			}
		} else {
			if delta >= r.minRegress-eps {
				status = "regressed"
				if r.guard {
					rep.Regressions = append(rep.Regressions, fmt.Sprintf("%s 恶化 %s -> %s (+%s)", r.name, fmtNum(r.base), fmtNum(r.cur), fmtNum(delta)))
				}
			} else if -delta >= r.minImprove-eps {
				status = "improved"
				rep.Improvements = append(rep.Improvements, fmt.Sprintf("%s 改善 %s -> %s (%s)", r.name, fmtNum(r.base), fmtNum(r.cur), fmtNum(delta)))
			}
		}
		rep.Deltas = append(rep.Deltas, JudgeDelta{
			Key: r.key, Name: r.name, Direction: r.dir, Guard: r.guard,
			Base: r.base, Current: r.cur, Delta: delta, Status: status,
		})
	}

	switch {
	case len(rep.Regressions) > 0:
		rep.Verdict = VerdictReject
		rep.Summary = fmt.Sprintf("拒绝合入：存在 %d 项守卫/棘轮退步", len(rep.Regressions))
	case len(rep.Improvements) > 0:
		rep.Verdict = VerdictPromote
		rep.Summary = fmt.Sprintf("准予晋级：零守卫退步，达成 %d 项实质改善", len(rep.Improvements))
	default:
		rep.Verdict = VerdictNoop
		rep.Summary = "原地踏步：零退步但无达到阈值的实质改善"
	}
	rep.Hints = BuildJudgeHints(curScan, &rep, addedFindingRules(baseScan.Findings, curScan.Findings))
	return rep
}

func fmtNum(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

// FormatJudgeReport formats JudgeReport as text | json | markdown.
func FormatJudgeReport(rep *JudgeReport, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
		var b strings.Builder
		shortSHA := rep.BaseSHA
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		fmt.Fprintf(&b, "[catscoop:judge] %s vs %s (%s) · %.1fms · %s\n",
			rep.Verdict, rep.BaseRef, shortSHA, rep.ElapsedMs, rep.Summary)
		for _, reg := range rep.Regressions {
			fmt.Fprintf(&b, "  REJECT  %s\n", reg)
		}
		for _, imp := range rep.Improvements {
			fmt.Fprintf(&b, "  BETTER  %s\n", imp)
		}
		FormatHintsText(&b, rep.Hints)
		if rep.Verdict == VerdictPromote {
			b.WriteString("  建议：可合入主线并运行 `catscoop ratchet` 单向锁死新水位\n")
		} else if rep.Verdict == VerdictNoop {
			b.WriteString("  建议：放弃无收益折腾，运行 `catscoop targets` 挑更高杠杆靶点\n")
		}
		return b.String(), nil
	case "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		return string(b) + "\n", err
	case "markdown", "md":
		var b strings.Builder
		fmt.Fprintf(&b, "## CatScoop Judge · **%s** (vs `%s`)\n\n%s\n\n", rep.Verdict, rep.BaseRef, rep.Summary)
		b.WriteString("| 指标 | 基线 | 当前 | 变化 | 判定 |\n|---|---:|---:|---:|---|\n")
		for _, d := range rep.Deltas {
			if d.Status == "unchanged" && !d.Guard {
				continue
			}
			sign := ""
			if d.Delta > 0 {
				sign = "+"
			}
			fmt.Fprintf(&b, "| %s (`%s`) | %s | %s | %s%s | %s |\n",
				d.Name, d.Key, fmtNum(d.Base), fmtNum(d.Current), sign, fmtNum(d.Delta), d.Status)
		}
		b.WriteByte('\n')
		FormatHintsMarkdown(&b, rep.Hints)
		return b.String(), nil
	default:
		return "", fmt.Errorf("不支持的输出格式 %q（可选 text | json | markdown）", format)
	}
}
