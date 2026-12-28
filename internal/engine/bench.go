package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/store"
)

var goBenchLineRe = regexp.MustCompile(`^Benchmark(\S+?)(?:-\d+)?\s+\d+\s+([\d.]+)\s+ns/op(?:\s+([\d.]+)\s+B/op)?(?:\s+([\d.]+)\s+allocs/op)?`)

type NormalizedBenchRow struct {
	Hash          string                       `json:"hash"`
	FullHash      string                       `json:"fullHash"`
	Tag           string                       `json:"tag,omitempty"`
	TS            int64                        `json:"ts"`
	Msg           string                       `json:"msg,omitempty"`
	Env           string                       `json:"env,omitempty"`
	PerfIdx       *float64                     `json:"perfIdx"`
	MemIdx        *float64                     `json:"memIdx"`
	MemWorstRatio *float64                     `json:"memWorstRatio"`
	MemWorstKey   string                       `json:"memWorstKey,omitempty"`
	Go            map[string]store.BenchMetric `json:"go,omitempty"`
	Web           map[string]float64           `json:"web,omitempty"`
	Custom        map[string]store.BenchMetric `json:"custom,omitempty"`
}

type PerfReport struct {
	Records  []NormalizedBenchRow `json:"records"`
	GoKeys   []string             `json:"goKeys"`
	WebKeys  []string             `json:"webKeys"`
	GoCount  int                  `json:"goCount"`
	WebCount int                  `json:"webCount"`
}

func geoMean(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	prod := 1.0
	for _, v := range vals {
		if v <= 0 {
			continue
		}
		prod *= v
	}
	res := math.Round(math.Pow(prod, 1.0/float64(len(vals)))*100) / 100
	return &res
}

func BuildPerfReport(raw []store.BenchRecord) PerfReport {
	rep := PerfReport{Records: []NormalizedBenchRow{}}
	if len(raw) == 0 {
		return rep
	}
	goKeySet := map[string]bool{}
	webKeySet := map[string]bool{}
	var baseGo map[string]store.BenchMetric
	var baseWeb map[string]float64

	for _, r := range raw {
		if len(r.Go) > 0 {
			rep.GoCount++
			if baseGo == nil {
				baseGo = r.Go
			}
			for k := range r.Go {
				goKeySet[k] = true
			}
		}
		if len(r.Web) > 0 {
			rep.WebCount++
			if baseWeb == nil {
				baseWeb = r.Web
			}
			for k := range r.Web {
				webKeySet[k] = true
			}
		}
	}
	for k := range goKeySet {
		rep.GoKeys = append(rep.GoKeys, k)
	}
	sort.Strings(rep.GoKeys)
	for k := range webKeySet {
		rep.WebKeys = append(rep.WebKeys, k)
	}
	sort.Strings(rep.WebKeys)

	var carriedGo map[string]store.BenchMetric
	var carriedWeb map[string]float64
	for _, r := range raw {
		if len(r.Go) > 0 {
			carriedGo = r.Go
		}
		if len(r.Web) > 0 {
			carriedWeb = r.Web
		}
		effGo := carriedGo
		effWeb := carriedWeb

		var cpuRatios, memRatios []float64
		var worstRatio float64
		worstKey := ""
		for k, cur := range effGo {
			b, ok := baseGo[k]
			if !ok {
				continue
			}
			if cur.NsPerOp > 0 && b.NsPerOp > 0 {
				cpuRatios = append(cpuRatios, cur.NsPerOp/b.NsPerOp)
			}
			if cur.BytesPerOp > 0 && b.BytesPerOp > 0 {
				ratio := cur.BytesPerOp / b.BytesPerOp
				memRatios = append(memRatios, ratio)
				if ratio > worstRatio {
					worstRatio = ratio
					worstKey = k
				}
			}
		}
		for _, wk := range []string{"streamScriptMs", "bootDomNodes"} {
			if cur, ok := effWeb[wk]; ok && cur > 0 {
				if b, ok2 := baseWeb[wk]; ok2 && b > 0 {
					cpuRatios = append(cpuRatios, cur/b)
				}
			}
		}
		if cur, ok := effWeb["streamHeapPeakMB"]; ok && cur > 0 {
			if b, ok2 := baseWeb["streamHeapPeakMB"]; ok2 && b > 0 {
				ratio := cur / b
				memRatios = append(memRatios, ratio)
				if ratio > worstRatio {
					worstRatio = ratio
					worstKey = "web:streamHeapPeakMB"
				}
			}
		}

		short := r.SHA
		if len(short) > 7 {
			short = short[:7]
		}
		var wrPtr *float64
		if worstRatio > 0 {
			v := math.Round(worstRatio*100) / 100
			wrPtr = &v
		}
		rep.Records = append(rep.Records, NormalizedBenchRow{
			Hash: short, FullHash: r.FullSHA, Tag: r.Tag, TS: r.TS, Msg: r.Msg, Env: r.Env,
			PerfIdx: geoMean(cpuRatios), MemIdx: geoMean(memRatios),
			MemWorstRatio: wrPtr, MemWorstKey: worstKey,
			Go: r.Go, Web: r.Web, Custom: r.Custom,
		})
	}
	return rep
}

// RecordGoBench executes `go test -run=^$ -bench=. -benchmem` in repoPath and stores HEAD benchmark results.
func RecordGoBench(st *store.Store, repoPath string, benchPattern, benchTime string) (*store.BenchRecord, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return nil, err
	}
	repo, err := st.GetRepoByPath(abs)
	if err != nil || repo == nil {
		return nil, fmt.Errorf("仓库尚未扫描入库，请先运行 `catscoop scan %s`", abs)
	}
	if benchPattern == "" {
		benchPattern = "."
	}
	if benchTime == "" {
		benchTime = "300ms"
	}
	cmd := exec.Command("go", "test", "-run=^$", "-bench="+benchPattern, "-benchmem", "-benchtime="+benchTime, "./...")
	cmd.Dir = abs
	out, err := cmd.CombinedOutput()
	if err != nil && !bytes.Contains(out, []byte("ns/op")) {
		return nil, fmt.Errorf("go bench failed: %w\n%s", err, string(out))
	}

	goMetrics := map[string]store.BenchMetric{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		m := goBenchLineRe.FindStringSubmatch(line)
		if len(m) < 3 {
			continue
		}
		ns, _ := strconv.ParseFloat(m[2], 64)
		var bOp, allocs float64
		if len(m) > 3 && m[3] != "" {
			bOp, _ = strconv.ParseFloat(m[3], 64)
		}
		if len(m) > 4 && m[4] != "" {
			allocs, _ = strconv.ParseFloat(m[4], 64)
		}
		goMetrics[m[1]] = store.BenchMetric{NsPerOp: ns, BytesPerOp: bOp, AllocsPerOp: allocs}
	}
	if len(goMetrics) == 0 {
		return nil, fmt.Errorf("未在仓库 %s 中匹配到 Go Benchmark 输出", abs)
	}

	headOut, _ := runGit(abs, "log", "-1", "--format=%H%x1f%ct%x1f%s")
	parts := strings.Split(strings.TrimSpace(string(headOut)), "\x1f")
	fullSHA, msg := repo.HeadSHA, ""
	ts := time.Now().Unix()
	if len(parts) >= 3 {
		fullSHA = parts[0]
		if parsed, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
			ts = parsed
		}
		msg = parts[2]
	}
	short := fullSHA
	if len(short) > 7 {
		short = short[:7]
	}
	rec := store.BenchRecord{
		RepoID: repo.ID, SHA: short, FullSHA: fullSHA, TS: ts, Msg: msg,
		Env: fmt.Sprintf("%s/%s · %s", runtime.GOOS, runtime.GOARCH, runtime.Version()),
		Go:  goMetrics,
	}
	if err := st.UpsertBenchRecords(repo.ID, []store.BenchRecord{rec}); err != nil {
		return nil, err
	}
	return &rec, nil
}

// ImportBenchFile imports a bench-history.json (compatible with both CatScoop and Clowder formats).
func ImportBenchFile(st *store.Store, repoPath, jsonPath string) (int, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return 0, err
	}
	repo, err := st.GetRepoByPath(abs)
	if err != nil || repo == nil {
		return 0, fmt.Errorf("仓库尚未扫描入库，请先运行 `catscoop scan %s`", abs)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return 0, err
	}
	var wrapper struct {
		Records []store.BenchRecord `json:"records"`
	}
	var recs []store.BenchRecord
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.Records) > 0 {
		recs = wrapper.Records
	} else if err := json.Unmarshal(raw, &recs); err != nil {
		return 0, fmt.Errorf("无法解析基准 JSON：%w", err)
	}
	if err := st.UpsertBenchRecords(repo.ID, recs); err != nil {
		return 0, err
	}
	return len(recs), nil
}

var ghRepoSlugRe = regexp.MustCompile(`github\.com[:/]([^/]+/[^/.]+?)(?:\.git)?$`)

// SyncGitHubCI pulls recent GitHub Actions workflow durations via `gh` CLI for the repo's default branch.
func SyncGitHubCI(st *store.Store, repoPath string, limit int) (int, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return 0, err
	}
	repo, err := st.GetRepoByPath(abs)
	if err != nil || repo == nil {
		return 0, fmt.Errorf("仓库尚未扫描入库，请先运行 `catscoop scan %s`", abs)
	}
	remoteOut, err := runGit(abs, "remote", "get-url", "origin")
	if err != nil {
		return 0, fmt.Errorf("无法读取 origin remote：%w", err)
	}
	m := ghRepoSlugRe.FindStringSubmatch(strings.TrimSpace(string(remoteOut)))
	if len(m) < 2 {
		return 0, fmt.Errorf("origin 不是 GitHub 仓库地址：%s", strings.TrimSpace(string(remoteOut)))
	}
	slug := m[1]
	if limit <= 0 || limit > 100 {
		limit = 60
	}
	endpoint := fmt.Sprintf("repos/%s/actions/runs?branch=%s&per_page=%d", slug, repo.DefaultBranch, limit)
	cmd := exec.Command("gh", "api", endpoint)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("gh api %s failed: %w", endpoint, err)
	}
	var payload struct {
		WorkflowRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			HeadSHA    string `json:"head_sha"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			RunStarted string `json:"run_started_at"`
			UpdatedAt  string `json:"updated_at"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return 0, err
	}
	bySHA := map[string]store.CIRecord{}
	for _, r := range payload.WorkflowRuns {
		if r.Status != "completed" || r.HeadSHA == "" {
			continue
		}
		// Prefer primary CI workflow over auxiliary dashboard/pages workflows
		if _, exists := bySHA[r.HeadSHA]; exists && !strings.EqualFold(r.Name, "CI") {
			continue
		}
		tStart, err1 := time.Parse(time.RFC3339, r.RunStarted)
		tEnd, err2 := time.Parse(time.RFC3339, r.UpdatedAt)
		dur := 0.0
		if err1 == nil && err2 == nil && tEnd.After(tStart) {
			dur = math.Round(tEnd.Sub(tStart).Seconds()*10) / 10
		}
		detB, _ := json.Marshal(map[string]any{"workflow": r.Name})
		bySHA[r.HeadSHA] = store.CIRecord{
			RepoID:      repo.ID,
			SHA:         r.HeadSHA,
			RunID:       r.ID,
			Conclusion:  r.Conclusion,
			DurationSec: dur,
			Details:     detB,
			TS:          tEnd.Unix(),
		}
	}
	recs := make([]store.CIRecord, 0, len(bySHA))
	for _, r := range bySHA {
		recs = append(recs, r)
	}
	if err := st.UpsertCIRecords(repo.ID, recs); err != nil {
		return 0, err
	}
	return len(recs), nil
}

// ImportCICacheFile imports a cached CI timings JSON (compatible with Clowder's ci-cache.json).
func ImportCICacheFile(st *store.Store, repoPath, jsonPath string) (int, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return 0, err
	}
	repo, err := st.GetRepoByPath(abs)
	if err != nil || repo == nil {
		return 0, fmt.Errorf("仓库尚未扫描入库，请先运行 `catscoop scan %s`", abs)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return 0, err
	}
	type ciEntry struct {
		SHA         string  `json:"sha"`
		RunID       int64   `json:"runId"`
		Conclusion  string  `json:"conclusion"`
		DurationSec float64 `json:"durationSec"`
		TotalSec    float64 `json:"totalSec"`
		TS          int64   `json:"ts"`
	}
	toRec := func(sha string, e ciEntry) (store.CIRecord, bool) {
		if sha == "" {
			sha = e.SHA
		}
		dur := e.DurationSec
		if dur <= 0 {
			dur = e.TotalSec
		}
		if sha == "" || dur <= 0 {
			return store.CIRecord{}, false
		}
		return store.CIRecord{
			RepoID: repo.ID, SHA: sha, RunID: e.RunID,
			Conclusion: e.Conclusion, DurationSec: dur, TS: e.TS,
		}, true
	}

	var recs []store.CIRecord
	var arr []ciEntry
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
		for _, e := range arr {
			if r, ok := toRec(e.SHA, e); ok {
				recs = append(recs, r)
			}
		}
	} else {
		var wrapped struct {
			Runs    map[string]ciEntry `json:"runs"`
			Commits map[string]ciEntry `json:"commits"`
		}
		if json.Unmarshal(raw, &wrapped) == nil && (len(wrapped.Runs) > 0 || len(wrapped.Commits) > 0) {
			for sha, e := range wrapped.Runs {
				if r, ok := toRec(sha, e); ok {
					recs = append(recs, r)
				}
			}
			for sha, e := range wrapped.Commits {
				if r, ok := toRec(sha, e); ok {
					recs = append(recs, r)
				}
			}
		} else {
			var flat map[string]ciEntry
			if err := json.Unmarshal(raw, &flat); err != nil {
				return 0, fmt.Errorf("无法解析 CI 缓存 JSON：%w", err)
			}
			for sha, e := range flat {
				if r, ok := toRec(sha, e); ok {
					recs = append(recs, r)
				}
			}
		}
	}
	if err := st.UpsertCIRecords(repo.ID, recs); err != nil {
		return 0, err
	}
	return len(recs), nil
}
