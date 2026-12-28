package engine

import (
	"fmt"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// collectStateSprawlHotspots aggregates runtime mutable state, remote stores, and async drivers
// per (module, lang) across all non-test files. Splitting one stateful god class into multiple
// small files cannot hide state-machine density from this module-level detector.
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
		totalLOC      int
		topFile       string
		topWeight     int
	}
	buckets := map[bucketKey]*bucket{}
	for _, ir := range files {
		if ir.IsTest || ir.StateSurface == nil {
			continue
		}
		ss := ir.StateSurface
		w := ss.MutableFields*12 + ss.RemoteStores*15 + ss.AsyncEntries*10
		if w <= 0 {
			continue
		}
		k := bucketKey{module: ir.Module, lang: lang.CanonicalLang(ir.Lang)}
		b := buckets[k]
		if b == nil {
			b = &bucket{}
			buckets[k] = b
		}
		b.mutFields += ss.MutableFields
		b.remStores += ss.RemoteStores
		b.asyncEntries += ss.AsyncEntries
		b.statefulFiles++
		b.totalLOC += ir.LOC
		if w > b.topWeight || (w == b.topWeight && ir.Path < b.topFile) {
			b.topWeight = w
			b.topFile = ir.Path
		}
	}

	var out []HotspotItem
	for k, b := range buckets {
		total := b.mutFields + b.remStores + b.asyncEntries
		if total < 8 || b.mutFields < 3 || (b.remStores+b.asyncEntries == 0 && b.mutFields < 6) {
			continue
		}
		score := b.mutFields*12 + b.remStores*15 + b.asyncEntries*10
		if b.remStores > 0 && b.mutFields >= 2 {
			score += 40
		}
		out = append(out, HotspotItem{
			Kind:   "state-sprawl",
			Lang:   k.lang,
			Path:   b.topFile,
			Line:   1,
			Symbol: k.module,
			Metric: fmt.Sprintf("状态面 %d 可变态 · %d 远端态 · %d 异步入口（跨 %d 文件）",
				b.mutFields, b.remStores, b.asyncEntries, b.statefulFiles),
			Score: score,
			LOC:   b.totalLOC,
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
