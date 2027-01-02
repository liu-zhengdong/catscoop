package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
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
	NewKernelFuncMaxLOC   int     `json:"newKernelFuncMaxLoc,omitempty"` // 0 = exempt device kernels; >0 = dedicated cap
	NewComponentMaxStates int     `json:"newComponentMaxStates,omitempty"`
	StateBuffer           int     `json:"stateBuffer,omitempty"`
	MaxCouplingEdges      int     `json:"maxCouplingEdges"`
	MaxCycleNodes         int     `json:"maxCycleNodes"`
	MaxDupLines           int     `json:"maxDupLines"`
	MaxHardFindings       int     `json:"maxHardFindings"`
	MaxDebtMarkers        int     `json:"maxDebtMarkers"`
	MaxLayerViolations    int     `json:"maxLayerViolations"`
	MaxGoSerialTests      *int    `json:"maxGoSerialTests,omitempty"`
	MaxSharedStateSpread  *int    `json:"maxSharedStateSpread,omitempty"`
	NewStateMaxFiles      int     `json:"newStateMaxFiles,omitempty"`
	StateSpreadBuffer     int     `json:"stateSpreadBuffer,omitempty"`
	NewHostMaxFiles       int     `json:"newHostMaxFiles,omitempty"`
	HostSpanBuffer        int     `json:"hostSpanBuffer,omitempty"`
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
	Version      int                         `json:"version"`
	Limits       RatchetLimits               `json:"limits"`
	Files        map[string]int              `json:"files"`
	FileBytesKB  map[string]float64          `json:"fileBytesKB,omitempty"`
	Funcs        map[string]int              `json:"funcs"`
	WebStates    map[string]int              `json:"webStates,omitempty"`
	SharedStates map[string]int              `json:"sharedStates,omitempty"`
	HostSpans    map[string]int              `json:"hostSpans,omitempty"`
	Custom       map[string]CustomRatchetCap `json:"custom,omitempty"`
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

func funcMaxLOCLimit(lim RatchetLimits, fn lang.FuncInfo) (int, bool) {
	if fn.Kernel {
		if lim.NewKernelFuncMaxLOC <= 0 {
			return 0, false
		}
		return lim.NewKernelFuncMaxLOC, true
	}
	return lim.NewFuncMaxLOC, true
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
			maxLOC, active := funcMaxLOCLimit(lim, fn)
			if !active || fn.LOC < maxLOC {
				continue
			}
			key := fmt.Sprintf("%s::%s", f.Path, fn.DisplayName)
			if fn.LOC > r.Funcs[key] {
				r.Funcs[key] = fn.LOC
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
			maxLOC, active := funcMaxLOCLimit(lim, fn)
			if !active || fn.LOC < maxLOC {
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
					Rule: "new-long-func", Target: fmt.Sprintf("%s:%d", f.Path, fn.Line), Actual: fn.LOC, Limit: maxLOC - 1,
					Message: fmt.Sprintf("新增超长函数 %s:%d %s() 达 %d 行（上限 <%d）", f.Path, fn.Line, fn.DisplayName, fn.LOC, maxLOC),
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
			maxLOC, active := funcMaxLOCLimit(next.Limits, fn)
			if !active || fn.LOC < maxLOC {
				continue
			}
			key := fmt.Sprintf("%s::%s", f.Path, fn.DisplayName)
			if fn.LOC > curFuncs[key] {
				curFuncs[key] = fn.LOC
			}
		}
	}
	nextFuncs := map[string]int{}
	for k, base := range r.Funcs {
		cur, ok := curFuncs[k]
		if !ok {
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
		items, hasItems := scan.CustomItems[ms.Key]
		if !hasScalar && !hasItems {
			continue
		}
		capCfg := CustomRatchetCap{Direction: ms.Direction, Limit: val, Buffer: ms.RatchetBuffer, BufferPct: ms.RatchetBufferPct}
		if capCfg.Direction != "higher" {
			capCfg.Direction = "lower"
		}
		if hasItems {
			capCfg.seedItems(ms.Threshold, items)
		}
		out[ms.Key] = capCfg
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *CustomRatchetCap) seedItems(threshold *float64, items map[string]float64) {
	if threshold != nil {
		v := *threshold
		c.ItemLimit = &v
	}
	for k, v := range items {
		if threshold == nil || c.worse(v, *threshold) {
			if c.Items == nil {
				c.Items = map[string]float64{}
			}
			c.Items[k] = v
		}
	}
}

func (c CustomRatchetCap) worse(value, limit float64) bool {
	if c.Direction == "higher" {
		return value+1e-6 < limit
	}
	return value-1e-6 > limit
}

func (c CustomRatchetCap) improved(value, base float64) bool {
	gain := base - value
	if c.Direction == "higher" {
		gain = -gain
	}
	return gain > math.Max(1e-6, math.Abs(base)*c.BufferPct/100)
}

func evaluateCustomRatchets(scan *WorkspaceScan, r *Ratchet, res *GateResult) {
	if scan == nil || len(r.Custom) == 0 {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(r.Custom)) {
		c := r.Custom[k]
		if val, ok := scan.CustomMetrics[k]; ok {
			c.evaluateBound("custom-metric:"+k, k, "自定义指标 "+k, val, c.Limit, res)
			if _, hasItems := scan.CustomItems[k]; !hasItems && (len(c.Items) > 0 || c.ItemLimit != nil) {
				res.Violations = append(res.Violations, GateViolation{Rule: "custom-item:" + k, Target: k, Message: k + " 缺少实体明细 items"})
			}
		}
		if items, ok := scan.CustomItems[k]; ok {
			evaluateCustomItemRatchet(k, c, items, res)
		}
	}
}

func (c CustomRatchetCap) evaluateBound(rule, target, label string, val, base float64, res *GateResult) {
	buf := effectiveCustomBuffer(base, c.Buffer, c.BufferPct)
	lim := base + buf
	if c.Direction == "higher" {
		lim = base - buf
	}
	if c.worse(val, lim) {
		res.Violations = append(res.Violations, GateViolation{Rule: rule, Target: target, Actual: int(math.Round(val)), Limit: int(math.Round(lim)), Message: fmt.Sprintf("%s 为 %.3f（违反水位 %.3f）", label, val, lim)})
	} else if c.improved(val, base) {
		res.Improvements = append(res.Improvements, fmt.Sprintf("%s 改善 %.3f -> %.3f", label, base, val))
	}
}

func evaluateCustomItemRatchet(key string, c CustomRatchetCap, items map[string]float64, res *GateResult) {
	for _, ent := range slices.Sorted(maps.Keys(items)) {
		val := items[ent]
		if base, ok := c.Items[ent]; ok {
			if c.ItemLimit != nil && !c.worse(val, *c.ItemLimit) {
				res.Improvements = append(res.Improvements, fmt.Sprintf("%s[%s] 达标 %.3f（可移出豁免）", key, ent, val))
			} else {
				c.evaluateBound("custom-item:"+key, ent, key+"["+ent+"]", val, base, res)
			}
		} else if c.ItemLimit != nil && c.worse(val, *c.ItemLimit) {
			res.Violations = append(res.Violations, GateViolation{Rule: "custom-item:" + key, Target: ent, Actual: int(math.Round(val)), Limit: int(math.Round(*c.ItemLimit)), Message: fmt.Sprintf("%s[%s] 为 %.3f（违反红线 %.3f）", key, ent, val, *c.ItemLimit)})
		}
	}
	for ent := range c.Items {
		if _, ok := items[ent]; !ok {
			res.Improvements = append(res.Improvements, fmt.Sprintf("存量实体 %s[%s] 已移除（可收紧水位）", key, ent))
		}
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
		cp.Items = maps.Clone(c.Items)
		next[k] = cp
	}
	// Auto-enroll newly added ratchet:true metrics from .catscoop.json
	for k, seeded := range seedCustomRatchets(scan) {
		if c, exists := next[k]; !exists {
			next[k] = seeded
			tightened++
		} else if c.ItemLimit == nil && seeded.ItemLimit != nil && len(c.Items) == 0 {
			c.ItemLimit, c.Items = seeded.ItemLimit, seeded.Items
			next[k] = c
			tightened++
		}
	}
	for k, capCfg := range next {
		if val, ok := scan.CustomMetrics[k]; ok && capCfg.improved(val, capCfg.Limit) {
			capCfg.Limit = val
			tightened++
		}
		if curItems, hasItems := scan.CustomItems[k]; hasItems {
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
	out := map[string]float64{}
	for ent, base := range capCfg.Items {
		cur, exists := curItems[ent]
		if !exists || (capCfg.ItemLimit != nil && !capCfg.worse(cur, *capCfg.ItemLimit)) {
			tightened++
			continue
		}
		if capCfg.improved(cur, base) {
			out[ent] = cur
			tightened++
		} else {
			out[ent] = base
		}
	}
	// When no global ItemLimit exists, enroll newly observed entities under their initial watermark.
	if capCfg.ItemLimit == nil {
		for ent, cur := range curItems {
			if _, ok := capCfg.Items[ent]; !ok {
				out[ent] = cur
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
