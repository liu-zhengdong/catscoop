package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/graph"
)

const (
	DefaultSpecFile = ".catscoop.json"
	DefaultViewsDir = ".catscoop/views"
)

// RepoSpec is the optional repo-native co-building configuration (.catscoop.json).
// Agents and teams edit it to compose derived metrics, external probes, and custom views.
type RepoSpec struct {
	Version  int                   `json:"version"`
	Topology *graph.TopologyConfig `json:"topology,omitempty"`
	Metrics  []MetricSpec          `json:"metrics,omitempty"`
	Probes   []ProbeSpec           `json:"probes,omitempty"`
	Views    []ViewSpec            `json:"views,omitempty"`
}

// MetricSpec defines metadata and optional derived arithmetic formula for a custom metric.
type MetricSpec struct {
	Key            string   `json:"key"`
	Name           string   `json:"name"`
	Short          string   `json:"short,omitempty"`
	Desc           string   `json:"desc,omitempty"`
	Unit           string   `json:"unit,omitempty"`
	Color          string   `json:"color,omitempty"`
	Direction      string   `json:"direction,omitempty"` // lower | higher | neutral
	Threshold      *float64 `json:"threshold,omitempty"`
	ThresholdLabel string   `json:"thresholdLabel,omitempty"`
	Decimals       *int     `json:"decimals,omitempty"`
	Expr           string   `json:"expr,omitempty"` // derived formula over built-in/custom metrics
	Ratchet        bool     `json:"ratchet,omitempty"`
	RatchetBuffer  float64  `json:"ratchetBuffer,omitempty"`
}

// ProbeSpec defines a built-in cross-platform probe (glob_size | file_count)
// or an executable command emitting JSON {"metrics": {...}, "findings": [...]}.
type ProbeSpec struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Kind       string   `json:"kind,omitempty"`       // cmd (default) | glob_size | file_count | web_entry_gzip
	Cmd        string   `json:"cmd,omitempty"`        // Unix/default command when kind == cmd
	CmdWin     string   `json:"cmdWin,omitempty"`     // Optional Windows command override
	Metric     string   `json:"metric,omitempty"`     // Output metric key for glob_size | file_count | web_entry_gzip (JS)
	CSSMetric  string   `json:"cssMetric,omitempty"`  // Optional CSS gzip KB metric key for web_entry_gzip
	Paths      []string `json:"paths,omitempty"`      // Relative glob patterns (or index.html path for web_entry_gzip)
	Unit       string   `json:"unit,omitempty"`       // glob_size unit: bytes | kb (default) | mb
	MissingOK  bool     `json:"missingOk,omitempty"`  // Emit 0 instead of skipping when 0 files match
	TimeoutSec int      `json:"timeoutSec,omitempty"` // Command timeout (default 15s)
	RunOn      string   `json:"runOn,omitempty"`      // check | scan | both (default: both)
	Stage      string   `json:"stage,omitempty"`      // local | ci | both (default: both)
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
	Metrics     []MetricSpec `json:"metrics,omitempty"`
	Views       []ViewSpec   `json:"views,omitempty"`
	ProbesCount int          `json:"probesCount"`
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

	viewsDir := filepath.Join(rootDir, filepath.FromSlash(DefaultViewsDir))
	if entries, err := os.ReadDir(viewsDir); err == nil {
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		seenView := map[string]int{}
		for i, v := range spec.Views {
			seenView[v.ID] = i
		}
		for _, name := range names {
			raw, err := os.ReadFile(filepath.Join(viewsDir, name))
			if err != nil {
				continue
			}
			var v ViewSpec
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, true, fmt.Errorf("解析 %s/%s 失败：%w", DefaultViewsDir, name, err)
			}
			if strings.TrimSpace(v.ID) == "" {
				v.ID = strings.TrimSuffix(name, filepath.Ext(name))
			}
			if strings.TrimSpace(v.Title) == "" {
				v.Title = v.ID
			}
			if idx, ok := seenView[v.ID]; ok {
				spec.Views[idx] = v
			} else {
				seenView[v.ID] = len(spec.Views)
				spec.Views = append(spec.Views, v)
			}
			found = true
		}
	}

	normalizeSpec(spec)
	return spec, found, nil
}

func normalizeSpec(spec *RepoSpec) {
	if spec.Version <= 0 {
		spec.Version = 1
	}
	for i := range spec.Metrics {
		m := &spec.Metrics[i]
		m.Key = strings.TrimSpace(m.Key)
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
		default:
			m.Direction = "lower"
		}
	}
	for i := range spec.Probes {
		p := &spec.Probes[i]
		p.ID = strings.TrimSpace(p.ID)
		if p.ID == "" {
			p.ID = fmt.Sprintf("probe-%d", i+1)
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		switch strings.ToLower(strings.TrimSpace(p.Kind)) {
		case "glob_size", "file_count", "web_entry_gzip":
			p.Kind = strings.ToLower(strings.TrimSpace(p.Kind))
		default:
			p.Kind = "cmd"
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
		switch strings.ToLower(strings.TrimSpace(p.RunOn)) {
		case "check", "scan":
			p.RunOn = strings.ToLower(strings.TrimSpace(p.RunOn))
		default:
			p.RunOn = "both"
		}
		switch strings.ToLower(strings.TrimSpace(p.Stage)) {
		case "local", "ci":
			p.Stage = strings.ToLower(strings.TrimSpace(p.Stage))
		default:
			p.Stage = "both"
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
}

func (s *RepoSpec) Summary(hasFile bool) RepoSpecSummary {
	if s == nil {
		return RepoSpecSummary{}
	}
	return RepoSpecSummary{
		HasFile:     hasFile,
		Metrics:     s.Metrics,
		Views:       s.Views,
		ProbesCount: len(s.Probes),
	}
}
