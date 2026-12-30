package server

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type ExportRepoMeta struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	HeadSHA     string  `json:"headSha"`
	CommitCount int     `json:"commitCount"`
	CIMeasured  int     `json:"ciMeasured"`
	BenchCount  int     `json:"benchCount"`
	Fingerprint string  `json:"fingerprint"`
	OverviewKB  float64 `json:"overview180KB"`
}

type ExportStats struct {
	OutDir     string           `json:"outDir"`
	Version    string           `json:"version"`
	ExportedAt int64            `json:"exportedAt"`
	FilesCount int              `json:"filesCount"`
	TotalKB    float64          `json:"totalKB"`
	Repos      []ExportRepoMeta `json:"repos"`
}

var slugRe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

func moduleFileSlug(mod string) string {
	return slugRe.ReplaceAllString(mod, "__")
}

// overlayCommitMeta overlays persisted CI records, custom metrics, and live .catscoop.json formulas.
func overlayCommitMeta(st *store.Store, repo store.RepoRecord, commits []store.CommitRow, spec *engine.RepoSpec, hasSpec bool) (int, engine.RepoSpecSummary) {
	ciMeasured := 0
	if ciMap, err := st.ListCIRecords(repo.ID); err == nil && len(ciMap) > 0 {
		for i := range commits {
			rec, ok := ciMap[commits[i].SHA]
			if !ok {
				rec, ok = ciMap[commits[i].ShortSHA]
			}
			if ok {
				dur := rec.DurationSec
				commits[i].Metrics.CISec = &dur
				commits[i].Metrics.CIConclusion = rec.Conclusion
				commits[i].Metrics.CIRunID = rec.RunID
				ciMeasured++
			}
		}
	}
	if customMap, err := st.ListCustomMetrics(repo.ID); err == nil && len(customMap) > 0 {
		for i := range commits {
			cm, ok := customMap[commits[i].SHA]
			if !ok {
				cm, ok = customMap[commits[i].ShortSHA]
			}
			if ok && len(cm) > 0 {
				if commits[i].Metrics.Custom == nil {
					commits[i].Metrics.Custom = make(map[string]float64, len(cm))
				}
				for k, v := range cm {
					if _, replayed := commits[i].Metrics.Custom[k]; !replayed {
						commits[i].Metrics.Custom[k] = v
					}
				}
			}
		}
	}
	engine.ApplySpecToCommits(commits, spec)
	return ciMeasured, spec.Summary(hasSpec)
}

// ExportStaticSite exports embedded webdist + sliced static JSONs to a directory
// (for GitHub Pages / static hosting), or into one self-contained offline HTML file
// when outDir ends with .html / .htm (zero server, double-click or share anywhere).
func ExportStaticSite(st *store.Store, outDir, version string, repoIDs []string) (*ExportStats, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	lowOut := strings.ToLower(absOut)
	singleFile := strings.HasSuffix(lowOut, ".html") || strings.HasSuffix(lowOut, ".htm")
	initDir := filepath.Join(absOut, "data")
	if singleFile {
		initDir = filepath.Dir(absOut)
	}
	if err := os.MkdirAll(initDir, 0o755); err != nil {
		return nil, err
	}
	stats := &ExportStats{
		OutDir:     absOut,
		Version:    version,
		ExportedAt: time.Now().Unix(),
	}
	var totalBytes int64
	memFiles := map[string][]byte{}
	jsonKeys := map[string]bool{}
	writeFile := func(rel string, data []byte) error {
		dst := filepath.Join(absOut, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		stats.FilesCount++
		totalBytes += int64(len(data))
		return nil
	}
	readFile := func(rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(absOut, filepath.FromSlash(rel)))
	}
	if singleFile {
		writeFile = func(rel string, data []byte) error {
			memFiles[rel] = append([]byte(nil), data...)
			if strings.HasSuffix(rel, ".json") {
				jsonKeys[rel] = true
			}
			return nil
		}
		readFile = func(rel string) ([]byte, error) {
			return memFiles[rel], nil
		}
	}
	writeJSONFile := func(rel string, v any) (int, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return 0, err
		}
		return len(b), writeFile(rel, b)
	}

	// 1. Copy embedded frontend assets + inject static mode flag into index.html
	sub, err := fs.Sub(embeddedWeb, "webdist")
	if err != nil {
		return nil, err
	}
	hasIndex := false
	_ = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == ".gitkeep" {
			return nil
		}
		raw, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		if p == "index.html" {
			hasIndex = true
			html := string(raw)
			inject := `<script>window.__CATSCOOP_STATIC__=true;</script>`
			if strings.Contains(html, "</head>") {
				html = strings.Replace(html, "</head>", inject+"</head>", 1)
			} else {
				html = inject + html
			}
			raw = []byte(html)
		}
		return writeFile(p, raw)
	})
	if !hasIndex {
		return nil, fmt.Errorf("未找到内嵌前端构建产物（请使用含前端的预编译版本或先运行 make build）")
	}
	_ = writeFile(".nojekyll", []byte(""))

	// 2. Select repos to export, resolve icons & redact local filesystem paths for public hosting safety
	allRepos, err := st.ListRepos()
	if err != nil {
		return nil, err
	}
	wantSet := map[string]bool{}
	for _, id := range repoIDs {
		wantSet[id] = true
	}
	var repos []store.RepoRecord
	var publicRepos []store.RepoRecord
	for _, r := range allRepos {
		if len(wantSet) == 0 || wantSet[r.ID] {
			spec, _, _ := engine.LoadRepoSpec(r.Path)
			applyRepoBrand(&r, spec)
			repos = append(repos, r)
			pub := r
			pub.Path = r.Name
			pub.IconURL = exportRepoIcon(r, singleFile, writeFile)
			publicRepos = append(publicRepos, pub)
		}
	}
	// When exporting a single branded repo, also update exported index.html title & icon-192.png.
	if len(repos) == 1 {
		applySingleRepoSiteBrand(repos[0], publicRepos[0], readFile, writeFile)
	}
	if _, err := writeJSONFile("data/repos.json", map[string]any{"repos": publicRepos}); err != nil {
		return nil, err
	}

	// 3. Export sliced JSON files per repo (never bundling topology/perf/hotspots into overview)
	for i, repo := range repos {
		meta, err := exportSingleRepo(st, repo, publicRepos[i], singleFile, writeFile, writeJSONFile)
		if err != nil {
			return nil, fmt.Errorf("导出仓库 %s 失败：%w", repo.Name, err)
		}
		stats.Repos = append(stats.Repos, meta)
	}

	if singleFile {
		doc := assembleSingleFileHTML(memFiles, jsonKeys)
		if err := os.WriteFile(absOut, doc, 0o644); err != nil {
			return nil, err
		}
		stats.FilesCount = 1
		stats.TotalKB = float64(len(doc)) / 1024.0
		return stats, nil
	}

	stats.TotalKB = float64(totalBytes) / 1024.0
	if _, err := writeJSONFile("data/meta.json", stats); err != nil {
		return nil, err
	}
	return stats, nil
}

func exportSingleRepo(
	st *store.Store,
	repo store.RepoRecord,
	publicRepo store.RepoRecord,
	singleFile bool,
	writeFile func(string, []byte) error,
	writeJSONFile func(string, any) (int, error),
) (ExportRepoMeta, error) {
	prefix := "data/" + repo.ID
	allCommits, err := st.GetCommits(repo.ID, 0)
	if err != nil {
		return ExportRepoMeta{}, err
	}
	spec, hasSpec, _ := engine.LoadRepoSpec(repo.Path)
	ciMeasured, specSummary := overlayCommitMeta(st, repo, allCommits, spec, hasSpec)

	snap, err := st.GetSnapshot(repo.ID)
	if err != nil {
		return ExportRepoMeta{}, err
	}
	var authors, summary json.RawMessage = json.RawMessage("[]"), json.RawMessage("{}")
	if snap != nil {
		if len(snap.Authors) > 0 {
			authors = engine.OverlayAuthorDefaults(snap.Authors, spec)
		}
		if len(snap.Summary) > 0 {
			summary = snap.Summary
		}
	}
	benchRecs, _ := st.ListBenchRecords(repo.ID)

	var ov180Bytes int
	windows := []struct {
		name string
		n    int
	}{{"60", 60}, {"all", 0}, {"180", 180}}
	if singleFile {
		windows = windows[1:2]
	}
	for _, win := range windows {
		slice := allCommits
		if win.n > 0 && len(slice) > win.n {
			slice = slice[len(slice)-win.n:]
		}
		sz, err := writeJSONFile(prefix+"/overview-"+win.name+".json", map[string]any{
			"repo":       publicRepo,
			"summary":    summary,
			"authors":    authors,
			"commits":    slice,
			"ciMeasured": ciMeasured,
			"benchCount": len(benchRecs),
			"spec":       specSummary,
		})
		if err != nil {
			return ExportRepoMeta{}, err
		}
		ov180Bytes = sz
	}

	if snap != nil {
		if len(snap.OuterTopology) > 0 {
			if err := writeFile(prefix+"/topology.json", snap.OuterTopology); err != nil {
				return ExportRepoMeta{}, err
			}
			if inners, err := st.ListInnerTopologies(repo.ID); err == nil {
				for mod, raw := range inners {
					_ = writeFile(prefix+"/inner/"+moduleFileSlug(mod)+".json", raw)
				}
			}
		}
		if len(snap.Evo) > 0 {
			var evo engine.EvoReport
			if json.Unmarshal(snap.Evo, &evo) == nil {
				evo.Meta.BenchCount = len(benchRecs)
				evo.Meta.CICount = ciMeasured
				_, _ = writeJSONFile(prefix+"/evo.json", evo)
			} else {
				_ = writeFile(prefix+"/evo.json", snap.Evo)
			}
		}
		hotspotSlices := map[string]json.RawMessage{
			"findings":   snap.Findings,
			"hotspots":   snap.Hotspots,
			"subsystems": snap.Subsystems,
			"monoliths":  snap.Monoliths,
			"duplicates": snap.Duplicates,
		}
		for tab, raw := range hotspotSlices {
			var arr []json.RawMessage
			_ = json.Unmarshal(raw, &arr)
			if arr == nil {
				arr = []json.RawMessage{}
			}
			_, _ = writeJSONFile(prefix+"/hotspots/"+tab+".json", map[string]any{
				"tab":   tab,
				"total": len(arr),
				"items": arr,
			})
		}
	}
	if _, err := writeJSONFile(prefix+"/perf.json", engine.BuildPerfReport(benchRecs)); err != nil {
		return ExportRepoMeta{}, err
	}

	fp := fmt.Sprintf("%s:%d:%d:%d", repo.HeadSHA, ciMeasured, len(benchRecs), len(allCommits))
	return ExportRepoMeta{
		ID:          repo.ID,
		Name:        repo.Name,
		HeadSHA:     repo.HeadSHA,
		CommitCount: len(allCommits),
		CIMeasured:  ciMeasured,
		BenchCount:  len(benchRecs),
		Fingerprint: fp,
		OverviewKB:  float64(ov180Bytes) / 1024.0,
	}, nil
}

func exportRepoIcon(repo store.RepoRecord, inlineDataURI bool, writeFile func(string, []byte) error) string {
	low := strings.ToLower(strings.TrimSpace(repo.IconPath))
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return repo.IconPath
	}
	abs, ext := engine.ResolveRepoIconFile(repo.Path, repo.IconPath)
	if abs == "" {
		return ""
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	if inlineDataURI {
		return iconDataURI(ext, raw)
	}
	rel := "data/" + repo.ID + "/icon" + ext
	if err := writeFile(rel, raw); err != nil {
		return ""
	}
	return "./" + rel
}

var iconMimeTypes = map[string]string{
	".svg":  "image/svg+xml",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".ico":  "image/x-icon",
}

func iconDataURI(ext string, raw []byte) string {
	mime := iconMimeTypes[strings.ToLower(ext)]
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

var (
	inlineCSSRe   = regexp.MustCompile(`<link[^>]+rel="stylesheet"[^>]+href="\./(assets/[^"]+\.css)"[^>]*>`)
	inlineJSRe    = regexp.MustCompile(`<script[^>]+src="\./(assets/[^"]+\.js)"[^>]*></script>`)
	offlineLinkRe = regexp.MustCompile(`<link\b[^>]*(?:https?://|\./favicon|\./apple-touch-icon)[^>]*>`)
	htmlTitleRe   = regexp.MustCompile(`<title>[^<]*</title>`)
	ogTitleRe     = regexp.MustCompile(`<meta property="og:title" content="[^"]*"`)
)

func inlineAssetTag(doc string, re *regexp.Regexp, files map[string][]byte, openTag, closeTag, escNeedle string) string {
	return re.ReplaceAllStringFunc(doc, func(tag string) string {
		if raw, ok := files[re.FindStringSubmatch(tag)[1]]; ok {
			return openTag + strings.ReplaceAll(string(raw), escNeedle, `<\/`+escNeedle[2:]) + closeTag
		}
		return tag
	})
}

func assembleSingleFileHTML(files map[string][]byte, jsonKeys map[string]bool) []byte {
	doc := inlineAssetTag(string(files["index.html"]), inlineCSSRe, files, "<style>", "</style>", "</style")
	doc = offlineLinkRe.ReplaceAllString(doc, "")

	keys := make([]string, 0, len(jsonKeys))
	for k := range jsonKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]string, 0, len(keys))
	for _, k := range keys {
		kb, _ := json.Marshal("./" + k)
		entries = append(entries, string(kb)+":"+string(files[k]))
	}
	var gzBuf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	_, _ = gz.Write([]byte("{" + strings.Join(entries, ",") + "}"))
	_ = gz.Close()

	iconAssign := ""
	if iconBytes, ok := files["icon-192.png"]; ok {
		ib, _ := json.Marshal(iconDataURI(".png", iconBytes))
		iconAssign = "window.__CATSCOOP_ICON__=" + string(ib) + ";"
	}
	bundleTag := `<script>window.__CATSCOOP_STATIC__=true;` + iconAssign + `window.__CATSCOOP_BUNDLE_GZ__="` + base64.StdEncoding.EncodeToString(gzBuf.Bytes()) + `";</script>`
	doc = strings.Replace(doc, `<script>window.__CATSCOOP_STATIC__=true;</script>`, bundleTag, 1)
	doc = inlineAssetTag(doc, inlineJSRe, files, `<script type="module">`, `</script>`, "</script")
	return []byte(doc)
}

func applySingleRepoSiteBrand(repo, pub store.RepoRecord, readFile func(string) ([]byte, error), writeFile func(string, []byte) error) {
	if abs, ext := engine.ResolveRepoIconFile(repo.Path, repo.IconPath); abs != "" && ext == ".png" {
		if raw, err := os.ReadFile(abs); err == nil {
			_ = writeFile("icon-192.png", raw)
		}
	}
	title := strings.TrimSpace(pub.BrandTitle)
	iconURL := strings.TrimSpace(pub.IconURL)
	if title == "" && iconURL == "" {
		return
	}
	raw, err := readFile("index.html")
	if err != nil || len(raw) == 0 {
		return
	}
	doc := string(raw)
	if title != "" {
		fullTitle := html.EscapeString(title + " · " + pub.Name)
		doc = htmlTitleRe.ReplaceAllString(doc, "<title>"+fullTitle+"</title>")
		doc = ogTitleRe.ReplaceAllString(doc, `<meta property="og:title" content="`+fullTitle+`"`)
	}
	if iconURL != "" {
		escIcon := html.EscapeString(iconURL)
		doc = strings.Replace(doc, `<link rel="icon" type="image/png" sizes="32x32" href="./favicon-32x32.png" />`, `<link rel="icon" href="`+escIcon+`" />`, 1)
		doc = strings.Replace(doc, `<link rel="icon" href="./favicon.ico" sizes="any" />`, "", 1)
		doc = strings.Replace(doc, `href="./apple-touch-icon.png"`, `href="`+escIcon+`"`, 1)
		doc = strings.Replace(doc, `content="./icon-192.png"`, `content="`+escIcon+`"`, 1)
	}
	_ = writeFile("index.html", []byte(doc))
}
