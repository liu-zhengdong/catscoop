package graph

import (
	"math"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type DupPair struct {
	FileA        string `json:"fileA"`
	FileB        string `json:"fileB"`
	Lang         string `json:"lang"`
	DupLines     int    `json:"dupLines"`
	ShortFilePct int    `json:"similarity"` // Preserve the wire key for existing dashboards.
	SampleLineA  int    `json:"sampleLineA"`
	SampleEndA   int    `json:"sampleEndA"`
	SampleLineB  int    `json:"sampleLineB"`
	SampleEndB   int    `json:"sampleEndB"`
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

// Windows are emitted in source order, but short windows are omitted. Count
// the union by normalized line offset, never by position in the filtered slice.
func (st *dupFileState) coveredLines(matches func(lang.DupWindow) bool) int {
	count, end := 0, 0
	for _, w := range st.windows {
		if matches(w) {
			start := max(end, w.Offset)
			end = w.Offset + lang.DupWindowSize
			count += end - start
		}
	}
	return count
}

func (dt *DuplicationTracker) recalcFile(filePath string) {
	st := dt.files[filePath]
	if st == nil {
		return
	}
	oldDup := dt.fileDupCount[filePath]
	newDup := st.coveredLines(func(w lang.DupWindow) bool {
		n := len(dt.hashIndex[w.Hash])
		return n >= 2 && n <= lang.DupMaxIdiomFiles
	})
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
		var current, best lineSpan
		cnt := st.coveredLines(func(w lang.DupWindow) bool {
			if _, ok := shared[w.Hash]; !ok {
				return false
			}
			if current.start == 0 || w.Start > current.end+2 {
				current.start = w.Start
			}
			current.end = w.End
			if current.end-current.start >= best.end-best.start {
				best = current
			}
			return true
		})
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
		dupLines := min(cntA, cntB)
		if dupLines < lang.DupWindowSize {
			continue
		}
		shorter := min(stA.normLines, stB.normLines)
		langLabel := lang.CanonicalLang(stA.lang)
		pairs = append(pairs, DupPair{
			FileA:        k.a,
			FileB:        k.b,
			Lang:         langLabel,
			DupLines:     dupLines,
			ShortFilePct: int(math.Round(float64(dupLines) * 100 / float64(shorter))),
			SampleLineA:  bestA.start,
			SampleEndA:   bestA.end,
			SampleLineB:  bestB.start,
			SampleEndB:   bestB.end,
		})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].DupLines != pairs[j].DupLines {
			return pairs[i].DupLines > pairs[j].DupLines
		}
		if pairs[i].ShortFilePct != pairs[j].ShortFilePct {
			return pairs[i].ShortFilePct > pairs[j].ShortFilePct
		}
		return pairs[i].FileA < pairs[j].FileA
	})
	if limit > 0 && len(pairs) > limit {
		pairs = pairs[:limit]
	}
	return pairs
}
