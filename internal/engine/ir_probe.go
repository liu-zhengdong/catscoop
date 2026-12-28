package engine

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// IRFieldInfo describes a queryable field exposed by ir_query.
type IRFieldInfo struct {
	Name  string `json:"name"`
	Level string `json:"level"` // file | func | class | module
	Desc  string `json:"desc"`
}

// IRQueryFields is the single source of truth for ir_query fields (used by evaluator & schema).
var IRQueryFields = []IRFieldInfo{
	{Name: "loc", Level: "file", Desc: "文件源码行数"},
	{Name: "bytes", Level: "file", Desc: "文件字节数"},
	{Name: "kb", Level: "file", Desc: "文件体积（KB）"},
	{Name: "branches", Level: "file", Desc: "文件控制流分支数"},
	{Name: "imports", Level: "file", Desc: "文件 import 语句数"},
	{Name: "routes", Level: "file", Desc: "文件暴露的 HTTP 路由数"},
	{Name: "tables", Level: "file", Desc: "文件声明的数据表/实体数"},
	{Name: "hookStates", Level: "file", Desc: "React useState 计数"},
	{Name: "hookRefs", Level: "file", Desc: "React useRef 计数"},
	{Name: "hookStateTotal", Level: "file", Desc: "React useState + useRef 总数"},
	{Name: "hookEffects", Level: "file", Desc: "React useEffect 计数"},
	{Name: "testCases", Level: "file", Desc: "AST 静态测试用例数"},
	{Name: "debtMarkers", Level: "file", Desc: "代码债务注释标记数"},
	{Name: "testSkips", Level: "file", Desc: "跳过测试标记数"},
	{Name: "findings", Level: "file", Desc: "文件内匹配的 AST 规则发现数（支持 rulePrefix/severity）"},
	{Name: "files", Level: "file", Desc: "匹配文件计数（每文件为 1）"},
	{Name: "funcLoc", Level: "func", Desc: "每个被追踪函数的行数（配合 min/max/count/p95）"},
	{Name: "funcBranches", Level: "func", Desc: "每个被追踪函数的控制流分支数"},
	{Name: "classFields", Level: "class", Desc: "每个类/实体的字段数"},
	{Name: "modFanIn", Level: "module", Desc: "外层模块总入度"},
	{Name: "modFanOut", Level: "module", Desc: "外层模块总出度"},
	{Name: "modNetIn", Level: "module", Desc: "外层模块净耦合入度"},
	{Name: "modNetOut", Level: "module", Desc: "外层模块净耦合出度"},
	{Name: "modLoc", Level: "module", Desc: "外层模块业务代码行数"},
	{Name: "modFiles", Level: "module", Desc: "外层模块业务文件数"},
}

func isValidIRField(field string) bool {
	for _, f := range IRQueryFields {
		if f.Name == field {
			return true
		}
	}
	return false
}

// EvalIRProbes evaluates all pure in-memory ir_query and dep_guard probes against FileIR & OuterTopology.
// It touches neither disk nor subprocesses, so it runs identically in historical replay, check, and judge.
func EvalIRProbes(files map[string]*lang.FileIR, outer graph.OuterTopology, spec *RepoSpec) *ProbeRunResult {
	res := &ProbeRunResult{
		Metrics: map[string]float64{},
		Items:   map[string]map[string]float64{},
	}
	if spec == nil || len(spec.Probes) == 0 {
		return res
	}
	var cachedEdgesBiz, cachedEdgesAll []graph.FileImportEdge
	hasBizEdges, hasAllEdges := false, false
	getEdges := func(includeTests bool) []graph.FileImportEdge {
		if includeTests {
			if !hasAllEdges {
				cachedEdgesAll = graph.CollectFileImportEdges(files, true)
				hasAllEdges = true
			}
			return cachedEdgesAll
		}
		if !hasBizEdges {
			cachedEdgesBiz = graph.CollectFileImportEdges(files, false)
			hasBizEdges = true
		}
		return cachedEdgesBiz
	}

	for _, p := range spec.Probes {
		if !IsIRProbeKind(p.Kind) {
			continue
		}
		t0 := time.Now()
		var out *ProbeOutput
		var err error
		switch p.Kind {
		case "ir_query":
			out, err = evalIRQueryProbe(files, outer, p)
		case "dep_guard":
			out = evalDepGuardProbe(getEdges(p.Scope != "biz"), p)
		}
		summary := ProbeRunSummary{
			ID:        p.ID,
			Name:      p.Name,
			Kind:      p.Kind,
			Stage:     p.Stage,
			ElapsedMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		}
		if err != nil {
			summary.Error = err.Error()
			res.Runs = append(res.Runs, summary)
			continue
		}
		summary.Metrics = out.Metrics
		summary.FindingCount = len(out.Findings)
		res.Runs = append(res.Runs, summary)
		mergeProbeOutput(res, p, out)
	}
	return res
}

func evalIRQueryProbe(files map[string]*lang.FileIR, outer graph.OuterTopology, p ProbeSpec) (*ProbeOutput, error) {
	field := strings.TrimSpace(p.Field)
	if field == "" {
		field = "loc"
	}
	if !isValidIRField(field) {
		return nil, fmt.Errorf("未知 ir_query 字段 %q", field)
	}
	metricKey := strings.TrimSpace(p.Metric)
	if metricKey == "" {
		metricKey = p.ID
	}

	var allVals []float64
	grouped := map[string][]float64{}
	addSample := func(groupKey string, val float64) {
		if p.Min != nil && val < *p.Min {
			return
		}
		allVals = append(allVals, val)
		if p.GroupBy != "" && groupKey != "" {
			grouped[groupKey] = append(grouped[groupKey], val)
		}
	}

	if strings.HasPrefix(field, "mod") {
		for _, m := range outer.Modules {
			if !matchLangFilter(p.Lang, m.Lang) {
				continue
			}
			if !matchModuleFilter(p.Module, m.ID) {
				continue
			}
			if len(p.Paths) > 0 && !matchAnyPattern(m.ID, p.Paths) {
				continue
			}
			if len(p.Exclude) > 0 && matchAnyPattern(m.ID, p.Exclude) {
				continue
			}
			addSample(m.ID, extractModuleField(m, field))
		}
	} else {
		paths := make([]string, 0, len(files))
		for fp := range files {
			paths = append(paths, fp)
		}
		sort.Strings(paths)
		for _, fp := range paths {
			ir := files[fp]
			if ir == nil || !matchFileScope(p.Scope, ir.IsTest) {
				continue
			}
			if !matchLangFilter(p.Lang, ir.Lang) || !matchModuleFilter(p.Module, ir.Module) {
				continue
			}
			if len(p.Paths) > 0 && !matchAnyPattern(ir.Path, p.Paths) {
				continue
			}
			if len(p.Exclude) > 0 && matchAnyPattern(ir.Path, p.Exclude) {
				continue
			}
			gKey := ir.Path
			if p.GroupBy == "module" {
				gKey = ir.Module
			}
			switch field {
			case "funcLoc":
				for _, fn := range ir.Functions {
					addSample(gKey, float64(fn.LOC))
				}
			case "funcBranches":
				for _, fn := range ir.Functions {
					addSample(gKey, float64(fn.Branches))
				}
			case "classFields":
				for _, cls := range ir.ClassFields {
					addSample(gKey, float64(cls.Fields))
				}
			default:
				addSample(gKey, extractFileField(ir, field, p.RulePrefix, p.Severity))
			}
		}
	}

	out := &ProbeOutput{
		Metrics: map[string]float64{metricKey: aggregateSamples(allVals, p.Agg)},
	}
	if p.GroupBy != "" {
		itemMap := make(map[string]float64, len(grouped))
		for k, vals := range grouped {
			itemMap[k] = aggregateSamples(vals, p.Agg)
		}
		out.Items = map[string]map[string]float64{metricKey: itemMap}
	}
	return out, nil
}

func evalDepGuardProbe(edges []graph.FileImportEdge, p ProbeSpec) *ProbeOutput {
	metricKey := strings.TrimSpace(p.Metric)
	if metricKey == "" {
		metricKey = p.ID
	}
	rule := strings.TrimSpace(p.Rule)
	if rule == "" {
		rule = "dep/" + p.ID
	}
	sev := lang.SeverityHard
	switch p.Severity {
	case "warn":
		sev = lang.SeverityWarn
	case "info":
		sev = lang.SeverityInfo
	}

	seen := map[string]bool{}
	var findings []lang.Finding
	groupCounts := map[string]float64{}

	for _, e := range edges {
		if !matchLangFilter(p.Lang, e.Lang) {
			continue
		}
		if len(p.Exclude) > 0 && matchAnyPattern(e.FromFile, p.Exclude) {
			continue
		}
		if len(p.From) > 0 && !matchAnyPattern(e.FromFile, p.From) && !matchAnyPattern(e.FromMod, p.From) {
			continue
		}
		if len(p.Forbid) == 0 {
			continue
		}
		matchedTarget := ""
		switch {
		case e.ToFile != "" && matchAnyPattern(e.ToFile, p.Forbid):
			matchedTarget = e.ToFile
		case e.ToMod != "" && matchAnyPattern(e.ToMod, p.Forbid):
			matchedTarget = e.ToMod
		case e.RawImport != "" && matchAnyPattern(e.RawImport, p.Forbid):
			matchedTarget = e.RawImport
		default:
			continue
		}
		dedup := e.FromFile + "->" + matchedTarget
		if seen[dedup] {
			continue
		}
		seen[dedup] = true
		findings = append(findings, lang.Finding{
			Rule:     rule,
			Severity: sev,
			Lang:     e.Lang,
			File:     e.FromFile,
			Line:     1,
			Symbol:   matchedTarget,
			Detail:   fmt.Sprintf("禁止依赖 %s（来自 %s）", matchedTarget, e.FromMod),
		})
		if p.GroupBy == "file" {
			groupCounts[e.FromFile]++
		} else if p.GroupBy == "module" {
			groupCounts[e.FromMod]++
		}
	}

	out := &ProbeOutput{
		Metrics:  map[string]float64{metricKey: float64(len(findings))},
		Findings: findings,
	}
	if p.GroupBy != "" {
		out.Items = map[string]map[string]float64{metricKey: groupCounts}
	}
	return out
}

func extractFileField(ir *lang.FileIR, field, rulePrefix, sev string) float64 {
	switch field {
	case "loc":
		return float64(ir.LOC)
	case "bytes":
		return float64(ir.Bytes)
	case "kb":
		return math.Round(float64(ir.Bytes)/1024.0*100) / 100
	case "branches":
		return float64(ir.Branches)
	case "imports":
		return float64(len(ir.Imports))
	case "routes":
		return float64(len(ir.Routes))
	case "tables":
		return float64(len(ir.Tables))
	case "hookStates":
		return float64(ir.HookStates)
	case "hookRefs":
		return float64(ir.HookRefs)
	case "hookStateTotal":
		return float64(ir.HookStates + ir.HookRefs)
	case "hookEffects":
		return float64(ir.HookEffects)
	case "testCases":
		return float64(ir.TestCases)
	case "debtMarkers":
		return float64(ir.DebtMarkers)
	case "testSkips":
		return float64(ir.TestSkips)
	case "files":
		return 1
	case "findings":
		n := 0
		rp := strings.ToLower(strings.TrimSpace(rulePrefix))
		for _, f := range ir.Findings {
			if rp != "" && !strings.HasPrefix(strings.ToLower(f.Rule), rp) {
				continue
			}
			if sev != "" && string(f.Severity) != sev {
				continue
			}
			n++
		}
		return float64(n)
	}
	return 0
}

func extractModuleField(m graph.ModuleNode, field string) float64 {
	switch field {
	case "modFanIn":
		return float64(m.FanIn)
	case "modFanOut":
		return float64(m.FanOut)
	case "modNetIn":
		return float64(m.NetIn)
	case "modNetOut":
		return float64(m.NetOut)
	case "modLoc":
		return float64(m.LOC)
	case "modFiles":
		return float64(m.Files)
	}
	return 0
}

func aggregateSamples(vals []float64, agg string) float64 {
	if len(vals) == 0 {
		return 0
	}
	var out float64
	switch agg {
	case "count":
		out = float64(len(vals))
	case "max":
		out = vals[0]
		for _, v := range vals[1:] {
			if v > out {
				out = v
			}
		}
	case "avg":
		sum := 0.0
		for _, v := range vals {
			sum += v
		}
		out = sum / float64(len(vals))
	case "p95":
		cp := append([]float64(nil), vals...)
		sort.Float64s(cp)
		idx := int(math.Ceil(float64(len(cp))*0.95)) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		out = cp[idx]
	default: // sum
		for _, v := range vals {
			out += v
		}
	}
	return math.Round(out*1000) / 1000
}

func matchFileScope(scope string, isTest bool) bool {
	switch scope {
	case "test":
		return isTest
	case "all":
		return true
	default:
		return !isTest
	}
}

func matchLangFilter(filter, got string) bool {
	if filter == "" || filter == "all" {
		return true
	}
	if got == "tsx" {
		got = "ts"
	}
	return strings.EqualFold(filter, got)
}

func matchModuleFilter(prefix, mod string) bool {
	p := strings.TrimSuffix(strings.TrimSpace(prefix), "/")
	if p == "" {
		return true
	}
	return mod == p || strings.HasPrefix(mod, p+"/") || strings.HasPrefix(mod, p+".")
}

func matchAnyPattern(target string, patterns []string) bool {
	t := strings.TrimPrefix(strings.TrimSpace(target), "./")
	if t == "" {
		return false
	}
	for _, raw := range patterns {
		pat := strings.TrimPrefix(strings.TrimSpace(raw), "./")
		if pat == "" {
			continue
		}
		if t == pat || strings.HasPrefix(t, strings.TrimSuffix(pat, "/")+"/") && !strings.ContainsAny(pat, "*?[") {
			return true
		}
		if matchDoublestar(pat, t) {
			return true
		}
	}
	return false
}
