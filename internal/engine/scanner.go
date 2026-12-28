package engine

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type HotspotItem struct {
	Kind     string `json:"kind"` // func | react-state | wide-class
	Lang     string `json:"lang"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	EndLine  int    `json:"endLine,omitempty"`
	Symbol   string `json:"symbol"`
	Metric   string `json:"metric"`
	Score    int    `json:"score"`
	LOC      int    `json:"loc,omitempty"`
	Branches int    `json:"branches,omitempty"`
}

type MonolithItem struct {
	Path   string `json:"path"`
	Lang   string `json:"lang"`
	Module string `json:"module"`
	LOC    int    `json:"loc"`
	Bytes  int    `json:"bytes"`
}

type AuthorSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Email       string `json:"email,omitempty"`
	Color       string `json:"color"`
	Initials    string `json:"initials"`
	Commits     int    `json:"commits"`
	AddLines    int    `json:"add"`
	DelLines    int    `json:"del"`
	BizNet      int    `json:"bizNet"`
	FixCommits  int    `json:"fixCommits"`
	ReworkFiles int    `json:"reworkFiles"`
}

type WorkspaceScan struct {
	RootDir        string
	Files          map[string]*lang.FileIR
	Metrics        graph.SnapshotMetrics
	OuterTopology  graph.OuterTopology
	InnerTopology  map[string]graph.InnerTopology
	Hotspots       []HotspotItem
	Monoliths      []MonolithItem
	Findings       []lang.Finding
	Duplicates     []graph.DupPair
	DetectedLangs  []string
	ElapsedMs      float64
}

var (
	fixSubjectRe = regexp.MustCompile(`(?i)^(?:fix|hotfix|bugfix)(?:\(|:|\s)`)
	authorPalette = []string{"#2383e2", "#0f7b6c", "#c47f17", "#84259c", "#d94343", "#2b6cb0", "#2f855a", "#b7791f"}
)

func RepoIDForPath(absPath string) string {
	clean := filepath.Clean(absPath)
	base := filepath.Base(clean)
	// Keep human-readable prefix + short hash suffix for uniqueness
	var slug strings.Builder
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			slug.WriteRune(r)
		} else if r == ' ' || r == '.' {
			slug.WriteByte('-')
		}
	}
	prefix := strings.Trim(slug.String(), "-_")
	if prefix == "" {
		prefix = "repo"
	}
	h := sha1.Sum([]byte(clean))
	return prefix + "-" + hex.EncodeToString(h[:3])
}

func listWorkspaceFiles(rootDir string) ([]string, error) {
	if out, err := runGit(rootDir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"); err == nil {
		var files []string
		for _, rec := range strings.Split(string(out), "\x00") {
			if rec == "" {
				continue
			}
			if registry.DetectLanguage(rec) != "" {
				files = append(files, rec)
			}
		}
		sort.Strings(files)
		return files, nil
	}
	// Non-git directory fallback
	var files []string
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if registry.ShouldIgnorePath(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(rootDir, p)
		rel = filepath.ToSlash(rel)
		if registry.DetectLanguage(rel) != "" {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// ScanWorkspace performs a fast parallel AST scan of the live working tree.
func ScanWorkspace(rootDir string) (*WorkspaceScan, error) {
	t0 := time.Now()
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	paths, err := listWorkspaceFiles(absRoot)
	if err != nil {
		return nil, err
	}

	results := make([]*lang.FileIR, len(paths))
	workers := runtime.GOMAXPROCS(0)
	if workers > len(paths) && len(paths) > 0 {
		workers = len(paths)
	}
	ch := make(chan int, len(paths))
	for i := range paths {
		ch <- i
	}
	close(ch)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range ch {
				rel := paths[idx]
				src, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
				if err != nil {
					continue
				}
				if ir, ok := registry.Analyze(rel, src); ok {
					results[idx] = &ir
				}
			}
		}()
	}
	wg.Wait()

	fileMap := make(map[string]*lang.FileIR, len(paths))
	dup := graph.NewDuplicationTracker()
	for _, ir := range results {
		if ir == nil {
			continue
		}
		fileMap[ir.Path] = ir
		if !ir.IsTest && ir.Dup != nil {
			dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
		}
	}

	metrics, outer, inners := graph.BuildSnapshot(fileMap, dup, true)
	hotspots, monoliths, findings := buildHeadArtifacts(fileMap)

	return &WorkspaceScan{
		RootDir:       absRoot,
		Files:         fileMap,
		Metrics:       metrics,
		OuterTopology: outer,
		InnerTopology: inners,
		Hotspots:      hotspots,
		Monoliths:     monoliths,
		Findings:      findings,
		Duplicates:    dup.TopPairs(30),
		DetectedLangs: detectLangList(metrics.LangLOC),
		ElapsedMs:     float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

func detectLangList(langLOC map[string]int) []string {
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range langLOC {
		if v > 0 {
			list = append(list, kv{k, v})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, item.k)
	}
	return out
}

func buildHeadArtifacts(files map[string]*lang.FileIR) ([]HotspotItem, []MonolithItem, []lang.Finding) {
	var hotspots []HotspotItem
	var monoliths []MonolithItem
	var findings []lang.Finding

	for _, ir := range files {
		for _, f := range ir.Findings {
			findings = append(findings, f)
		}
		if ir.IsTest {
			continue
		}
		l := ir.Lang
		if l == "tsx" {
			l = "ts"
		}
		monoliths = append(monoliths, MonolithItem{
			Path: ir.Path, Lang: l, Module: ir.Module, LOC: ir.LOC, Bytes: ir.Bytes,
		})
		for _, fn := range ir.Functions {
			if fn.LOC >= 120 || fn.Branches >= 25 {
				hotspots = append(hotspots, HotspotItem{
					Kind: "func", Lang: l, Path: ir.Path, Line: fn.Line, EndLine: fn.EndLine,
					Symbol: fn.DisplayName + "()",
					Metric: fmt.Sprintf("%d 行 · %d 分支", fn.LOC, fn.Branches),
					Score:  fn.LOC + fn.Branches*4, LOC: fn.LOC, Branches: fn.Branches,
				})
			}
		}
		if totalStates := ir.HookStates + ir.HookRefs; totalStates+ir.HookEffects >= 12 {
			hotspots = append(hotspots, HotspotItem{
				Kind: "react-state", Lang: "ts", Path: ir.Path, Line: 1,
				Symbol: filepath.Base(ir.Path),
				Metric: fmt.Sprintf("%d state · %d ref · %d effect", ir.HookStates, ir.HookRefs, ir.HookEffects),
				Score:  totalStates*14 + ir.HookEffects*10, LOC: ir.LOC,
			})
		}
		for _, cls := range ir.ClassFields {
			if cls.Fields >= 20 {
				hotspots = append(hotspots, HotspotItem{
					Kind: "wide-class", Lang: l, Path: ir.Path, Line: cls.Line,
					Symbol: cls.Name,
					Metric: fmt.Sprintf("%d 字段", cls.Fields),
					Score:  cls.Fields * 10, LOC: ir.LOC,
				})
			}
		}
	}

	sort.Slice(hotspots, func(i, j int) bool {
		if hotspots[i].Score != hotspots[j].Score {
			return hotspots[i].Score > hotspots[j].Score
		}
		return hotspots[i].Path < hotspots[j].Path
	})
	if len(hotspots) > 100 {
		hotspots = hotspots[:100]
	}

	sort.Slice(monoliths, func(i, j int) bool {
		if monoliths[i].LOC != monoliths[j].LOC {
			return monoliths[i].LOC > monoliths[j].LOC
		}
		return monoliths[i].Path < monoliths[j].Path
	})
	if len(monoliths) > 80 {
		monoliths = monoliths[:80]
	}

	sevRank := map[lang.Severity]int{lang.SeverityHard: 0, lang.SeverityWarn: 1, lang.SeverityInfo: 2}
	sort.Slice(findings, func(i, j int) bool {
		if sevRank[findings[i].Severity] != sevRank[findings[j].Severity] {
			return sevRank[findings[i].Severity] < sevRank[findings[j].Severity]
		}
		if findings[i].Rule != findings[j].Rule {
			return findings[i].Rule < findings[j].Rule
		}
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		return findings[i].Line < findings[j].Line
	})
	return hotspots, monoliths, findings
}

type complexityBaseline struct {
	Surface  float64
	Branches float64
	DepEdges float64
	WFileLOC float64
}

func makeBaseline(m graph.SnapshotMetrics) complexityBaseline {
	clamp := func(v int, floor float64) float64 {
		if float64(v) < floor {
			return floor
		}
		return float64(v)
	}
	return complexityBaseline{
		Surface:  clamp(m.Surface, 10),
		Branches: clamp(m.Branches, 200),
		DepEdges: clamp(m.DepEdges, 20),
		WFileLOC: clamp(m.WeightedFileLOC, 150),
	}
}

func computeComplexity(m graph.SnapshotMetrics, b complexityBaseline) float64 {
	s := float64(m.Surface) / b.Surface
	br := float64(m.Branches) / b.Branches
	de := float64(m.DepEdges) / b.DepEdges
	wf := float64(m.WeightedFileLOC) / b.WFileLOC
	return math.Round(((s+br+de+wf)/4.0)*1000) / 1000
}

type ScanOptions struct {
	Limit int
	Name  string
	Force bool
}

type ScanStats struct {
	RepoID        string
	Commits       int
	BlobsTotal    int
	BlobsCached   int
	BlobsParsed   int
	ElapsedMs     float64
	SkippedNoDiff bool
}

func normAuthorKey(name, email string) (id, display, initials, color string) {
	e := strings.ToLower(strings.TrimSpace(email))
	n := strings.TrimSpace(name)
	if n == "" {
		n = "unknown"
	}
	id = e
	if id == "" {
		id = strings.ToLower(n)
	}
	runes := []rune(n)
	if len(runes) > 0 {
		initials = strings.ToUpper(string(runes[:1]))
	} else {
		initials = "?"
	}
	h := sha1.Sum([]byte(id))
	color = authorPalette[int(h[0])%len(authorPalette)]
	return id, n, initials, color
}

// ScanRepoHistory replays first-parent git history with SQLite blob_ir caching
// and persists sliced commit metrics, HEAD snapshot, and per-module inner topologies.
func ScanRepoHistory(st *store.Store, repoPath string, opts ScanOptions) (*ScanStats, error) {
	t0 := time.Now()
	absPath, err := filepath.Abs(repoPath)
	if err != nil {
		return nil, err
	}
	if opts.Limit <= 0 {
		opts.Limit = 200
	}
	repoName := strings.TrimSpace(opts.Name)
	if repoName == "" {
		repoName = filepath.Base(absPath)
	}
	repoID := RepoIDForPath(absPath)
	if existing, err := st.GetRepoByPath(absPath); err == nil && existing != nil {
		repoID = existing.ID
		if opts.Name == "" && existing.Name != "" {
			repoName = existing.Name
		}
	}

	events, branch, err := loadFirstParentHistory(absPath, opts.Limit)
	if err != nil {
		return nil, fmt.Errorf("load git history for %s: %w", absPath, err)
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("no git commits found in %s", absPath)
	}
	headSHA := events[len(events)-1].SHA

	if !opts.Force {
		if existing, err := st.GetRepo(repoID); err == nil && existing != nil && existing.HeadSHA == headSHA && existing.CommitCount >= len(events) && existing.ScanStatus == "ready" {
			return &ScanStats{
				RepoID:        repoID,
				Commits:       existing.CommitCount,
				ElapsedMs:     float64(time.Since(t0).Microseconds()) / 1000.0,
				SkippedNoDiff: true,
			}, nil
		}
	}

	// Mark scanning
	_ = st.UpsertRepo(store.RepoRecord{
		ID: repoID, Name: repoName, Path: absPath, DefaultBranch: branch,
		HeadSHA: headSHA, ScanStatus: "scanning", UpdatedAt: time.Now().Unix(),
	})

	// 1. Collect initial tree blobs for events[0]
	baseTree, err := listTreeBlobs(absPath, events[0].SHA)
	if err != nil {
		_ = st.SetRepoScanStatus(repoID, "error", err.Error())
		return nil, err
	}

	// 2. Gather ALL (blobSHA, relPath) keys across the entire commit window
	neededMap := map[store.BlobCacheKey]struct{}{}
	for _, te := range baseTree {
		if registry.DetectLanguage(te.Path) != "" {
			neededMap[store.BlobCacheKey{BlobSHA: te.BlobSHA, RelPath: te.Path}] = struct{}{}
		}
	}
	for _, ev := range events[1:] {
		for _, ch := range ev.RawChanges {
			if ch.NewPath != "" && ch.NewSHA != "" && registry.DetectLanguage(ch.NewPath) != "" {
				neededMap[store.BlobCacheKey{BlobSHA: ch.NewSHA, RelPath: ch.NewPath}] = struct{}{}
			}
		}
	}
	neededKeys := make([]store.BlobCacheKey, 0, len(neededMap))
	for k := range neededMap {
		neededKeys = append(neededKeys, k)
	}

	// 3. Look up SQLite blob_ir cache
	cached, err := st.GetCachedBlobIRs(neededKeys)
	if err != nil {
		_ = st.SetRepoScanStatus(repoID, "error", err.Error())
		return nil, err
	}
	var missKeys []store.BlobCacheKey
	var missSHAs []string
	for _, k := range neededKeys {
		if _, ok := cached[k]; !ok {
			missKeys = append(missKeys, k)
			missSHAs = append(missSHAs, k.BlobSHA)
		}
	}

	// 4. Batch read missed blobs and parse in parallel
	newlyParsed := make(map[store.BlobCacheKey]*lang.FileIR, len(missKeys))
	if len(missKeys) > 0 {
		blobBytes, err := batchReadBlobs(absPath, missSHAs)
		if err != nil {
			_ = st.SetRepoScanStatus(repoID, "error", err.Error())
			return nil, err
		}
		parsedSlice := make([]*lang.FileIR, len(missKeys))
		workers := runtime.GOMAXPROCS(0)
		if workers > len(missKeys) {
			workers = len(missKeys)
		}
		ch := make(chan int, len(missKeys))
		for i := range missKeys {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range ch {
					k := missKeys[idx]
					src := blobBytes[k.BlobSHA]
					if src == nil {
						continue
					}
					if ir, ok := registry.Analyze(k.RelPath, src); ok {
						parsedSlice[idx] = &ir
					}
				}
			}()
		}
		wg.Wait()
		for i, ir := range parsedSlice {
			if ir != nil {
				k := missKeys[i]
				cached[k] = ir
				newlyParsed[k] = ir
			}
		}
		if err := st.PutCachedBlobIRs(newlyParsed); err != nil {
			_ = st.SetRepoScanStatus(repoID, "error", err.Error())
			return nil, err
		}
	}

	// 5. Replay commit stream in memory with rolling conserved window (mass20, 15-commit churnRate)
	curFiles := make(map[string]*lang.FileIR, len(baseTree))
	dup := graph.NewDuplicationTracker()
	for _, te := range baseTree {
		if ir, ok := cached[store.BlobCacheKey{BlobSHA: te.BlobSHA, RelPath: te.Path}]; ok {
			curFiles[te.Path] = ir
			if !ir.IsTest && ir.Dup != nil {
				dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
			}
		}
	}

	type churnPoint struct{ bizAdd, bizNet, shortDel int }
	var win []churnPoint
	lastTouch := map[string]int{}
	authorMap := map[string]*AuthorSummary{}

	commitRows := make([]store.CommitRow, 0, len(events))
	var baseLine complexityBaseline
	var headOuter graph.OuterTopology
	var headInners map[string]graph.InnerTopology
	var headMetrics graph.SnapshotMetrics

	for idx, ev := range events {
		if idx > 0 {
			for _, ch := range ev.RawChanges {
				if ch.OldPath != "" && ch.OldPath != ch.NewPath {
					delete(curFiles, ch.OldPath)
					dup.UpdateFile(ch.OldPath, "", nil)
				}
				if ch.Status == "D" || ch.NewPath == "" {
					delete(curFiles, ch.OldPath)
					dup.UpdateFile(ch.OldPath, "", nil)
					continue
				}
				if ir, ok := cached[store.BlobCacheKey{BlobSHA: ch.NewSHA, RelPath: ch.NewPath}]; ok {
					curFiles[ch.NewPath] = ir
					if !ir.IsTest && ir.Dup != nil {
						dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
					} else {
						dup.UpdateFile(ir.Path, "", nil)
					}
				}
			}
		}

		// Churn / conserved window accounting
		addTot, delTot, bizAdd, bizDel, shortDel := 0, 0, 0, 0, 0
		reworkTouches := 0
		touched := map[string]bool{}
		for _, ns := range ev.Numstats {
			addTot += ns.Added
			delTot += ns.Deleted
			target := ns.NewPath
			if target == "" {
				target = ns.OldPath
			}
			if ns.OldPath != "" && ns.NewPath != "" && ns.OldPath != ns.NewPath {
				if prev, ok := lastTouch[ns.OldPath]; ok {
					lastTouch[ns.NewPath] = prev
					delete(lastTouch, ns.OldPath)
				}
			}
			if registry.DetectLanguage(target) == "" || registry.IsTestFile(target) {
				continue
			}
			bizAdd += ns.Added
			bizDel += ns.Deleted
			if prev, ok := lastTouch[target]; ok && idx-prev <= 15 && ns.Deleted > 0 {
				shortDel += ns.Deleted
				if ns.Deleted >= 15 {
					reworkTouches++
				}
			}
			touched[target] = true
		}
		for f := range touched {
			lastTouch[f] = idx
		}
		bizNet := bizAdd - bizDel
		win = append(win, churnPoint{bizAdd: bizAdd, bizNet: bizNet, shortDel: shortDel})
		if len(win) > 20 {
			win = win[1:]
		}
		mass20, winBizAdd, winShortDel := 0, 0, 0
		for _, wp := range win {
			mass20 += wp.bizNet
			winBizAdd += wp.bizAdd
			winShortDel += wp.shortDel
		}
		churnRate := 0.0
		if winBizAdd > 0 {
			churnRate = math.Round(math.Min(100, float64(winShortDel)/float64(winBizAdd)*100)*10) / 10
		}

		isHead := idx == len(events)-1
		snapM, outer, inners := graph.BuildSnapshot(curFiles, dup, isHead)
		if idx == 0 {
			baseLine = makeBaseline(snapM)
		}
		complexity := computeComplexity(snapM, baseLine)
		if isHead {
			headMetrics = snapM
			headOuter = outer
			headInners = inners
		}

		aid, aName, aInit, aColor := normAuthorKey(ev.AuthorName, ev.AuthorMail)
		isFix := fixSubjectRe.MatchString(ev.Subject) || strings.Contains(ev.Subject, "修复")
		as := authorMap[aid]
		if as == nil {
			as = &AuthorSummary{ID: aid, Name: aName, Email: ev.AuthorMail, Color: aColor, Initials: aInit}
			authorMap[aid] = as
		}
		as.Commits++
		as.AddLines += addTot
		as.DelLines += delTot
		as.BizNet += bizNet
		if isFix {
			as.FixCommits++
		}
		as.ReworkFiles += reworkTouches

		shortSHA := ev.SHA
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		commitRows = append(commitRows, store.CommitRow{
			Seq: idx + 1, SHA: ev.SHA, ShortSHA: shortSHA, TS: ev.TS,
			AuthorID: aid, AuthorName: aName, AuthorEmail: ev.AuthorMail,
			Subject: ev.Subject, AddLines: addTot, DelLines: delTot, BizNet: bizNet,
			FilesChanged: len(ev.Numstats), IsFix: isFix,
			Metrics: store.CommitMetrics{
				Complexity:       complexity,
				Surface:          snapM.Surface,
				Routes:           snapM.Routes,
				Tables:           snapM.Tables,
				Branches:         snapM.Branches,
				DepEdges:         snapM.DepEdges,
				BizLOC:           snapM.BizLOC,
				TestLOC:          snapM.TestLOC,
				TotalLOC:         snapM.TotalLOC,
				WeightedFileLOC:  snapM.WeightedFileLOC,
				MonolithFiles:    snapM.MonolithFiles,
				LongFuncs:        snapM.LongFuncs,
				NetCouplingEdges: snapM.NetCouplingEdges,
				CycleNodes:       snapM.CycleNodes,
				CycleRate:        snapM.CycleRate,
				HardFindings:     snapM.HardFindings,
				WarnFindings:     snapM.WarnFindings,
				DebtMarkers:      snapM.DebtMarkers,
				DupLines:         snapM.DupLines,
				DupRate:          snapM.DupRate,
				Mass20:           mass20,
				ChurnRate:        churnRate,
			},
		})
	}

	hotspots, monoliths, findings := buildHeadArtifacts(curFiles)
	dups := dup.TopPairs(30)
	authors := make([]AuthorSummary, 0, len(authorMap))
	for _, a := range authorMap {
		authors = append(authors, *a)
	}
	sort.Slice(authors, func(i, j int) bool {
		if authors[i].Commits != authors[j].Commits {
			return authors[i].Commits > authors[j].Commits
		}
		return authors[i].Name < authors[j].Name
	})

	// Build compact 30-point sparkline for multi-repo overview card
	sparkStart := len(commitRows) - 30
	if sparkStart < 0 {
		sparkStart = 0
	}
	spark := make([]float64, 0, len(commitRows)-sparkStart)
	for _, cr := range commitRows[sparkStart:] {
		spark = append(spark, cr.Metrics.Complexity)
	}

	latestCommit := commitRows[len(commitRows)-1]
	latestB, _ := json.Marshal(latestCommit.Metrics)
	outerB, _ := json.Marshal(headOuter)
	hotB, _ := json.Marshal(hotspots)
	findB, _ := json.Marshal(findings)
	monoB, _ := json.Marshal(monoliths)
	dupB, _ := json.Marshal(dups)
	authB, _ := json.Marshal(authors)
	sumB, _ := json.Marshal(map[string]any{
		"headSha":     headSHA,
		"branch":      branch,
		"commitCount": len(commitRows),
		"langLoc":     headMetrics.LangLOC,
		"latest":      latestCommit.Metrics,
		"blobsCached": len(cached) - len(newlyParsed),
		"blobsParsed": len(newlyParsed),
		"scanMs":      math.Round(float64(time.Since(t0).Microseconds())/100) / 10,
	})

	now := time.Now().Unix()
	repoRec := store.RepoRecord{
		ID:            repoID,
		Name:          repoName,
		Path:          absPath,
		DefaultBranch: branch,
		Langs:         detectLangList(headMetrics.LangLOC),
		HeadSHA:       headSHA,
		CommitCount:   len(commitRows),
		Latest:        latestB,
		Sparkline:     spark,
		UpdatedAt:     now,
		ScanStatus:    "ready",
	}
	snapRec := store.RepoSnapshot{
		RepoID:        repoID,
		HeadSHA:       headSHA,
		OuterTopology: outerB,
		Hotspots:      hotB,
		Findings:      findB,
		Monoliths:     monoB,
		Duplicates:    dupB,
		Authors:       authB,
		Summary:       sumB,
		UpdatedAt:     now,
	}

	if err := st.SaveScanResult(repoRec, commitRows, snapRec, headInners); err != nil {
		return nil, err
	}

	return &ScanStats{
		RepoID:      repoID,
		Commits:     len(commitRows),
		BlobsTotal:  len(neededKeys),
		BlobsCached: len(neededKeys) - len(newlyParsed),
		BlobsParsed: len(newlyParsed),
		ElapsedMs:   float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}
