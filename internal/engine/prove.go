package engine

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type ProveOptions struct {
	Limit   int    // max first-parent commits to inspect (default 300)
	Horizon int    // forward commit observation window H (default 50)
	MinAdd  int    // unified min added business lines for fix & non-fix commits (default 10)
	Since   string // "auto" (default: ratchet intro), "", "none", git ref, or YYYY-MM-DD
	DBPath  string // optional CatScoop SQLite DB for blob_ir cache reuse
}

type LinkageBucket struct {
	Bucket   string   `json:"bucket"`
	MinLines int      `json:"minLines"`
	MaxLines int      `json:"maxLines,omitempty"`
	Mature   int      `json:"mature"`
	Linked   int      `json:"linked"`
	RatePct  *float64 `json:"ratePct"`
}

type LinkageGroup struct {
	Mature  int             `json:"mature"`
	Linked  int             `json:"linked"`
	RatePct *float64        `json:"ratePct"`
	Buckets []LinkageBucket `json:"buckets"`
}

type LinkageSummary struct {
	HorizonCommits int          `json:"horizonCommits"`
	MinAddLines    int          `json:"minAddLines"`
	NonFix         LinkageGroup `json:"nonFix"`
	Fix            LinkageGroup `json:"fix"`
	Refactor       LinkageGroup `json:"refactor"`
}

type EraWindowStats struct {
	Label            string          `json:"label"`
	FromDate         string          `json:"fromDate,omitempty"`
	ToDate           string          `json:"toDate,omitempty"`
	MatureNonFix     int             `json:"matureNonFix"`
	LinkedNonFix     int             `json:"linkedNonFix"`
	RawRatePct       *float64        `json:"rawRatePct"`
	StdRatePct       *float64        `json:"stdRatePct"`
	Buckets          []LinkageBucket `json:"buckets"`
	MappedFixes      int             `json:"mappedFixes"`
	MultiModuleFixes int             `json:"multiModuleFixes"`
	CrossModulePct   *float64        `json:"crossModulePct"`
}

type EraComparison struct {
	SplitSource          string         `json:"splitSource"`
	SplitSHA             string         `json:"splitSha,omitempty"`
	SplitDate            string         `json:"splitDate,omitempty"`
	LinkageEstimable     bool           `json:"linkageEstimable"`
	LinkageReason        string         `json:"linkageReason,omitempty"`
	CrossModuleEstimable bool           `json:"crossModuleEstimable"`
	CrossModuleReason    string         `json:"crossModuleReason,omitempty"`
	Pre                  EraWindowStats `json:"pre"`
	Post                 EraWindowStats `json:"post"`
}

type CrossModuleCommit struct {
	SHA     string   `json:"sha"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Modules []string `json:"modules"`
}

type CrossModuleSummary struct {
	Estimable        bool                `json:"estimable"`
	MappedFixes      int                 `json:"mappedFixes"`
	MultiModuleFixes int                 `json:"multiModuleFixes"`
	SharePct         *float64            `json:"sharePct"`
	AvgModules       float64             `json:"avgModules"`
	MedianModules    float64             `json:"medianModules"`
	Commits          []CrossModuleCommit `json:"commits,omitempty"`
}

type ProveCoverage struct {
	FromSHA                   string         `json:"fromSha,omitempty"`
	ToSHA                     string         `json:"toSha,omitempty"`
	FromDate                  string         `json:"fromDate,omitempty"`
	ToDate                    string         `json:"toDate,omitempty"`
	TotalCommits              int            `json:"totalCommits"`
	HorizonCommits            int            `json:"horizonCommits"`
	MedianHorizonDays         float64        `json:"medianHorizonDays"`
	ClassifierVersion         string         `json:"classifierVersion"`
	MinAddLines               int            `json:"minAddLines"`
	MatureNonFix              int            `json:"matureNonFix"`
	MatureFix                 int            `json:"matureFix"`
	MatureRefactor            int            `json:"matureRefactor"`
	TailExcludedCommits       int            `json:"tailExcludedCommits"`
	CandidateFixes            int            `json:"candidateFixes"`
	CandidateFixPct           float64        `json:"candidateFixPct"`
	FixKinds                  map[string]int `json:"fixKinds"`
	BusinessFixes             int            `json:"businessFixes"`
	TracedFixes               int            `json:"tracedFixes"`
	AddOnlyFixes              int            `json:"addOnlyFixes"`
	SkippedLargeFixes         int            `json:"skippedLargeFixes"`
	TruncatedHunkFiles        int            `json:"truncatedHunkFiles"`
	SameFileMoveLinesFiltered int            `json:"sameFileMoveLinesFiltered"`
	UnmappedModuleFixes       int            `json:"unmappedModuleFixes"`
	Warnings                  []string       `json:"warnings,omitempty"`
}

type ProveReport struct {
	RootDir     string             `json:"root"`
	Branch      string             `json:"branch"`
	ElapsedMs   float64            `json:"elapsedMs"`
	Linkage     LinkageSummary     `json:"linkage"`
	CrossModule CrossModuleSummary `json:"crossModule"`
	Era         *EraComparison     `json:"era,omitempty"`
	Coverage    ProveCoverage      `json:"coverage"`
}

type proveCommitInfo struct {
	idx    int
	ev     gitCommitEvent
	cls    CommitClass
	bizAdd int
	bizDel int
	bizCnt int
}

const minEraSample = 10

// ProveRepo computes auditable, rule-independent Git stability evidence:
// 1) size-stratified subsequent-fix linkage rate for mature commits,
// 2) canonical cross-module fix share, and 3) explicit evidence coverage.
func ProveRepo(repoDir string, opts ProveOptions) (*ProveReport, error) {
	t0 := time.Now()
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, err
	}
	if opts.Limit <= 0 {
		opts.Limit = 300
	}
	if opts.Horizon <= 0 {
		opts.Horizon = 50
	}
	if opts.MinAdd <= 0 {
		opts.MinAdd = 10
	}

	spec, _, err := LoadRepoSpec(absDir)
	if err != nil {
		return nil, err
	}
	events, branch, err := loadFirstParentHistory(absDir, opts.Limit)
	if err != nil {
		return nil, fmt.Errorf("读取 Git 历史失败：%w", err)
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("仓库无可用提交历史")
	}

	infos, bizFixIndices, cov := buildProveCommitInfos(events, spec, opts)
	shaToFP := buildFirstParentMap(absDir, events)

	// Run parallel SZZ trace over all business candidate fixes.
	linkedByIntro := runParallelSZZ(absDir, events, bizFixIndices, spec, shaToFP, opts.Horizon, &cov)

	// Resolve canonical FileIR.Module for business fixes using optional DB cache.
	var st *store.Store
	if opts.DBPath != "" {
		if _, err := os.Stat(opts.DBPath); err == nil {
			if opened, err := store.Open(opts.DBPath); err == nil {
				st = opened
				defer st.Close()
			}
		}
	}
	fixModules, fixComplete := resolveFixModules(absDir, events, bizFixIndices, spec, st)

	linkage := computeLinkageSummary(infos, linkedByIntro, opts.Horizon, opts.MinAdd, &cov)
	crossMod := computeCrossModuleSummary(infos, bizFixIndices, fixModules, fixComplete, &cov)
	era := computeEraComparison(absDir, infos, bizFixIndices, linkedByIntro, fixModules, fixComplete, opts)
	finalizeProveWarnings(&cov, opts)

	return &ProveReport{
		RootDir:     absDir,
		Branch:      branch,
		ElapsedMs:   round1(float64(time.Since(t0).Milliseconds())),
		Linkage:     linkage,
		CrossModule: crossMod,
		Era:         era,
		Coverage:    cov,
	}, nil
}

func buildProveCommitInfos(events []gitCommitEvent, spec *RepoSpec, opts ProveOptions) ([]proveCommitInfo, []int, ProveCoverage) {
	n := len(events)
	cov := ProveCoverage{
		FromSHA:           shortSHA(events[0].SHA),
		ToSHA:             shortSHA(events[n-1].SHA),
		FromDate:          formatUnixDate(events[0].TS),
		ToDate:            formatUnixDate(events[n-1].TS),
		TotalCommits:      n,
		HorizonCommits:    opts.Horizon,
		ClassifierVersion: ProveClassifierVersion,
		MinAddLines:       opts.MinAdd,
		FixKinds:          map[string]int{},
	}

	infos := make([]proveCommitInfo, n)
	var bizFixIndices []int
	for i, ev := range events {
		cls := ClassifyCommitSubject(ev.Subject)
		bizAdd, bizDel, bizCnt := 0, 0, 0
		for _, ns := range ev.Numstats {
			target := ns.NewPath
			if target == "" {
				target = ns.OldPath
			}
			if !spec.includesSource(target) || registry.IsTestFile(target) {
				continue
			}
			bizAdd += ns.Added
			bizDel += ns.Deleted
			bizCnt++
		}
		infos[i] = proveCommitInfo{idx: i, ev: ev, cls: cls, bizAdd: bizAdd, bizDel: bizDel, bizCnt: bizCnt}
		if cls.IsFix {
			cov.CandidateFixes++
			cov.FixKinds[cls.FixKind]++
			if cls.FixKind != "deps" && bizCnt > 0 {
				cov.BusinessFixes++
				bizFixIndices = append(bizFixIndices, i)
			}
		}
	}
	cov.CandidateFixPct = round1(float64(cov.CandidateFixes) / float64(n) * 100)
	cov.TailExcludedCommits = min(opts.Horizon, max(0, n-1))

	if n > opts.Horizon+1 {
		spans := make([]float64, 0, n-opts.Horizon-1)
		for i := 1; i < n-opts.Horizon; i++ {
			days := float64(events[i+opts.Horizon].TS-events[i].TS) / 86400.0
			if days >= 0 {
				spans = append(spans, days)
			}
		}
		cov.MedianHorizonDays = round1(medianFloat(spans))
	}
	return infos, bizFixIndices, cov
}

func runParallelSZZ(
	repoDir string,
	events []gitCommitEvent,
	bizFixIndices []int,
	spec *RepoSpec,
	shaToFP map[string]int,
	horizon int,
	cov *ProveCoverage,
) map[int]bool {
	results := make([]szzFixResult, len(bizFixIndices))
	workers := min(8, max(1, runtime.NumCPU()))
	ch := make(chan int, len(bizFixIndices))
	for pos := range bizFixIndices {
		ch <- pos
	}
	close(ch)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pos := range ch {
				idx := bizFixIndices[pos]
				results[pos] = traceFixCommitSZZ(repoDir, idx, events, spec, shaToFP, horizon)
			}
		}()
	}
	wg.Wait()

	linkedByIntro := map[int]bool{}
	for _, r := range results {
		if r.addOnly {
			cov.AddOnlyFixes++
			continue
		}
		if r.skippedLarge {
			cov.SkippedLargeFixes++
			continue
		}
		cov.TracedFixes++
		cov.TruncatedHunkFiles += r.truncatedFiles
		cov.SameFileMoveLinesFiltered += r.sameFileMoveFilter
		for introIdx := range r.linkedIntros {
			linkedByIntro[introIdx] = true
		}
	}
	return linkedByIntro
}

type sizeBucketDef struct {
	label string
	minL  int
	maxL  int // 0 means unbounded
}

func sizeBucketDefs(minAdd int) []sizeBucketDef {
	if minAdd >= 200 {
		return []sizeBucketDef{{label: fmt.Sprintf("%d+", minAdd), minL: minAdd}}
	}
	if minAdd >= 50 {
		return []sizeBucketDef{
			{label: fmt.Sprintf("%d-199", minAdd), minL: minAdd, maxL: 199},
			{label: "200+", minL: 200},
		}
	}
	return []sizeBucketDef{
		{label: fmt.Sprintf("%d-49", minAdd), minL: minAdd, maxL: 49},
		{label: "50-199", minL: 50, maxL: 199},
		{label: "200+", minL: 200},
	}
}

func bucketIndexFor(add int, defs []sizeBucketDef) int {
	for i, d := range defs {
		if add >= d.minL && (d.maxL == 0 || add <= d.maxL) {
			return i
		}
	}
	return -1
}

func tallyLinkageGroup(infos []proveCommitInfo, linked map[int]bool, defs []sizeBucketDef) LinkageGroup {
	buckets := make([]LinkageBucket, len(defs))
	for i, d := range defs {
		buckets[i] = LinkageBucket{Bucket: d.label, MinLines: d.minL, MaxLines: d.maxL}
	}
	totM, totL := 0, 0
	for _, info := range infos {
		bi := bucketIndexFor(info.bizAdd, defs)
		if bi < 0 {
			continue
		}
		buckets[bi].Mature++
		totM++
		if linked[info.idx] {
			buckets[bi].Linked++
			totL++
		}
	}
	for i := range buckets {
		buckets[i].RatePct = pctPtr(buckets[i].Linked, buckets[i].Mature)
	}
	return LinkageGroup{Mature: totM, Linked: totL, RatePct: pctPtr(totL, totM), Buckets: buckets}
}

func computeLinkageSummary(infos []proveCommitInfo, linked map[int]bool, horizon, minAdd int, cov *ProveCoverage) LinkageSummary {
	n := len(infos)
	defs := sizeBucketDefs(minAdd)
	var nf, fx, rf []proveCommitInfo
	for i := 1; i < n-horizon; i++ {
		info := infos[i]
		if info.bizAdd < minAdd {
			continue
		}
		switch {
		case info.cls.IsFix && info.cls.FixKind != "deps":
			fx = append(fx, info)
		case info.cls.Role == "refactor":
			rf = append(rf, info)
		case !info.cls.IsFix:
			nf = append(nf, info)
		}
	}
	cov.MatureNonFix = len(nf)
	cov.MatureFix = len(fx)
	cov.MatureRefactor = len(rf)
	return LinkageSummary{
		HorizonCommits: horizon,
		MinAddLines:    minAdd,
		NonFix:         tallyLinkageGroup(nf, linked, defs),
		Fix:            tallyLinkageGroup(fx, linked, defs),
		Refactor:       tallyLinkageGroup(rf, linked, defs),
	}
}

func computeCrossModuleSummary(
	infos []proveCommitInfo,
	bizFixIndices []int,
	fixModules map[int][]string,
	fixComplete map[int]bool,
	cov *ProveCoverage,
) CrossModuleSummary {
	var modCounts []float64
	var commits []CrossModuleCommit
	mapped, multi, modSum := 0, 0, 0

	for _, idx := range bizFixIndices {
		if !fixComplete[idx] {
			cov.UnmappedModuleFixes++
			continue
		}
		mods := fixModules[idx]
		if len(mods) == 0 {
			cov.UnmappedModuleFixes++
			continue
		}
		mapped++
		modSum += len(mods)
		modCounts = append(modCounts, float64(len(mods)))
		if len(mods) >= 2 {
			multi++
			commits = append(commits, CrossModuleCommit{
				SHA:     shortSHA(infos[idx].ev.SHA),
				Date:    formatUnixDate(infos[idx].ev.TS),
				Subject: infos[idx].ev.Subject,
				Modules: mods,
			})
		}
	}
	// Most recent first for quick human inspection.
	for l, r := 0, len(commits)-1; l < r; l, r = l+1, r-1 {
		commits[l], commits[r] = commits[r], commits[l]
	}
	avgMods := 0.0
	if mapped > 0 {
		avgMods = round2(float64(modSum) / float64(mapped))
	}
	return CrossModuleSummary{
		Estimable:        mapped > 0,
		MappedFixes:      mapped,
		MultiModuleFixes: multi,
		SharePct:         pctPtr(multi, mapped),
		AvgModules:       avgMods,
		MedianModules:    round1(medianFloat(modCounts)),
		Commits:          commits,
	}
}

func resolveSplitIndex(repoDir string, infos []proveCommitInfo, since string) (int, string) {
	s := strings.TrimSpace(since)
	if strings.EqualFold(s, "none") {
		return -1, ""
	}
	if s == "" || strings.EqualFold(s, "auto") {
		// Detect first commit in window that introduced `.catscoop.ratchet.json`.
		for i, info := range infos {
			for _, ch := range info.ev.RawChanges {
				if ch.NewPath == DefaultRatchetFile && ch.Status == "A" {
					return i, "auto (.catscoop.ratchet.json)"
				}
			}
		}
		return -1, ""
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		ts := t.Unix()
		for i, info := range infos {
			if info.ev.TS >= ts {
				return i, "date:" + s
			}
		}
		return -1, ""
	}
	out, err := runGit(repoDir, "rev-parse", s)
	if err != nil {
		return -1, ""
	}
	targetSHA := strings.TrimSpace(string(out))
	for i, info := range infos {
		if info.ev.SHA == targetSHA {
			return i, "ref:" + s
		}
	}
	return -1, ""
}

func computeEraComparison(
	repoDir string,
	infos []proveCommitInfo,
	bizFixIndices []int,
	linked map[int]bool,
	fixModules map[int][]string,
	fixComplete map[int]bool,
	opts ProveOptions,
) *EraComparison {
	splitIdx, source := resolveSplitIndex(repoDir, infos, opts.Since)
	if splitIdx <= 0 || splitIdx >= len(infos) {
		return nil
	}
	n := len(infos)
	defs := sizeBucketDefs(opts.MinAdd)
	var preNF, postNF []proveCommitInfo
	for i := 1; i < n-opts.Horizon; i++ {
		info := infos[i]
		if info.cls.IsFix || info.cls.Role == "refactor" || info.bizAdd < opts.MinAdd {
			continue
		}
		if i < splitIdx {
			preNF = append(preNF, info)
		} else {
			postNF = append(postNF, info)
		}
	}
	preG := tallyLinkageGroup(preNF, linked, defs)
	postG := tallyLinkageGroup(postNF, linked, defs)

	// Common size-bucket weights strictly over buckets present on both sides.
	preStd, postStd := computeCommonWeightedRates(preG.Buckets, postG.Buckets)

	preMap, preMulti, postMap, postMulti := 0, 0, 0, 0
	for _, idx := range bizFixIndices {
		if !fixComplete[idx] || len(fixModules[idx]) == 0 {
			continue
		}
		isMulti := len(fixModules[idx]) >= 2
		if idx < splitIdx {
			preMap++
			if isMulti {
				preMulti++
			}
		} else {
			postMap++
			if isMulti {
				postMulti++
			}
		}
	}

	era := &EraComparison{
		SplitSource: source,
		SplitSHA:    shortSHA(infos[splitIdx].ev.SHA),
		SplitDate:   formatUnixDate(infos[splitIdx].ev.TS),
		Pre: EraWindowStats{
			Label:            "切分前",
			FromDate:         formatUnixDate(infos[0].ev.TS),
			ToDate:           formatUnixDate(infos[splitIdx-1].ev.TS),
			MatureNonFix:     preG.Mature,
			LinkedNonFix:     preG.Linked,
			RawRatePct:       preG.RatePct,
			StdRatePct:       preStd,
			Buckets:          preG.Buckets,
			MappedFixes:      preMap,
			MultiModuleFixes: preMulti,
			CrossModulePct:   pctPtr(preMulti, preMap),
		},
		Post: EraWindowStats{
			Label:            "切分后",
			FromDate:         formatUnixDate(infos[splitIdx].ev.TS),
			ToDate:           formatUnixDate(infos[n-1].ev.TS),
			MatureNonFix:     postG.Mature,
			LinkedNonFix:     postG.Linked,
			RawRatePct:       postG.RatePct,
			StdRatePct:       postStd,
			Buckets:          postG.Buckets,
			MappedFixes:      postMap,
			MultiModuleFixes: postMulti,
			CrossModulePct:   pctPtr(postMulti, postMap),
		},
	}

	if preG.Mature < minEraSample || postG.Mature < minEraSample || preStd == nil || postStd == nil {
		era.LinkageReason = fmt.Sprintf("前后成熟非修复提交需均 ≥%d 笔（当前 前 %d / 后 %d），暂不可对比", minEraSample, preG.Mature, postG.Mature)
	} else {
		era.LinkageEstimable = true
	}
	if preMap < minEraSample || postMap < minEraSample {
		era.CrossModuleReason = fmt.Sprintf("前后可映射修复提交需均 ≥%d 笔（当前 前 %d / 后 %d），暂不可对比", minEraSample, preMap, postMap)
	} else {
		era.CrossModuleEstimable = true
	}
	return era
}

func computeCommonWeightedRates(preB, postB []LinkageBucket) (*float64, *float64) {
	totW := 0.0
	preSum, postSum := 0.0, 0.0
	for i := 0; i < len(preB) && i < len(postB); i++ {
		if preB[i].Mature == 0 || postB[i].Mature == 0 {
			continue
		}
		w := float64(preB[i].Mature + postB[i].Mature)
		totW += w
		preSum += w * (float64(preB[i].Linked) / float64(preB[i].Mature) * 100.0)
		postSum += w * (float64(postB[i].Linked) / float64(postB[i].Mature) * 100.0)
	}
	if totW == 0 {
		return nil, nil
	}
	p1 := round1(preSum / totW)
	p2 := round1(postSum / totW)
	return &p1, &p2
}

func finalizeProveWarnings(cov *ProveCoverage, opts ProveOptions) {
	if cov.TotalCommits <= opts.Horizon+1 {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("历史提交数（%d）不足以覆盖观察窗 H=%d，成熟样本为空，关联率不可估计", cov.TotalCommits, opts.Horizon))
	}
	if cov.CandidateFixPct < 8.0 || cov.TracedFixes < minEraSample {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("候选修复标题占比 %.1f%%（已回溯 %d 笔），该仓库可能未普遍使用规范修复前缀，切勿将低关联率解读为零风险", cov.CandidateFixPct, cov.TracedFixes))
	}
	if cov.MatureNonFix < minEraSample {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("成熟非修复提交仅 %d 笔（<%d），统计波动较大", cov.MatureNonFix, minEraSample))
	}
	if cov.MedianHorizonDays > 0 && cov.MedianHorizonDays < 3.0 {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("当前窗口 H=%d 中位跨度仅 %.1f 天，仅反映极短期返修，建议增大 --horizon", opts.Horizon, cov.MedianHorizonDays))
	}
	if cov.SkippedLargeFixes > 0 {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("跳过 %d 笔涉及 >%d 个业务文件的大型修复提交（未纳入行回溯）", cov.SkippedLargeFixes, proveMaxFilesPerFix))
	}
	if cov.UnmappedModuleFixes > 0 {
		cov.Warnings = append(cov.Warnings, fmt.Sprintf("有 %d 笔业务修复含未解析模块的文件，已从跨模块占比分母中剔除", cov.UnmappedModuleFixes))
	}
}

func pctPtr(num, den int) *float64 {
	if den <= 0 {
		return nil
	}
	v := round1(float64(num) / float64(den) * 100.0)
	return &v
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func formatUnixDate(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02")
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
