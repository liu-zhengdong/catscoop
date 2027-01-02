package engine

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func stateSurfaceWeight(mut, rem, async int) int {
	w := mut*12 + rem*15 + async*10
	if rem > 0 && mut >= 2 {
		w += 40
	}
	return w
}

// collectStateSprawlHotspots measures state-machine density (per kLOC) and peak single-file
// state weight per (module, lang) across all non-test files.
// Module-wide density is invariant when one stateful god class is split across multiple files
// in the same module, while preventing sparse utility/UI packages from inflating via linear sum.
// Peak single-file weight (topWeight) is an intentional per-file concentration fallback for
// spotting one overloaded state file inside an otherwise large sparse module; unlike module
// density, topWeight (and peak-driven score/eligibility) decreases when state is split out.
func collectStateSprawlHotspots(files map[string]*lang.FileIR) []HotspotItem {
	type bucketKey struct {
		module string
		lang   string
	}
	type bucket struct {
		mutFields     int
		remStores     int
		asyncEntries  int
		statefulFiles int
		modLOC        int
		topFile       string
		topWeight     int
		topMut        int
		topRem        int
		topAsync      int
	}
	buckets := map[bucketKey]*bucket{}
	for _, ir := range files {
		if ir.IsTest {
			continue
		}
		k := bucketKey{module: ir.Module, lang: lang.CanonicalLang(ir.Lang)}
		b := buckets[k]
		if b == nil {
			b = &bucket{}
			buckets[k] = b
		}
		b.modLOC += ir.LOC
		if ir.StateSurface == nil {
			continue
		}
		ss := ir.StateSurface
		w := stateSurfaceWeight(ss.MutableFields, ss.RemoteStores, ss.AsyncEntries)
		if w <= 0 {
			continue
		}
		b.mutFields += ss.MutableFields
		b.remStores += ss.RemoteStores
		b.asyncEntries += ss.AsyncEntries
		b.statefulFiles++
		if w > b.topWeight || (w == b.topWeight && ir.Path < b.topFile) {
			b.topWeight = w
			b.topFile = ir.Path
			b.topMut = ss.MutableFields
			b.topRem = ss.RemoteStores
			b.topAsync = ss.AsyncEntries
		}
	}

	var out []HotspotItem
	for k, b := range buckets {
		total := b.mutFields + b.remStores + b.asyncEntries
		if total < 8 || b.mutFields < 3 || (b.remStores+b.asyncEntries == 0 && b.mutFields < 6) {
			continue
		}
		raw := stateSurfaceWeight(b.mutFields, b.remStores, b.asyncEntries)
		density := int(math.Round(float64(raw) / math.Max(0.5, float64(b.modLOC)/1000.0)))
		// Require either genuine module-wide state density or a single heavily stateful file;
		// sparse utility packages with 1–2 containers per file should not crowd out real hotspots.
		if density < 120 && b.topWeight < 140 {
			continue
		}
		score := max(density, b.topWeight)
		metric := fmt.Sprintf("模块密度 %d/kL · %d 可变态 · %d 远端态 · %d 异步入口（跨 %d 文件）",
			density, b.mutFields, b.remStores, b.asyncEntries, b.statefulFiles)
		if b.topWeight > density {
			metric = fmt.Sprintf("峰值文件 %d 可变态 · %d 远端态 · %d 异步入口（模块密度 %d/kL，跨 %d 文件）",
				b.topMut, b.topRem, b.topAsync, density, b.statefulFiles)
		}
		out = append(out, HotspotItem{
			Kind:   "state-sprawl",
			Lang:   k.lang,
			Path:   b.topFile,
			Line:   1,
			Symbol: k.module,
			Metric: metric,
			Score:  score,
			LOC:    b.modLOC,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Symbol < out[j].Symbol
	})
	return out
}

// collectStateSpreadHotspots surfaces packages with high intra-package mutable state
// cross-file spread or oversized multi-file receiver hosts (un-diluted by package LOC).
func collectStateSpreadHotspots(spread graph.StateSpreadSummary, existing []HotspotItem) []HotspotItem {
	type pkgBucket struct {
		pkg        string
		lang       string
		declFile   string
		pkgSpread  int
		stateCount int
		topState   *graph.SharedStateItem
		topHost    *graph.HostSpanItem
	}
	buckets := map[string]*pkgBucket{}
	ensure := func(pkg, l, declFile string) *pkgBucket {
		k := l + "::" + pkg
		b := buckets[k]
		if b == nil {
			b = &pkgBucket{pkg: pkg, lang: l, declFile: declFile}
			buckets[k] = b
		}
		if b.declFile == "" {
			b.declFile = declFile
		}
		return b
	}

	for i := range spread.SharedStates {
		st := &spread.SharedStates[i]
		b := ensure(st.Pkg, st.Lang, st.DeclFile)
		b.pkgSpread += st.Spread
		b.stateCount++
		if b.topState == nil || st.Spread > b.topState.Spread || (st.Spread == b.topState.Spread && st.Files > b.topState.Files) {
			b.topState = st
			if st.DeclFile != "" {
				b.declFile = st.DeclFile
			}
		}
	}
	for i := range spread.HostSpans {
		h := &spread.HostSpans[i]
		b := ensure(h.Pkg, h.Lang, h.DeclFile)
		if b.topHost == nil || h.Files > b.topHost.Files || (h.Files == b.topHost.Files && h.Methods > b.topHost.Methods) {
			b.topHost = h
			if b.declFile == "" {
				b.declFile = h.DeclFile
			}
		}
	}

	existingByMod := map[string]int{}
	for idx, it := range existing {
		if it.Kind == "state-sprawl" {
			existingByMod[it.Lang+"::"+it.Symbol] = idx
		}
	}

	out := append([]HotspotItem(nil), existing...)
	for _, b := range buckets {
		hasState := b.topState != nil && (b.topState.Files >= 5 || b.pkgSpread >= 25)
		hasHost := b.topHost != nil && b.topHost.Files >= 10
		if !hasState && !hasHost {
			continue
		}
		var parts []string
		score := 0
		if b.topState != nil && (hasState || b.pkgSpread > 0) {
			writeNote := ""
			if b.topState.WriteFiles > 0 {
				writeNote = fmt.Sprintf("/%d写锁", b.topState.WriteFiles)
			}
			parts = append(parts, fmt.Sprintf("%s 跨 %d 文件%s（包内共享税 %d）", b.topState.Symbol, b.topState.Files, writeNote, b.pkgSpread))
			score = max(score, max(b.topState.Spread*8+b.topState.WriteFiles*10, b.pkgSpread*2))
		}
		if b.topHost != nil && hasHost {
			parts = append(parts, fmt.Sprintf("宿主 %s 跨 %d 文件/%d 方法", b.topHost.Type, b.topHost.Files, b.topHost.Methods))
			score = max(score, b.topHost.Files*8+b.topHost.Methods/5)
		}
		item := HotspotItem{
			Kind:   "state-sprawl",
			Lang:   b.lang,
			Path:   b.declFile,
			Line:   1,
			Symbol: b.pkg,
			Metric: strings.Join(parts, " · "),
			Score:  score,
		}
		if idx, ok := existingByMod[b.lang+"::"+b.pkg]; ok {
			if item.Score >= out[idx].Score {
				out[idx] = item
			}
		} else {
			out = append(out, item)
		}
	}
	return out
}
