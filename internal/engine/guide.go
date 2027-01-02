package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

const (
	maxBuiltinHints    = 3
	maxTotalHints      = 5
	targetsPromptGuide = "targets-prompt"
)

// GuidanceHint is a deduplicated, scenario-specific prompt hint emitted alongside
// diagnostics so Agents default to subtraction & upstream cleanup rather than patches.
type GuidanceHint struct {
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Hint     string   `json:"hint"`
	Triggers []string `json:"triggers,omitempty"`
}

// GuideCategoryInfo documents a built-in guide family exposed by `catscoop schema`.
type GuideCategoryInfo struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	DefaultHint string `json:"defaultHint"`
}

type guideRule struct {
	category string
	title    string
	hint     string
	on       []string
	match    []string
	paths    []string
	when     string
	custom   bool // true for repo-authored guides & inline metric/probe guides
}

// builtinGuideRules defines the orthogonal built-in rot families in priority order.
// Every repo guide, inline metric/probe guide, and built-in family shares this same rule model.
var builtinGuideRules = []guideRule{
	{
		category: "hard-safety",
		title:    "先修根因慎豁免",
		hint:     "优先从根因修复（批处理、移出循环、配对释放或明确错误处理）；仅确属设计意图时才用 `// catscoop:allow <理由>`，不要顺手豁免消告警。",
		match:    []string{"hard-ast-findings", "hard-ast", "hardFindings", "python/mutable-default-arg", "swift/force-try", "*/loop-sql-query", "*/loop-regexp-compile", "*/loop-subprocess", "*/loop-string-concat", "*/loop-dao-call", "*/ticker-no-stop", "*/effect-no-cleanup", "*/lifecycle-no-cleanup", "*/unguarded-claim", "*/tx-non-public", "*/tx-no-rollback", "*/empty-catch", "*/bare-except", "*/empty-except"},
	},
	{
		category: "state-sprawl",
		title:    "收拢状态源",
		hint:     "先审视能否删减状态层、将多份可变状态归一为单一真源、收口锁与写入口或拆独立子包隔离宿主，禁止在旧结构外继续叠锁、缓存、兜底标志位或跨文件裸摸私有状态。",
		match:    []string{"state-sprawl", "shared-state-spread", "new-shared-state", "legacy-shared-state-growth", "new-host-span", "legacy-host-span-growth", "sharedStateSpread", "maxStateFileSpread", "maxHostFileSpread", "legacy-web-states-growth", "new-web-states", "*/dual-state-fallback", "*/flag-explosion", "*/state-overload"},
	},
	{
		category: "dep-boundary",
		title:    "上游收口边界",
		hint:     "优先把共享类型或纯逻辑下沉、删除多余跨层调用；不要用空壳桥接层、重导出桶文件或旁路接口掩盖循环与越权依赖。",
		match:    []string{"coupling-edges", "couplingEdges", "cycle-nodes", "cycleNodes", "cycle-module", "layer-violations", "layerViolations", "layer-violation", "depEdges", "java/controller-direct-dao", "ts/barrel-star-reexport", "dep/**", "arch/**"},
	},
	{
		category: "size-bloat",
		title:    "先减法再拆分",
		hint:     "先找可删除的旧分支、死代码、兼容层或可表驱动合并的重复逻辑；仅职责确实正交时再按边界拆分，不要为绕开行数水位机械切文件或压行。",
		match:    []string{"legacy-file-growth", "new-file-size", "legacy-func-growth", "new-long-func", "legacy-file-bytes-growth", "new-file-bytes", "ratchet-tight", "hotspot", "monolithFiles", "longFuncs", "wFileLoc", "branches", "bizLoc", "*/wide-class", "*/wide-struct", "*/wide-type"},
	},
	{
		category: "dup-rework",
		title:    "停手补丁链",
		hint:     "先检查旧假设是否失效并停手局部打补丁，把同构逻辑收拢到最薄的共享路径；避免复制粘贴或造过重的新抽象。",
		match:    []string{"dup-lines", "dupLines", "duplicate", "rework-hotspot", "conserved-spike", "debt-markers", "debtMarkers", "rust/todo-macro"},
	},
	{
		category: "test-guard",
		title:    "守住行为契约",
		hint:     "保持外部行为与不变量验证覆盖，优先复用表驱动和共享夹具，不靠删核心测试或 skip 测试来凑指标通过。",
		match:    []string{"testCases", "testSkips", "go-serial-tests", "go/serial-test"},
	},
}

var fallbackCustomRule = guideRule{
	category: "custom",
	title:    "领域红线收敛",
	hint:     "优先从源头削减指标，禁止手动放宽 `.catscoop.ratchet.json` 水位或用表面技巧绕过检测。",
	match:    []string{"custom-metric:*", "custom-item:*", "custom-tight", "probe/**"},
}

// BuiltinGuideCategories returns metadata for all built-in overridable guide families.
func BuiltinGuideCategories() []GuideCategoryInfo {
	out := make([]GuideCategoryInfo, 0, len(builtinGuideRules)+1)
	for _, r := range builtinGuideRules {
		out = append(out, GuideCategoryInfo{ID: r.category, Title: r.title, DefaultHint: r.hint})
	}
	out = append(out, GuideCategoryInfo{
		ID:          targetsPromptGuide,
		Title:       "targets --prompt 整段模板覆写",
		DefaultHint: "支持 {{root}} / {{targets}} / {{hints}} / {{rules}} 占位符（建议配合 hintFile 指向仓内 Markdown）",
	})
	return out
}

func isBuiltinGuideFamily(id string) bool {
	return slices.ContainsFunc(builtinGuideRules, func(r guideRule) bool { return r.category == id })
}

func (g GuideSpec) effectiveHint() string {
	return firstNonEmpty(strings.TrimSpace(g.ResolvedHint), strings.TrimSpace(g.Hint))
}

func (g GuideSpec) hasConditions() bool {
	return len(g.Match) > 0 || len(g.Paths) > 0 || strings.TrimSpace(g.When) != ""
}

func (g GuideSpec) appliesTo(event string) bool {
	if len(g.On) == 0 {
		return (g.ID == targetsPromptGuide) == (event == "prompt")
	}
	return slices.Contains(g.On, event)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// GuidanceContext supplies all diagnostic facts evaluated by the unified guidance engine.
type GuidanceContext struct {
	Event    string // check | targets | judge
	Spec     *RepoSpec
	Triggers []string           // hit rule IDs / target kinds / metric keys
	Paths    []string           // changed files or target paths
	Vars     map[string]float64 // snapshot built-in & custom metric values
}

// compileGuideRules merges repo custom guides, inline metric/probe guides, and built-in families
// into a single priority-ordered rule list.
func compileGuideRules(spec *RepoSpec) []guideRule {
	overrides := map[string]GuideSpec{}
	var customRules []guideRule
	if spec != nil {
		for _, g := range spec.Guides {
			if isBuiltinGuideFamily(g.ID) {
				overrides[g.ID] = g
				continue
			}
			if g.Disabled || g.ID == targetsPromptGuide || !g.hasConditions() || g.effectiveHint() == "" {
				continue
			}
			customRules = append(customRules, guideRule{
				category: "guide:" + g.ID,
				title:    firstNonEmpty(g.Title, g.ID),
				hint:     g.effectiveHint(),
				on:       g.On,
				match:    g.Match,
				paths:    g.Paths,
				when:     g.When,
				custom:   true,
			})
		}
		customRules = appendInlineGuides(customRules, spec)
	}

	rules := append([]guideRule(nil), customRules...)
	for _, base := range builtinGuideRules {
		r := base
		if ov, ok := overrides[base.category]; ok {
			if ov.Disabled {
				continue
			}
			r.title = firstNonEmpty(ov.Title, r.title)
			r.hint = firstNonEmpty(ov.effectiveHint(), r.hint)
			r.on = ov.On
			if len(ov.Match) > 0 {
				r.match = ov.Match
			}
			r.paths = ov.Paths
			r.when = ov.When
		}
		rules = append(rules, r)
	}
	return append(rules, fallbackCustomRule)
}

func appendInlineGuides(dst []guideRule, spec *RepoSpec) []guideRule {
	seen := map[string]bool{}
	add := func(key, title, hint string) {
		if key == "" || hint == "" || seen[key] {
			return
		}
		seen[key] = true
		dst = append(dst, guideRule{
			category: "custom:" + key,
			title:    firstNonEmpty(title, key),
			hint:     hint,
			match:    []string{key},
			custom:   true,
		})
	}
	for _, m := range spec.Metrics {
		add(m.Key, firstNonEmpty(m.Short, m.Name), strings.TrimSpace(m.Guide))
	}
	for _, p := range spec.Probes {
		g := strings.TrimSpace(p.Guide)
		for _, k := range []string{p.Metric, p.CSSMetric, p.Rule, "probe/" + p.ID, "dep/" + p.ID} {
			add(k, firstNonEmpty(p.Name, p.ID), g)
		}
	}
	return dst
}

func ruleApplies(on []string, event string) bool {
	return (len(on) == 0 && event != "prompt") || slices.Contains(on, event)
}

func matchGuideTrigger(trigger string, patterns []string) bool {
	stripped := strings.TrimPrefix(strings.TrimPrefix(trigger, "custom-metric:"), "custom-item:")
	return matchAnyPattern(trigger, patterns) || (stripped != trigger && matchAnyPattern(stripped, patterns))
}

func evalRuleConditions(r guideRule, triggers, paths []string, vars map[string]float64, handled map[string]bool) []string {
	var hits []string
	if len(r.match) > 0 {
		for _, tr := range triggers {
			if (!r.custom && handled[tr]) || !matchGuideTrigger(tr, r.match) {
				continue
			}
			hits = append(hits, tr)
		}
		if len(hits) == 0 {
			return nil
		}
	}
	if len(r.paths) > 0 {
		var pHits []string
		for _, p := range paths {
			if matchAnyPattern(p, r.paths) {
				pHits = append(pHits, "path:"+p)
			}
		}
		if len(pHits) == 0 {
			return nil
		}
		hits = append(hits, pHits...)
	}
	if when := strings.TrimSpace(r.when); when != "" {
		ok, err := EvalCondition(when, vars)
		if err != nil || !ok {
			return nil
		}
		hits = append(hits, "when:"+when)
	}
	return hits
}

// EvaluateGuidance evaluates all repo custom guides and built-in families on one unified pass.
func EvaluateGuidance(ctx GuidanceContext) []GuidanceHint {
	rules := compileGuideRules(ctx.Spec)
	handled := map[string]bool{}
	var out []GuidanceHint
	for _, r := range rules {
		if !ruleApplies(r.on, ctx.Event) {
			continue
		}
		if len(out) >= maxTotalHints || (!r.custom && len(out) >= maxBuiltinHints) {
			break
		}
		hits := evalRuleConditions(r, ctx.Triggers, ctx.Paths, ctx.Vars, handled)
		if len(hits) == 0 {
			continue
		}
		if r.custom && len(r.match) > 0 {
			for _, h := range hits {
				if !strings.HasPrefix(h, "path:") && !strings.HasPrefix(h, "when:") {
					handled[h] = true
				}
			}
		}
		out = append(out, GuidanceHint{
			Category: r.category,
			Title:    r.title,
			Hint:     r.hint,
			Triggers: uniqueSorted(hits),
		})
	}
	return out
}

func uniqueSorted(in []string) []string {
	cp := append([]string(nil), in...)
	sort.Strings(cp)
	return slices.Compact(cp)
}

// BuildCheckHints derives deduplicated guidance for check reports (violations, actionable diff findings,
// and matching custom path/metric guides). Clean PASS with no custom triggers returns nil.
func BuildCheckHints(scan *WorkspaceScan, res GateResult, changed []string, diffFindings []lang.Finding) []GuidanceHint {
	var triggers, paths []string
	paths = append(paths, changed...)
	for _, v := range res.Violations {
		triggers = append(triggers, v.Rule)
		if f, _ := splitTargetFileLine(v.Target); f != "" {
			paths = append(paths, f)
		}
	}
	for _, f := range diffFindings {
		if f.Severity == lang.SeverityHard || f.Severity == lang.SeverityWarn {
			triggers = append(triggers, f.Rule)
			paths = append(paths, f.File)
		}
	}
	spec, vars := scanGuidanceMeta(scan)
	return EvaluateGuidance(GuidanceContext{
		Event: "check", Spec: spec, Triggers: triggers, Paths: paths, Vars: vars,
	})
}

func scanGuidanceMeta(scan *WorkspaceScan) (*RepoSpec, map[string]float64) {
	if scan == nil {
		return nil, nil
	}
	return scan.Spec, BuiltinSnapshotMetricMap(scan.Metrics, scan.CustomMetrics)
}

// BuildTargetHints derives deduplicated guidance for prioritized refactoring targets.
func BuildTargetHints(spec *RepoSpec, targets []EvoTarget, vars map[string]float64) []GuidanceHint {
	if len(targets) == 0 {
		return nil
	}
	triggers, paths := collectTargetContext(targets)
	return EvaluateGuidance(GuidanceContext{
		Event: "targets", Spec: spec, Triggers: triggers, Paths: paths, Vars: vars,
	})
}

func collectTargetContext(targets []EvoTarget) (triggers, paths []string) {
	for _, t := range targets {
		triggers = append(triggers, firstNonEmpty(t.Rule, t.Kind))
		if t.Path != "" {
			paths = append(paths, t.Path)
		}
	}
	return triggers, paths
}

// BuildJudgeHints derives guidance for judge reports: REJECT emits anti-patch hints for regressions
// plus matching custom guides; PROMOTE/NOOP stay silent unless a custom path/when guide matches.
func BuildJudgeHints(curScan *WorkspaceScan, rep *JudgeReport, addedRules []string) []GuidanceHint {
	if rep == nil {
		return nil
	}
	spec, vars := scanGuidanceMeta(curScan)
	ctx := GuidanceContext{Event: "judge", Spec: spec, Paths: rep.ChangedFiles, Vars: vars}
	if rep.Verdict == VerdictReject {
		ctx.Triggers = append(ctx.Triggers, addedRules...)
		if rep.Ratchet != nil {
			for _, v := range rep.Ratchet.Violations {
				ctx.Triggers = append(ctx.Triggers, v.Rule)
			}
		}
		for _, d := range rep.Deltas {
			if d.Status != "regressed" || !d.Guard || d.Key == "warnFindings" {
				continue
			}
			if isBuiltinMetricTrigger(d.Key) {
				ctx.Triggers = append(ctx.Triggers, d.Key)
			} else {
				ctx.Triggers = append(ctx.Triggers, "custom-metric:"+d.Key)
			}
		}
	}
	return EvaluateGuidance(ctx)
}

func isBuiltinMetricTrigger(key string) bool {
	return slices.ContainsFunc(builtinGuideRules, func(r guideRule) bool { return matchAnyPattern(key, r.match) })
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
	minSev := firstNonEmpty(strings.ToLower(strings.TrimSpace(minSeverity)), "info")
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
	rep.Hints = BuildTargetHints(spec, filtered, rep.vars)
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

// FormatTargetsPrompt builds a ready-to-feed Agent prompt combining concrete targets,
// scenario guidance, repo custom prompt rules (on: ["prompt"]), and optional full template override
// (id: "targets-prompt" supporting {{root}}, {{targets}}, {{hints}}, {{rules}}).
func FormatTargetsPrompt(rep TargetsReport, spec *RepoSpec) string {
	if len(rep.Targets) == 0 {
		return ""
	}
	var targetBuf, hintsBuf strings.Builder
	for i, t := range rep.Targets {
		loc := t.Path
		if t.Line > 0 {
			loc = fmt.Sprintf("%s:%d", t.Path, t.Line)
		}
		fmt.Fprintf(&targetBuf, "%d. **[%s][%s]** `%s` — %s\n", i+1, strings.ToUpper(t.Severity), t.Kind, loc, t.Reason)
		for _, ev := range t.Evidence {
			fmt.Fprintf(&targetBuf, "   - %s\n", ev)
		}
	}
	for _, h := range rep.Hints {
		fmt.Fprintf(&hintsBuf, "- **%s**：%s\n", h.Title, h.Hint)
	}
	targetsMD := strings.TrimRight(targetBuf.String(), "\n")
	hintsMD := strings.TrimRight(hintsBuf.String(), "\n")
	rulesMD, customTpl := collectPromptGuides(rep, spec)
	if customTpl != "" {
		r := strings.NewReplacer("{{root}}", rep.RootDir, "{{targets}}", targetsMD, "{{hints}}", hintsMD, "{{rules}}", rulesMD)
		return strings.TrimRight(r.Replace(customTpl), "\n") + "\n"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# CatScoop 防腐化治理任务（%s）\n\n", rep.RootDir)
	b.WriteString("以下靶点由 CatScoop 基于 AST 与单向棘轮确定性检出。硬指标由棘轮与 `catscoop judge` 客观裁决，以下提示仅作方向引导（不限定具体实现）：\n\n")
	b.WriteString("## 优先靶点\n\n" + targetsMD + "\n")
	if hintsMD != "" {
		b.WriteString("\n## 场景引导（先做减法，不叠补丁）\n\n" + hintsMD + "\n")
	}
	if rulesMD != "" {
		b.WriteString("\n## 项目自定义约束\n\n" + rulesMD + "\n")
	}
	b.WriteString("\n## 验收闭环（硬指标裁决）\n\n")
	b.WriteString("1. 先挑 1–2 个最高杠杆靶点动手，优先删旧逻辑、合并重复通道与收拢上游前提；禁止通过放宽 `.catscoop.ratchet.json`、删核心测试或机械拆文件凑指标。\n")
	b.WriteString("2. 跑通仓库原有测试确认外部行为契约未破。\n")
	b.WriteString("3. 运行 `catscoop check` 与 `catscoop judge --against main` 确认零守卫退步且指标实质改善（退出码 `0` = `PROMOTE`），合入后按需运行 `catscoop ratchet` 单向锁死新水位。\n")
	return b.String()
}

func collectPromptGuides(rep TargetsReport, spec *RepoSpec) (rulesMD, customTpl string) {
	if spec == nil {
		return "", ""
	}
	triggers, paths := collectTargetContext(rep.Targets)
	var parts []string
	for _, g := range spec.Guides {
		if g.Disabled {
			continue
		}
		h := g.effectiveHint()
		if g.ID == targetsPromptGuide {
			customTpl = firstNonEmpty(h, customTpl)
			continue
		}
		if !g.appliesTo("prompt") || h == "" {
			continue
		}
		r := guideRule{match: g.Match, paths: g.Paths, when: g.When, custom: true}
		if g.hasConditions() && len(evalRuleConditions(r, triggers, paths, rep.vars, nil)) == 0 {
			continue
		}
		if g.Title != "" && !strings.Contains(h, "\n") {
			parts = append(parts, fmt.Sprintf("- **%s**：%s", g.Title, h))
		} else {
			parts = append(parts, h)
		}
	}
	return strings.Join(parts, "\n\n"), customTpl
}
