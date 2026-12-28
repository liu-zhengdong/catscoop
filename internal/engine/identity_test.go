package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeRemoteURL(t *testing.T) {
	t.Parallel()
	cases := [][2]string{
		{"git@github.com:zts212653/clowder-ai.git", "https://github.com/zts212653/clowder-ai"},
		{"https://github.com/liu-zhengdong/catscoop.git", "https://github.com/liu-zhengdong/catscoop"},
		{"https://token@gitlab.com/team/app.git/", "https://gitlab.com/team/app"},
		{"not-a-url", ""},
	}
	for _, tc := range cases {
		if got := NormalizeRemoteURL(tc[0]); got != tc[1] {
			t.Errorf("NormalizeRemoteURL(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestResolveRepoBrandAndIconSafety(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// Create auto-discoverable dark icon
	darkIcon := filepath.Join(dir, "web", "public", "icon-192-dark.png")
	if err := os.MkdirAll(filepath.Dir(darkIcon), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(darkIcon, []byte("fake-png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := ResolveRepoBrand(dir, nil)
	if b.IconPath != "web/public/icon-192-dark.png" {
		t.Fatalf("expected auto-discovered dark icon, got %+v", b)
	}

	// Path traversal in brand.icon must be rejected and fall back cleanly
	spec := &RepoSpec{Brand: &BrandSpec{
		Title:   "My Project",
		Icon:    "../../etc/passwd.png",
		RepoURL: "git@github.com:org/demo.git",
	}}
	b2 := ResolveRepoBrand(dir, spec)
	if b2.Title != "My Project" || b2.RepoURL != "https://github.com/org/demo" || b2.IconPath != "web/public/icon-192-dark.png" {
		t.Fatalf("unexpected brand with traversal guard: %+v", b2)
	}

	// Explicit https URL icon is accepted directly
	spec.Brand.Icon = "https://example.com/logo.png"
	b3 := ResolveRepoBrand(dir, spec)
	if b3.IconPath != "https://example.com/logo.png" {
		t.Fatalf("expected remote icon URL, got %q", b3.IconPath)
	}
	if abs, _ := ResolveRepoIconFile(dir, b3.IconPath); abs != "" {
		t.Fatalf("remote icon URL should not resolve to local file: %q", abs)
	}
}

func TestEnrichAuthorAvatars(t *testing.T) {
	t.Setenv("CATSCOOP_NO_NETWORK", "1")
	authors := []AuthorSummary{
		{ID: "51485001+liu-zhengdong@users.noreply.github.com", Name: "liuzhengdong", Email: "51485001+liu-zhengdong@users.noreply.github.com"},
		{ID: "octocat@users.noreply.github.com", Name: "Octocat", Email: "octocat@users.noreply.github.com"},
		{ID: "alice@company.io", Name: "Alice", Email: "alice@company.io"},
		{ID: "custom@demo.dev", Name: "Custom", Email: "custom@demo.dev"},
		{ID: "cached@demo.dev", Name: "Cached", Email: "cached@demo.dev"},
		{ID: "41898282+github-actions[bot]@users.noreply.github.com", Name: "github-actions[bot]", Email: "41898282+github-actions[bot]@users.noreply.github.com"},
	}
	prev := []AuthorSummary{
		{ID: "cached@demo.dev", Handle: "@cached-user", Avatar: "https://avatars.githubusercontent.com/u/999?s=80"},
	}
	spec := &RepoSpec{
		Authors: map[string]AuthorOverride{
			"custom@demo.dev": {Name: "政东", Handle: "@custom", Avatar: "https://cdn.example.com/u.png"},
		},
	}

	EnrichAuthorAvatars("https://github.com/org/repo", authors, nil, prev, spec)

	if authors[0].Handle != "@liu-zhengdong" || !strings.Contains(authors[0].Avatar, "/u/51485001") {
		t.Fatalf("noreply id author mismatch: %+v", authors[0])
	}
	if authors[1].Handle != "@octocat" || !strings.Contains(authors[1].Avatar, "github.com/octocat.png") {
		t.Fatalf("noreply user author mismatch: %+v", authors[1])
	}
	if !strings.HasPrefix(authors[2].Avatar, "https://www.gravatar.com/avatar/") || !strings.HasSuffix(authors[2].Avatar, "?s=80&d=404") {
		t.Fatalf("gravatar fallback mismatch: %+v", authors[2])
	}
	if authors[3].Name != "政东" || authors[3].Handle != "@custom" || authors[3].Avatar != "https://cdn.example.com/u.png" {
		t.Fatalf("override mismatch: %+v", authors[3])
	}
	if authors[4].Handle != "@cached-user" || !strings.Contains(authors[4].Avatar, "/u/999") {
		t.Fatalf("cached author reuse mismatch: %+v", authors[4])
	}
	if authors[5].Handle != "@github-actions" || !strings.Contains(authors[5].Avatar, "/in/15368") {
		t.Fatalf("github-actions bot mismatch: %+v", authors[5])
	}

	// Verify OverlayAuthorDefaults works over cached snapshot JSON
	raw, _ := json.Marshal([]AuthorSummary{{ID: "51485001+liu-zhengdong@users.noreply.github.com", Name: "liuzhengdong", Email: "51485001+liu-zhengdong@users.noreply.github.com"}})
	out := OverlayAuthorDefaults(raw, nil)
	var decoded []AuthorSummary
	if err := json.Unmarshal(out, &decoded); err != nil || len(decoded) != 1 || decoded[0].Avatar == "" {
		t.Fatalf("OverlayAuthorDefaults failed: %s (%v)", string(out), err)
	}
}
