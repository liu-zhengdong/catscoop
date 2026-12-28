package graph

import (
	"math"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type DupPair struct {
	FileA       string `json:"fileA"`
	FileB       string `json:"fileB"`
	Lang        string `json:"lang"`
	DupLines    int    `json:"dupLines"`
	Similarity  int    `json:"similarity"`
	SampleLineA int    `json:"sampleLineA"`
	SampleEndA  int    `json:"sampleEndA"`
	SampleLineB int    `json:"sampleLineB"`
	SampleEndB  int    `json:"sampleEndB"`
}

type dupFileState struct {
	lang         string
	normLines    int
	windows      []lang.DupWindow
	uniqueHashes []uint64
}

// DuplicationTracker incrementally tracks cross-file normalized code duplication
// across commits in O(changed_windows) time.
type DuplicationTracker struct {
	files          map[string]*dupFileState
	hashIndex      map[uint64]map[string]struct{}
	fileDupCount   map[string]int
	totalNormLines int
	totalDupLines  int
}

func NewDuplicationTracker() *DuplicationTracker {
	return &DuplicationTracker{
		files:        make(map[string]*dupFileState),
		hashIndex:    make(map[uint64]map[string]struct{}),
		fileDupCount: make(map[string]int),
	}
}

func (dt *DuplicationTracker) UpdateFile(filePath, fileLang string, fp *lang.DupFingerprint) {
	dirty := map[string]struct{}{}
	if prev, ok := dt.files[filePath]; ok {
		dt.totalNormLines -= prev.normLines
		dt.totalDupLines -= dt.fileDupCount[filePath]
		delete(dt.fileDupCount, filePath)
		delete(dt.files, filePath)
		for _, h := range prev.uniqueHashes {
			set := dt.hashIndex[h]
			if set == nil {
				continue
			}
			wasTracked := len(set) <= lang.DupMaxIdiomFiles+1
			delete(set, filePath)
			if len(set) == 0 {
				delete(dt.hashIndex, h)
			} else if wasTracked || len(set) <= lang.DupMaxIdiomFiles {
				for o := range set {
					dirty[o] = struct{}{}
				}
			}
		}
	}

	if fp != nil && fp.NormLines > 0 {
		seen := make(map[uint64]struct{}, len(fp.Windows))
		uniq := make([]uint64, 0, len(fp.Windows))
		for _, w := range fp.Windows {
			if _, ok := seen[w.Hash]; !ok {
				seen[w.Hash] = struct{}{}
				uniq = append(uniq, w.Hash)
			}
		}
		dt.files[filePath] = &dupFileState{
			lang:         fileLang,
			normLines:    fp.NormLines,
			windows:      fp.Windows,
			uniqueHashes: uniq,
		}
		dt.totalNormLines += fp.NormLines
		dirty[filePath] = struct{}{}
		for _, h := range uniq {
			set := dt.hashIndex[h]
			if set == nil {
				set = make(map[string]struct{}, 2)
				dt.hashIndex[h] = set
			}
			set[filePath] = struct{}{}
			if len(set) >= 2 && len(set) <= lang.DupMaxIdiomFiles+1 {
				for o := range set {
					dirty[o] = struct{}{}
				}
			}
		}
	}

	for p := range dirty {
		dt.recalcFile(p)
	}
}

func (dt *DuplicationTracker) recalcFile(filePath string) {
	st := dt.files[filePath]
	if st == nil {
		return
	}
	oldDup := dt.fileDupCount[filePath]
	var covered []bool
	newDup := 0
	for i, w := range st.windows {
		set := dt.hashIndex[w.Hash]
		if len(set) >= 2 && len(set) <= lang.DupMaxIdiomFiles {
			if covered == nil {
				covered = make([]bool, st.normLines)
			}
			end := i + lang.DupWindowSize
			if end > st.normLines {
				end = st.normLines
			}
			for j := i; j < end; j++ {
				if !covered[j] {
					covered[j] = true
					newDup++
				}
			}
		}
	}
	if newDup != oldDup {
		dt.totalDupLines += newDup - oldDup
		dt.fileDupCount[filePath] = newDup
	}
}

func (dt *DuplicationTracker) Summary() (dupLines, normLines int, dupRate float64) {
	if dt.totalNormLines > 0 {
		dupRate = math.Round((float64(dt.totalDupLines)/float64(dt.totalNormLines))*10000) / 100
	}
	return dt.totalDupLines, dt.totalNormLines, dupRate
}

type lineSpan struct{ start, end int }

func mergeSpans(spans []lineSpan) []lineSpan {
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})
	merged := []lineSpan{spans[0]}
	for _, cur := range spans[1:] {
		last := &merged[len(merged)-1]
		if cur.start <= last.end+2 {
			if cur.end > last.end {
				last.end = cur.end
			}
		} else {
			merged = append(merged, cur)
		}
	}
	return merged
}

func (dt *DuplicationTracker) TopPairs(limit int) []DupPair {
	type pairKey struct{ a, b string }
	pairHashes := make(map[pairKey]map[uint64]struct{})
	for h, set := range dt.hashIndex {
		if len(set) < 2 || len(set) > lang.DupMaxIdiomFiles {
			continue
		}
		arr := make([]string, 0, len(set))
		for f := range set {
			arr = append(arr, f)
		}
		sort.Strings(arr)
		for i := 0; i < len(arr); i++ {
			for j := i + 1; j < len(arr); j++ {
				k := pairKey{a: arr[i], b: arr[j]}
				hs := pairHashes[k]
				if hs == nil {
					hs = make(map[uint64]struct{})
					pairHashes[k] = hs
				}
				hs[h] = struct{}{}
			}
		}
	}

	cover := func(st *dupFileState, shared map[uint64]struct{}) (int, lineSpan) {
		cov := make([]bool, st.normLines)
		var spans []lineSpan
		cnt := 0
		for i, w := range st.windows {
			if _, ok := shared[w.Hash]; !ok {
				continue
			}
			spans = append(spans, lineSpan{start: w.Start, end: w.End})
			end := i + lang.DupWindowSize
			if end > st.normLines {
				end = st.normLines
			}
			for j := i; j < end; j++ {
				if !cov[j] {
					cov[j] = true
					cnt++
				}
			}
		}
		merged := mergeSpans(spans)
		best := lineSpan{1, 1}
		for _, sp := range merged {
			if sp.end-sp.start >= best.end-best.start {
				best = sp
			}
		}
		return cnt, best
	}

	var pairs []DupPair
	for k, shared := range pairHashes {
		stA, stB := dt.files[k.a], dt.files[k.b]
		if stA == nil || stB == nil {
			continue
		}
		cntA, bestA := cover(stA, shared)
		cntB, bestB := cover(stB, shared)
		dupLines := cntA
		if cntB < dupLines {
			dupLines = cntB
		}
		if dupLines < lang.DupWindowSize {
			continue
		}
		minNorm := stA.normLines
		if stB.normLines < minNorm {
			minNorm = stB.normLines
		}
		if minNorm < 1 {
			minNorm = 1
		}
		sim := int(math.Round(float64(dupLines) / float64(minNorm) * 100))
		if sim > 100 {
			sim = 100
		}
		langLabel := stA.lang
		if langLabel == "tsx" {
			langLabel = "ts"
		}
		pairs = append(pairs, DupPair{
			FileA:       k.a,
			FileB:       k.b,
			Lang:        langLabel,
			DupLines:    dupLines,
			Similarity:  sim,
			SampleLineA: bestA.start,
			SampleEndA:  bestA.end,
			SampleLineB: bestB.start,
			SampleEndB:  bestB.end,
		})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].DupLines != pairs[j].DupLines {
			return pairs[i].DupLines > pairs[j].DupLines
		}
		if pairs[i].Similarity != pairs[j].Similarity {
			return pairs[i].Similarity > pairs[j].Similarity
		}
		return pairs[i].FileA < pairs[j].FileA
	})
	if limit > 0 && len(pairs) > limit {
		pairs = pairs[:limit]
	}
	return pairs
}
