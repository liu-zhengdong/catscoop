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
	Kind     string `json:"kind"` // func | react-state | wide-class | state-sprawl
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
	Handle      string `json:"handle,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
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
	RootDir       string
	Files         map[string]*lang.FileIR
	Metrics       graph.SnapshotMetrics
	StateSpread   graph.StateSpreadSummary
	OuterTopology graph.OuterTopology
	InnerTopology map[string]graph.InnerTopology
	Hotspots      []HotspotItem
	Monoliths     []MonolithItem
	Findings      []lang.Finding
	Duplicates    []graph.DupPair
	DetectedLangs []string
	Spec          *RepoSpec
	HasSpec       bool
	CustomMetrics map[string]float64
	CustomItems   map[string]map[string]float64
	ProbeRuns     []ProbeRunSummary
	ElapsedMs     float64
}

var (
	innerFixRe    = regexp.MustCompile(`(?im)^\s*\*\s*(?:fix|hotfix|bugfix)(?:\(|:|\s)`)
	authorPalette = []string{"#2383e2", "#0f7b6c", "#c47f17", "#84259c", "#d94343", "#2b6cb0", "#2f855a", "#b7791f"}
	bootDocFiles  = map[string]bool{
		"AGENTS.md":       true,
		"CLAUDE.md":       true,
		"DESIGN.md":       true,
		"CONTRIBUTING.md": true,
		".cursorrules":    true,
	}
	adrRuleDocs = map[string]bool{
		"AGENTS.md":   true,
		"CLAUDE.md":   true,
		"docs/ADR.md": true,
	}
)

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	m := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[m]
	}
	return (cp[m-1] + cp[m]) / 2
}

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

func (spec *RepoSpec) includesSource(rel string) bool {
	return registry.DetectLanguage(rel) != "" && !matchAnyPattern(rel, spec.Exclude)
}

func listWorkspaceFiles(rootDir string, spec *RepoSpec) ([]string, error) {
	if out, err := runGit(rootDir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"); err == nil {
		var files []string
		for _, rec := range strings.Split(string(out), "\x00") {
			if rec == "" {
				continue
			}
			if spec.includesSource(rec) {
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
		rel, _ := filepath.Rel(rootDir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != rootDir && registry.ShouldIgnorePath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if spec.includesSource(rel) {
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
	spec, hasSpec, err := LoadRepoSpec(absRoot)
	if err != nil {
		return nil, err
	}
	paths, err := listWorkspaceFiles(absRoot, spec)
	if err != nil {
		return nil, err
	}
	return buildWorkspaceScan(absRoot, spec, hasSpec, paths, func(rel string) []byte {
		src, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil {
			return nil
		}
		return src
	}, t0), nil
}

func buildWorkspaceScan(absRoot string, spec *RepoSpec, hasSpec bool, paths []string, readSrc func(rel string) []byte, t0 time.Time) *WorkspaceScan {
	results := analyzeFiles(len(paths), func(i int) (string, []byte) { return paths[i], readSrc(paths[i]) })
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

	metrics, outer, inners := graph.BuildSnapshot(fileMap, dup, true, spec.Topology)
	stateSpread := graph.AnalyzeStateSpread(fileMap)
	hotspots, monoliths, findings := buildHeadArtifacts(fileMap, stateSpread)

	return &WorkspaceScan{
		RootDir:       absRoot,
		Spec:          spec,
		HasSpec:       hasSpec,
		Files:         fileMap,
		Metrics:       metrics,
		StateSpread:   stateSpread,
		OuterTopology: outer,
		InnerTopology: inners,
		Hotspots:      hotspots,
		Monoliths:     monoliths,
		Findings:      findings,
		Duplicates:    dup.TopPairs(30),
		DetectedLangs: detectLangList(metrics.LangLOC),
		CustomMetrics: map[string]float64{},
		CustomItems:   map[string]map[string]float64{},
		ElapsedMs:     float64(time.Since(t0).Microseconds()) / 1000.0,
	}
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

func buildHeadArtifacts(files map[string]*lang.FileIR, stateSpread graph.StateSpreadSummary) ([]HotspotItem, []MonolithItem, []lang.Finding) {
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
		l := lang.CanonicalLang(ir.Lang)
		monoliths = append(monoliths, MonolithItem{
			Path: ir.Path, Lang: l, Module: ir.Module, LOC: ir.LOC, Bytes: ir.Bytes,
		})
		for _, fn := range ir.Functions {
			if fn.Kernel {
				if fn.LOC >= 500 || fn.Branches >= 80 {
					hotspots = append(hotspots, HotspotItem{
						Kind: "func", Lang: l, Path: ir.Path, Line: fn.Line, EndLine: fn.EndLine,
						Symbol: fn.DisplayName + "()",
						Metric: fmt.Sprintf("%d 行 · %d 分支 [kernel]", fn.LOC, fn.Branches),
						Score:  max(1, fn.LOC-300) + fn.Branches*2, LOC: fn.LOC, Branches: fn.Branches,
					})
				}
				continue
			}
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
	hotspots = append(hotspots, collectStateSpreadHotspots(stateSpread, collectStateSprawlHotspots(files))...)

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

	sortFindingsInPlace(findings)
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
	Limit     int
	Name      string
	Force     bool
	RunProbes bool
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

	spec, _, err := LoadRepoSpec(absPath)
	if err != nil {
		return nil, err
	}
	config, _ := json.Marshal([]any{lang.AnalyzerVersion, spec.Topology, spec.Probes, spec.Exclude})
	scanKey := fmt.Sprintf("%x", sha1.Sum(config))
	if !opts.Force {
		if existing, err := st.GetRepo(repoID); err == nil && existing != nil && existing.HeadSHA == headSHA && existing.CommitCount >= len(events) && existing.ScanStatus == "ready" && st.ScanKey(repoID) == scanKey {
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

	// 2. Gather ALL (blobSHA, relPath) keys + boot/rule doc SHAs across the commit window
	neededMap := map[store.BlobCacheKey]struct{}{}
	docSHAs := map[string]bool{}
	for _, te := range baseTree {
		if spec.includesSource(te.Path) {
			neededMap[store.BlobCacheKey{BlobSHA: te.BlobSHA, RelPath: te.Path}] = struct{}{}
		} else if bootDocFiles[te.Path] {
			docSHAs[te.BlobSHA] = true
		}
	}
	for _, ev := range events[1:] {
		for _, ch := range ev.RawChanges {
			if ch.NewPath != "" && ch.NewSHA != "" {
				if spec.includesSource(ch.NewPath) {
					neededMap[store.BlobCacheKey{BlobSHA: ch.NewSHA, RelPath: ch.NewPath}] = struct{}{}
				} else if bootDocFiles[ch.NewPath] {
					docSHAs[ch.NewSHA] = true
				}
			}
		}
	}
	docSizes := map[string]int{}
	if len(docSHAs) > 0 {
		shas := make([]string, 0, len(docSHAs))
		for s := range docSHAs {
			shas = append(shas, s)
		}
		if blobs, err := batchReadBlobs(absPath, shas); err == nil {
			for s, b := range blobs {
				docSizes[s] = lang.LFByteLen(b)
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
		parsedSlice := analyzeFiles(len(missKeys), func(i int) (string, []byte) {
			k := missKeys[i]
			return k.RelPath, blobBytes[k.BlobSHA]
		})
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

	// 5. Replay commit stream in memory with rolling conserved window
	rep, err := replayCommitStream(events, baseTree, cached, docSizes, spec)
	if err != nil {
		_ = st.SetRepoScanStatus(repoID, "error", err.Error())
		return nil, err
	}
	stateSpread := graph.AnalyzeStateSpread(rep.curFiles)
	hotspots, monoliths, findings := buildHeadArtifacts(rep.curFiles, stateSpread)
	if len(rep.headIRFindings) > 0 {
		findings = append(findings, rep.headIRFindings...)
		sortFindingsInPlace(findings)
	}
	dups := rep.dup.TopPairs(30)
	subsystems := buildSubsystemGrowth(rep.baseModLOC, rep.curFiles)

	// Build compact 30-point sparkline for multi-repo overview card
	sparkStart := max(0, len(rep.commitRows)-30)
	spark := make([]float64, 0, len(rep.commitRows)-sparkStart)
	for _, cr := range rep.commitRows[sparkStart:] {
		spark = append(spark, cr.Metrics.Complexity)
	}

	latestCommit := rep.commitRows[len(rep.commitRows)-1]
	if opts.RunProbes {
		headScan := &WorkspaceScan{
			RootDir:       absPath,
			Files:         rep.curFiles,
			Metrics:       rep.rawHeadMetrics,
			StateSpread:   stateSpread,
			Spec:          spec,
			OuterTopology: rep.headOuter,
			InnerTopology: rep.headInners,
		}
		if err := runScanHeadProbes(st, repoID, absPath, headSHA, latestCommit.TS, headScan, &findings); err != nil {
			_ = st.SetRepoScanStatus(repoID, "error", err.Error())
			return nil, err
		}
	}
	brand := resolveScanIdentity(st, repoID, absPath, spec, rep.authors, rep.commitRows)
	evoReport := buildEvoReport(absPath, rep.curFiles, rep.headMetrics, rep.headOuter, findings, rep.fixHotspots, latestCommit.Metrics)
	latestB, _ := json.Marshal(latestCommit.Metrics)
	outerB, _ := json.Marshal(rep.headOuter)
	hotB, _ := json.Marshal(hotspots)
	findB, _ := json.Marshal(findings)
	monoB, _ := json.Marshal(monoliths)
	dupB, _ := json.Marshal(dups)
	authB, _ := json.Marshal(rep.authors)
	subB, _ := json.Marshal(subsystems)
	evoB, _ := json.Marshal(evoReport)
	sumB, _ := json.Marshal(map[string]any{
		"headSha":     headSHA,
		"branch":      branch,
		"scanKey":     scanKey,
		"commitCount": len(rep.commitRows),
		"langLoc":     rep.headMetrics.LangLOC,
		"langTests":   rep.headMetrics.LangTests,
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
		Langs:         detectLangList(rep.headMetrics.LangLOC),
		HeadSHA:       headSHA,
		CommitCount:   len(rep.commitRows),
		Latest:        latestB,
		Sparkline:     spark,
		UpdatedAt:     now,
		ScanStatus:    "ready",
		BrandTitle:    brand.Title,
		IconPath:      brand.IconPath,
		RepoURL:       brand.RepoURL,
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
		Subsystems:    subB,
		Evo:           evoB,
		Summary:       sumB,
		UpdatedAt:     now,
	}

	if err := st.SaveScanResult(repoRec, rep.commitRows, snapRec, rep.headInners); err != nil {
		return nil, err
	}

	return &ScanStats{
		RepoID:      repoID,
		Commits:     len(rep.commitRows),
		BlobsTotal:  len(neededKeys),
		BlobsCached: len(neededKeys) - len(newlyParsed),
		BlobsParsed: len(newlyParsed),
		ElapsedMs:   float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

func analyzeFiles(n int, read func(int) (string, []byte)) []*lang.FileIR {
	results := make([]*lang.FileIR, n)
	ch := make(chan int, n)
	for i := range n {
		ch <- i
	}
	close(ch)
	var wg sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			for idx := range ch {
				rel, src := read(idx)
				if src == nil {
					continue
				}
				if ir, ok := registry.Analyze(rel, src); ok {
					results[idx] = &ir
				}
			}
		})
	}
	wg.Wait()
	return results
}
