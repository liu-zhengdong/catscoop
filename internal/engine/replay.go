package engine

import (
	"math"
	"sort"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type replayResult struct {
	commitRows     []store.CommitRow
	curFiles       map[string]*lang.FileIR
	dup            *graph.DuplicationTracker
	baseModLOC     map[string]int
	headMetrics    graph.SnapshotMetrics
	rawHeadMetrics graph.SnapshotMetrics
	headOuter      graph.OuterTopology
	headInners     map[string]graph.InnerTopology
	headIRFindings []lang.Finding
	authors        []AuthorSummary
	fixHotspots    []FixHotspot
}

type churnPoint struct {
	bizAdd, bizNet, shortDel int
	isFix, adrChanged        bool
	wsBytes                  float64
}

type fileChurnStat struct {
	fixCount    int
	reworkCount int
	totalCount  int
}

func replayCommitStream(
	events []gitCommitEvent,
	baseTree []treeEntry,
	cached map[store.BlobCacheKey]*lang.FileIR,
	docSizes map[string]int,
	spec *RepoSpec,
) (replayResult, error) {
	curFiles := make(map[string]*lang.FileIR, len(baseTree))
	curBootDocs := map[string]int{}
	dup := graph.NewDuplicationTracker()
	for _, te := range baseTree {
		if bootDocFiles[te.Path] {
			curBootDocs[te.Path] = docSizes[te.BlobSHA]
		}
		if ir, ok := cached[store.BlobCacheKey{BlobSHA: te.BlobSHA, RelPath: te.Path}]; ok {
			curFiles[te.Path] = ir
			if !ir.IsTest && ir.Dup != nil {
				dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
			}
		}
	}
	baseModLOC := map[string]int{}
	for _, ir := range curFiles {
		if !ir.IsTest {
			baseModLOC[ir.Module] += ir.LOC
		}
	}

	var win []churnPoint
	lastTouch := map[string]int{}
	fileChurn := map[string]*fileChurnStat{}
	authorMap := map[string]*AuthorSummary{}
	recentStart := max(0, len(events)-100)

	commitRows := make([]store.CommitRow, 0, len(events))
	var baseLine complexityBaseline
	var headOuter graph.OuterTopology
	var headInners map[string]graph.InnerTopology
	var headMetrics, rawHeadMetrics graph.SnapshotMetrics
	var headIRFindings []lang.Finding

	for idx, ev := range events {
		adrChanged := false
		if idx > 0 {
			adrChanged = applyCommitChanges(ev.RawChanges, curFiles, curBootDocs, fileChurn, dup, cached, docSizes)
		}
		cls := ClassifyCommitSubject(ev.Subject)
		isFix := cls.IsFix && cls.FixKind != "deps"
		innerFixes := len(innerFixRe.FindAllStringIndex(ev.Body, -1))

		addTot, delTot, bizAdd, bizDel, shortDel, wsBytes, reworkTouches, numAdr := spec.tallyNumstats(
			idx, recentStart, isFix, ev.Numstats, curFiles, lastTouch, fileChurn,
		)
		adrChanged = adrChanged || numAdr

		bootBytes := 0
		for _, sz := range curBootDocs {
			bootBytes += sz
		}
		bizNet := bizAdd - bizDel
		win = append(win, churnPoint{
			bizAdd: bizAdd, bizNet: bizNet, shortDel: shortDel,
			isFix: isFix, adrChanged: adrChanged, wsBytes: float64(wsBytes),
		})
		if len(win) > 20 {
			win = win[1:]
		}
		mass20, churnRate, reworkRate, adrChanges20, cogTokK := summarizeWindow(win, bootBytes)

		isHead := idx == len(events)-1
		snapM, outer, inners := graph.BuildSnapshot(curFiles, dup, isHead, spec.Topology)
		if isHead {
			rawHeadMetrics = snapM
		}
		var irCustom map[string]float64
		if len(spec.Probes) > 0 {
			irRes, err := runProbesInternal("", spec, "scan", "all", &WorkspaceScan{Files: curFiles, OuterTopology: outer}, irOnly)
			if err != nil {
				return replayResult{}, err
			}
			if len(irRes.Metrics) > 0 {
				irCustom = irRes.Metrics
			}
			if len(irRes.Findings) > 0 {
				hard, warn, info := CountFindingsBySeverity(irRes.Findings)
				snapM.HardFindings += hard
				snapM.WarnFindings += warn
				snapM.InfoFindings += info
				if isHead {
					headIRFindings = irRes.Findings
				}
			}
		}
		if idx == 0 {
			baseLine = makeBaseline(snapM)
		}
		complexity := computeComplexity(snapM, baseLine)
		if isHead {
			headMetrics, headOuter, headInners = snapM, outer, inners
		}

		aid, aName, aInit, aColor := normAuthorKey(ev.AuthorName, ev.AuthorMail)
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
				Complexity: complexity, Surface: snapM.Surface, Routes: snapM.Routes, Tables: snapM.Tables,
				Branches: snapM.Branches, DepEdges: snapM.DepEdges, BizLOC: snapM.BizLOC, TestLOC: snapM.TestLOC,
				TotalLOC: snapM.TotalLOC, TestCases: snapM.TestCases, TestRatio: snapM.TestRatio,
				WeightedFileLOC: snapM.WeightedFileLOC, MonolithFiles: snapM.MonolithFiles, LongFuncs: snapM.LongFuncs,
				NetCouplingEdges: snapM.NetCouplingEdges, CycleNodes: snapM.CycleNodes, CycleRate: snapM.CycleRate,
				HardFindings: snapM.HardFindings, WarnFindings: snapM.WarnFindings, DebtMarkers: snapM.DebtMarkers,
				TestSkips: snapM.TestSkips, DupLines: snapM.DupLines, DupRate: snapM.DupRate,
				SharedStateSpread: snapM.SharedStateSpread, MaxStateFileSpread: snapM.MaxStateFileSpread, MaxHostFileSpread: snapM.MaxHostFileSpread,
				BootKB:  math.Round(float64(bootBytes)/1024.0*10) / 10,
				WsKB:    math.Round(float64(wsBytes)/1024.0*10) / 10,
				CogTokK: cogTokK, Mass20: mass20, ChurnRate: churnRate, ReworkRate: reworkRate,
				AdrChanged: adrChanged, AdrChanges20: adrChanges20, InnerFixes: innerFixes, LangTests: snapM.LangTests,
				Custom: irCustom,
			},
		})
	}

	return replayResult{
		commitRows:     commitRows,
		curFiles:       curFiles,
		dup:            dup,
		baseModLOC:     baseModLOC,
		headMetrics:    headMetrics,
		rawHeadMetrics: rawHeadMetrics,
		headOuter:      headOuter,
		headInners:     headInners,
		headIRFindings: headIRFindings,
		authors:        sortAuthors(authorMap),
		fixHotspots:    sortFixHotspots(fileChurn, curFiles),
	}, nil
}

func applyCommitChanges(
	changes []rawFileChange,
	curFiles map[string]*lang.FileIR,
	curBootDocs map[string]int,
	fileChurn map[string]*fileChurnStat,
	dup *graph.DuplicationTracker,
	cached map[store.BlobCacheKey]*lang.FileIR,
	docSizes map[string]int,
) bool {
	adrChanged := false
	for _, ch := range changes {
		if adrRuleDocs[ch.OldPath] || adrRuleDocs[ch.NewPath] {
			adrChanged = true
		}
		if bootDocFiles[ch.OldPath] && ch.OldPath != ch.NewPath {
			delete(curBootDocs, ch.OldPath)
		}
		if ch.Status == "D" || ch.NewPath == "" {
			delete(curBootDocs, ch.OldPath)
			delete(curFiles, ch.OldPath)
			delete(fileChurn, ch.OldPath)
			dup.UpdateFile(ch.OldPath, "", nil)
			continue
		}
		if bootDocFiles[ch.NewPath] {
			curBootDocs[ch.NewPath] = docSizes[ch.NewSHA]
		}
		if ch.OldPath != "" && ch.OldPath != ch.NewPath {
			delete(curFiles, ch.OldPath)
			if stOld, ok := fileChurn[ch.OldPath]; ok {
				fileChurn[ch.NewPath] = stOld
				delete(fileChurn, ch.OldPath)
			}
			dup.UpdateFile(ch.OldPath, "", nil)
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
	return adrChanged
}

func (spec *RepoSpec) tallyNumstats(
	idx, recentStart int,
	isFix bool,
	stats []numstatChange,
	curFiles map[string]*lang.FileIR,
	lastTouch map[string]int,
	fileChurn map[string]*fileChurnStat,
) (addTot, delTot, bizAdd, bizDel, shortDel, wsBytes, reworkTouches int, adrChanged bool) {
	touched := map[string]bool{}
	for _, ns := range stats {
		addTot += ns.Added
		delTot += ns.Deleted
		target := ns.NewPath
		if target == "" {
			target = ns.OldPath
		}
		if adrRuleDocs[target] {
			adrChanged = true
		}
		if ns.OldPath != "" && ns.NewPath != "" && ns.OldPath != ns.NewPath {
			if prev, ok := lastTouch[ns.OldPath]; ok {
				lastTouch[ns.NewPath] = prev
				delete(lastTouch, ns.OldPath)
			}
		}
		if ir := curFiles[target]; ir != nil {
			wsBytes += ir.Bytes
		}
		if !spec.includesSource(target) || registry.IsTestFile(target) {
			continue
		}
		bizAdd += ns.Added
		bizDel += ns.Deleted
		prevIdx, hadPrev := lastTouch[target]
		withinRework := hadPrev && idx-prevIdx <= 15
		if withinRework && ns.Deleted > 0 {
			shortDel += ns.Deleted
			if ns.Deleted >= 15 {
				reworkTouches++
			}
		}
		if idx >= recentStart && (ns.Added+ns.Deleted) >= 10 {
			fc := fileChurn[target]
			if fc == nil {
				fc = &fileChurnStat{}
				fileChurn[target] = fc
			}
			fc.totalCount++
			if isFix {
				fc.fixCount++
				if withinRework {
					fc.reworkCount++
				}
			} else if withinRework && ns.Deleted >= 20 {
				fc.reworkCount++
			}
		}
		touched[target] = true
	}
	for f := range touched {
		lastTouch[f] = idx
	}
	return
}

func summarizeWindow(win []churnPoint, bootBytes int) (mass20 int, churnRate, reworkRate float64, adrChanges20 int, cogTokK float64) {
	winBizAdd, winShortDel, winFixes := 0, 0, 0
	wsSamples := make([]float64, 0, len(win))
	for _, wp := range win {
		mass20 += wp.bizNet
		winBizAdd += wp.bizAdd
		winShortDel += wp.shortDel
		if wp.isFix {
			winFixes++
		}
		if wp.adrChanged {
			adrChanges20++
		}
		if wp.wsBytes > 0 {
			wsSamples = append(wsSamples, wp.wsBytes)
		}
	}
	if winBizAdd > 0 {
		churnRate = math.Round(math.Min(100, float64(winShortDel)/float64(winBizAdd)*100)*10) / 10
	}
	if len(win) > 0 {
		reworkRate = math.Round(float64(winFixes)/float64(len(win))*1000) / 10
	}
	cogTokK = math.Round((float64(bootBytes)+medianFloat(wsSamples))/4096.0*10) / 10
	return
}

func sortAuthors(authorMap map[string]*AuthorSummary) []AuthorSummary {
	out := make([]AuthorSummary, 0, len(authorMap))
	for _, a := range authorMap {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Commits != out[j].Commits {
			return out[i].Commits > out[j].Commits
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func sortFixHotspots(fileChurn map[string]*fileChurnStat, curFiles map[string]*lang.FileIR) []FixHotspot {
	var out []FixHotspot
	for p, fc := range fileChurn {
		if fc.fixCount == 0 && fc.reworkCount == 0 {
			continue
		}
		ir := curFiles[p]
		if ir == nil || ir.IsTest {
			continue
		}
		l := lang.CanonicalLang(ir.Lang)
		out = append(out, FixHotspot{
			Path: p, Lang: l, FixCount: fc.fixCount, ReworkCount: fc.reworkCount, TotalCount: fc.totalCount, LOC: ir.LOC,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		si := out[i].FixCount*3 + out[i].ReworkCount*4
		sj := out[j].FixCount*3 + out[j].ReworkCount*4
		if si != sj {
			return si > sj
		}
		return out[i].LOC > out[j].LOC
	})
	return out
}
