package engine

import (
	"fmt"
	"math"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func countGoSerialTestFindings(scan *WorkspaceScan) int {
	if scan == nil {
		return 0
	}
	n := 0
	for _, f := range scan.Findings {
		if f.Rule == "go/serial-test" {
			n++
		}
	}
	return n
}

func evaluateExtendedRatchets(scan *WorkspaceScan, r *Ratchet, res *GateResult) {
	if scan == nil || r == nil {
		return
	}
	lim := r.Limits

	// 1. Optional per-file byte size ratchet (protects dense/prose files under LOC limit)
	if lim.NewFileMaxKB > 0 || len(r.FileBytesKB) > 0 {
		maxKB := lim.NewFileMaxKB
		if maxKB <= 0 {
			maxKB = 32
		}
		bufKB := lim.FileKBBuffer
		seen := map[string]bool{}
		for _, f := range scan.Files {
			if f.IsTest {
				continue
			}
			seen[f.Path] = true
			kb := math.Round(float64(f.Bytes)/1024.0*10) / 10
			if base, ok := r.FileBytesKB[f.Path]; ok {
				capKB := base + bufKB
				if kb > capKB+0.05 {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "legacy-file-bytes-growth", Target: f.Path, Actual: int(math.Round(kb)), Limit: int(math.Round(capKB)),
						Message: fmt.Sprintf("%s 体积增至 %.1f KB，超出水位 %.1f KB（+%.1f 缓冲）", f.Path, kb, base, bufKB),
					})
				} else if kb <= maxKB {
					res.Improvements = append(res.Improvements, fmt.Sprintf("文件 %s 体积降至 %.1f KB（可移除字节豁免）", f.Path, kb))
				}
			} else if kb > maxKB+0.05 {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "new-file-bytes", Target: f.Path, Actual: int(math.Round(kb)), Limit: int(math.Round(maxKB)),
					Message: fmt.Sprintf("新增/膨胀文件 %s 达 %.1f KB，超出上限 %.1f KB", f.Path, kb, maxKB),
				})
			}
		}
		for oldP := range r.FileBytesKB {
			if !seen[oldP] {
				res.Improvements = append(res.Improvements, fmt.Sprintf("存量字节豁免文件 %s 已移除", oldP))
			}
		}
	}

	// 2. Optional React state hook ratchet (useState + useRef count)
	if lim.NewComponentMaxStates > 0 || len(r.WebStates) > 0 {
		maxStates := lim.NewComponentMaxStates
		if maxStates <= 0 {
			maxStates = 25
		}
		buf := lim.StateBuffer
		seen := map[string]bool{}
		for _, f := range scan.Files {
			if f.IsTest || lang.CanonicalLang(f.Lang) != "ts" {
				continue
			}
			st := f.HookStates + f.HookRefs
			if st == 0 {
				continue
			}
			seen[f.Path] = true
			if base, ok := r.WebStates[f.Path]; ok {
				capSt := base + buf
				if st > capSt {
					res.Violations = append(res.Violations, GateViolation{
						Rule: "legacy-web-states-growth", Target: f.Path, Actual: st, Limit: capSt,
						Message: fmt.Sprintf("%s 状态钩子增至 %d，超出水位 %d（+%d 缓冲）", f.Path, st, base, buf),
					})
				} else if st <= maxStates {
					res.Improvements = append(res.Improvements, fmt.Sprintf("组件 %s 状态钩子降至 %d（可移除豁免）", f.Path, st))
				}
			} else if st > maxStates {
				res.Violations = append(res.Violations, GateViolation{
					Rule: "new-web-states", Target: f.Path, Actual: st, Limit: maxStates,
					Message: fmt.Sprintf("组件 %s 状态钩子达 %d（上限 %d）", f.Path, st, maxStates),
				})
			}
		}
		for oldP := range r.WebStates {
			if !seen[oldP] {
				res.Improvements = append(res.Improvements, fmt.Sprintf("存量状态豁免组件 %s 已移除", oldP))
			}
		}
	}

	// 3. Optional Go serial test cap
	if lim.MaxGoSerialTests != nil {
		actual := countGoSerialTestFindings(scan)
		capVal := *lim.MaxGoSerialTests
		if actual > capVal {
			res.Violations = append(res.Violations, GateViolation{
				Rule: "go-serial-tests", Target: "Go 串行测试", Actual: actual, Limit: capVal,
				Message: fmt.Sprintf("Go 串行单测增至 %d（水位上限 %d，请加 t.Parallel()）", actual, capVal),
			})
		} else if actual < capVal {
			res.Improvements = append(res.Improvements, fmt.Sprintf("Go 串行测试下降 %d -> %d", capVal, actual))
		}
	}
}

func tightenExtendedRatchets(scan *WorkspaceScan, r *Ratchet, next *Ratchet, tightened *int) {
	if scan == nil || r == nil {
		return
	}
	if len(r.FileBytesKB) > 0 {
		maxKB := r.Limits.NewFileMaxKB
		if maxKB <= 0 {
			maxKB = 32
		}
		nf := map[string]float64{}
		for p, base := range r.FileBytesKB {
			f := scan.Files[p]
			if f == nil {
				*tightened++
				continue
			}
			kb := math.Round(float64(f.Bytes)/1024.0*10) / 10
			if kb <= maxKB {
				*tightened++
				continue
			}
			if kb < base {
				nf[p] = kb
				*tightened++
			} else {
				nf[p] = base
			}
		}
		if len(nf) > 0 {
			next.FileBytesKB = nf
		} else {
			next.FileBytesKB = nil
		}
	}
	if len(r.WebStates) > 0 {
		maxSt := r.Limits.NewComponentMaxStates
		if maxSt <= 0 {
			maxSt = 25
		}
		ns := map[string]int{}
		for p, base := range r.WebStates {
			f := scan.Files[p]
			if f == nil {
				*tightened++
				continue
			}
			st := f.HookStates + f.HookRefs
			if st <= maxSt {
				*tightened++
				continue
			}
			if st < base {
				ns[p] = st
				*tightened++
			} else {
				ns[p] = base
			}
		}
		if len(ns) > 0 {
			next.WebStates = ns
		} else {
			next.WebStates = nil
		}
	}
	if r.Limits.MaxGoSerialTests != nil {
		actual := countGoSerialTestFindings(scan)
		if actual < *r.Limits.MaxGoSerialTests {
			v := actual
			next.Limits.MaxGoSerialTests = &v
			*tightened++
		}
	}
}
