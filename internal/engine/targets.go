package engine

import (
	"fmt"
	"math"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// TargetsReport is the deterministic, prioritized refactoring worklist for Agents and humans.
type TargetsReport struct {
	RootDir   string             `json:"root"`
	Stage     string             `json:"stage"`
	ElapsedMs float64            `json:"elapsedMs"`
	Total     int                `json:"total"`
	Targets   []EvoTarget        `json:"targets"`
	Hints     []GuidanceHint     `json:"hints,omitempty"`
	vars      map[string]float64 `json:"-"`
}

// CollectTargets ranks the highest-leverage anti-rot targets directly from a live WorkspaceScan.
// Priority order: Tier 0 (hard AST / module cycles / layer violations / ratchet breaches)
// -> Tier 1 (tight ratchet files & long funcs) -> Tier 2 (warn AST / duplicates / top hotspots).
func CollectTargets(scan *WorkspaceScan, ratchet *Ratchet, stage string, top int) TargetsReport {
	if top <= 0 {
		top = 12
	}
	var out []EvoTarget
	seen := map[string]bool{}
	push := func(t EvoTarget) {
		k := t.Kind + ":" + t.Path + ":" + fmt.Sprintf("%d", t.Line)
		if seen[k] || len(out) >= top {
			return
		}
		seen[k] = true
		out = append(out, t)
	}

	// Tier 0: Hard AST / probe findings
	for _, f := range scan.Findings {
		if f.Severity != lang.SeverityHard {
			continue
		}
		push(EvoTarget{
			Kind: "hard-ast", Rule: f.Rule, Severity: "hard", Path: f.File, Line: f.Line,
			Reason:   fmt.Sprintf("命中硬红线 [%s]", f.Rule),
			Evidence: []string{f.Detail},
		})
	}
	// Tier 0: Module cycles & layer violations
	for _, cyc := range scan.OuterTopology.Cycles {
		if len(cyc) < 2 {
			continue
		}
		push(EvoTarget{
			Kind: "cycle-module", Severity: "hard", Path: cyc[0],
			Reason:   fmt.Sprintf("模块强连通循环依赖（%d 个模块）", len(cyc)),
			Evidence: []string{fmt.Sprintf("%v", cyc)},
		})
	}
	for _, lv := range scan.OuterTopology.LayerViolations {
		push(EvoTarget{
			Kind: "layer-violation", Severity: "hard", Path: lv.FromFile,
			Reason:   fmt.Sprintf("基础层反向依赖 %s -> %s", lv.SrcMod, lv.DstMod),
			Evidence: []string{"目标文件：" + lv.ToFile},
		})
	}

	// Tier 1: Ratchet breaches & tight headroom (files, long funcs, custom metrics)
	if ratchet != nil {
		res := EvaluateRatchet(scan, ratchet)
		for _, v := range res.Violations {
			push(EvoTarget{
				Kind: "ratchet-breach", Rule: v.Rule, Severity: "hard", Path: v.Target,
				Reason:   fmt.Sprintf("棘轮超限 [%s]", v.Rule),
				Evidence: []string{v.Message},
			})
		}
		buf := ratchet.Limits.FileBuffer
		type tightFile struct {
			path     string
			loc, lim int
			hr       int
		}
		var tfs []tightFile
		for p, base := range ratchet.Files {
			ir := scan.Files[p]
			if ir == nil {
				continue
			}
			lim := base + buf
			hr := lim - ir.LOC
			if hr <= 25 {
				tfs = append(tfs, tightFile{p, ir.LOC, lim, hr})
			}
		}
		sort.Slice(tfs, func(i, j int) bool { return tfs[i].hr < tfs[j].hr })
		for _, tf := range tfs {
			push(EvoTarget{
				Kind: "ratchet-tight", Severity: "warn", Path: tf.path,
				Reason:   fmt.Sprintf("单文件接近棘轮上限（%d / %d 行）", tf.loc, tf.lim),
				Evidence: []string{fmt.Sprintf("剩余余量 %d 行，先排查可删旧逻辑或可合并分支，再决定是否按职责拆分", tf.hr)},
			})
		}
		for k, capCfg := range ratchet.Custom {
			val, ok := scan.CustomMetrics[k]
			if !ok {
				continue
			}
			var margin float64
			if capCfg.Direction == "higher" {
				margin = val - (capCfg.Limit - capCfg.Buffer)
			} else {
				margin = (capCfg.Limit + capCfg.Buffer) - val
			}
			if margin <= math.Max(1, math.Abs(capCfg.Limit)*0.05) {
				push(EvoTarget{
					Kind: "custom-tight", Rule: "custom-metric:" + k, Severity: "warn", Path: DefaultSpecFile,
					Reason:   fmt.Sprintf("自定义指标 %s 接近棘轮水位（当前 %.3g）", k, val),
					Evidence: []string{fmt.Sprintf("方向 %s · 基线 %.3g · 缓冲 %.3g", capCfg.Direction, capCfg.Limit, capCfg.Buffer)},
				})
			}
		}
	}

	// Tier 2: Warn AST findings (round-robin by rule), cross-file duplicates, top complexity hotspots.
	// Cap warn-ast and duplicates on the first pass when hotspots/duplicates exist so a single noisy
	// warning rule cannot crowd out duplicates and high-score complexity hotspots; backfill leftovers.
	warns := interleaveWarnFindings(scan.Findings)
	rem := top - len(out)
	warnCap := len(warns)
	if (len(scan.Duplicates) > 0 || len(scan.Hotspots) > 0) && rem > 1 {
		warnCap = min(warnCap, max(1, rem/2))
	}
	for _, f := range warns[:warnCap] {
		push(warnFindingTarget(f))
	}
	dupCap := len(scan.Duplicates)
	if len(scan.Hotspots) > 0 && rem > 2 {
		dupCap = min(dupCap, max(1, rem/4))
	}
	for _, d := range scan.Duplicates[:dupCap] {
		push(duplicateTarget(d))
	}
	for _, h := range scan.Hotspots {
		kind := "hotspot"
		if h.Kind == "state-sprawl" {
			kind = "state-sprawl"
		}
		push(EvoTarget{
			Kind: kind, Severity: "info", Path: h.Path, Line: h.Line,
			Reason:   fmt.Sprintf("高复杂度病灶 %s（%s）", h.Symbol, h.Metric),
			Evidence: []string{fmt.Sprintf("语言 %s · 综合分 %d", h.Lang, h.Score)},
		})
	}
	for _, f := range warns[warnCap:] {
		push(warnFindingTarget(f))
	}
	for _, d := range scan.Duplicates[dupCap:] {
		push(duplicateTarget(d))
	}

	vars := BuiltinSnapshotMetricMap(scan.Metrics, scan.CustomMetrics)
	return TargetsReport{
		RootDir:   scan.RootDir,
		Stage:     stage,
		ElapsedMs: scan.ElapsedMs,
		Total:     len(out),
		Targets:   out,
		Hints:     BuildTargetHints(scan.Spec, out, vars),
		vars:      vars,
	}
}

func warnFindingTarget(f lang.Finding) EvoTarget {
	return EvoTarget{
		Kind: "warn-ast", Rule: f.Rule, Severity: "warn", Path: f.File, Line: f.Line,
		Reason:   fmt.Sprintf("AST 警告 [%s]", f.Rule),
		Evidence: []string{f.Detail},
	}
}

func duplicateTarget(d graph.DupPair) EvoTarget {
	return EvoTarget{
		Kind: "duplicate", Severity: "warn", Path: d.FileA, Line: d.SampleLineA,
		Reason:   fmt.Sprintf("跨文件重复 %d 行（占较短文件归一化行数的 %d%%）", d.DupLines, d.ShortFilePct),
		Evidence: []string{fmt.Sprintf("重复对：%s:%d <-> %s:%d", d.FileA, d.SampleLineA, d.FileB, d.SampleLineB)},
	}
}

// interleaveWarnFindings orders warn findings round-robin across rules so no single rule monopolizes Tier 2.
func interleaveWarnFindings(findings []lang.Finding) []lang.Finding {
	byRule := map[string][]lang.Finding{}
	var rules []string
	for _, f := range findings {
		if f.Severity != lang.SeverityWarn {
			continue
		}
		if _, ok := byRule[f.Rule]; !ok {
			rules = append(rules, f.Rule)
		}
		byRule[f.Rule] = append(byRule[f.Rule], f)
	}
	sort.Strings(rules)
	out := make([]lang.Finding, 0)
	for round := 0; ; round++ {
		added := false
		for _, r := range rules {
			if round < len(byRule[r]) {
				out = append(out, byRule[r][round])
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out
}
