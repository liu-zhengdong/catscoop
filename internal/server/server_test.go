package server_test

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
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
	// Verify icon endpoint serves project icon cleanly when present
	iconDir := filepath.Join(repoDir, "assets")
	if err := os.MkdirAll(iconDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(iconDir, "icon.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reposAfter := getJSON("/api/repos")
	firstRepo := reposAfter["repos"].([]any)[0].(map[string]any)
	iconURL, _ := firstRepo["iconUrl"].(string)
	if !strings.HasPrefix(iconURL, "/api/repos/"+stats1.RepoID+"/icon") {
		t.Fatalf("expected auto-discovered iconUrl, got %q", iconURL)
	}
	icResp, err := http.Get(srv.URL + iconURL)
	if err != nil {
		t.Fatal(err)
	}
	icResp.Body.Close()
	if icResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s -> %d", iconURL, icResp.StatusCode)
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

func TestCustomSpecMetricsAndDeclarativeViewsAPI(t *testing.T) {
	t.Parallel()
	repoDir := initTempGitRepo(t)
	specJSON := `{
  "version": 1,
  "metrics": [
    {"key": "branchPerK", "name": "千行分支", "unit": "/kLOC", "direction": "lower", "expr": "branches / max(bizLoc / 1000, 0.01)"},
    {"key":"growth","expr":"delta(bizLoc,1)"},
    {"key": "apkMB", "name": "安装包体积", "unit": "MB", "direction": "lower"}
  ],
  "views": [
    {
      "id": "custom-release",
      "title": "发版体检",
      "blocks": [
        {"type": "kpi_strip", "metrics": ["branchPerK", "apkMB"]},
        {"type": "findings", "rulePrefix": "go/"}
      ]
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(repoDir, engine.DefaultSpecFile), []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	stats, err := engine.ScanRepoHistory(st, repoDir, engine.ScanOptions{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(server.New(st, "test").Handler())
	defer srv.Close()

	// Push external custom metric onto HEAD
	postResp, err := http.Post(
		srv.URL+"/api/repos/"+stats.RepoID+"/metrics",
		"application/json",
		strings.NewReader(`{"metrics":{"apkMB":18.4,"growth":999}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /metrics -> %d", postResp.StatusCode)
	}

	resp, err := http.Get(srv.URL + "/api/repos/" + stats.RepoID + "/overview?range=60")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ov struct {
		Commits []store.CommitRow      `json:"commits"`
		Spec    engine.RepoSpecSummary `json:"spec"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if !ov.Spec.HasFile || len(ov.Spec.Views) != 1 || ov.Spec.Views[0].ID != "custom-release" {
		t.Fatalf("expected declarative view in overview spec, got %+v", ov.Spec)
	}
	latestCustom := ov.Commits[len(ov.Commits)-1].Metrics.Custom
	one, err := http.Get(srv.URL + "/api/repos/" + stats.RepoID + "/overview?range=1")
	if err != nil {
		t.Fatal(err)
	}
	defer one.Body.Close()
	var page struct {
		Commits []store.CommitRow `json:"commits"`
	}
	want := float64(ov.Commits[1].Metrics.BizLOC - ov.Commits[0].Metrics.BizLOC)
	if err := json.NewDecoder(one.Body).Decode(&page); err != nil || len(page.Commits) != 1 || page.Commits[0].Metrics.Custom["growth"] != want || latestCustom["growth"] != want {
		t.Fatalf("window should be %v on both pages: %+v %+v %v", want, latestCustom, page, err)
	}
	if latestCustom["apkMB"] != 18.4 {
		t.Fatalf("expected pushed apkMB=18.4 on HEAD, got %+v", latestCustom)
	}
	if _, ok := latestCustom["branchPerK"]; !ok {
		t.Fatalf("expected formula metric branchPerK backfilled, got %+v", latestCustom)
	}

	// Verify rulePrefix & pathPrefix filtering on /hotspots
	hResp, err := http.Get(srv.URL + "/api/repos/" + stats.RepoID + "/hotspots?tab=findings&rulePrefix=go/&pathPrefix=internal/app")
	if err != nil {
		t.Fatal(err)
	}
	defer hResp.Body.Close()
	var hBody map[string]any
	if err := json.NewDecoder(hResp.Body).Decode(&hBody); err != nil {
		t.Fatal(err)
	}
	if int(hBody["total"].(float64)) != 1 {
		t.Fatalf("expected 1 filtered finding, got %+v", hBody)
	}
}

func TestIngestPushAndBearerAuth(t *testing.T) {
	t.Parallel()
	repoDir := initTempGitRepo(t)
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	stats, err := engine.ScanRepoHistory(st, repoDir, engine.ScanOptions{Name: "my-service", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(server.New(st, "test").WithAuthToken("secret-ci-token").Handler())
	defer srv.Close()

	// Unauthenticated POST /api/ingest must fail with 401
	unauth, err := http.Post(srv.URL+"/api/ingest", "application/json", strings.NewReader(`{"repo":"my-service","sha":"abc","metrics":{"k":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauth.StatusCode)
	}

	// Authenticated PushCheckReport by repo name succeeds and overlays metrics + CI onto /overview
	scan, err := engine.ScanWorkspace(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	scan.CustomMetrics = map[string]float64{"bundleKB": 288.5}
	rep := engine.BuildCheckReport(scan, engine.GateResult{Passed: true}, "ci", "", nil)
	if err := engine.PushCheckReport(srv.URL, "secret-ci-token", "my-service", rep, 42.5); err != nil {
		t.Fatalf("PushCheckReport failed: %v", err)
	}

	resp, err := http.Get(srv.URL + "/api/repos/" + stats.RepoID + "/overview?range=20")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ov struct {
		Commits    []store.CommitRow `json:"commits"`
		CIMeasured int               `json:"ciMeasured"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	latest := ov.Commits[len(ov.Commits)-1].Metrics
	if latest.Custom["bundleKB"] != 288.5 || ov.CIMeasured != 1 || latest.CISec == nil || *latest.CISec != 42.5 {
		t.Fatalf("expected pushed metric & CI overlay, got custom=%+v ciMeasured=%d ciSec=%v", latest.Custom, ov.CIMeasured, latest.CISec)
	}
}

func TestExportStaticSiteSlicedOutput(t *testing.T) {
	t.Parallel()
	// Skip only when running in pure-CLI checkout without built webdist/index.html
	if _, err := os.Stat("webdist/index.html"); err != nil {
		t.Skip("webdist/index.html not built")
	}
	repoDir := initTempGitRepo(t)
	if err := os.MkdirAll(filepath.Join(repoDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "assets", "icon.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, engine.DefaultSpecFile), []byte(`{"version":1,"brand":{"title":"自定义看板","icon":"assets/icon.png"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	stats, err := engine.ScanRepoHistory(st, repoDir, engine.ScanOptions{Name: "demo-repo", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "health")
	exp, err := server.ExportStaticSite(st, outDir, "test", []string{stats.RepoID})
	if err != nil {
		t.Fatalf("ExportStaticSite failed: %v", err)
	}
	if len(exp.Repos) != 1 || exp.Repos[0].CommitCount != 2 {
		t.Fatalf("unexpected export stats: %+v", exp)
	}
	// Verify sliced JSON structure, static flag injection, single-repo brand favicon/title & path redaction
	idxBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	idxHTML := string(idxBytes)
	wantIconHref := `href="./data/` + stats.RepoID + `/icon.png"`
	if err != nil || !strings.Contains(idxHTML, "__CATSCOOP_STATIC__=true") ||
		!strings.Contains(idxHTML, "<title>自定义看板 · demo-repo</title>") ||
		!strings.Contains(idxHTML, wantIconHref) ||
		strings.Contains(idxHTML, `href="./favicon.ico"`) {
		t.Fatalf("index.html brand/static rewrite mismatch:\n%s", idxHTML)
	}
	reposBytes, err := os.ReadFile(filepath.Join(outDir, "data", "repos.json"))
	if err != nil || strings.Contains(string(reposBytes), repoDir) {
		t.Fatalf("repos.json should exist and redact local absolute path: %s", string(reposBytes))
	}
	for _, rel := range []string{
		"data/meta.json",
		filepath.Join("data", stats.RepoID, "overview-180.json"),
		filepath.Join("data", stats.RepoID, "topology.json"),
		filepath.Join("data", stats.RepoID, "evo.json"),
		filepath.Join("data", stats.RepoID, "perf.json"),
		filepath.Join("data", stats.RepoID, "hotspots", "findings.json"),
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("missing exported slice %s: %v", rel, err)
		}
	}

	// Single-file offline HTML export (--out *.html) inlines assets and JSON bundle cleanly
	singleHTML := filepath.Join(t.TempDir(), "report.html")
	expSingle, err := server.ExportStaticSite(st, singleHTML, "test", []string{stats.RepoID})
	if err != nil {
		t.Fatalf("single-file export failed: %v", err)
	}
	rawSingle, err := os.ReadFile(singleHTML)
	if err != nil || expSingle.FilesCount != 1 {
		t.Fatalf("unexpected single-file export stats=%+v err=%v", expSingle, err)
	}
	sDoc := string(rawSingle)
	const marker = `window.__CATSCOOP_BUNDLE_GZ__="`
	idx := strings.Index(sDoc, marker)
	if idx < 0 || strings.Contains(sDoc, `src="./assets/`) {
		t.Fatalf("single-file HTML missing inlined gzip bundle/assets")
	}
	b64 := sDoc[idx+len(marker):]
	b64 = b64[:strings.IndexByte(b64, '"')]
	gzBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("invalid bundle base64: %v", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("invalid bundle gzip: %v", err)
	}
	plain, _ := io.ReadAll(zr)
	_ = zr.Close()
	if !strings.Contains(string(plain), `"./data/repos.json"`) {
		t.Fatalf("decompressed bundle missing ./data/repos.json")
	}
}
