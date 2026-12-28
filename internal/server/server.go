package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

type Server struct {
	store     *store.Store
	version   string
	authToken string

	mu       sync.Mutex
	scanning map[string]bool
}

func New(st *store.Store, version string) *Server {
	if version == "" {
		version = "dev"
	}
	return &Server{
		store:    st,
		version:  version,
		scanning: map[string]bool{},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/repos", s.handleListRepos)
	mux.HandleFunc("POST /api/repos", s.handleAddRepo)
	mux.HandleFunc("DELETE /api/repos/{id}", s.handleDeleteRepo)
	mux.HandleFunc("POST /api/repos/{id}/scan", s.handleScanRepo)
	mux.HandleFunc("POST /api/repos/{id}/webhook", s.handleWebhook)
	mux.HandleFunc("GET /api/repos/{id}/overview", s.handleOverview)
	mux.HandleFunc("GET /api/repos/{id}/icon", s.handleRepoIcon)
	mux.HandleFunc("GET /api/repos/{id}/topology", s.handleOuterTopology)
	mux.HandleFunc("GET /api/repos/{id}/topology/inner", s.handleInnerTopology)
	mux.HandleFunc("GET /api/repos/{id}/hotspots", s.handleHotspots)
	mux.HandleFunc("GET /api/repos/{id}/evo", s.handleEvo)
	mux.HandleFunc("GET /api/repos/{id}/perf", s.handlePerf)
	mux.HandleFunc("POST /api/repos/{id}/bench", s.handlePostBench)
	mux.HandleFunc("POST /api/repos/{id}/ci", s.handlePostCI)
	mux.HandleFunc("POST /api/repos/{id}/metrics", s.handlePostMetrics)
	mux.HandleFunc("POST /api/ingest", s.handleIngest)
	mux.Handle("/", s.staticHandler())
	return withJSONCORS(s.withWriteAuth(mux))
}

func withJSONCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRawJSON(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.version})
}

func (s *Server) handleListRepos(w http.ResponseWriter, _ *http.Request) {
	repos, err := s.store.ListRepos()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repos == nil {
		repos = []store.RepoRecord{}
	}
	for i := range repos {
		hydrateRepoIdentity(&repos[i], nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func hydrateRepoIdentity(repo *store.RepoRecord, spec *engine.RepoSpec) {
	if repo == nil {
		return
	}
	if spec == nil && repo.Path != "" {
		spec, _, _ = engine.LoadRepoSpec(repo.Path)
	}
	brand := engine.ResolveRepoBrand(repo.Path, spec)
	if brand.Title != "" {
		repo.BrandTitle = brand.Title
	}
	if brand.RepoURL != "" {
		repo.RepoURL = brand.RepoURL
	}
	if brand.IconPath != "" {
		repo.IconPath = brand.IconPath
	}
	low := strings.ToLower(repo.IconPath)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		repo.IconURL = repo.IconPath
	} else if abs, _ := engine.ResolveRepoIconFile(repo.Path, repo.IconPath); abs != "" {
		v := repo.HeadSHA
		if len(v) > 7 {
			v = v[:7]
		}
		repo.IconURL = "/api/repos/" + repo.ID + "/icon"
		if v != "" {
			repo.IconURL += "?v=" + v
		}
	}
}

func (s *Server) handleRepoIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil || repo == nil {
		http.NotFound(w, r)
		return
	}
	hydrateRepoIdentity(repo, nil)
	abs, _ := engine.ResolveRepoIconFile(repo.Path, repo.IconPath)
	if abs == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeFile(w, r, abs)
}

func (s *Server) handleAddRepo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Name  string `json:"name"`
		Limit int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	p := strings.TrimSpace(body.Path)
	if p == "" {
		writeErr(w, http.StatusBadRequest, "仓库路径不能为空")
		return
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不存在或无法访问："+abs)
		return
	}
	if body.Limit <= 0 {
		body.Limit = 200
	}
	stats, err := engine.ScanRepoHistory(s.store, abs, engine.ScanOptions{
		Name:  body.Name,
		Limit: body.Limit,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	repo, _ := s.store.GetRepo(stats.RepoID)
	hydrateRepoIdentity(repo, nil)
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "stats": stats})
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteRepo(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleScanRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	s.mu.Lock()
	if s.scanning[id] {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, "scan already in progress")
		return
	}
	s.scanning[id] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.scanning, id)
		s.mu.Unlock()
	}()

	stats, err := engine.ScanRepoHistory(s.store, repo.Path, engine.ScanOptions{
		Name:  repo.Name,
		Limit: limit,
		Force: force,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, _ := s.store.GetRepo(id)
	hydrateRepoIdentity(updated, nil)
	writeJSON(w, http.StatusOK, map[string]any{"repo": updated, "stats": stats})
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil || repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	s.mu.Lock()
	if s.scanning[id] {
		s.mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "already_scanning"})
		return
	}
	s.scanning[id] = true
	s.mu.Unlock()

	go func(repoPath, repoName, repoID string) {
		defer func() {
			s.mu.Lock()
			delete(s.scanning, repoID)
			s.mu.Unlock()
		}()
		_, _ = engine.ScanRepoHistory(s.store, repoPath, engine.ScanOptions{Name: repoName, Limit: 200})
	}(repo.Path, repo.Name, repo.ID)

	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "repoId": id})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	rangeStr := r.URL.Query().Get("range")
	limit := 180
	switch rangeStr {
	case "all", "0":
		limit = 0
	case "":
		limit = 180
	default:
		if n, err := strconv.Atoi(rangeStr); err == nil && n > 0 {
			limit = n
		}
	}
	// Evaluate windows over the same history as static exports, then slice for display.
	spec, hasSpec, _ := engine.LoadRepoSpec(repo.Path)
	fetch := limit
	if spec != nil && limit > 0 && repo.CommitCount > limit {
		for _, m := range spec.Metrics {
			if _, window, _ := engine.InspectFormula(m.Expr); window {
				fetch = 0
				break
			}
		}
	}
	commits, err := s.store.GetCommits(id, fetch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if commits == nil {
		commits = []store.CommitRow{}
	}
	ciMeasured, specSummary := overlayCommitMeta(s.store, *repo, commits, spec, hasSpec)
	if limit > 0 && len(commits) > limit {
		commits = commits[len(commits)-limit:]
		ciMeasured = 0
		for _, c := range commits {
			if c.Metrics.CISec != nil {
				ciMeasured++
			}
		}
	}
	snap, err := s.store.GetSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var authors json.RawMessage = json.RawMessage("[]")
	var summary json.RawMessage = json.RawMessage("{}")
	if snap != nil {
		if len(snap.Authors) > 0 {
			authors = engine.OverlayAuthorDefaults(snap.Authors, spec)
		}
		if len(snap.Summary) > 0 {
			summary = snap.Summary
		}
	}
	hydrateRepoIdentity(repo, spec)
	benchRecs, _ := s.store.ListBenchRecords(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"repo":       repo,
		"summary":    summary,
		"authors":    authors,
		"commits":    commits,
		"ciMeasured": ciMeasured,
		"benchCount": len(benchRecs),
		"spec":       specSummary,
	})
}

func (s *Server) handleOuterTopology(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if snap == nil || len(snap.OuterTopology) == 0 {
		writeErr(w, http.StatusNotFound, "topology not found")
		return
	}
	writeRawJSON(w, http.StatusOK, snap.OuterTopology)
}

func (s *Server) handleInnerTopology(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mod := strings.TrimSpace(r.URL.Query().Get("module"))
	if mod == "" {
		writeErr(w, http.StatusBadRequest, "missing module query param")
		return
	}
	raw, err := s.store.GetInnerTopology(id, mod)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(raw) == 0 {
		writeErr(w, http.StatusNotFound, "inner topology not found for module: "+mod)
		return
	}
	writeRawJSON(w, http.StatusOK, raw)
}

func (s *Server) handleHotspots(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if snap == nil {
		writeErr(w, http.StatusNotFound, "snapshot not found")
		return
	}

	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "findings"
	}
	langFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
	sevFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("severity")))
	rulePrefix := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("rulePrefix")))
	pathPrefix := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("pathPrefix")))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	matchLang := func(l string) bool {
		if langFilter == "" || langFilter == "all" {
			return true
		}
		if l == "tsx" {
			l = "ts"
		}
		return strings.ToLower(l) == langFilter
	}

	switch tab {
	case "findings":
		var all []lang.Finding
		_ = json.Unmarshal(snap.Findings, &all)
		filtered := make([]lang.Finding, 0, len(all))
		for _, f := range all {
			if !matchLang(f.Lang) {
				continue
			}
			if sevFilter != "" && sevFilter != "all" && string(f.Severity) != sevFilter {
				continue
			}
			if rulePrefix != "" && !strings.HasPrefix(strings.ToLower(f.Rule), rulePrefix) {
				continue
			}
			if pathPrefix != "" && !strings.HasPrefix(strings.ToLower(f.File), pathPrefix) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(f.File+" "+f.Rule+" "+f.Detail+" "+f.Symbol), q) {
				continue
			}
			filtered = append(filtered, f)
		}
		page := slicePage(filtered, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "total": len(filtered), "items": page})
	case "hotspots":
		var all []engine.HotspotItem
		_ = json.Unmarshal(snap.Hotspots, &all)
		filtered := make([]engine.HotspotItem, 0, len(all))
		for _, h := range all {
			if !matchLang(h.Lang) {
				continue
			}
			if pathPrefix != "" && !strings.HasPrefix(strings.ToLower(h.Path), pathPrefix) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(h.Path+" "+h.Symbol+" "+h.Metric), q) {
				continue
			}
			filtered = append(filtered, h)
		}
		page := slicePage(filtered, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "total": len(filtered), "items": page})
	case "monoliths":
		var all []engine.MonolithItem
		_ = json.Unmarshal(snap.Monoliths, &all)
		filtered := make([]engine.MonolithItem, 0, len(all))
		for _, m := range all {
			if !matchLang(m.Lang) {
				continue
			}
			if pathPrefix != "" && !strings.HasPrefix(strings.ToLower(m.Path), pathPrefix) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(m.Path+" "+m.Module), q) {
				continue
			}
			filtered = append(filtered, m)
		}
		page := slicePage(filtered, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "total": len(filtered), "items": page})
	case "subsystems":
		var all []engine.SubsystemGrowth
		_ = json.Unmarshal(snap.Subsystems, &all)
		filtered := make([]engine.SubsystemGrowth, 0, len(all))
		for _, sub := range all {
			if !matchLang(sub.Lang) {
				continue
			}
			if pathPrefix != "" && !strings.HasPrefix(strings.ToLower(sub.Module), pathPrefix) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(sub.Module), q) {
				continue
			}
			filtered = append(filtered, sub)
		}
		page := slicePage(filtered, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "total": len(filtered), "items": page})
	case "duplicates":
		var all []graph.DupPair
		_ = json.Unmarshal(snap.Duplicates, &all)
		filtered := make([]graph.DupPair, 0, len(all))
		for _, d := range all {
			if !matchLang(d.Lang) {
				continue
			}
			if pathPrefix != "" && !strings.HasPrefix(strings.ToLower(d.FileA), pathPrefix) && !strings.HasPrefix(strings.ToLower(d.FileB), pathPrefix) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(d.FileA+" "+d.FileB), q) {
				continue
			}
			filtered = append(filtered, d)
		}
		page := slicePage(filtered, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"tab": tab, "total": len(filtered), "items": page})
	default:
		writeErr(w, http.StatusBadRequest, "unknown tab: "+tab)
	}
}

func (s *Server) handleEvo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if snap == nil || len(snap.Evo) == 0 {
		writeErr(w, http.StatusNotFound, "evo snapshot not found")
		return
	}
	var evo engine.EvoReport
	if err := json.Unmarshal(snap.Evo, &evo); err != nil {
		writeRawJSON(w, http.StatusOK, snap.Evo)
		return
	}
	if benches, err := s.store.ListBenchRecords(id); err == nil {
		evo.Meta.BenchCount = len(benches)
	}
	if ciMap, err := s.store.ListCIRecords(id); err == nil {
		evo.Meta.CICount = len(ciMap) / 2
	}
	writeJSON(w, http.StatusOK, evo)
}

func (s *Server) handlePerf(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	recs, err := s.store.ListBenchRecords(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, engine.BuildPerfReport(recs))
}

func (s *Server) handlePostBench(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil || repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	var body struct {
		Records []store.BenchRecord `json:"records"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Records) == 0 {
		writeErr(w, http.StatusBadRequest, "expected JSON {\"records\": [...]}")
		return
	}
	if err := s.store.UpsertBenchRecords(id, body.Records); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": len(body.Records)})
}

func (s *Server) handlePostCI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil || repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	var body struct {
		Records []store.CIRecord `json:"records"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Records) == 0 {
		writeErr(w, http.StatusBadRequest, "expected JSON {\"records\": [...]}")
		return
	}
	if err := s.store.UpsertCIRecords(id, body.Records); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": len(body.Records)})
}

func (s *Server) handlePostMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil || repo == nil {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	var body struct {
		SHA     string             `json:"sha"`
		TS      int64              `json:"ts"`
		Metrics map[string]float64 `json:"metrics"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Metrics) == 0 {
		writeErr(w, http.StatusBadRequest, "expected JSON {\"sha\": \"...\", \"metrics\": {\"key\": 1.23}}")
		return
	}
	sha := strings.TrimSpace(body.SHA)
	if sha == "" {
		sha = repo.HeadSHA
	}
	if sha == "" {
		writeErr(w, http.StatusBadRequest, "missing sha and repo has no headSha")
		return
	}
	if err := s.store.UpsertCustomMetrics(id, sha, body.TS, body.Metrics); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sha": sha, "saved": len(body.Metrics)})
}

func slicePage[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return []T{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

func (s *Server) staticHandler() http.Handler {
	sub, err := fs.Sub(embeddedWeb, "webdist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileSrv := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := sub.Open(clean); err == nil {
			info, _ := f.Stat()
			_ = f.Close()
			if info != nil && !info.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileSrv.ServeHTTP(w, r)
				return
			}
		}
		if strings.HasPrefix(clean, "assets/") {
			http.NotFound(w, r)
			return
		}
		// SPA fallback to index.html
		idx, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("CatScoop API server running. Build frontend with `make build` to serve dashboard UI.\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(idx)
	})
}
