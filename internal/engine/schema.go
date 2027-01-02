package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// BuiltinMetricInfo documents a built-in scalar metric available to formulas and views.
type BuiltinMetricInfo struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Direction   string   `json:"direction"`
	AvailableIn []string `json:"availableIn"` // check | history
}

// ProbeKindInfo documents a supported probe kind and its key config fields.
type ProbeKindInfo struct {
	Kind      string   `json:"kind"`
	Mode      string   `json:"mode"` // in-memory-ir | filesystem | command
	Backfill  bool     `json:"backfill"`
	Desc      string   `json:"desc"`
	KeyFields []string `json:"keyFields"`
}

// RepoSchema is the machine-readable metric infrastructure catalog exported by `catscoop schema`.
type RepoSchema struct {
	Version         int                 `json:"version"`
	RootDir         string              `json:"rootDir"`
	Langs           []string            `json:"langs"`
	Modules         []string            `json:"modules"`
	BuiltinMetrics  []BuiltinMetricInfo `json:"builtinMetrics"`
	IRFields        []IRFieldInfo       `json:"irFields"`
	IRAggs          []string            `json:"irAggs"`
	IRGroupBy       []string            `json:"irGroupBy"`
	FormulaFuncs    []string            `json:"formulaFuncs"`
	ProbeKinds      []ProbeKindInfo     `json:"probeKinds"`
	ViewBlocks      []string            `json:"viewBlocks"`
	GuideCategories []GuideCategoryInfo `json:"guideCategories"`
	Configured      RepoSpecSummary     `json:"configured"`
}

var builtinMetricCatalog = []BuiltinMetricInfo{
	{Key: "complexity", Name: "系统综合复杂度指数", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "surface", Name: "公共表面积（路由+表）", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "routes", Name: "HTTP 路由总数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "tables", Name: "数据表/实体声明数（模块内去重）", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "branches", Name: "业务控制流分支数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "depEdges", Name: "细粒度依赖边数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "bizFiles", Name: "业务文件数", Direction: "neutral", AvailableIn: []string{"check"}},
	{Key: "testFiles", Name: "测试文件数", Direction: "neutral", AvailableIn: []string{"check"}},
	{Key: "bizLoc", Name: "业务源码行数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "testLoc", Name: "测试源码行数", Direction: "higher", AvailableIn: []string{"check", "history"}},
	{Key: "totalLoc", Name: "源码总行数", Direction: "neutral", AvailableIn: []string{"check", "history"}},
	{Key: "testCases", Name: "AST 静态测试用例数", Direction: "higher", AvailableIn: []string{"check", "history"}},
	{Key: "testRatio", Name: "测试代码占比 (%)", Direction: "higher", AvailableIn: []string{"check", "history"}},
	{Key: "wFileLoc", Name: "加权平均文件长", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "bigFiles", Name: "巨石文件数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "longFuncs", Name: "超长函数数 (≥200行)", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "couplingEdges", Name: "净跨模块耦合边", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "sharedStateSpread", Name: "同包状态共享税", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "maxStateFileSpread", Name: "最大状态扩散文件数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "maxHostFileSpread", Name: "最大宿主跨文件数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "cycleNodes", Name: "模块循环依赖节点", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "cycleRate", Name: "模块成环率 (%)", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "layerViolations", Name: "基础层反向依赖数", Direction: "lower", AvailableIn: []string{"check"}},
	{Key: "hardFindings", Name: "AST/探针严重红线数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "warnFindings", Name: "AST/探针警告数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "debtMarkers", Name: "代码债务标记数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "testSkips", Name: "跳过测试数", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "dupLines", Name: "跨文件重复行", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "dupRate", Name: "跨文件重复率 (%)", Direction: "lower", AvailableIn: []string{"check", "history"}},
	{Key: "bootKB", Name: "开机规则文档体积 (KB)", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "wsKB", Name: "单次提交工作集体积 (KB)", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "cogTokK", Name: "单次作业认知负荷 (k tok)", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "mass20", Name: "近20提交净增业务行", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "churnRate", Name: "近20提交物理短期覆写率 (%)", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "reworkRate", Name: "近20提交修复占比 (%)", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "adrChanges20", Name: "近20提交规则文档变动次数", Direction: "lower", AvailableIn: []string{"history"}},
	{Key: "ciSec", Name: "实测 CI 耗时 (s)", Direction: "lower", AvailableIn: []string{"history"}},
}

// BuildRepoSchema inspects rootDir (read-only) and returns the full metric & probe menu.
func BuildRepoSchema(rootDir string) (*RepoSchema, error) {
	scan, err := ScanWorkspace(rootDir)
	if err != nil {
		return nil, err
	}
	mods := make([]string, 0, len(scan.OuterTopology.Modules))
	for _, m := range scan.OuterTopology.Modules {
		mods = append(mods, m.ID)
	}
	sort.Strings(mods)
	return &RepoSchema{
		Version:        1,
		RootDir:        scan.RootDir,
		Langs:          scan.DetectedLangs,
		Modules:        mods,
		BuiltinMetrics: builtinMetricCatalog,
		IRFields:       IRQueryFields,
		IRAggs:         irAggs,
		IRGroupBy:      []string{"file", "module"},
		FormulaFuncs:   []string{"min(a,b,...)", "max(a,b,...)", "abs(x)", "round(x[,digits])", "prev(metric)", "base(metric)", "delta(metric,n)", "avg(metric,n)"},
		ProbeKinds: []ProbeKindInfo{
			{Kind: "ir_query", Mode: "in-memory-ir", Backfill: true, Desc: "零脚本按路径/语言/模块聚合 FileIR 与拓扑字段，自动全历史回放", KeyFields: []string{"metric", "field", "agg", "paths", "exclude", "lang", "module", "scope", "min", "groupBy", "rulePrefix", "severity", "guide"}},
			{Kind: "dep_guard", Mode: "in-memory-ir", Backfill: true, Desc: "基于已解析导入图声明架构禁连边规则，同时产出指标与 Findings", KeyFields: []string{"metric", "from", "forbid", "exclude", "lang", "scope", "rule", "severity", "groupBy", "guide"}},
			{Kind: "glob_size", Mode: "filesystem", Backfill: false, Desc: "纯 Go 跨平台计算匹配产物文件总大小", KeyFields: []string{"metric", "paths", "unit", "missingOk", "stage", "guide"}},
			{Kind: "file_count", Mode: "filesystem", Backfill: false, Desc: "纯 Go 跨平台统计匹配文件数", KeyFields: []string{"metric", "paths", "stage", "guide"}},
			{Kind: "web_entry_gzip", Mode: "filesystem", Backfill: false, Desc: "解析 index.html 入口 JS/CSS 真实 gzip 体积（跳过懒加载 chunk）", KeyFields: []string{"metric", "cssMetric", "paths", "missingOk", "stage", "guide"}},
			{Kind: "cmd", Mode: "command", Backfill: false, Desc: "任意外部脚本，支持 input:\"ir\" 从 stdin 接收 FileIR+Topology JSON，支持 repeat 多次采样取中位数与 items 实体级棘轮", KeyFields: []string{"cmd", "cmdWin", "input", "repeat", "timeoutSec", "stage", "guide"}},
		},
		ViewBlocks:      []string{"kpi_strip", "trend_chart", "findings", "hotspots"},
		GuideCategories: BuiltinGuideCategories(),
		Configured:      scan.Spec.Summary(scan.HasSpec),
	}, nil
}

// VerifyIssue is one config or probe quality finding reported by `catscoop probe verify`.
type VerifyIssue struct {
	Severity string `json:"severity"` // error | warn | info
	Scope    string `json:"scope"`    // spec | metric:<key> | probe:<id> | view:<id>
	Message  string `json:"message"`
}

// ProbeVerifyRow summarizes repeated verification runs for one probe.
type ProbeVerifyRow struct {
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Stage         string             `json:"stage"`
	Status        string             `json:"status"` // ok | warn | error | skipped
	Runs          int                `json:"runs"`
	AvgElapsedMs  float64            `json:"avgElapsedMs"`
	MaxDriftPct   float64            `json:"maxDriftPct,omitempty"`
	Deterministic bool               `json:"deterministic"`
	Metrics       map[string]float64 `json:"metrics,omitempty"`
	ItemCount     int                `json:"itemCount,omitempty"`
	FindingCount  int                `json:"findingCount,omitempty"`
	Issues        []string           `json:"issues,omitempty"`
}

// VerifyOptions configures `catscoop probe verify`.
type VerifyOptions struct {
	ProbeID    string
	Runs       int
	Stage      string
	MaxLocalMs float64
}

// VerifyReport is the full output of `catscoop probe verify`.
type VerifyReport struct {
	RootDir      string           `json:"rootDir"`
	HasSpec      bool             `json:"hasSpec"`
	Passed       bool             `json:"passed"`
	ErrorCount   int              `json:"errorCount"`
	WarnCount    int              `json:"warnCount"`
	ConfigIssues []VerifyIssue    `json:"configIssues,omitempty"`
	Probes       []ProbeVerifyRow `json:"probes,omitempty"`
}

// VerifyRepoSpec validates .catscoop.json formulas, views, and runs each probe repeatedly
// to check determinism (drift), latency budget, metadata completeness, and finding paths.
func VerifyRepoSpec(rootDir string, opts VerifyOptions) (*VerifyReport, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	if opts.Runs == 0 {
		opts.Runs = 2
	}
	if opts.Runs < 2 || opts.Runs > 10 {
		return nil, fmt.Errorf("runs 必须在 2 到 10 之间")
	}
	if opts.Stage == "" {
		opts.Stage = "all"
	}
	if opts.Stage != "all" && opts.Stage != "local" && opts.Stage != "ci" {
		return nil, fmt.Errorf("未知 stage %q", opts.Stage)
	}
	if math.IsNaN(opts.MaxLocalMs) || math.IsInf(opts.MaxLocalMs, 0) {
		return nil, fmt.Errorf("max-local-ms 必须是有限数值")
	}
	if opts.MaxLocalMs <= 0 {
		opts.MaxLocalMs = 1000
	}

	spec, hasSpec, err := LoadRepoSpec(absRoot)
	if err != nil {
		return nil, err
	}
	rep := &VerifyReport{RootDir: absRoot, HasSpec: hasSpec, Passed: true}
	if !hasSpec {
		rep.ConfigIssues = append(rep.ConfigIssues, VerifyIssue{
			Severity: "warn", Scope: "spec",
			Message: "仓库尚未配置 .catscoop.json（可先运行 `catscoop schema --json` 查看可用原语）",
		})
		rep.WarnCount++
		return rep, nil
	}

	addIssue := func(sev, scope, msg string) {
		rep.ConfigIssues = append(rep.ConfigIssues, VerifyIssue{Severity: sev, Scope: scope, Message: msg})
		if sev == "error" {
			rep.ErrorCount++
			rep.Passed = false
		} else if sev == "warn" {
			rep.WarnCount++
		}
	}

	// Build known metric symbol set (normalized lowercase without underscores).

	knownNorm := map[string]bool{}
	for _, bm := range builtinMetricCatalog {
		knownNorm[normKey(bm.Key)] = true
	}
	specByKey := map[string]MetricSpec{}
	for _, ms := range spec.Metrics {
		if ms.Key == "" {
			addIssue("error", "spec", "metrics 中存在空 key")
			continue
		}
		if knownNorm[normKey(ms.Key)] {
			addIssue("error", "metric:"+ms.Key, "指标 key 与内置或已声明指标重名（忽略大小写和下划线）")
		}
		specByKey[ms.Key] = ms
		knownNorm[normKey(ms.Key)] = true
	}
	for _, p := range spec.Probes {
		if k := strings.TrimSpace(p.Metric); k != "" {
			knownNorm[normKey(k)] = true
		}
		if k := strings.TrimSpace(p.CSSMetric); k != "" {
			knownNorm[normKey(k)] = true
		}
	}

	// Validate probes repeatedly for determinism, latency, metadata, and findings.
	scan, err := ScanWorkspace(absRoot)
	if err != nil {
		return nil, err
	}
	emittedKeys := map[string]bool{}

	for _, p := range spec.Probes {
		if opts.ProbeID != "" && p.ID != opts.ProbeID {
			continue
		}
		row := verifySingleProbe(absRoot, scan, p, specByKey, opts)
		for _, key := range slices.Sorted(maps.Keys(row.Metrics)) {
			if emittedKeys[key] || specByKey[key].Expr != "" {
				addIssue("error", "probe:"+p.ID, "指标重复产出 "+key)
			}
			emittedKeys[key] = true
		}
		rep.Probes = append(rep.Probes, row)
		if row.Status == "error" {
			rep.ErrorCount++
			rep.Passed = false
		} else if row.Status == "warn" {
			rep.WarnCount++
		}
	}
	for k := range emittedKeys {
		knownNorm[normKey(k)] = true
	}

	if opts.ProbeID != "" && len(rep.Probes) == 0 {
		addIssue("error", "spec", "找不到探针 "+opts.ProbeID)
	}
	ordered, orderErr := orderedFormulas(spec.Metrics)
	if orderErr != nil {
		addIssue("error", "spec", orderErr.Error())
	}
	// Propagate history-only dependencies through chains, in declaration-independent order.
	historyOnly := map[string]bool{}
	for _, bm := range builtinMetricCatalog {
		historyOnly[normKey(bm.Key)] = !slices.Contains(bm.AvailableIn, "check")
	}
	for _, m := range ordered {
		refs, win, _ := InspectFormula(m.Expr)
		for _, ref := range refs {
			win = win || historyOnly[normKey(ref)]
		}
		historyOnly[normKey(m.Key)] = win
	}
	// Validate metric formulas & ratchet semantics.
	for _, ms := range spec.Metrics {
		if ms.Key == "" {
			continue
		}
		if ms.Ratchet && ms.Expr == "" && !emittedKeys[ms.Key] && opts.ProbeID == "" && opts.Stage == "all" {
			addIssue("warn", "metric:"+ms.Key, "未采集到该棘轮指标，请核对探针输出")
		}
		if ms.Ratchet && ms.Direction == "neutral" {
			addIssue("error", "metric:"+ms.Key, "ratchet:true 指标的 direction 不能为 neutral（需声明 lower 或 higher）")
		}
		if strings.TrimSpace(ms.Expr) != "" {
			vars, _, fErr := InspectFormula(ms.Expr)
			if fErr == nil {
				for _, v := range vars {
					if !knownNorm[normKey(v)] {
						addIssue("error", "metric:"+ms.Key, fmt.Sprintf("公式引用了未知指标 %q", v))
					}
				}
				if ms.Ratchet && historyOnly[normKey(ms.Key)] {
					addIssue("warn", "metric:"+ms.Key, "依赖历史数据的公式仅在多提交历史曲线求值，单点 catscoop check 不会参与棘轮拦截")
				}
			}
		}
	}

	// Validate views reference known metrics.
	for _, v := range spec.Views {
		for _, b := range v.Blocks {
			for _, mk := range b.Metrics {
				if !knownNorm[normKey(mk)] {
					addIssue("warn", "view:"+v.ID, fmt.Sprintf("看板积木引用了未声明指标 %q", mk))
				}
			}
		}
	}

	verifyGuides(spec.Guides, knownNorm, historyOnly, addIssue)
	return rep, nil
}

func verifyGuides(
	guides []GuideSpec,
	knownNorm, historyOnly map[string]bool,
	addIssue func(sev, scope, msg string),
) {
	for _, g := range guides {
		scope := "guide:" + g.ID
		if g.Disabled {
			continue
		}
		if g.effectiveHint() == "" && !isBuiltinGuideFamily(g.ID) {
			addIssue("error", scope, "未配置 hint 或 hintFile（且非内置场景覆写）")
		}
		if !g.hasConditions() && !isBuiltinGuideFamily(g.ID) && g.ID != targetsPromptGuide && !g.appliesTo("prompt") {
			addIssue("warn", scope, "未声明 match/paths/when 且非内置覆写或 prompt 规则，不会被自动触发")
		}
		if g.When == "" {
			continue
		}
		vars, usesWin, err := InspectCondition(g.When)
		if err != nil {
			addIssue("error", scope, "when 条件语法无效："+err.Error())
			continue
		}
		if usesWin {
			addIssue("error", scope, "when 条件不支持历史窗口函数（prev/base/delta/avg），请改用单点指标")
		}
		for _, v := range vars {
			nk := normKey(v)
			if !knownNorm[nk] {
				addIssue("error", scope, fmt.Sprintf("when 条件引用了未知指标 %q", v))
			} else if historyOnly[nk] {
				addIssue("warn", scope, fmt.Sprintf("when 条件引用了历史指标 %q，单点 check/targets/judge 下不可用", v))
			}
		}
	}
}

func verifySingleProbe(
	absRoot string,
	scan *WorkspaceScan,
	p ProbeSpec,
	specByKey map[string]MetricSpec,
	opts VerifyOptions,
) ProbeVerifyRow {
	row := ProbeVerifyRow{
		ID:     p.ID,
		Kind:   p.Kind,
		Stage:  p.Stage,
		Status: "ok",
	}
	if opts.Stage != "all" && p.Stage != "both" && p.Stage != opts.Stage {
		row.Status = "skipped"
		row.Issues = append(row.Issues, fmt.Sprintf("已按 stage=%s 跳过（当前 %s）", p.Stage, opts.Stage))
		return row
	}
	singleSpec := &RepoSpec{Version: 1, Probes: []ProbeSpec{p}}
	type sampleKey struct{ metric, entity string }
	metricRuns := map[sampleKey][]float64{}
	var totalMs float64
	var lastRes *ProbeRunResult

	for i := 0; i < opts.Runs; i++ {
		pr, err := runProbesInternal(absRoot, singleSpec, "all", "all", scan, allProbes)
		if err != nil {
			row.Status = "error"
			row.Runs = i + 1
			row.Issues = append(row.Issues, err.Error())
			return row
		}
		if len(pr.Runs) > 0 {
			totalMs += pr.Runs[0].ElapsedMs
			if pr.Runs[0].Skipped {
				row.Status = "warn"
				row.Deterministic = false
				row.Runs = i + 1
				row.Issues = append(row.Issues, pr.Runs[0].SkipReason)
				return row
			}
		}
		if lastRes != nil && !sameOutputShape(lastRes.Metrics, lastRes.Items, lastRes.Findings, pr.Metrics, pr.Items, pr.Findings) {
			row.Status = "error"
			row.Deterministic = false
			row.Runs = i + 1
			row.Issues = append(row.Issues, "连跑时指标、实体集合或发现发生变化")
			return row
		}
		for k, em := range pr.Items {
			for ent, v := range em {
				key := sampleKey{k, ent}
				metricRuns[key] = append(metricRuns[key], v)
			}
		}
		for k, v := range pr.Metrics {
			key := sampleKey{metric: k}
			metricRuns[key] = append(metricRuns[key], v)
		}
		lastRes = pr
	}

	row.Deterministic = true
	row.Runs = opts.Runs
	row.AvgElapsedMs = math.Round((totalMs/float64(opts.Runs))*10) / 10
	if lastRes != nil {
		row.Metrics = lastRes.Metrics
		row.FindingCount = len(lastRes.Findings)
		for _, em := range lastRes.Items {
			row.ItemCount += len(em)
		}
	}

	// Check determinism across runs.
	maxDrift := 0.0
	var driftedKeys []string
	for key, vals := range metricRuns {
		med := medianFloat(vals)
		d := sampleSpreadPct(vals, med)
		maxDrift = max(maxDrift, d)
		if d <= 1e-6 {
			continue
		}
		row.Deterministic = false
		ms := specByKey[key.metric]
		if slices.Max(vals)-slices.Min(vals) > effectiveCustomBuffer(med, ms.RatchetBuffer, ms.RatchetBufferPct)+1e-9 {
			label := key.metric
			if key.entity != "" {
				label += "[" + key.entity + "]"
			}
			driftedKeys = append(driftedKeys, label)
		}
	}
	row.MaxDriftPct = math.Round(maxDrift*100) / 100
	if len(driftedKeys) > 0 {
		sort.Strings(driftedKeys)
		row.Status = "warn"
		row.Issues = append(row.Issues, fmt.Sprintf("连跑 %d 次结果漂移 %.2f%%（%s），超过已配置容差", opts.Runs, row.MaxDriftPct, strings.Join(driftedKeys, ", ")))
	}
	// Check local latency budget.
	if p.Stage != "ci" && row.AvgElapsedMs > opts.MaxLocalMs {
		row.Status = "warn"
		row.Issues = append(row.Issues, fmt.Sprintf("平均耗时 %.1fms 超过本地预算 %.0fms，建议设为 stage: \"ci\"", row.AvgElapsedMs, opts.MaxLocalMs))
	}

	// Check metadata declarations & finding path validity.
	for _, k := range slices.Sorted(maps.Keys(row.Metrics)) {
		if _, declared := specByKey[k]; !declared {
			if row.Status == "ok" {
				row.Status = "warn"
			}
			row.Issues = append(row.Issues, fmt.Sprintf("产出的指标 %q 未在 .catscoop.json metrics 中声明 name/unit/direction", k))
		}
	}
	if lastRes != nil {
		badPaths := 0
		for _, f := range lastRes.Findings {
			if !filepath.IsLocal(f.File) || f.Line < 1 {
				badPaths++
				continue
			}
			if info, statErr := os.Stat(filepath.Join(absRoot, filepath.FromSlash(f.File))); statErr != nil || info.IsDir() {
				badPaths++
			}
		}
		if badPaths > 0 {
			if row.Status == "ok" {
				row.Status = "warn"
			}
			row.Issues = append(row.Issues, fmt.Sprintf("有 %d 条 finding 的文件路径不存在或行号 < 1", badPaths))
		}
	}
	return row
}

// FormatVerifyReport renders VerifyReport in text or json format.
func FormatVerifyReport(rep *VerifyReport, asJSON bool) (string, error) {
	if asJSON {
		b, err := json.MarshalIndent(rep, "", "  ")
		return string(b) + "\n", err
	}
	var b strings.Builder
	badge := "PASS"
	if !rep.Passed {
		badge = "FAIL"
	} else if rep.WarnCount > 0 {
		badge = "WARN"
	}
	fmt.Fprintf(&b, "[catscoop:verify] %s · 错误 %d · 建议 %d · 探针 %d\n", badge, rep.ErrorCount, rep.WarnCount, len(rep.Probes))
	for _, iss := range rep.ConfigIssues {
		fmt.Fprintf(&b, "  %-5s [%s] %s\n", strings.ToUpper(iss.Severity), iss.Scope, iss.Message)
	}
	for _, pr := range rep.Probes {
		det := "确定"
		if pr.Status == "error" || pr.Runs < 2 {
			det = "未验证"
		} else if !pr.Deterministic {
			det = fmt.Sprintf("漂移 %.2f%%", pr.MaxDriftPct)
		}
		fmt.Fprintf(&b, "  %-7s probe:%s (%s/%s) · %.1fms ×%d · %s · 指标 %d · 实体 %d · 发现 %d\n",
			strings.ToUpper(pr.Status), pr.ID, pr.Kind, pr.Stage, pr.AvgElapsedMs, pr.Runs, det, len(pr.Metrics), pr.ItemCount, pr.FindingCount)
		for _, iss := range pr.Issues {
			fmt.Fprintf(&b, "          -> %s\n", iss)
		}
	}
	return b.String(), nil
}
