package server

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

// WithAuthToken protects mutating HTTP endpoints (/api/* POST/DELETE) with a Bearer/Header token.
func (s *Server) WithAuthToken(token string) *Server {
	s.authToken = strings.TrimSpace(token)
	return s
}

func (s *Server) checkWriteAuth(r *http.Request) bool {
	if s.authToken == "" {
		return true
	}
	var got string
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		got = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	} else if hdr := strings.TrimSpace(r.Header.Get("X-CatScoop-Token")); hdr != "" {
		got = hdr
	}
	if len(got) != len(s.authToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.authToken)) == 1
}

func (s *Server) withWriteAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete) {
			if !s.checkWriteAuth(r) {
				writeErr(w, http.StatusUnauthorized, "unauthorized: missing or invalid Bearer token")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// handleIngest accepts CI/local check pushes by repoId or repo name without needing internal IDs.
func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	var body engine.IngestPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid ingest JSON payload")
		return
	}
	if strings.TrimSpace(body.SHA) == "" {
		writeErr(w, http.StatusBadRequest, "missing sha")
		return
	}
	repo, err := s.resolveIngestRepo(body.RepoID, body.Repo)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repo == nil {
		writeErr(w, http.StatusNotFound, "repo not registered on server: "+body.Repo)
		return
	}
	ts := body.TS
	if ts == 0 {
		ts = time.Now().Unix()
	}
	savedMetrics := 0
	if len(body.Metrics) > 0 {
		if err := s.store.UpsertCustomMetrics(repo.ID, body.SHA, ts, body.Metrics); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		savedMetrics = len(body.Metrics)
	}
	savedCI := false
	if body.CI != nil {
		rec := store.CIRecord{
			RepoID:      repo.ID,
			SHA:         body.SHA,
			RunID:       body.CI.RunID,
			Conclusion:  body.CI.Conclusion,
			DurationSec: body.CI.DurationSec,
			TS:          ts,
		}
		if err := s.store.UpsertCIRecords(repo.ID, []store.CIRecord{rec}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		savedCI = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repoId":       repo.ID,
		"sha":          body.SHA,
		"savedMetrics": savedMetrics,
		"savedCI":      savedCI,
	})
}

func (s *Server) resolveIngestRepo(repoID, repoName string) (*store.RepoRecord, error) {
	if id := strings.TrimSpace(repoID); id != "" {
		if r, err := s.store.GetRepo(id); err == nil && r != nil {
			return r, nil
		}
	}
	repos, err := s.store.ListRepos()
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(strings.TrimSpace(repoName))
	if want == "" {
		return nil, nil
	}
	for i := range repos {
		if strings.ToLower(repos[i].Name) == want || strings.ToLower(filepath.Base(repos[i].Path)) == want {
			return &repos[i], nil
		}
	}
	return nil, nil
}
