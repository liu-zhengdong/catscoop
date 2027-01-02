package engine

import (
	"fmt"
	"maps"
	"math"
	"slices"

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

type intEntityCapSpec struct {
	limit      int
	defaultCap int
	buffer     int
	legacyRule string
	newRule    string
	label      string
	unit       string
	base       map[string]int
	current    map[string]int
}

func evalIntEntityRatchet(spec intEntityCapSpec, res *GateResult) {
	if spec.limit <= 0 && len(spec.base) == 0 {
		return
	}
	maxVal := spec.limit
	if maxVal <= 0 {
		maxVal = spec.defaultCap
	}
	for _, k := range slices.Sorted(maps.Keys(spec.current)) {
		actual := spec.current[k]
		if base, ok := spec.base[k]; ok {
			capVal := base + spec.buffer
			if actual > capVal {
				res.Violations = append(res.Violations, GateViolation{
					Rule: spec.legacyRule, Target: k, Actual: actual, Limit: capVal,
					Message: fmt.Sprintf("%s %s 增至 %d%s，超出存量水位 %d（+%d 缓冲）", spec.label, k, actual, spec.unit, base, spec.buffer),
				})
			} else if actual <= maxVal {
				res.Improvements = append(res.Improvements, fmt.Sprintf("%s %s 降至 %d%s（可移除豁免）", spec.label, k, actual, spec.unit))
			} else if actual < base {
				res.Improvements = append(res.Improvements, fmt.Sprintf("%s %s 收敛 %d -> %d%s", spec.label, k, base, actual, spec.unit))
			}
			continue
		}
		if actual > maxVal {
			res.Violations = append(res.Violations, GateViolation{
				Rule: spec.newRule, Target: k, Actual: actual, Limit: maxVal,
				Message: fmt.Sprintf("新增%s %s 达 %d%s（上限 %d）", spec.label, k, actual, spec.unit, maxVal),
			})
		}
	}
	for _, oldK := range slices.Sorted(maps.Keys(spec.base)) {
		if _, ok := spec.current[oldK]; !ok {
			res.Improvements = append(res.Improvements, fmt.Sprintf("存量%s %s 已收敛/移除", spec.label, oldK))
		}
	}
}

func tightenIntEntityRatchet(limit, defaultCap int, base, current map[string]int, seedWhenEmpty bool, tightened *int) map[string]int {
	if limit <= 0 && len(base) == 0 {
		return base
	}
	maxVal := limit
	if maxVal <= 0 {
		maxVal = defaultCap
	}
	if len(base) == 0 {
		if !seedWhenEmpty || limit <= 0 {
			return nil
		}
		seeded := map[string]int{}
		for k, v := range current {
			if v > maxVal {
				seeded[k] = v
			}
		}
		if len(seeded) > 0 {
			*tightened++
			return seeded
		}
		return nil
	}
	next := map[string]int{}
	for k, b := range base {
		v, ok := current[k]
		if !ok || v <= maxVal {
			*tightened++
			continue
		}
		if v < b {
			next[k] = v
			*tightened++
		} else {
			next[k] = b
		}
	}
	if len(next) == 0 {
		return nil
	}
	return next
}

func collectWebStateCounts(scan *WorkspaceScan) map[string]int {
	out := map[string]int{}
	for _, f := range scan.Files {
		if f.IsTest || lang.CanonicalLang(f.Lang) != "ts" {
			continue
		}
		if st := f.HookStates + f.HookRefs; st > 0 {
			out[f.Path] = st
		}
	}
	return out
}

func collectSharedStateCounts(scan *WorkspaceScan) map[string]int {
	out := make(map[string]int, len(scan.StateSpread.SharedStates))
	for _, st := range scan.StateSpread.SharedStates {
		out[st.Key] = st.Files
	}
	return out
}

func collectHostSpanCounts(scan *WorkspaceScan) map[string]int {
	out := make(map[string]int, len(scan.StateSpread.HostSpans))
	for _, h := range scan.StateSpread.HostSpans {
		out[h.Key] = h.Files
	}
	return out
}

func evalOptScalarCap(capPtr *int, actual int, rule, target, msg string, res *GateResult) {
	if capPtr == nil {
		return
	}
	capVal := *capPtr
	if actual > capVal {
		res.Violations = append(res.Violations, GateViolation{
			Rule: rule, Target: target, Actual: actual, Limit: capVal,
			Message: fmt.Sprintf(msg, actual, capVal),
		})
	} else if actual < capVal {
		res.Improvements = append(res.Improvements, fmt.Sprintf("%s下降 %d -> %d", target, capVal, actual))
	}
}

func tightenOptScalarCap(capPtr *int, actual int, tightened *int) *int {
	if capPtr == nil || actual >= *capPtr {
		return capPtr
	}
	v := actual
	*tightened++
	return &v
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
		for _, oldP := range slices.Sorted(maps.Keys(r.FileBytesKB)) {
			if !seen[oldP] {
				res.Improvements = append(res.Improvements, fmt.Sprintf("存量字节豁免文件 %s 已移除", oldP))
			}
		}
	}

	// 2. Entity-level int caps: React states, intra-package shared mutable states, host receiver spans
	evalIntEntityRatchet(intEntityCapSpec{
		limit: lim.NewComponentMaxStates, defaultCap: 25, buffer: lim.StateBuffer,
		legacyRule: "legacy-web-states-growth", newRule: "new-web-states",
		label: "组件状态钩子", unit: "", base: r.WebStates, current: collectWebStateCounts(scan),
	}, res)
	evalIntEntityRatchet(intEntityCapSpec{
		limit: lim.NewStateMaxFiles, defaultCap: 4, buffer: lim.StateSpreadBuffer,
		legacyRule: "legacy-shared-state-growth", newRule: "new-shared-state",
		label: "共享状态", unit: " 文件", base: r.SharedStates, current: collectSharedStateCounts(scan),
	}, res)
	evalIntEntityRatchet(intEntityCapSpec{
		limit: lim.NewHostMaxFiles, defaultCap: 6, buffer: lim.HostSpanBuffer,
		legacyRule: "legacy-host-span-growth", newRule: "new-host-span",
		label: "宿主跨文件", unit: " 文件", base: r.HostSpans, current: collectHostSpanCounts(scan),
	}, res)

	// 3. Optional scalar caps: Go serial tests & intra-package shared mutable state total spread
	evalOptScalarCap(lim.MaxGoSerialTests, countGoSerialTestFindings(scan),
		"go-serial-tests", "Go 串行测试", "Go 串行单测增至 %d（水位上限 %d，请加 t.Parallel()）", res)
	evalOptScalarCap(lim.MaxSharedStateSpread, scan.Metrics.SharedStateSpread,
		"shared-state-spread", "同包状态共享税", "同包可变状态共享税增至 %d（水位上限 %d，请收口锁/可变字段或拆独立子包）", res)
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
	next.WebStates = tightenIntEntityRatchet(r.Limits.NewComponentMaxStates, 25, r.WebStates, collectWebStateCounts(scan), false, tightened)
	next.SharedStates = tightenIntEntityRatchet(r.Limits.NewStateMaxFiles, 4, r.SharedStates, collectSharedStateCounts(scan), true, tightened)
	next.HostSpans = tightenIntEntityRatchet(r.Limits.NewHostMaxFiles, 6, r.HostSpans, collectHostSpanCounts(scan), true, tightened)
	next.Limits.MaxGoSerialTests = tightenOptScalarCap(r.Limits.MaxGoSerialTests, countGoSerialTestFindings(scan), tightened)
	next.Limits.MaxSharedStateSpread = tightenOptScalarCap(r.Limits.MaxSharedStateSpread, scan.Metrics.SharedStateSpread, tightened)
}
