package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

const maxGuidanceHints = 3

// GuidanceHint is a deduplicated, scenario-specific prompt hint emitted alongside
// diagnostics so Agents default to subtraction & upstream cleanup rather than patches.
type GuidanceHint struct {
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Hint     string   `json:"hint"`
	Triggers []string `json:"triggers,omitempty"`
}

type guideFamily struct {
	category string
	title    string
	hint     string
	exact    []string
	prefixes []string
	suffixes []string
}

// guideFamilies defines the orthogonal built-in rot families in priority order.
var guideFamilies = []guideFamily{
	{
		category: "hard-safety",
		title:    "先修根因慎豁免",
		hint:     "优先从根因修复（批处理、移出循环、配对释放或明确错误处理）；仅确属设计意图时才用 `// catscoop:allow <理由>`，不要顺手豁免消告警。",
		exact:    []string{"hard-ast-findings", "hard-ast", "hardFindings", "python/mutable-default-arg", "swift/force-try"},
		suffixes: []string{"/loop-sql-query", "/loop-regexp-compile", "/loop-subprocess", "/loop-string-concat", "/loop-dao-call", "/ticker-no-stop", "/effect-no-cleanup", "/lifecycle-no-cleanup", "/unguarded-claim", "/tx-non-public", "/tx-no-rollback", "/empty-catch", "/bare-except", "/empty-except"},
	},
	{
		category: "state-sprawl",
		title:    "收拢状态源",
		hint:     "先审视能否删减状态层、将多份可变状态归一为单一真源或收敛布尔开关，禁止在旧结构外继续叠锁、缓存或兜底标志位。",
		exact:    []string{"state-sprawl", "legacy-web-states-growth", "new-web-states"},
		suffixes: []string{"/dual-state-fallback", "/flag-explosion", "/state-overload"},
	},
	{
		category: "dep-boundary",
		title:    "上游收口边界",
		hint:     "优先把共享类型或纯逻辑下沉、删除多余跨层调用；不要用空壳桥接层、重导出桶文件或旁路接口掩盖循环与越权依赖。",
		exact:    []string{"coupling-edges", "couplingEdges", "cycle-nodes", "cycleNodes", "cycle-module", "layer-violations", "layerViolations", "layer-violation", "depEdges", "java/controller-direct-dao", "ts/barrel-star-reexport"},
		prefixes: []string{"dep/", "arch/"},
	},
	{
		category: "size-bloat",
		title:    "先减法再拆分",
		hint:     "先找可删除的旧分支、死代码、兼容层或可表驱动合并的重复逻辑；仅职责确实正交时再按边界拆分，不要为绕开行数水位机械切文件或压行。",
		exact:    []string{"legacy-file-growth", "new-file-size", "legacy-func-growth", "new-long-func", "legacy-file-bytes-growth", "new-file-bytes", "ratchet-tight", "hotspot", "monolithFiles", "longFuncs", "wFileLoc", "branches", "bizLoc"},
		suffixes: []string{"/wide-class", "/wide-struct", "/wide-type"},
	},
	{
		category: "dup-rework",
		title:    "停手补丁链",
		hint:     "先检查旧假设是否失效并停手局部打补丁，把同构逻辑收拢到最薄的共享路径；避免复制粘贴或造过重的新抽象。",
		exact:    []string{"dup-lines", "dupLines", "duplicate", "rework-hotspot", "conserved-spike", "debt-markers", "debtMarkers", "rust/todo-macro"},
	},
	{
		category: "test-guard",
		title:    "守住行为契约",
		hint:     "保持外部行为与不变量验证覆盖，优先复用表驱动和共享夹具，不靠删核心测试或 skip 测试来凑指标通过。",
		exact:    []string{"testCases", "testSkips", "go-serial-tests", "go/serial-test"},
	},
}

const defaultCustomGuideHint = "优先从源头削减指标，禁止手动放宽 `.catscoop.ratchet.json` 水位或用表面技巧绕过检测。"

type customGuideEntry struct{ title, hint string }

type guidanceBuilder struct {
	custom  map[string]customGuideEntry
	buckets map[string]*GuidanceHint
	order   []string
}

func newGuidanceBuilder(spec *RepoSpec) *guidanceBuilder {
	b := &guidanceBuilder{
		custom:  map[string]customGuideEntry{},
		buckets: map[string]*GuidanceHint{},
	}
	if spec == nil {
		return b
	}
	put := func(key, title, fallback, hint string) {
		if key == "" || hint == "" {
			return
		}
		if _, exists := b.custom[key]; exists {
			return
		}
		if title == "" {
			title = fallback
		}
		b.custom[key] = customGuideEntry{title: title, hint: hint}
	}
	for _, m := range spec.Metrics {
		put(m.Key, m.Short, m.Name, strings.TrimSpace(m.Guide))
	}
	for _, p := range spec.Probes {
		g := strings.TrimSpace(p.Guide)
		for _, k := range []string{p.Metric, p.CSSMetric, p.Rule, "probe/" + p.ID, "dep/" + p.ID} {
			put(k, p.Name, p.ID, g)
		}
	}
	return b
}

func (b *guidanceBuilder) add(trigger string) bool {
	trigger = strings.TrimSpace(trigger)
	if trigger == "" {
		return false
	}
	stripped := strings.TrimPrefix(strings.TrimPrefix(trigger, "custom-metric:"), "custom-item:")
	for _, k := range []string{stripped, trigger} {
		if entry, ok := b.custom[k]; ok {
			b.push("custom:"+k, entry.title, entry.hint, trigger)
			return true
		}
	}
	if fam := matchGuideFamily(trigger); fam != nil {
		b.push(fam.category, fam.title, fam.hint, trigger)
		return true
	}
	if stripped != trigger || trigger == "custom-tight" || strings.HasPrefix(trigger, "probe/") {
		b.push("custom", "领域红线收敛", defaultCustomGuideHint, trigger)
		return true
	}
	return false
}

func (b *guidanceBuilder) push(cat, title, hint, trigger string) {
	h := b.buckets[cat]
	if h == nil {
		h = &GuidanceHint{Category: cat, Title: title, Hint: hint}
		b.buckets[cat] = h
		b.order = append(b.order, cat)
	}
	if !slices.Contains(h.Triggers, trigger) {
		h.Triggers = append(h.Triggers, trigger)
	}
}

func (b *guidanceBuilder) build(limit int) []GuidanceHint {
	if len(b.buckets) == 0 {
		return nil
	}
	rankOf := func(cat string) int {
		if strings.HasPrefix(cat, "custom:") {
			return 0
		}
		if idx := slices.IndexFunc(guideFamilies, func(f guideFamily) bool { return f.category == cat }); idx >= 0 {
			return idx + 10
		}
		return 100
	}
	cats := append([]string(nil), b.order...)
	sort.SliceStable(cats, func(i, j int) bool {
		ri, rj := rankOf(cats[i]), rankOf(cats[j])
		if ri != rj {
			return ri < rj
		}
		return cats[i] < cats[j]
	})
	if limit > 0 && len(cats) > limit {
		cats = cats[:limit]
	}
	out := make([]GuidanceHint, 0, len(cats))
	for _, c := range cats {
		h := *b.buckets[c]
		sort.Strings(h.Triggers)
		out = append(out, h)
	}
	return out
}

func matchGuideFamily(trigger string) *guideFamily {
	for i := range guideFamilies {
		f := &guideFamilies[i]
		if slices.Contains(f.exact, trigger) ||
			slices.ContainsFunc(f.prefixes, func(p string) bool { return strings.HasPrefix(trigger, p) }) ||
			slices.ContainsFunc(f.suffixes, func(s string) bool { return strings.HasSuffix(trigger, s) }) {
			return f
		}
	}
	return nil
}

// BuildCheckHints derives concise, deduplicated guidance for failed checks or actionable diff findings.
// Returns nil on clean PASS with no actionable diff findings (zero prompt tax).
func BuildCheckHints(spec *RepoSpec, res GateResult, diffFindings []lang.Finding) []GuidanceHint {
	b := newGuidanceBuilder(spec)
	for _, v := range res.Violations {
		b.add(v.Rule)
	}
	for _, f := range diffFindings {
		if f.Severity == lang.SeverityHard || f.Severity == lang.SeverityWarn {
			b.add(f.Rule)
		}
	}
	return b.build(maxGuidanceHints)
}

// BuildTargetHints derives deduplicated guidance for prioritized refactoring targets.
func BuildTargetHints(spec *RepoSpec, targets []EvoTarget) []GuidanceHint {
	b := newGuidanceBuilder(spec)
	for _, t := range targets {
		if t.Rule == "" || !b.add(t.Rule) {
			b.add(t.Kind)
		}
	}
	return b.build(maxGuidanceHints)
}

// BuildJudgeHints derives anti-patch guidance only when a change is REJECTed.
// PROMOTE and NOOP return nil to keep outputs clean.
func BuildJudgeHints(spec *RepoSpec, rep *JudgeReport, addedRules []string) []GuidanceHint {
	if rep == nil || rep.Verdict != VerdictReject {
		return nil
	}
	b := newGuidanceBuilder(spec)
	for _, r := range addedRules {
		b.add(r)
	}
	if rep.Ratchet != nil {
		for _, v := range rep.Ratchet.Violations {
			b.add(v.Rule)
		}
	}
	for _, d := range rep.Deltas {
		if d.Status != "regressed" || !d.Guard || (d.Key == "warnFindings" && len(addedRules) > 0) {
			continue
		}
		if !b.add(d.Key) && d.Key != "warnFindings" {
			b.add("custom-metric:" + d.Key)
		}
	}
	return b.build(maxGuidanceHints)
}

func addedFindingRules(baseFindings, curFindings []lang.Finding) []string {
	delta := map[string]int{}
	for _, f := range curFindings {
		if f.Severity == lang.SeverityHard || f.Severity == lang.SeverityWarn {
			delta[f.Rule]++
		}
	}
	for _, f := range baseFindings {
		if f.Severity == lang.SeverityHard || f.Severity == lang.SeverityWarn {
			delta[f.Rule]--
		}
	}
	var added []string
	for rule, n := range delta {
		if n > 0 {
			added = append(added, rule)
		}
	}
	sort.Strings(added)
	return added
}

// FilterTargetsBySeverity filters rep.Targets in place to severity >= minSeverity (hard | warn | info)
// and refreshes Total and Hints.
func FilterTargetsBySeverity(rep *TargetsReport, spec *RepoSpec, minSeverity string) error {
	rank := map[string]int{"hard": 3, "warn": 2, "info": 1}
	minSev := strings.ToLower(strings.TrimSpace(minSeverity))
	if minSev == "" {
		minSev = "info"
	}
	threshold, ok := rank[minSev]
	if !ok {
		return fmt.Errorf("不支持的严重度过滤 %q（可选 hard | warn | info）", minSeverity)
	}
	if threshold <= 1 {
		return nil
	}
	filtered := make([]EvoTarget, 0, len(rep.Targets))
	for _, t := range rep.Targets {
		if rank[strings.ToLower(t.Severity)] >= threshold {
			filtered = append(filtered, t)
		}
	}
	rep.Targets = filtered
	rep.Total = len(filtered)
	rep.Hints = BuildTargetHints(spec, filtered)
	return nil
}

// FormatHintsText appends compact HINT lines to CLI text output.
func FormatHintsText(b *strings.Builder, hints []GuidanceHint) {
	for _, h := range hints {
		fmt.Fprintf(b, "  HINT [%s] %s\n", h.Title, h.Hint)
	}
}

// FormatHintsMarkdown appends a compact Markdown guidance section.
func FormatHintsMarkdown(b *strings.Builder, hints []GuidanceHint) {
	if len(hints) == 0 {
		return
	}
	b.WriteString("### 减法与重构引导\n\n")
	for _, h := range hints {
		fmt.Fprintf(b, "- **%s**：%s\n", h.Title, h.Hint)
	}
	b.WriteByte('\n')
}

// FormatTargetsPrompt builds a self-contained, ready-to-feed Agent prompt combining
// concrete targets, scenario-specific subtraction guidance, and hard ratchet verification.
func FormatTargetsPrompt(rep TargetsReport) string {
	if len(rep.Targets) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# CatScoop 防腐化治理任务（%s）\n\n", rep.RootDir)
	b.WriteString("以下靶点由 CatScoop 基于 AST 与单向棘轮确定性检出。硬指标由棘轮与 `catscoop judge` 客观裁决，以下提示仅作方向引导（不限定具体实现）：\n\n")

	b.WriteString("## 优先靶点\n\n")
	for i, t := range rep.Targets {
		loc := t.Path
		if t.Line > 0 {
			loc = fmt.Sprintf("%s:%d", t.Path, t.Line)
		}
		fmt.Fprintf(&b, "%d. **[%s][%s]** `%s` — %s\n", i+1, strings.ToUpper(t.Severity), t.Kind, loc, t.Reason)
		for _, ev := range t.Evidence {
			fmt.Fprintf(&b, "   - %s\n", ev)
		}
	}

	if len(rep.Hints) > 0 {
		b.WriteString("\n## 场景引导（先做减法，不叠补丁）\n\n")
		for _, h := range rep.Hints {
			fmt.Fprintf(&b, "- **%s**：%s\n", h.Title, h.Hint)
		}
	}

	b.WriteString("\n## 验收闭环（硬指标裁决）\n\n")
	b.WriteString("1. 先挑 1–2 个最高杠杆靶点动手，优先删旧逻辑、合并重复通道与收拢上游前提；禁止通过放宽 `.catscoop.ratchet.json`、删核心测试或机械拆文件凑指标。\n")
	b.WriteString("2. 跑通仓库原有测试确认外部行为契约未破。\n")
	b.WriteString("3. 运行 `catscoop check` 与 `catscoop judge --against main` 确认零守卫退步且指标实质改善（退出码 `0` = `PROMOTE`），合入后按需运行 `catscoop ratchet` 单向锁死新水位。\n")
	return b.String()
}
