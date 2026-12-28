package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

const DefaultRatchetFile = ".catscoop.ratchet.json"

type RatchetLimits struct {
	NewFileMaxLOC         int     `json:"newFileMaxLoc"`
	FileBuffer            int     `json:"fileBuffer"`
	NewFileMaxKB          float64 `json:"newFileMaxKB,omitempty"`
	FileKBBuffer          float64 `json:"fileKBBuffer,omitempty"`
	NewFuncMaxLOC         int     `json:"newFuncMaxLoc"`
	FuncBuffer            int     `json:"funcBuffer"`
	NewComponentMaxStates int     `json:"newComponentMaxStates,omitempty"`
	StateBuffer           int     `json:"stateBuffer,omitempty"`
	MaxCouplingEdges      int     `json:"maxCouplingEdges"`
	MaxCycleNodes         int     `json:"maxCycleNodes"`
	MaxDupLines           int     `json:"maxDupLines"`
	MaxHardFindings       int     `json:"maxHardFindings"`
	MaxDebtMarkers        int     `json:"maxDebtMarkers"`
	MaxLayerViolations    int     `json:"maxLayerViolations"`
	MaxGoSerialTests      *int    `json:"maxGoSerialTests,omitempty"`
}

type CustomRatchetCap struct {
	Direction string  `json:"direction,omitempty"` // lower (default) | higher
	Limit     float64 `json:"limit"`
	Buffer    float64 `json:"buffer,omitempty"`
}

type Ratchet struct {
	Version     int                         `json:"version"`
	Limits      RatchetLimits               `json:"limits"`
	Files       map[string]int              `json:"files"`
	FileBytesKB map[string]float64          `json:"fileBytesKB,omitempty"`
	Funcs       map[string]int              `json:"funcs"`
	WebStates   map[string]int              `json:"webStates,omitempty"`
	Custom      map[string]CustomRatchetCap `json:"custom,omitempty"`
}

type GateViolation struct {
	Rule    string `json:"rule"`
	Target  string `json:"target"`
	Actual  int    `json:"actual"`
	Limit   int    `json:"limit"`
	Message string `json:"message"`
}

type GateResult struct {
	Passed       bool            `json:"passed"`
	Violations   []GateViolation `json:"violations"`
	Improvements []string        `json:"improvements"`
}

func DefaultLimits() RatchetLimits {
	return RatchetLimits{
		NewFileMaxLOC: 800,
		FileBuffer:    50,
		NewFuncMaxLOC: 200,
		FuncBuffer:    20,
	}
}

func BuildInitialRatchet(scan *WorkspaceScan) Ratchet {
	lim := DefaultLimits()
	lim.MaxCouplingEdges = scan.Metrics.NetCouplingEdges
	lim.MaxCycleNodes = scan.Metrics.CycleNodes
	lim.MaxDupLines = scan.Metrics.DupLines
	lim.MaxHardFindings = scan.Metrics.HardFindings
	lim.MaxDebtMarkers = scan.Metrics.DebtMarkers
	lim.MaxLayerViolations = scan.Metrics.LayerViolations

	r := Ratchet{
		Version: 1,
		Limits:  lim,
		Files:   map[string]int{},
		Funcs:   map[string]int{},
		Custom:  seedCustomRatchets(scan),
	}
	for _, f := range scan.Files {
		if f.IsTest {
			continue
		}
		if f.LOC > lim.NewFileMaxLOC {
			r.Files[f.Path] = f.LOC
		}
		for _, fn := range f.Functions {
			if fn.LOC >= lim.NewFuncMaxLOC {
				key := fmt.Sprintf("%s::%s", f.Path, fn.DisplayName)
				if fn.LOC > r.Funcs[key] {
					r.Funcs[key] = fn.LOC
				}
			}
		}
	}
	return r
}

func LoadRatchet(filePath string) (*Ratchet, error) {
	b, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	var r Ratchet
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.Files == nil {
		r.Files = map[string]int{}
	}
	if r.Funcs == nil {
		r.Funcs = map[string]int{}
	}
	if r.Custom == nil {
		r.Custom = map[string]CustomRatchetCap{}
	}
	return &r, nil
}

func SaveRatchet(filePath string, r Ratchet) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filePath, append(b, '\n'), 0o644)
}

// EvaluateRatchet checks current workspace scan against one-way ratchet baselines.
func EvaluateRatchet(scan *WorkspaceScan, r *Ratchet) GateResult {
	res := GateResult{Passed: true}
	lim := r.Limits

	// 1. File LOC ratchet
	seenFiles := map[string]bool{}
	for _, f := range scan.Files {
		if f.IsTest {
			continue
		}
		seenFiles[f.Path] = true
		if base, ok := r.Files[f.Path]; ok {
			maxAllowed := base + lim.FileBuffer
			if f.LOC > maxAllowed {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "legacy-file-growth", Target: f.Path, Actual: f.LOC, Limit: maxAllowed,
					Message: fmt.Sprintf("%s 膨胀至 %d 行，超出存量水位 %d（+%d 缓冲）", f.Path, f.LOC, base, lim.FileBuffer),
				})
			} else if f.LOC <= lim.NewFileMaxLOC {
				res.Improvements = append(res.Improvements, fmt.Sprintf("巨石文件 %s 已瘦身至 %d 行（可移出豁免）", f.Path, f.LOC))
			} else if f.LOC <= base-50 {
				res.Improvements = append(res.Improvements, fmt.Sprintf("文件 %s 瘦身 %d -> %d 行", f.Path, base, f.LOC))
			}
		} else if f.LOC > lim.NewFileMaxLOC {
			res.Violations = append(res.Violations, GateViolation{
				Rule: "new-file-size", Target: f.Path, Actual: f.LOC, Limit: lim.NewFileMaxLOC,
				Message: fmt.Sprintf("新增文件 %s 达 %d 行，超出上限 %d 行", f.Path, f.LOC, lim.NewFileMaxLOC),
			})
		}
	}
	for oldP := range r.Files {
		if !seenFiles[oldP] {
			res.Improvements = append(res.Improvements, fmt.Sprintf("存量巨石 %s 已移除（可收紧水位）", oldP))
		}
	}

	// 2. Long function ratchet
	seenFuncs := map[string]bool{}
	for _, f := range scan.Files {
		if f.IsTest {
			continue
		}
		for _, fn := range f.Functions {
			if fn.LOC < lim.NewFuncMaxLOC {
				continue
			}
			key := fmt.Sprintf("%s::%s", f.Path, fn.DisplayName)
			seenFuncs[key] = true
			if base, ok := r.Funcs[key]; ok {
				maxAllowed := base + lim.FuncBuffer
				if fn.LOC > maxAllowed {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "legacy-func-growth", Target: fmt.Sprintf("%s:%d", f.Path, fn.Line), Actual: fn.LOC, Limit: maxAllowed,
						Message: fmt.Sprintf("%s:%d %s() 膨胀至 %d 行，超出水位 %d", f.Path, fn.Line, fn.DisplayName, fn.LOC, maxAllowed),
					})
				} else if fn.LOC <= base-30 {
					res.Improvements = append(res.Improvements, fmt.Sprintf("长函数 %s 瘦身 %d -> %d 行", key, base, fn.LOC))
				}
			} else {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "new-long-func", Target: fmt.Sprintf("%s:%d", f.Path, fn.Line), Actual: fn.LOC, Limit: lim.NewFuncMaxLOC - 1,
					Message: fmt.Sprintf("新增超长函数 %s:%d %s() 达 %d 行（上限 <%d）", f.Path, fn.Line, fn.DisplayName, fn.LOC, lim.NewFuncMaxLOC),
				})
			}
		}
	}
	for oldK := range r.Funcs {
		if !seenFuncs[oldK] {
			res.Improvements = append(res.Improvements, fmt.Sprintf("长函数 %s 已拆解（可收紧水位）", oldK))
		}
	}

	// 3. Scalar structural & AST finding ratchets
	checkScalar := func(rule, label string, actual, capVal int) {
		if actual > capVal {
			res.Violations = append(res.Violations, GateViolation{
				Rule: rule, Target: label, Actual: actual, Limit: capVal,
				Message: fmt.Sprintf("%s 增至 %d（水位上限 %d）", label, actual, capVal),
			})
		} else if actual < capVal {
			res.Improvements = append(res.Improvements, fmt.Sprintf("%s 下降 %d -> %d", label, capVal, actual))
		}
	}
	checkScalar("coupling-edges", "净跨模块耦合边", scan.Metrics.NetCouplingEdges, lim.MaxCouplingEdges)
	checkScalar("cycle-nodes", "模块循环依赖节点", scan.Metrics.CycleNodes, lim.MaxCycleNodes)
	checkScalar("layer-violations", "基础层反向依赖", scan.Metrics.LayerViolations, lim.MaxLayerViolations)
	checkScalar("dup-lines", "跨文件重复代码行", scan.Metrics.DupLines, lim.MaxDupLines)
	checkScalar("hard-ast-findings", "AST 严重红线发现", scan.Metrics.HardFindings, lim.MaxHardFindings)
	checkScalar("debt-markers", "代码债务标记", scan.Metrics.DebtMarkers, lim.MaxDebtMarkers)
	evaluateExtendedRatchets(scan, r, &res)
	evaluateCustomRatchets(scan, r, &res)

	sort.Slice(res.Violations, func(i, j int) bool { return res.Violations[i].Rule < res.Violations[j].Rule })
	sort.Strings(res.Improvements)
	res.Passed = len(res.Violations) == 0
	return res
}

// TightenRatchet monotonically lowers ratchet limits wherever workspace improved.
func TightenRatchet(scan *WorkspaceScan, r *Ratchet) (Ratchet, int) {
	next := *r
	tightened := 0
	minDown := func(cur *int, actual int) {
		if actual < *cur {
			*cur = actual
			tightened++
		}
	}
	minDown(&next.Limits.MaxCouplingEdges, scan.Metrics.NetCouplingEdges)
	minDown(&next.Limits.MaxCycleNodes, scan.Metrics.CycleNodes)
	minDown(&next.Limits.MaxLayerViolations, scan.Metrics.LayerViolations)
	minDown(&next.Limits.MaxDupLines, scan.Metrics.DupLines)
	minDown(&next.Limits.MaxHardFindings, scan.Metrics.HardFindings)
	minDown(&next.Limits.MaxDebtMarkers, scan.Metrics.DebtMarkers)

	nextFiles := map[string]int{}
	for p, base := range r.Files {
		f := scan.Files[p]
		if f == nil || f.LOC <= next.Limits.NewFileMaxLOC {
			tightened++
			continue
		}
		if f.LOC < base {
			nextFiles[p] = f.LOC
			tightened++
		} else {
			nextFiles[p] = base
		}
	}
	next.Files = nextFiles

	curFuncs := map[string]int{}
	for _, f := range scan.Files {
		if f.IsTest {
			continue
		}
		for _, fn := range f.Functions {
			key := fmt.Sprintf("%s::%s", f.Path, fn.DisplayName)
			if fn.LOC > curFuncs[key] {
				curFuncs[key] = fn.LOC
			}
		}
	}
	nextFuncs := map[string]int{}
	for k, base := range r.Funcs {
		cur, ok := curFuncs[k]
		if !ok || cur < next.Limits.NewFuncMaxLOC {
			tightened++
			continue
		}
		if cur < base {
			nextFuncs[k] = cur
			tightened++
		} else {
			nextFuncs[k] = base
		}
	}
	next.Funcs = nextFuncs
	tightenExtendedRatchets(scan, r, &next, &tightened)
	next.Custom, tightened = tightenCustomRatchets(scan, r, tightened)
	return next, tightened
}

func seedCustomRatchets(scan *WorkspaceScan) map[string]CustomRatchetCap {
	if scan == nil || scan.Spec == nil || len(scan.CustomMetrics) == 0 {
		return nil
	}
	out := map[string]CustomRatchetCap{}
	for _, ms := range scan.Spec.Metrics {
		if !ms.Ratchet || ms.Key == "" {
			continue
		}
		val, ok := scan.CustomMetrics[ms.Key]
		if !ok {
			continue
		}
		dir := ms.Direction
		if dir != "higher" {
			dir = "lower"
		}
		out[ms.Key] = CustomRatchetCap{
			Direction: dir,
			Limit:     math.Round(val*1000) / 1000,
			Buffer:    ms.RatchetBuffer,
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func evaluateCustomRatchets(scan *WorkspaceScan, r *Ratchet, res *GateResult) {
	if scan == nil || len(r.Custom) == 0 {
		return
	}
	const eps = 1e-6
	keys := make([]string, 0, len(r.Custom))
	for k := range r.Custom {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		capCfg := r.Custom[k]
		val, ok := scan.CustomMetrics[k]
		if !ok {
			continue
		}
		if capCfg.Direction == "higher" {
			floor := capCfg.Limit - capCfg.Buffer
			if val+eps < floor {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "custom-metric:" + k, Target: k, Actual: int(math.Round(val)), Limit: int(math.Round(floor)),
					Message: fmt.Sprintf("自定义指标 %s 降至 %.3f（低于下限 %.3f）", k, val, floor),
				})
			} else if val > capCfg.Limit+eps {
				res.Improvements = append(res.Improvements, fmt.Sprintf("自定义指标 %s 提升 %.3f -> %.3f", k, capCfg.Limit, val))
			}
		} else {
			ceil := capCfg.Limit + capCfg.Buffer
			if val-eps > ceil {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "custom-metric:" + k, Target: k, Actual: int(math.Round(val)), Limit: int(math.Round(ceil)),
					Message: fmt.Sprintf("自定义指标 %s 升至 %.3f（超出上限 %.3f）", k, val, ceil),
				})
			} else if val+eps < capCfg.Limit {
				res.Improvements = append(res.Improvements, fmt.Sprintf("自定义指标 %s 下降 %.3f -> %.3f", k, capCfg.Limit, val))
			}
		}
	}
}

func tightenCustomRatchets(scan *WorkspaceScan, r *Ratchet, tightened int) (map[string]CustomRatchetCap, int) {
	if scan == nil {
		return r.Custom, tightened
	}
	next := map[string]CustomRatchetCap{}
	for k, c := range r.Custom {
		next[k] = c
	}
	// Auto-enroll newly added ratchet:true metrics from .catscoop.json
	for k, seeded := range seedCustomRatchets(scan) {
		if _, exists := next[k]; !exists {
			next[k] = seeded
			tightened++
		}
	}
	const eps = 1e-6
	for k, capCfg := range next {
		val, ok := scan.CustomMetrics[k]
		if !ok {
			continue
		}
		rounded := math.Round(val*1000) / 1000
		if capCfg.Direction == "higher" {
			if rounded > capCfg.Limit+eps {
				capCfg.Limit = rounded
				next[k] = capCfg
				tightened++
			}
		} else {
			if rounded+eps < capCfg.Limit {
				capCfg.Limit = rounded
				next[k] = capCfg
				tightened++
			}
		}
	}
	if len(next) == 0 {
		return nil, tightened
	}
	return next, tightened
}

func CountFindingsBySeverity(findings []lang.Finding) (hard, warn, info int) {
	for _, f := range findings {
		switch f.Severity {
		case lang.SeverityHard:
			hard++
		case lang.SeverityWarn:
			warn++
		default:
			info++
		}
	}
	return
}
