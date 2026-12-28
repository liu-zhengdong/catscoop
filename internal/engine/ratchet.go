package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

const DefaultRatchetFile = ".catscoop.ratchet.json"

type RatchetLimits struct {
	NewFileMaxLOC       int `json:"newFileMaxLoc"`
	FileBuffer          int `json:"fileBuffer"`
	NewFuncMaxLOC       int `json:"newFuncMaxLoc"`
	FuncBuffer          int `json:"funcBuffer"`
	MaxCouplingEdges    int `json:"maxCouplingEdges"`
	MaxCycleNodes       int `json:"maxCycleNodes"`
	MaxDupLines         int `json:"maxDupLines"`
	MaxHardFindings     int `json:"maxHardFindings"`
	MaxDebtMarkers      int `json:"maxDebtMarkers"`
	MaxLayerViolations  int `json:"maxLayerViolations"`
}

type Ratchet struct {
	Version int            `json:"version"`
	Limits  RatchetLimits  `json:"limits"`
	Files   map[string]int `json:"files"`
	Funcs   map[string]int `json:"funcs"`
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
