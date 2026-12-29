package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type SubsystemGrowth struct {
	Module   string  `json:"module"`
	Lang     string  `json:"lang"`
	Files    int     `json:"files"`
	LOC      int     `json:"loc"`
	DeltaLOC int     `json:"deltaLoc"`
	DeltaPct float64 `json:"deltaPct"`
}

type FixHotspot struct {
	Path        string `json:"path"`
	Lang        string `json:"lang"`
	FixCount    int    `json:"fixCount"`
	ReworkCount int    `json:"reworkCount"`
	TotalCount  int    `json:"totalCount"`
	LOC         int    `json:"loc"`
}

type RatchetFileRow struct {
	Path     string `json:"path"`
	Lang     string `json:"lang"`
	LOC      int    `json:"loc"`
	Limit    int    `json:"limit"`
	Headroom int    `json:"headroom"`
}

type EvoTarget struct {
	Kind     string   `json:"kind"` // hard-ast | cycle-module | ratchet-tight | rework-hotspot | conserved-spike
	Rule     string   `json:"rule,omitempty"`
	Severity string   `json:"severity"`
	Path     string   `json:"path"`
	Line     int      `json:"line,omitempty"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
}

type RuleCount struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Lang     string `json:"lang"`
	Count    int    `json:"count"`
}

type EvoReport struct {
	Ratchet struct {
		HasFile      bool             `json:"hasFile"`
		FileBuffer   int              `json:"fileBuffer"`
		ExemptFiles  int              `json:"exemptFiles"`
		Monoliths    int              `json:"monoliths"`
		HeadroomZero int              `json:"headroomZero"`
		Files        []RatchetFileRow `json:"files"`
	} `json:"ratchet"`
	Targets       []EvoTarget  `json:"targets"`
	FixHotspots   []FixHotspot `json:"fixHotspots"`
	RuleBreakdown []RuleCount  `json:"ruleBreakdown"`
	Meta          struct {
		ActiveRules     int `json:"activeRules"`
		HardFindings    int `json:"hardFindings"`
		WarnFindings    int `json:"warnFindings"`
		CycleNodes      int `json:"cycleNodes"`
		FixHotspotCount int `json:"fixHotspotCount"`
		BenchCount      int `json:"benchCount"`
		CICount         int `json:"ciCount"`
	} `json:"meta"`
}

func buildSubsystemGrowth(baseModLOC map[string]int, curFiles map[string]*lang.FileIR) []SubsystemGrowth {
	curModLOC := map[string]int{}
	curModFiles := map[string]int{}
	curModLang := map[string]string{}
	for _, ir := range curFiles {
		if ir.IsTest {
			continue
		}
		l := lang.CanonicalLang(ir.Lang)
		curModLOC[ir.Module] += ir.LOC
		curModFiles[ir.Module]++
		curModLang[ir.Module] = l
	}
	out := make([]SubsystemGrowth, 0, len(curModLOC))
	for mod, loc := range curModLOC {
		base := baseModLOC[mod]
		delta := loc - base
		pct := 0.0
		if base > 0 {
			pct = float64(int(float64(delta)/float64(base)*1000)) / 10
		} else if delta > 0 {
			pct = 100
		}
		out = append(out, SubsystemGrowth{
			Module: mod, Lang: curModLang[mod], Files: curModFiles[mod],
			LOC: loc, DeltaLOC: delta, DeltaPct: pct,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeltaLOC != out[j].DeltaLOC {
			return out[i].DeltaLOC > out[j].DeltaLOC
		}
		return out[i].LOC > out[j].LOC
	})
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func buildEvoReport(
	repoPath string,
	curFiles map[string]*lang.FileIR,
	headMetrics graph.SnapshotMetrics,
	outer graph.OuterTopology,
	findings []lang.Finding,
	fixHotspots []FixHotspot,
	latestCommit store.CommitMetrics,
) EvoReport {
	var evo EvoReport
	evo.Meta.ActiveRules = 16
	evo.Meta.HardFindings = headMetrics.HardFindings
	evo.Meta.WarnFindings = headMetrics.WarnFindings
	evo.Meta.CycleNodes = headMetrics.CycleNodes
	evo.Meta.FixHotspotCount = len(fixHotspots)

	// 1. Load ratchet file if present (.catscoop.ratchet.json or scripts/health/ratchet.json)
	var ratchet *Ratchet
	for _, rel := range []string{DefaultRatchetFile, "scripts/health/ratchet.json"} {
		p := filepath.Join(repoPath, rel)
		if _, err := os.Stat(p); err == nil {
			if r, err := LoadRatchet(p); err == nil {
				ratchet = r
				evo.Ratchet.HasFile = true
				break
			}
		}
	}
	buf := 50
	newMax := 800
	if ratchet != nil {
		if ratchet.Limits.FileBuffer > 0 {
			buf = ratchet.Limits.FileBuffer
		}
		if ratchet.Limits.NewFileMaxLOC > 0 {
			newMax = ratchet.Limits.NewFileMaxLOC
		}
	}
	evo.Ratchet.FileBuffer = buf
	evo.Ratchet.Monoliths = headMetrics.MonolithFiles

	var rRows []RatchetFileRow
	if ratchet != nil && len(ratchet.Files) > 0 {
		evo.Ratchet.ExemptFiles = len(ratchet.Files)
		for p, base := range ratchet.Files {
			ir := curFiles[p]
			if ir == nil {
				continue
			}
			lim := base + buf
			hr := lim - ir.LOC
			if hr <= 5 {
				evo.Ratchet.HeadroomZero++
			}
			l := ir.Lang
			if l == "tsx" {
				l = "ts"
			}
			rRows = append(rRows, RatchetFileRow{Path: p, Lang: l, LOC: ir.LOC, Limit: lim, Headroom: hr})
		}
	} else {
		// Virtual ratchet view against default 800-LOC threshold when repo hasn't initialized ratchet yet
		for _, ir := range curFiles {
			if ir.IsTest || ir.LOC <= newMax {
				continue
			}
			hr := newMax - ir.LOC
			evo.Ratchet.HeadroomZero++
			l := ir.Lang
			if l == "tsx" {
				l = "ts"
			}
			rRows = append(rRows, RatchetFileRow{Path: ir.Path, Lang: l, LOC: ir.LOC, Limit: newMax, Headroom: hr})
		}
	}
	sort.Slice(rRows, func(i, j int) bool {
		if rRows[i].Headroom != rRows[j].Headroom {
			return rRows[i].Headroom < rRows[j].Headroom
		}
		return rRows[i].LOC > rRows[j].LOC
	})
	if len(rRows) > 20 {
		rRows = rRows[:20]
	}
	evo.Ratchet.Files = rRows

	// 2. AST rule breakdown
	type rk struct{ rule, sev, lang string }
	ruleCounts := map[rk]int{}
	for _, f := range findings {
		l := lang.CanonicalLang(f.Lang)
		ruleCounts[rk{f.Rule, string(f.Severity), l}]++
	}
	for k, c := range ruleCounts {
		evo.RuleBreakdown = append(evo.RuleBreakdown, RuleCount{Rule: k.rule, Severity: k.sev, Lang: k.lang, Count: c})
	}
	sevRank := map[string]int{"hard": 0, "warn": 1, "info": 2}
	sort.Slice(evo.RuleBreakdown, func(i, j int) bool {
		if sevRank[evo.RuleBreakdown[i].Severity] != sevRank[evo.RuleBreakdown[j].Severity] {
			return sevRank[evo.RuleBreakdown[i].Severity] < sevRank[evo.RuleBreakdown[j].Severity]
		}
		if evo.RuleBreakdown[i].Count != evo.RuleBreakdown[j].Count {
			return evo.RuleBreakdown[i].Count > evo.RuleBreakdown[j].Count
		}
		return evo.RuleBreakdown[i].Rule < evo.RuleBreakdown[j].Rule
	})

	// 3. Deterministic next-evolution targets (prioritized, zero fake composite score)
	var targets []EvoTarget
	seenTarget := map[string]bool{}
	pushTarget := func(t EvoTarget) {
		k := t.Kind + ":" + t.Path
		if seenTarget[k] || len(targets) >= 12 {
			return
		}
		seenTarget[k] = true
		targets = append(targets, t)
	}

	// Tier 0: Hard AST findings
	for _, f := range findings {
		if f.Severity != lang.SeverityHard {
			continue
		}
		pushTarget(EvoTarget{
			Kind: "hard-ast", Rule: f.Rule, Severity: "hard", Path: f.File, Line: f.Line,
			Reason:   fmt.Sprintf("命中 AST 硬红线 [%s]", f.Rule),
			Evidence: []string{f.Detail},
		})
	}
	// Tier 0: Module cycles
	for _, cyc := range outer.Cycles {
		if len(cyc) < 2 {
			continue
		}
		pushTarget(EvoTarget{
			Kind: "cycle-module", Severity: "hard", Path: cyc[0],
			Reason:   fmt.Sprintf("模块强连通循环依赖（涉及 %d 个模块）", len(cyc)),
			Evidence: []string{fmt.Sprintf("%v", cyc)},
		})
	}
	// Tier 1: Tight/exceeded ratchet headroom
	for _, rf := range rRows {
		if rf.Headroom <= 15 {
			pushTarget(EvoTarget{
				Kind: "ratchet-tight", Severity: "warn", Path: rf.Path,
				Reason:   fmt.Sprintf("单文件体积触达/超出棘轮水位（%d / %d 行）", rf.LOC, rf.Limit),
				Evidence: []string{fmt.Sprintf("余量 %d 行，先排查可删旧逻辑或可合并分支，再决定是否按职责拆分", rf.Headroom)},
			})
		}
	}
	// Tier 2: Rework/fix hotspots
	for _, fh := range fixHotspots {
		if fh.FixCount >= 3 || fh.ReworkCount >= 2 {
			pushTarget(EvoTarget{
				Kind: "rework-hotspot", Severity: "warn", Path: fh.Path,
				Reason:   fmt.Sprintf("近 100 提交高频返修热点（修复 %d 次 · 短期覆写 %d 次）", fh.FixCount, fh.ReworkCount),
				Evidence: []string{fmt.Sprintf("当前 %d 行 · 总触碰 %d 次，疑似补丁链聚集区", fh.LOC, fh.TotalCount)},
			})
		}
	}
	// Tier 2: Conserved spike
	if latestCommit.ChurnRate >= 15 || latestCommit.Mass20 >= 6000 {
		pushTarget(EvoTarget{
			Kind: "conserved-spike", Severity: "warn", Path: ".",
			Reason:   "近期守恒量陡增预警",
			Evidence: []string{fmt.Sprintf("20提交业务净增 %+d 行 · 物理短期覆写率 %.1f%%", latestCommit.Mass20, latestCommit.ChurnRate)},
		})
	}

	evo.Targets = targets
	if len(fixHotspots) > 15 {
		fixHotspots = fixHotspots[:15]
	}
	evo.FixHotspots = fixHotspots
	return evo
}
