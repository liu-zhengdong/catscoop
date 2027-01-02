package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
)

// MergeRatchets performs a deterministic, commutative 3-way monotonic merge of
// CatScoop ratchet files (base may be nil when both branches initialized independently).
// Concurrent tightenings take the stricter bound (min for lower-is-better, max for higher-is-better).
func MergeRatchets(base, ours, theirs *Ratchet) (Ratchet, []string) {
	if ours == nil && theirs == nil {
		return Ratchet{Version: 1, Limits: DefaultLimits(), Files: map[string]int{}, Funcs: map[string]int{}}, nil
	}
	if ours == nil {
		return cloneRatchet(*theirs), nil
	}
	if theirs == nil {
		return cloneRatchet(*ours), nil
	}

	var notes []string
	ver := ours.Version
	if theirs.Version > ver {
		ver = theirs.Version
	}
	if ver <= 0 {
		ver = 1
	}

	hasBase := base != nil
	var bLim RatchetLimits
	if hasBase {
		bLim = base.Limits
	}

	lim := RatchetLimits{
		NewFileMaxLOC:         mergeInt3Way(bLim.NewFileMaxLOC, hasBase, ours.Limits.NewFileMaxLOC, theirs.Limits.NewFileMaxLOC, true, "newFileMaxLoc", &notes),
		FileBuffer:            mergeInt3Way(bLim.FileBuffer, hasBase, ours.Limits.FileBuffer, theirs.Limits.FileBuffer, true, "fileBuffer", &notes),
		NewFileMaxKB:          mergeFloat3Way(bLim.NewFileMaxKB, hasBase, ours.Limits.NewFileMaxKB, theirs.Limits.NewFileMaxKB, true, "newFileMaxKB", &notes),
		FileKBBuffer:          mergeFloat3Way(bLim.FileKBBuffer, hasBase, ours.Limits.FileKBBuffer, theirs.Limits.FileKBBuffer, true, "fileKBBuffer", &notes),
		NewFuncMaxLOC:         mergeInt3Way(bLim.NewFuncMaxLOC, hasBase, ours.Limits.NewFuncMaxLOC, theirs.Limits.NewFuncMaxLOC, true, "newFuncMaxLoc", &notes),
		FuncBuffer:            mergeInt3Way(bLim.FuncBuffer, hasBase, ours.Limits.FuncBuffer, theirs.Limits.FuncBuffer, true, "funcBuffer", &notes),
		NewKernelFuncMaxLOC:   mergePositiveCap3Way(bLim.NewKernelFuncMaxLOC, hasBase, ours.Limits.NewKernelFuncMaxLOC, theirs.Limits.NewKernelFuncMaxLOC, "newKernelFuncMaxLoc", &notes),
		NewComponentMaxStates: mergeInt3Way(bLim.NewComponentMaxStates, hasBase, ours.Limits.NewComponentMaxStates, theirs.Limits.NewComponentMaxStates, true, "newComponentMaxStates", &notes),
		StateBuffer:           mergeInt3Way(bLim.StateBuffer, hasBase, ours.Limits.StateBuffer, theirs.Limits.StateBuffer, true, "stateBuffer", &notes),
		MaxCouplingEdges:      mergeInt3Way(bLim.MaxCouplingEdges, hasBase, ours.Limits.MaxCouplingEdges, theirs.Limits.MaxCouplingEdges, true, "maxCouplingEdges", &notes),
		MaxCycleNodes:         mergeInt3Way(bLim.MaxCycleNodes, hasBase, ours.Limits.MaxCycleNodes, theirs.Limits.MaxCycleNodes, true, "maxCycleNodes", &notes),
		MaxDupLines:           mergeInt3Way(bLim.MaxDupLines, hasBase, ours.Limits.MaxDupLines, theirs.Limits.MaxDupLines, true, "maxDupLines", &notes),
		MaxHardFindings:       mergeInt3Way(bLim.MaxHardFindings, hasBase, ours.Limits.MaxHardFindings, theirs.Limits.MaxHardFindings, true, "maxHardFindings", &notes),
		MaxDebtMarkers:        mergeInt3Way(bLim.MaxDebtMarkers, hasBase, ours.Limits.MaxDebtMarkers, theirs.Limits.MaxDebtMarkers, true, "maxDebtMarkers", &notes),
		MaxLayerViolations:    mergeInt3Way(bLim.MaxLayerViolations, hasBase, ours.Limits.MaxLayerViolations, theirs.Limits.MaxLayerViolations, true, "maxLayerViolations", &notes),
		MaxGoSerialTests:      mergeOptInt3Way(bLim.MaxGoSerialTests, hasBase, ours.Limits.MaxGoSerialTests, theirs.Limits.MaxGoSerialTests, "maxGoSerialTests", &notes),
		MaxSharedStateSpread:  mergeOptInt3Way(bLim.MaxSharedStateSpread, hasBase, ours.Limits.MaxSharedStateSpread, theirs.Limits.MaxSharedStateSpread, "maxSharedStateSpread", &notes),
		NewStateMaxFiles:      mergePositiveCap3Way(bLim.NewStateMaxFiles, hasBase, ours.Limits.NewStateMaxFiles, theirs.Limits.NewStateMaxFiles, "newStateMaxFiles", &notes),
		StateSpreadBuffer:     mergeInt3Way(bLim.StateSpreadBuffer, hasBase, ours.Limits.StateSpreadBuffer, theirs.Limits.StateSpreadBuffer, true, "stateSpreadBuffer", &notes),
		NewHostMaxFiles:       mergePositiveCap3Way(bLim.NewHostMaxFiles, hasBase, ours.Limits.NewHostMaxFiles, theirs.Limits.NewHostMaxFiles, "newHostMaxFiles", &notes),
		HostSpanBuffer:        mergeInt3Way(bLim.HostSpanBuffer, hasBase, ours.Limits.HostSpanBuffer, theirs.Limits.HostSpanBuffer, true, "hostSpanBuffer", &notes),
	}

	var bFiles, bFuncs, bStates, bSharedStates, bHostSpans map[string]int
	var bBytes map[string]float64
	var bCustom map[string]CustomRatchetCap
	if base != nil {
		bFiles, bFuncs, bStates = base.Files, base.Funcs, base.WebStates
		bSharedStates, bHostSpans = base.SharedStates, base.HostSpans
		bBytes, bCustom = base.FileBytesKB, base.Custom
	}

	files := mergeNumericMap(bFiles, ours.Files, theirs.Files, true, "files", &notes)
	if files == nil {
		files = map[string]int{}
	}
	funcs := mergeNumericMap(bFuncs, ours.Funcs, theirs.Funcs, true, "funcs", &notes)
	if funcs == nil {
		funcs = map[string]int{}
	}

	merged := Ratchet{
		Version:      ver,
		Limits:       lim,
		Files:        files,
		FileBytesKB:  mergeNumericMap(bBytes, ours.FileBytesKB, theirs.FileBytesKB, true, "fileBytesKB", &notes),
		Funcs:        funcs,
		WebStates:    mergeNumericMap(bStates, ours.WebStates, theirs.WebStates, true, "webStates", &notes),
		SharedStates: mergeNumericMap(bSharedStates, ours.SharedStates, theirs.SharedStates, true, "sharedStates", &notes),
		HostSpans:    mergeNumericMap(bHostSpans, ours.HostSpans, theirs.HostSpans, true, "hostSpans", &notes),
		Custom:       mergeCustomMap(bCustom, ours.Custom, theirs.Custom, &notes),
	}
	sort.Strings(notes)
	return merged, notes
}

// MergeRatchetFiles reads base/ours/theirs ratchet JSON files and atomically writes
// the merged result to outPath (or back to oursPath when outPath is empty, matching Git's %O %A %B contract).
func MergeRatchetFiles(basePath, oursPath, theirsPath, outPath string) ([]string, error) {
	base, err := loadOptionalRatchet(basePath)
	if err != nil {
		return nil, fmt.Errorf("读取基线版本 (%s) 失败：%w", basePath, err)
	}
	ours, err := loadOptionalRatchet(oursPath)
	if err != nil {
		return nil, fmt.Errorf("读取当前分支 (%s) 失败：%w", oursPath, err)
	}
	theirs, err := loadOptionalRatchet(theirsPath)
	if err != nil {
		return nil, fmt.Errorf("读取合并来源 (%s) 失败：%w", theirsPath, err)
	}
	// A direction change has no meaningful ordering against an independent
	// initialization in the opposite direction. Never write a guessed policy.
	if ours != nil && theirs != nil {
		for key, a := range ours.Custom {
			b, ok := theirs.Custom[key]
			if !ok || (a.Direction == "higher") == (b.Direction == "higher") {
				continue
			}
			if base != nil {
				if _, ok := base.Custom[key]; ok {
					continue
				}
			}
			return nil, fmt.Errorf("指标 %q 的棘轮方向冲突，请统一 lower 或 higher", key)
		}
	}
	merged, notes := MergeRatchets(base, ours, theirs)
	target := outPath
	if target == "" {
		target = oursPath
	}
	if err := SaveRatchet(target, merged); err != nil {
		return nil, fmt.Errorf("写回合并结果 (%s) 失败：%w", target, err)
	}
	return notes, nil
}

func loadOptionalRatchet(p string) (*Ratchet, error) {
	if p == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var r Ratchet
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func cloneRatchet(r Ratchet) Ratchet {
	b, _ := json.Marshal(r)
	var out Ratchet
	_ = json.Unmarshal(b, &out)
	if out.Files == nil {
		out.Files = map[string]int{}
	}
	if out.Funcs == nil {
		out.Funcs = map[string]int{}
	}
	return out
}

func mergeInt3Way(bVal int, hasBase bool, oVal, tVal int, lowerStricter bool, label string, notes *[]string) int {
	if oVal == tVal {
		return oVal
	}
	if hasBase {
		if oVal == bVal {
			return tVal
		}
		if tVal == bVal {
			return oVal
		}
	}
	win := oVal
	if (lowerStricter && tVal < oVal) || (!lowerStricter && tVal > oVal) {
		win = tVal
	}
	*notes = append(*notes, fmt.Sprintf("%s: 并发修改 (%d vs %d) -> 取更严 %d", label, oVal, tVal, win))
	return win
}

// mergePositiveCap3Way merges an optional upper-bound cap where 0 means disabled/exempt
// and any positive value is a stricter cap (smaller positive value is stricter).
func mergePositiveCap3Way(bVal int, hasBase bool, oVal, tVal int, label string, notes *[]string) int {
	if oVal == tVal {
		return oVal
	}
	if hasBase {
		if oVal == bVal {
			return tVal
		}
		if tVal == bVal {
			return oVal
		}
	}
	if oVal <= 0 {
		return tVal
	}
	if tVal <= 0 {
		return oVal
	}
	win := min(oVal, tVal)
	*notes = append(*notes, fmt.Sprintf("%s: 并发修改 (%d vs %d) -> 取更严 %d", label, oVal, tVal, win))
	return win
}

func floatEq(a, b float64) bool { return math.Abs(a-b) <= 1e-9 }

func mergeFloat3Way(bVal float64, hasBase bool, oVal, tVal float64, lowerStricter bool, label string, notes *[]string) float64 {
	if floatEq(oVal, tVal) {
		return oVal
	}
	if hasBase {
		if floatEq(oVal, bVal) {
			return tVal
		}
		if floatEq(tVal, bVal) {
			return oVal
		}
	}
	win := oVal
	if (lowerStricter && tVal < oVal) || (!lowerStricter && tVal > oVal) {
		win = tVal
	}
	*notes = append(*notes, fmt.Sprintf("%s: 并发修改 (%.3g vs %.3g) -> 取更严 %.3g", label, oVal, tVal, win))
	return win
}

func mergeOptInt3Way(bPtr *int, hasBase bool, oPtr, tPtr *int, label string, notes *[]string) *int {
	if oPtr == nil && tPtr == nil {
		return nil
	}
	if oPtr != nil && tPtr != nil {
		hasBVal := hasBase && bPtr != nil
		bVal := 0
		if hasBVal {
			bVal = *bPtr
		}
		v := mergeInt3Way(bVal, hasBVal, *oPtr, *tPtr, true, label, notes)
		return &v
	}
	// Exactly one side is non-nil.
	side := oPtr
	if side == nil {
		side = tPtr
	}
	if hasBase && bPtr != nil && *side == *bPtr {
		// One side explicitly removed the cap while the other left it untouched.
		return nil
	}
	v := *side
	return &v
}

type numConstraint interface{ ~int | ~float64 }

func mergeNumericMap[T numConstraint](base, ours, theirs map[string]T, lowerStricter bool, section string, notes *[]string) map[string]T {
	keys := map[string]bool{}
	for k := range base {
		keys[k] = true
	}
	for k := range ours {
		keys[k] = true
	}
	for k := range theirs {
		keys[k] = true
	}
	if len(keys) == 0 {
		return nil
	}
	sortedKeys := make([]string, 0, len(keys))
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	out := map[string]T{}
	for _, k := range sortedKeys {
		bVal, inB := base[k]
		oVal, inO := ours[k]
		tVal, inT := theirs[k]
		switch {
		case !inO && !inT:
			continue
		case inO && !inT:
			if inB && ((lowerStricter && float64(oVal) <= float64(bVal)+1e-9) || (!lowerStricter && float64(oVal) >= float64(bVal)-1e-9)) {
				continue
			}
			out[k] = oVal
		case !inO && inT:
			if inB && ((lowerStricter && float64(tVal) <= float64(bVal)+1e-9) || (!lowerStricter && float64(tVal) >= float64(bVal)-1e-9)) {
				continue
			}
			out[k] = tVal
		default:
			if floatEq(float64(oVal), float64(tVal)) {
				out[k] = oVal
				continue
			}
			if inB && floatEq(float64(oVal), float64(bVal)) {
				out[k] = tVal
				continue
			}
			if inB && floatEq(float64(tVal), float64(bVal)) {
				out[k] = oVal
				continue
			}
			win := oVal
			if (lowerStricter && tVal < oVal) || (!lowerStricter && tVal > oVal) {
				win = tVal
			}
			*notes = append(*notes, fmt.Sprintf("%s[%s]: 并发收紧 (%v vs %v) -> 取更严 %v", section, k, oVal, tVal, win))
			out[k] = win
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeCustomMap(base, ours, theirs map[string]CustomRatchetCap, notes *[]string) map[string]CustomRatchetCap {
	keys := map[string]bool{}
	for k := range base {
		keys[k] = true
	}
	for k := range ours {
		keys[k] = true
	}
	for k := range theirs {
		keys[k] = true
	}
	if len(keys) == 0 {
		return nil
	}
	sortedKeys := make([]string, 0, len(keys))
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	out := map[string]CustomRatchetCap{}
	for _, k := range sortedKeys {
		bCap, inB := base[k]
		oCap, inO := ours[k]
		tCap, inT := theirs[k]
		switch {
		case !inO && !inT:
			continue
		case inO && !inT:
			if inB && customCapEq(oCap, bCap) {
				continue
			}
			out[k] = oCap
		case !inO && inT:
			if inB && customCapEq(tCap, bCap) {
				continue
			}
			out[k] = tCap
		default:
			dir := oCap.Direction
			if dir != tCap.Direction {
				switch {
				case inB && dir == bCap.Direction:
					dir = tCap.Direction
				case inB && tCap.Direction == bCap.Direction:
				case dir == "":
					dir = tCap.Direction
				case tCap.Direction != "":
					// Independent, incompatible policy declarations have no stricter direction.
					dir = "lower"
					*notes = append(*notes, fmt.Sprintf("custom.%s: 方向冲突，使用默认 lower，请核对指标定义", k))
				}
			}
			lowerStricter := dir != "higher"
			itemLimit := mergeOptFloat3Way(bCap.ItemLimit, inB, oCap.ItemLimit, tCap.ItemLimit, lowerStricter, "custom."+k+".itemLimit", notes)
			itemBase := bCap.Items
			if itemLimit == nil {
				// Without a fallback threshold, removal loses protection. Keep a concurrent
				// tightening when one branch removes the entity; drop it if both remove it.
				itemBase = nil
			}
			out[k] = CustomRatchetCap{
				Direction: dir,
				Limit:     mergeFloat3Way(bCap.Limit, inB, oCap.Limit, tCap.Limit, lowerStricter, "custom."+k+".limit", notes),
				Buffer:    mergeFloat3Way(bCap.Buffer, inB, oCap.Buffer, tCap.Buffer, true, "custom."+k+".buffer", notes),
				BufferPct: mergeFloat3Way(bCap.BufferPct, inB, oCap.BufferPct, tCap.BufferPct, true, "custom."+k+".bufferPct", notes),
				ItemLimit: itemLimit,
				Items:     mergeNumericMap(itemBase, oCap.Items, tCap.Items, lowerStricter, "custom."+k+".items", notes),
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeOptFloat3Way(bPtr *float64, hasBase bool, oPtr, tPtr *float64, lowerStricter bool, label string, notes *[]string) *float64 {
	if oPtr == nil && tPtr == nil {
		return nil
	}
	if oPtr != nil && tPtr != nil {
		hasBVal := hasBase && bPtr != nil
		bVal := 0.0
		if hasBVal {
			bVal = *bPtr
		}
		v := mergeFloat3Way(bVal, hasBVal, *oPtr, *tPtr, lowerStricter, label, notes)
		return &v
	}
	side := oPtr
	if side == nil {
		side = tPtr
	}
	if hasBase && bPtr != nil && floatEq(*side, *bPtr) {
		return nil
	}
	v := *side
	return &v
}

func customCapEq(a, b CustomRatchetCap) bool {
	if a.Direction != b.Direction || !floatEq(a.Limit, b.Limit) || !floatEq(a.Buffer, b.Buffer) || !floatEq(a.BufferPct, b.BufferPct) {
		return false
	}
	if (a.ItemLimit == nil) != (b.ItemLimit == nil) {
		return false
	}
	if a.ItemLimit != nil && !floatEq(*a.ItemLimit, *b.ItemLimit) {
		return false
	}
	if len(a.Items) != len(b.Items) {
		return false
	}
	for k, v := range a.Items {
		bv, ok := b.Items[k]
		if !ok || !floatEq(v, bv) {
			return false
		}
	}
	return true
}
