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
	Direction string             `json:"direction,omitempty"` // lower (default) | higher
	Limit     float64            `json:"limit"`
	Buffer    float64            `json:"buffer,omitempty"`
	BufferPct float64            `json:"bufferPct,omitempty"` // relative noise tolerance (%), e.g. 5 = 5%
	ItemLimit *float64           `json:"itemLimit,omitempty"` // cap for new/non-exempt entities in Items
	Items     map[string]float64 `json:"items,omitempty"`     // legacy per-entity watermark map
}

func effectiveCustomBuffer(base, absBuf, pctBuf float64) float64 {
	return absBuf + math.Abs(base)*pctBuf/100.0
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
	if scan == nil || scan.Spec == nil || (len(scan.CustomMetrics) == 0 && len(scan.CustomItems) == 0) {
		return nil
	}
	out := map[string]CustomRatchetCap{}
	for _, ms := range scan.Spec.Metrics {
		if !ms.Ratchet || ms.Key == "" {
			continue
		}
		val, hasScalar := scan.CustomMetrics[ms.Key]
		items := scan.CustomItems[ms.Key]
		if !hasScalar && len(items) == 0 {
			continue
		}
		dir := ms.Direction
		if dir != "higher" {
			dir = "lower"
		}
		capCfg := CustomRatchetCap{
			Direction: dir,
			Limit:     math.Round(val*1000) / 1000,
			Buffer:    ms.RatchetBuffer,
			BufferPct: ms.RatchetBufferPct,
		}
		if len(items) > 0 {
			seededItems := map[string]float64{}
			if ms.Threshold != nil {
				th := math.Round(*ms.Threshold*1000) / 1000
				capCfg.ItemLimit = &th
				for ek, ev := range items {
					rv := math.Round(ev*1000) / 1000
					if (dir == "higher" && rv < th-1e-6) || (dir != "higher" && rv > th+1e-6) {
						seededItems[ek] = rv
					}
				}
			} else {
				for ek, ev := range items {
					seededItems[ek] = math.Round(ev*1000) / 1000
				}
			}
			if len(seededItems) > 0 {
				capCfg.Items = seededItems
			}
		}
		out[ms.Key] = capCfg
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
		if val, ok := scan.CustomMetrics[k]; ok {
			buf := effectiveCustomBuffer(capCfg.Limit, capCfg.Buffer, capCfg.BufferPct)
			if capCfg.Direction == "higher" {
				floor := capCfg.Limit - buf
				if val+eps < floor {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "custom-metric:" + k, Target: k, Actual: int(math.Round(val)), Limit: int(math.Round(floor)),
						Message: fmt.Sprintf("自定义指标 %s 降至 %.3f（低于下限 %.3f）", k, val, floor),
					})
				} else if val > capCfg.Limit+eps {
					res.Improvements = append(res.Improvements, fmt.Sprintf("自定义指标 %s 提升 %.3f -> %.3f", k, capCfg.Limit, val))
				}
			} else {
				ceil := capCfg.Limit + buf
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
		if curItems, hasItems := scan.CustomItems[k]; hasItems {
			evaluateCustomItemRatchet(k, capCfg, curItems, res)
		}
	}
}

func evaluateCustomItemRatchet(metricKey string, capCfg CustomRatchetCap, curItems map[string]float64, res *GateResult) {
	if len(capCfg.Items) == 0 && capCfg.ItemLimit == nil {
		return
	}
	const eps = 1e-6
	higher := capCfg.Direction == "higher"
	entities := make([]string, 0, len(curItems))
	for e := range curItems {
		entities = append(entities, e)
	}
	sort.Strings(entities)
	for _, ent := range entities {
		val := curItems[ent]
		if base, exempt := capCfg.Items[ent]; exempt {
			buf := effectiveCustomBuffer(base, capCfg.Buffer, capCfg.BufferPct)
			if higher {
				if val+eps < base-buf {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "custom-item:" + metricKey, Target: ent, Actual: int(math.Round(val)), Limit: int(math.Round(base - buf)),
						Message: fmt.Sprintf("%s[%s] 降至 %.3f（低于存量水位 %.3f）", metricKey, ent, val, base-buf),
					})
				} else if capCfg.ItemLimit != nil && val+eps >= *capCfg.ItemLimit {
					res.Improvements = append(res.Improvements, fmt.Sprintf("%s[%s] 达标 %.3f（可移出豁免）", metricKey, ent, val))
				} else if val > base+eps {
					res.Improvements = append(res.Improvements, fmt.Sprintf("%s[%s] 提升 %.3f -> %.3f", metricKey, ent, base, val))
				}
			} else {
				if val-eps > base+buf {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "custom-item:" + metricKey, Target: ent, Actual: int(math.Round(val)), Limit: int(math.Round(base + buf)),
						Message: fmt.Sprintf("%s[%s] 升至 %.3f（超出存量水位 %.3f）", metricKey, ent, val, base+buf),
					})
				} else if capCfg.ItemLimit != nil && val-eps <= *capCfg.ItemLimit {
					res.Improvements = append(res.Improvements, fmt.Sprintf("%s[%s] 达标 %.3f（可移出豁免）", metricKey, ent, val))
				} else if val+eps < base {
					res.Improvements = append(res.Improvements, fmt.Sprintf("%s[%s] 下降 %.3f -> %.3f", metricKey, ent, base, val))
				}
			}
			continue
		}
		if capCfg.ItemLimit != nil {
			lim := *capCfg.ItemLimit
			if (higher && val+eps < lim) || (!higher && val-eps > lim) {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "custom-item:" + metricKey, Target: ent, Actual: int(math.Round(val)), Limit: int(math.Round(lim)),
					Message: fmt.Sprintf("新增实体 %s[%s] 为 %.3f（违反红线 %.3f）", metricKey, ent, val, lim),
				})
			}
		}
	}
	oldKeys := make([]string, 0, len(capCfg.Items))
	for ent := range capCfg.Items {
		if _, ok := curItems[ent]; !ok {
			oldKeys = append(oldKeys, ent)
		}
	}
	sort.Strings(oldKeys)
	for _, ent := range oldKeys {
		res.Improvements = append(res.Improvements, fmt.Sprintf("存量实体 %s[%s] 已移除（可收紧水位）", metricKey, ent))
	}
}

func tightenCustomRatchets(scan *WorkspaceScan, r *Ratchet, tightened int) (map[string]CustomRatchetCap, int) {
	if scan == nil {
		return r.Custom, tightened
	}
	next := map[string]CustomRatchetCap{}
	for k, c := range r.Custom {
		cp := c
		if c.ItemLimit != nil {
			v := *c.ItemLimit
			cp.ItemLimit = &v
		}
		if len(c.Items) > 0 {
			cp.Items = make(map[string]float64, len(c.Items))
			for ek, ev := range c.Items {
				cp.Items[ek] = ev
			}
		}
		next[k] = cp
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
		higher := capCfg.Direction == "higher"
		if val, ok := scan.CustomMetrics[k]; ok {
			rounded := math.Round(val*1000) / 1000
			// For noisy metrics (BufferPct > 0), require improvement beyond the relative noise band before ratcheting down.
			minGain := eps
			if capCfg.BufferPct > 0 {
				minGain = math.Max(eps, math.Abs(capCfg.Limit)*capCfg.BufferPct/100.0)
			}
			if higher {
				if rounded > capCfg.Limit+minGain {
					capCfg.Limit = rounded
					tightened++
				}
			} else if rounded+minGain < capCfg.Limit {
				capCfg.Limit = rounded
				tightened++
			}
		}
		if curItems, hasItems := scan.CustomItems[k]; hasItems && (len(capCfg.Items) > 0 || capCfg.ItemLimit != nil) {
			capCfg.Items, tightened = tightenCustomItems(capCfg, curItems, tightened)
		}
		next[k] = capCfg
	}
	if len(next) == 0 {
		return nil, tightened
	}
	return next, tightened
}

func tightenCustomItems(capCfg CustomRatchetCap, curItems map[string]float64, tightened int) (map[string]float64, int) {
	const eps = 1e-6
	higher := capCfg.Direction == "higher"
	out := map[string]float64{}
	for ent, base := range capCfg.Items {
		cur, exists := curItems[ent]
		if !exists {
			tightened++
			continue
		}
		rv := math.Round(cur*1000) / 1000
		if capCfg.ItemLimit != nil {
			lim := *capCfg.ItemLimit
			if (higher && rv+eps >= lim) || (!higher && rv-eps <= lim) {
				tightened++
				continue
			}
		}
		minGain := eps
		if capCfg.BufferPct > 0 {
			minGain = math.Max(eps, math.Abs(base)*capCfg.BufferPct/100.0)
		}
		if (higher && rv > base+minGain) || (!higher && rv+minGain < base) {
			out[ent] = rv
			tightened++
		} else {
			out[ent] = base
		}
	}
	// When no global ItemLimit exists, enroll newly observed entities under their initial watermark.
	if capCfg.ItemLimit == nil {
		for ent, cur := range curItems {
			if _, ok := capCfg.Items[ent]; !ok {
				out[ent] = math.Round(cur*1000) / 1000
				tightened++
			}
		}
	}
	if len(out) == 0 {
		return nil, tightened
	}
	return out, tightened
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
