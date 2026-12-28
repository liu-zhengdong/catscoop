package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/server"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	mustWrite := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("internal/store/db.go", "package store\nfunc Get() string { return \"ok\" }\n")
	mustWrite("internal/app/run.go", "package app\nimport \"demo/internal/store\"\nfunc Run() string { return store.Get() }\n")
	mustWrite("src/main/java/com/demo/service/OrderService.java", "package com.demo.service;\npublic class OrderService { public void ok() {} }\n")
	run("add", ".")
	run("commit", "-m", "feat: init multi-lang repo")

	mustWrite("internal/app/run.go", "package app\nimport (\n\t\"demo/internal/store\"\n\t\"regexp\"\n)\nfunc Run(xs []string) string {\n\tfor _, x := range xs {\n\t\t_ = regexp.MustCompile(x)\n\t}\n\treturn store.Get()\n}\n")
	run("add", ".")
	run("commit", "-m", "fix: add loop regex")
	return dir
}

func TestEndToEndScanAndSlicedAPI(t *testing.T) {
	t.Parallel()
	repoDir := initTempGitRepo(t)
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. First scan populates blob_ir cache
	stats1, err := engine.ScanRepoHistory(st, repoDir, engine.ScanOptions{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if stats1.Commits != 2 || stats1.BlobsParsed == 0 {
		t.Fatalf("unexpected stats1: %+v", stats1)
	}

	// 2. Forced rescan must hit 100% blob_ir cache
	stats2, err := engine.ScanRepoHistory(st, repoDir, engine.ScanOptions{Limit: 50, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if stats2.BlobsParsed != 0 || stats2.BlobsCached != stats1.BlobsTotal {
		t.Fatalf("expected 100%% blob cache hit, got %+v", stats2)
	}

	// 3. Test sliced HTTP endpoints
	srv := httptest.NewServer(server.New(st, "test").Handler())
	defer srv.Close()

	getJSON := func(url string) map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s -> %d", url, resp.StatusCode)
		}
		var m map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	repos := getJSON("/api/repos")
	if len(repos["repos"].([]any)) != 1 {
		t.Fatalf("expected 1 repo, got %v", repos)
	}
	ov := getJSON("/api/repos/" + stats1.RepoID + "/overview?range=60")
	if len(ov["commits"].([]any)) != 2 {
		t.Fatalf("expected 2 commits in overview, got %v", ov["commits"])
	}
	topo := getJSON("/api/repos/" + stats1.RepoID + "/topology")
	if len(topo["modules"].([]any)) < 2 {
		t.Fatalf("expected >=2 modules in topology, got %v", topo)
	}
	inner := getJSON("/api/repos/" + stats1.RepoID + "/topology/inner?module=internal/app")
	if len(inner["nodes"].([]any)) != 1 {
		t.Fatalf("expected 1 node in inner topology, got %v", inner)
	}
	hot := getJSON("/api/repos/" + stats1.RepoID + "/hotspots?tab=findings&severity=hard")
	if int(hot["total"].(float64)) != 1 {
		t.Fatalf("expected 1 hard finding (loop-regexp-compile), got %v", hot)
	}
	subs := getJSON("/api/repos/" + stats1.RepoID + "/hotspots?tab=subsystems")
	if int(subs["total"].(float64)) < 2 {
		t.Fatalf("expected >=2 subsystems, got %v", subs)
	}
	evo := getJSON("/api/repos/" + stats1.RepoID + "/evo")
	if evo["meta"] == nil {
		t.Fatalf("expected evo meta, got %v", evo)
	}
	perf := getJSON("/api/repos/" + stats1.RepoID + "/perf")
	if perf["records"] == nil {
		t.Fatalf("expected perf records slice, got %v", perf)
	}
}

func TestStaticAssetsNotShadowedBySPAFallback(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := httptest.NewServer(server.New(st, "test").Handler())
	defer srv.Close()

	// Missing asset must return 404 instead of text/html SPA fallback
	resp, err := http.Get(srv.URL + "/assets/does-not-exist.js")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing asset, got %d (content-type=%s)", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// If built assets exist in webdist, verify JS asset is served as JS (regression for Windows filepath.Clean UNC bug)
	entries, err := os.ReadDir("webdist/assets")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		r, err := http.Get(srv.URL + "/assets/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		ct := r.Header.Get("Content-Type")
		if r.StatusCode != http.StatusOK || !strings.Contains(ct, "javascript") {
			t.Fatalf("GET /assets/%s -> status=%d content-type=%q, want 200 javascript", e.Name(), r.StatusCode, ct)
		}
	}
}
