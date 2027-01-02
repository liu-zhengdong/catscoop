package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/graph"
)

const (
	DefaultSpecFile  = ".catscoop.json"
	DefaultViewsDir  = ".catscoop/views"
	DefaultGuidesDir = ".catscoop/guides"
)

// RepoSpec is the optional repo-native co-building configuration (.catscoop.json).
// Agents and teams edit it to compose derived metrics, external probes, custom views, and prompt guides.
type RepoSpec struct {
	Version  int                       `json:"version"`
	Brand    *BrandSpec                `json:"brand,omitempty"`
	Authors  map[string]AuthorOverride `json:"authors,omitempty"`
	Topology *graph.TopologyConfig     `json:"topology,omitempty"`
	Exclude  []string                  `json:"exclude,omitempty"`
	Metrics  []MetricSpec              `json:"metrics,omitempty"`
	Probes   []ProbeSpec               `json:"probes,omitempty"`
	Views    []ViewSpec                `json:"views,omitempty"`
	Guides   []GuideSpec               `json:"guides,omitempty"`
}

// GuideSpec defines a declarative scenario prompt guidance rule or built-in family override.
type GuideSpec struct {
	ID           string   `json:"id"`
	Title        string   `json:"title,omitempty"`
	Hint         string   `json:"hint,omitempty"`
	HintFile     string   `json:"hintFile,omitempty"` // repo-relative markdown/text file
	On           []string `json:"on,omitempty"`       // check | targets | judge | prompt
	Match        []string `json:"match,omitempty"`    // rule IDs, target kinds, metric keys or globs
	Paths        []string `json:"paths,omitempty"`    // file globs matched against changed files or target paths
	When         string   `json:"when,omitempty"`     // metric condition expression (e.g. "branchDensity > 15.5")
	Disabled     bool     `json:"disabled,omitempty"` // disable built-in family matching ID
	ResolvedHint string   `json:"-"`                  // loaded content from Hint or HintFile
}

// BrandSpec customizes the dashboard title, project icon, and remote repository link.
type BrandSpec struct {
	Title   string `json:"title,omitempty"`
	Icon    string `json:"icon,omitempty"`    // repo-relative image path or https:// URL
	RepoURL string `json:"repoUrl,omitempty"` // optional override for git remote URL
}

// AuthorOverride allows explicit display name, handle, or avatar URL overrides in .catscoop.json.
type AuthorOverride struct {
	Name   string `json:"name,omitempty"`
	Handle string `json:"handle,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// MetricSpec defines metadata and optional derived arithmetic formula for a custom metric.
type MetricSpec struct {
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	Short            string   `json:"short,omitempty"`
	Desc             string   `json:"desc,omitempty"`
	Unit             string   `json:"unit,omitempty"`
	Color            string   `json:"color,omitempty"`
	Direction        string   `json:"direction,omitempty"` // lower | higher | neutral
	Threshold        *float64 `json:"threshold,omitempty"`
	ThresholdLabel   string   `json:"thresholdLabel,omitempty"`
	Decimals         *int     `json:"decimals,omitempty"`
	Expr             string   `json:"expr,omitempty"`             // derived formula over built-in/custom metrics
	Ratchet          bool     `json:"ratchet,omitempty"`          // enroll metric (and optional items) in ratchet
	RatchetBuffer    float64  `json:"ratchetBuffer,omitempty"`    // absolute tolerance buffer
	RatchetBufferPct float64  `json:"ratchetBufferPct,omitempty"` // relative tolerance buffer in percent (e.g. 5 = 5%)
	Guide            string   `json:"guide,omitempty"`            // optional domain prompt hint emitted when violated
	Dense            bool     `json:"dense,omitempty"`            // computed automatically for formula/IR-backed metrics
}

// ProbeSpec defines a built-in cross-platform probe (ir_query | dep_guard | glob_size | file_count | web_entry_gzip)
// or an executable command emitting JSON {"metrics": {...}, "items": {...}, "findings": [...]}.
type ProbeSpec struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Kind       string   `json:"kind,omitempty"`       // cmd (default) | glob_size | file_count | web_entry_gzip | ir_query | dep_guard
	Cmd        string   `json:"cmd,omitempty"`        // Unix/default command when kind == cmd
	CmdWin     string   `json:"cmdWin,omitempty"`     // Optional Windows command override
	Input      string   `json:"input,omitempty"`      // Optional cmd stdin payload: "" | "ir" (FileIR + Topology JSON)
	Repeat     int      `json:"repeat,omitempty"`     // Optional cmd sample repeats (>1 takes per-key median)
	Metric     string   `json:"metric,omitempty"`     // Output metric key for built-in probes
	CSSMetric  string   `json:"cssMetric,omitempty"`  // Optional CSS gzip KB metric key for web_entry_gzip
	Paths      []string `json:"paths,omitempty"`      // Relative glob patterns (or index.html path for web_entry_gzip)
	Exclude    []string `json:"exclude,omitempty"`    // Optional exclude glob patterns for ir_query | dep_guard
	Lang       string   `json:"lang,omitempty"`       // Optional language filter for ir_query | dep_guard (go|ts|java)
	Module     string   `json:"module,omitempty"`     // Optional module prefix filter for ir_query
	Scope      string   `json:"scope,omitempty"`      // biz (default) | test (default for testCases/testSkips) | all
	Field      string   `json:"field,omitempty"`      // Target IR/topology field for ir_query
	Agg        string   `json:"agg,omitempty"`        // Aggregation for ir_query: sum (default) | count | max | avg | p95
	GroupBy    string   `json:"groupBy,omitempty"`    // Optional entity breakdown for ir_query | dep_guard: file | module
	RulePrefix string   `json:"rulePrefix,omitempty"` // Optional rule prefix filter for ir_query field=findings
	Min        *float64 `json:"min,omitempty"`        // Optional minimum value filter for ir_query samples
	From       []string `json:"from,omitempty"`       // Source file/module globs for dep_guard
	Forbid     []string `json:"forbid,omitempty"`     // Forbidden target file/module/import globs for dep_guard
	Rule       string   `json:"rule,omitempty"`       // Finding rule ID for dep_guard (default "dep/<id>")
	Severity   string   `json:"severity,omitempty"`   // Finding severity filter/output: hard | warn | info
	Unit       string   `json:"unit,omitempty"`       // glob_size unit: bytes | kb (default) | mb
	MissingOK  bool     `json:"missingOk,omitempty"`  // Emit 0 instead of skipping when 0 files match
	TimeoutSec int      `json:"timeoutSec,omitempty"` // Command timeout (default 15s)
	RunOn      string   `json:"runOn,omitempty"`      // check | scan | both (default: both)
	Stage      string   `json:"stage,omitempty"`      // local | ci | both (default: both)
	Guide      string   `json:"guide,omitempty"`      // optional domain prompt hint emitted when triggered
}

// IsIRProbeKind reports whether a probe evaluates purely in memory from FileIR & OuterTopology.
func IsIRProbeKind(kind string) bool {
	return kind == "ir_query" || kind == "dep_guard"
}

// ViewSpec defines a declarative custom dashboard cabin composed of native UI blocks.
type ViewSpec struct {
	ID       string      `json:"id"`
	Title    string      `json:"title"`
	Subtitle string      `json:"subtitle,omitempty"`
	Blocks   []BlockSpec `json:"blocks"`
}

// BlockSpec is one composable visual block inside a declarative ViewSpec.
type BlockSpec struct {
	Type       string   `json:"type"` // kpi_strip | trend_chart | findings | hotspots
	Title      string   `json:"title,omitempty"`
	Subtitle   string   `json:"subtitle,omitempty"`
	Metrics    []string `json:"metrics,omitempty"`
	Compare    string   `json:"compare,omitempty"`
	Tab        string   `json:"tab,omitempty"`        // hotspots | monoliths | subsystems | duplicates
	RulePrefix string   `json:"rulePrefix,omitempty"` // findings filter
	PathPrefix string   `json:"pathPrefix,omitempty"` // hotspots/findings path filter
	Lang       string   `json:"lang,omitempty"`
	Severity   string   `json:"severity,omitempty"`
	Limit      int      `json:"limit,omitempty"`
}

// RepoSpecSummary is the safe declarative subset exposed to the web UI (no probe shell cmds).
type RepoSpecSummary struct {
	HasFile     bool         `json:"hasFile"`
	Exclude     []string     `json:"exclude,omitempty"`
	Brand       *BrandSpec   `json:"brand,omitempty"`
	Metrics     []MetricSpec `json:"metrics,omitempty"`
	Views       []ViewSpec   `json:"views,omitempty"`
	ProbesCount int          `json:"probesCount"`
	GuidesCount int          `json:"guidesCount,omitempty"`
}

// LoadRepoSpec loads optional .catscoop.json and merges any .catscoop/views/*.json files.
// Missing files are not an error and return an empty RepoSpec.
func LoadRepoSpec(rootDir string) (*RepoSpec, bool, error) {
	spec := &RepoSpec{Version: 1}
	found := false

	mainPath := filepath.Join(rootDir, DefaultSpecFile)
	if b, err := os.ReadFile(mainPath); err == nil {
		if err := json.Unmarshal(b, spec); err != nil {
			return nil, true, fmt.Errorf("解析 %s 失败：%w", DefaultSpecFile, err)
		}
		found = true
	} else if !os.IsNotExist(err) {
		return nil, false, err
	}

	if loaded, err := mergeDirJSON(rootDir, DefaultViewsDir, &spec.Views,
		func(v ViewSpec) string { return v.ID },
		func(v *ViewSpec, stem string) {
			if strings.TrimSpace(v.ID) == "" {
				v.ID = stem
			}
			if strings.TrimSpace(v.Title) == "" {
				v.Title = v.ID
			}
		},
	); err != nil {
		return nil, true, err
	} else if loaded {
		found = true
	}

	if loaded, err := mergeDirJSON(rootDir, DefaultGuidesDir, &spec.Guides,
		func(g GuideSpec) string { return g.ID },
		func(g *GuideSpec, stem string) {
			if strings.TrimSpace(g.ID) == "" {
				g.ID = stem
			}
		},
	); err != nil {
		return nil, true, err
	} else if loaded {
		found = true
	}

	if err := resolveGuideFiles(rootDir, spec); err != nil {
		return nil, found, err
	}
	if err := normalizeSpec(spec); err != nil {
		return nil, found, err
	}
	return spec, found, nil
}

func mergeDirJSON[T any](rootDir, relDir string, dst *[]T, idOf func(T) string, fill func(*T, string)) (bool, error) {
	dir := filepath.Join(rootDir, filepath.FromSlash(relDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	seen := map[string]int{}
	for i, item := range *dst {
		seen[idOf(item)] = i
	}
	loaded := false
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var item T
		if err := json.Unmarshal(raw, &item); err != nil {
			return true, fmt.Errorf("解析 %s/%s 失败：%w", relDir, name, err)
		}
		fill(&item, strings.TrimSuffix(name, filepath.Ext(name)))
		id := idOf(item)
		if idx, ok := seen[id]; ok {
			(*dst)[idx] = item
		} else {
			seen[id] = len(*dst)
			*dst = append(*dst, item)
		}
		loaded = true
	}
	return loaded, nil
}

func resolveGuideFiles(rootDir string, spec *RepoSpec) error {
	for i := range spec.Guides {
		g := &spec.Guides[i]
		g.Hint = strings.TrimSpace(g.Hint)
		g.HintFile = strings.TrimSpace(g.HintFile)
		if g.Hint != "" {
			g.ResolvedHint = g.Hint
			continue
		}
		if g.Disabled || g.HintFile == "" {
			continue
		}
		rel := filepath.FromSlash(g.HintFile)
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("guide %q 的 hintFile 必须是仓库内相对路径：%q", g.ID, g.HintFile)
		}
		raw, err := os.ReadFile(filepath.Join(rootDir, rel))
		if err != nil {
			return fmt.Errorf("读取 guide %q 的 hintFile %q 失败：%w", g.ID, g.HintFile, err)
		}
		g.ResolvedHint = strings.TrimSpace(string(raw))
	}
	return nil
}

func validatePatterns(groups ...[]string) error {
	for _, patterns := range groups {
		for _, pat := range patterns {
			if _, err := path.Match(pat, ""); err != nil || strings.TrimSpace(pat) == "" {
				return fmt.Errorf("无效匹配模式 %q", pat)
			}
		}
	}
	return nil
}

func normalizeSpec(spec *RepoSpec) error {
	if err := validatePatterns(spec.Exclude); err != nil {
		return fmt.Errorf("exclude: %w", err)
	}
	if spec.Version <= 0 {
		spec.Version = 1
	}
	for i := range spec.Metrics {
		m := &spec.Metrics[i]
		m.Key = strings.TrimSpace(m.Key)
		m.Expr = strings.TrimSpace(m.Expr)
		m.Guide = strings.TrimSpace(m.Guide)
		if m.RatchetBuffer < 0 || m.RatchetBufferPct < 0 {
			return fmt.Errorf("指标 %s 容差不能为负", m.Key)
		}
		if m.Name == "" {
			m.Name = m.Key
		}
		if m.Short == "" {
			m.Short = m.Name
		}
		switch strings.ToLower(strings.TrimSpace(m.Direction)) {
		case "higher", "up":
			m.Direction = "higher"
		case "neutral", "none":
			m.Direction = "neutral"
		case "", "lower", "down":
			m.Direction = "lower"
		default:
			return fmt.Errorf("指标 %s 方向无效 %q", m.Key, m.Direction)
		}
	}
	seen := map[string]bool{}
	for i := range spec.Probes {
		p := &spec.Probes[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Guide = strings.TrimSpace(p.Guide)
		if p.ID == "" {
			p.ID = fmt.Sprintf("probe-%d", i+1)
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		if seen[p.ID] {
			return fmt.Errorf("探针 ID 重复 %q", p.ID)
		}
		seen[p.ID] = true
		if err := normalizeProbe(p); err != nil {
			return fmt.Errorf("探针 %s: %w", p.ID, err)
		}
		switch strings.ToLower(strings.TrimSpace(p.Unit)) {
		case "bytes", "b":
			p.Unit = "bytes"
		case "mb":
			p.Unit = "mb"
		default:
			p.Unit = "kb"
		}
		if p.TimeoutSec <= 0 {
			p.TimeoutSec = 15
		}
	}
	// Reserve built-in cabin IDs so declarative views never shadow core tabs.
	reserved := map[string]bool{"struct": true, "perf": true, "evo": true}
	var cleanViews []ViewSpec
	for _, v := range spec.Views {
		v.ID = strings.TrimSpace(v.ID)
		if v.ID == "" || reserved[v.ID] {
			continue
		}
		if v.Title == "" {
			v.Title = v.ID
		}
		cleanViews = append(cleanViews, v)
	}
	spec.Views = cleanViews
	return normalizeGuides(spec)
}

var validGuideEvents = []string{"check", "targets", "judge", "prompt"}

func normalizeGuides(spec *RepoSpec) error {
	seen := map[string]bool{}
	for i := range spec.Guides {
		g := &spec.Guides[i]
		g.ID = strings.TrimSpace(g.ID)
		g.Title = strings.TrimSpace(g.Title)
		g.Hint = strings.TrimSpace(g.Hint)
		g.HintFile = strings.TrimSpace(g.HintFile)
		g.When = strings.TrimSpace(g.When)
		if g.ResolvedHint == "" && g.Hint != "" {
			g.ResolvedHint = g.Hint
		}
		if g.ID == "" {
			return fmt.Errorf("guides[%d] 缺少 id", i)
		}
		if seen[g.ID] {
			return fmt.Errorf("guide ID 重复 %q", g.ID)
		}
		seen[g.ID] = true
		for j, ev := range g.On {
			v := strings.ToLower(strings.TrimSpace(ev))
			if !slices.Contains(validGuideEvents, v) {
				return fmt.Errorf("guide %q 不支持 on=%q（可选 check|targets|judge|prompt）", g.ID, ev)
			}
			g.On[j] = v
		}
		if err := validatePatterns(g.Match, g.Paths); err != nil {
			return fmt.Errorf("guide %q 包含%w", g.ID, err)
		}
		if g.When != "" {
			if _, _, err := InspectCondition(g.When); err != nil {
				return fmt.Errorf("guide %q 的 when 条件无效：%w", g.ID, err)
			}
		}
	}
	return nil
}

var irAggs = []string{"sum", "count", "max", "avg", "p95"}

func normalizeProbe(p *ProbeSpec) error {
	p.Field = strings.TrimSpace(p.Field)
	if p.Scope == "" && (p.Field == "testCases" || p.Field == "testSkips") {
		p.Scope = "test"
	}
	for _, opt := range []struct {
		key     string
		val     *string
		choices []string
	}{
		{"kind", &p.Kind, []string{"cmd", "glob_size", "file_count", "web_entry_gzip", "ir_query", "dep_guard"}},
		{"input", &p.Input, []string{"", "ir"}},
		{"lang", &p.Lang, []string{"", "all", "ts", "tsx", "java", "go", "python", "rust", "swift", "cpp", "c", "cuda", "ascendc"}},
		{"scope", &p.Scope, []string{"biz", "all", "test"}},
		{"agg", &p.Agg, irAggs},
		{"groupBy", &p.GroupBy, []string{"", "file", "module"}},
		{"severity", &p.Severity, []string{"", "hard", "warn", "info"}},
		{"runOn", &p.RunOn, []string{"both", "check", "scan"}},
		{"stage", &p.Stage, []string{"both", "local", "ci"}},
	} {
		v := strings.ToLower(strings.TrimSpace(*opt.val))
		if v == "" {
			v = opt.choices[0]
		}
		if !slices.Contains(opt.choices, v) {
			return fmt.Errorf("不支持 %s=%q", opt.key, v)
		}
		*opt.val = v
	}
	if p.Lang == "tsx" {
		p.Lang = "ts"
	}
	p.Metric = strings.TrimSpace(p.Metric)
	if p.Repeat < 0 || p.Repeat > 15 {
		return fmt.Errorf("repeat 必须在 1 到 15 之间")
	}
	if p.Kind != "cmd" && (p.Input != "" || p.Repeat > 1) {
		return fmt.Errorf("仅 cmd 支持 input 或 repeat")
	}
	if p.Kind == "dep_guard" && len(p.Forbid) == 0 {
		return fmt.Errorf("缺少 forbid 规则列表")
	}
	if p.Kind == "ir_query" && strings.HasPrefix(p.Field, "mod") && (p.GroupBy == "file" || p.Scope != "biz") {
		return fmt.Errorf("模块字段只支持业务模块聚合")
	}
	if IsIRProbeKind(p.Kind) {
		if p.Metric == "" {
			p.Metric = p.ID
		}
		return validatePatterns(p.From, p.Forbid, p.Paths, p.Exclude)
	}
	return nil
}

func (s *RepoSpec) Summary(hasFile bool) RepoSpecSummary {
	if s == nil {
		return RepoSpecSummary{}
	}
	irKeys := map[string]bool{}
	for _, p := range s.Probes {
		if IsIRProbeKind(p.Kind) && p.RunOn != "check" {
			k := strings.TrimSpace(p.Metric)
			if k == "" {
				k = p.ID
			}
			if k != "" {
				irKeys[k] = true
			}
		}
	}
	metrics := make([]MetricSpec, len(s.Metrics))
	for i, m := range s.Metrics {
		m.Dense = strings.TrimSpace(m.Expr) != "" || irKeys[m.Key]
		metrics[i] = m
	}
	return RepoSpecSummary{
		HasFile:     hasFile,
		Exclude:     s.Exclude,
		Brand:       s.Brand,
		Metrics:     metrics,
		Views:       s.Views,
		ProbesCount: len(s.Probes),
		GuidesCount: len(s.Guides),
	}
}
