package engine

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// FormatProveReport renders ProveReport as text | json | markdown.
func FormatProveReport(rep *ProveReport, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
		return formatProveText(rep), nil
	case "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		return string(b) + "\n", err
	case "markdown", "md":
		return formatProveMarkdown(rep), nil
	default:
		return "", fmt.Errorf("不支持的输出格式 %q（可选 text | json | markdown）", format)
	}
}

func formatProveText(rep *ProveReport) string {
	var b strings.Builder
	c := rep.Coverage
	fmt.Fprintf(&b, "[catscoop:prove] %s (%s) · %s..%s (%d 提交 · H=%d 中位 %.1f 天 · %.0fms)\n\n",
		filepath.Base(rep.RootDir), rep.Branch, c.FromDate, c.ToDate, c.TotalCommits, c.HorizonCommits, c.MedianHorizonDays, rep.ElapsedMs)

	fmt.Fprintf(&b, "1. 成熟提交后续修复关联率（统一门槛 ≥%d 新增业务行 · 每笔提交至多计 1 次 · 已剔除尾部 %d 笔未成熟提交）\n",
		rep.Linkage.MinAddLines, c.TailExcludedCommits)
	writeLinkageGroupText(&b, "非修复改动", rep.Linkage.NonFix)
	writeLinkageGroupText(&b, "修复改动  ", rep.Linkage.Fix)
	if rep.Linkage.Refactor.Mature > 0 {
		writeLinkageGroupText(&b, "重构改动  ", rep.Linkage.Refactor)
	}

	fmt.Fprintf(&b, "\n2. 候选修复跨模块占比（复用 FileIR.Module）\n")
	if !rep.CrossModule.Estimable {
		b.WriteString("   不可估计（无可完整映射的业务修复提交）\n")
	} else {
		fmt.Fprintf(&b, "   跨模块修复：%s (%d/%d) · 均值 %.2f 模块 · 中位 %.1f 模块\n",
			fmtPctPtr(rep.CrossModule.SharePct), rep.CrossModule.MultiModuleFixes, rep.CrossModule.MappedFixes,
			rep.CrossModule.AvgModules, rep.CrossModule.MedianModules)
		for i, cm := range rep.CrossModule.Commits {
			if i >= 5 {
				fmt.Fprintf(&b, "   ... 其余 %d 笔详见 --json\n", len(rep.CrossModule.Commits)-5)
				break
			}
			fmt.Fprintf(&b, "   - %s %s [%s] %s\n", cm.SHA, cm.Date, strings.Join(cm.Modules, ", "), truncateStr(cm.Subject, 64))
		}
	}

	if rep.Era != nil {
		fmt.Fprintf(&b, "\n   [时期对照 · 切分点 %s %s (%s)]\n", rep.Era.SplitSHA, rep.Era.SplitDate, rep.Era.SplitSource)
		if rep.Era.LinkageEstimable {
			fmt.Fprintf(&b, "   - 非修复关联率（共同规模加权）：前 %s（原始 %d/%d） → 后 %s（原始 %d/%d）\n",
				fmtPctPtr(rep.Era.Pre.StdRatePct), rep.Era.Pre.LinkedNonFix, rep.Era.Pre.MatureNonFix,
				fmtPctPtr(rep.Era.Post.StdRatePct), rep.Era.Post.LinkedNonFix, rep.Era.Post.MatureNonFix)
		} else {
			fmt.Fprintf(&b, "   - 非修复关联率：不可估计（%s）\n", rep.Era.LinkageReason)
		}
		if rep.Era.CrossModuleEstimable {
			fmt.Fprintf(&b, "   - 跨模块修复占比：前 %s (%d/%d) → 后 %s (%d/%d)\n",
				fmtPctPtr(rep.Era.Pre.CrossModulePct), rep.Era.Pre.MultiModuleFixes, rep.Era.Pre.MappedFixes,
				fmtPctPtr(rep.Era.Post.CrossModulePct), rep.Era.Post.MultiModuleFixes, rep.Era.Post.MappedFixes)
		} else {
			fmt.Fprintf(&b, "   - 跨模块修复占比：不可估计（%s）\n", rep.Era.CrossModuleReason)
		}
	}

	fmt.Fprintf(&b, "\n3. 证据覆盖与边界（分类器 %s）\n", c.ClassifierVersion)
	fmt.Fprintf(&b, "   版本区间：%s..%s · 候选修复：%d (%.1f%%, 分布 %s)\n",
		c.FromSHA, c.ToSHA, c.CandidateFixes, c.CandidateFixPct, formatFixKinds(c.FixKinds))
	fmt.Fprintf(&b, "   业务修复：%d · 已回溯：%d · 仅新增无删行：%d · 跳过大修复：%d · 截断文件：%d · 同文件搬运过滤：%d 行 · 模块缺失：%d\n",
		c.BusinessFixes, c.TracedFixes, c.AddOnlyFixes, c.SkippedLargeFixes, c.TruncatedHunkFiles, c.SameFileMoveLinesFiltered, c.UnmappedModuleFixes)
	for _, w := range c.Warnings {
		fmt.Fprintf(&b, "   WARN %s\n", w)
	}
	return b.String()
}

func writeLinkageGroupText(b *strings.Builder, label string, g LinkageGroup) {
	if g.Mature == 0 {
		fmt.Fprintf(b, "   %s：不可估计 (0/0)\n", label)
		return
	}
	parts := make([]string, 0, len(g.Buckets))
	for _, bk := range g.Buckets {
		parts = append(parts, fmt.Sprintf("%s行 %s(%d/%d)", bk.Bucket, fmtPctPtr(bk.RatePct), bk.Linked, bk.Mature))
	}
	fmt.Fprintf(b, "   %s：%s (%d/%d) | 分层：%s\n", label, fmtPctPtr(g.RatePct), g.Linked, g.Mature, strings.Join(parts, " · "))
}

func formatProveMarkdown(rep *ProveReport) string {
	var b strings.Builder
	c := rep.Coverage
	fmt.Fprintf(&b, "## CatScoop 稳定性证据报告 · %s\n\n", filepath.Base(rep.RootDir))
	fmt.Fprintf(&b, "- 区间：`%s..%s`（%s 至 %s，%d 笔第一父链提交） · 观察窗：`H=%d`（中位 `%.1f` 天） · 分类器：`%s`\n\n",
		c.FromSHA, c.ToSHA, c.FromDate, c.ToDate, c.TotalCommits, c.HorizonCommits, c.MedianHorizonDays, c.ClassifierVersion)
	b.WriteString("### 1. 成熟提交后续修复关联率\n\n")
	b.WriteString("| 分组 | 规模档位（新增业务行） | 成熟提交 | 后续关联 | 关联率 |\n|---|---:|---:|---:|---:|\n")
	for _, row := range []struct {
		name string
		g    LinkageGroup
	}{{"非修复改动", rep.Linkage.NonFix}, {"修复改动", rep.Linkage.Fix}} {
		fmt.Fprintf(&b, "| %s | 合计 (≥%d) | %d | %d | %s |\n", row.name, rep.Linkage.MinAddLines, row.g.Mature, row.g.Linked, fmtPctPtr(row.g.RatePct))
		for _, bk := range row.g.Buckets {
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %s |\n", row.name, bk.Bucket, bk.Mature, bk.Linked, fmtPctPtr(bk.RatePct))
		}
	}
	b.WriteString("\n### 2. 候选修复跨模块占比\n\n")
	if !rep.CrossModule.Estimable {
		b.WriteString("不可估计（无可完整映射的业务修复提交）。\n")
	} else {
		fmt.Fprintf(&b, "- 跨模块占比：**%s**（`%d/%d`） · 均值 `%.2f` 模块 · 中位 `%.1f` 模块\n",
			fmtPctPtr(rep.CrossModule.SharePct), rep.CrossModule.MultiModuleFixes, rep.CrossModule.MappedFixes,
			rep.CrossModule.AvgModules, rep.CrossModule.MedianModules)
	}
	if rep.Era != nil {
		fmt.Fprintf(&b, "\n### 时期对照（%s %s · %s）\n\n", rep.Era.SplitSHA, rep.Era.SplitDate, rep.Era.SplitSource)
		if rep.Era.LinkageEstimable {
			fmt.Fprintf(&b, "- 非修复关联率（共同规模加权）：前 **%s**（%d/%d） → 后 **%s**（%d/%d）\n",
				fmtPctPtr(rep.Era.Pre.StdRatePct), rep.Era.Pre.LinkedNonFix, rep.Era.Pre.MatureNonFix,
				fmtPctPtr(rep.Era.Post.StdRatePct), rep.Era.Post.LinkedNonFix, rep.Era.Post.MatureNonFix)
		} else {
			fmt.Fprintf(&b, "- 非修复关联率：不可估计（%s）\n", rep.Era.LinkageReason)
		}
		if rep.Era.CrossModuleEstimable {
			fmt.Fprintf(&b, "- 跨模块修复占比：前 **%s**（%d/%d） → 后 **%s**（%d/%d）\n",
				fmtPctPtr(rep.Era.Pre.CrossModulePct), rep.Era.Pre.MultiModuleFixes, rep.Era.Pre.MappedFixes,
				fmtPctPtr(rep.Era.Post.CrossModulePct), rep.Era.Post.MultiModuleFixes, rep.Era.Post.MappedFixes)
		} else {
			fmt.Fprintf(&b, "- 跨模块修复占比：不可估计（%s）\n", rep.Era.CrossModuleReason)
		}
	}
	b.WriteString("\n### 3. 证据覆盖与边界\n\n")
	fmt.Fprintf(&b, "- 候选修复：`%d`（`%.1f%%`，%s） · 业务修复：`%d` · 已回溯：`%d` · 仅新增：`%d` · 跳过大修复：`%d` · 同文件搬运过滤：`%d` 行 · 模块缺失：`%d`\n",
		c.CandidateFixes, c.CandidateFixPct, formatFixKinds(c.FixKinds), c.BusinessFixes, c.TracedFixes, c.AddOnlyFixes,
		c.SkippedLargeFixes, c.SameFileMoveLinesFiltered, c.UnmappedModuleFixes)
	for _, w := range c.Warnings {
		fmt.Fprintf(&b, "- ⚠️ %s\n", w)
	}
	return b.String()
}

func formatFixKinds(kinds map[string]int) string {
	if len(kinds) == 0 {
		return "无"
	}
	keys := make([]string, 0, len(kinds))
	for k := range kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, kinds[k]))
	}
	return strings.Join(parts, ", ")
}

func fmtPctPtr(p *float64) string {
	if p == nil {
		return "不可估计"
	}
	return fmt.Sprintf("%.1f%%", *p)
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
