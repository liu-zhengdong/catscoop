package engine

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/store"
)

var (
	ghNoReplyIDRe   = regexp.MustCompile(`^(\d+)\+([^@]+)@users\.noreply\.github\.com$`)
	ghNoReplyUserRe = regexp.MustCompile(`^([^+@]+)@users\.noreply\.github\.com$`)
	sshRemoteRe     = regexp.MustCompile(`^git@([^:]+):(.+?)(?:\.git)?$`)
	httpsRemoteRe   = regexp.MustCompile(`^https?://(?:[^@]+@)?([^/]+/.+?)(?:\.git)?/?$`)

	validIconExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".svg": true, ".ico": true,
	}

	autoIconCandidates = []string{
		"web/public/icon-192-dark.png",
		"web/public/icon-512-dark.png",
		"public/icon-192-dark.png",
		"assets/icon-dark.png",
		"web/public/icon-192.png",
		"web/public/apple-touch-icon.png",
		"public/icon-192.png",
		"public/apple-touch-icon.png",
		"public/logo.png",
		"assets/icon.png",
		"assets/logo.png",
		"docs/icon.png",
		"icon.png",
		"logo.png",
		"web/public/favicon.svg",
		"public/favicon.svg",
	}
)

// RepoBrand holds resolved project display metadata (title, icon path/URL, remote URL).
type RepoBrand struct {
	Title    string
	IconPath string // repo-relative path or https:// URL
	RepoURL  string // normalized https://host/owner/repo
}

// NormalizeRemoteURL turns common Git SSH/HTTPS remote URLs into clean browser HTTPS URLs.
func NormalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := sshRemoteRe.FindStringSubmatch(s); len(m) == 3 {
		return "https://" + m[1] + "/" + strings.TrimSuffix(m[2], "/")
	}
	if m := httpsRemoteRe.FindStringSubmatch(s); len(m) == 2 {
		return "https://" + strings.TrimSuffix(m[1], "/")
	}
	return ""
}

// ResolveRepoBrand resolves optional .catscoop.json brand overrides and auto-discovers
// project icon files and Git remote URLs when omitted.
func ResolveRepoBrand(rootDir string, spec *RepoSpec) RepoBrand {
	var out RepoBrand
	if spec != nil && spec.Brand != nil {
		out.Title = strings.TrimSpace(spec.Brand.Title)
		out.RepoURL = NormalizeRemoteURL(spec.Brand.RepoURL)
		if ic := strings.TrimSpace(spec.Brand.Icon); ic != "" {
			if resolved := validateIconRef(rootDir, ic); resolved != "" {
				out.IconPath = resolved
			}
		}
	}
	if out.RepoURL == "" {
		if raw, err := runGit(rootDir, "remote", "get-url", "origin"); err == nil {
			out.RepoURL = NormalizeRemoteURL(string(raw))
		}
	}
	if out.IconPath == "" {
		out.IconPath = discoverProjectIcon(rootDir)
	}
	return out
}

func validateIconRef(rootDir, ref string) string {
	low := strings.ToLower(ref)
	if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://") {
		return ref
	}
	clean := filepath.Clean(filepath.FromSlash(ref))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return ""
	}
	if !validIconExts[strings.ToLower(filepath.Ext(clean))] {
		return ""
	}
	full := filepath.Join(rootDir, clean)
	info, err := os.Stat(full)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 5*1024*1024 {
		return ""
	}
	return filepath.ToSlash(clean)
}

func discoverProjectIcon(rootDir string) string {
	for _, rel := range autoIconCandidates {
		if valid := validateIconRef(rootDir, rel); valid != "" {
			return valid
		}
	}
	// Check one-level desktop asset directories such as cmd/<app>/assets/icon*.png.
	for _, pat := range []string{"cmd/*/assets/icon-dark.png", "cmd/*/assets/icon.png"} {
		matches, _ := filepath.Glob(filepath.Join(rootDir, filepath.FromSlash(pat)))
		for _, m := range matches {
			if rel, err := filepath.Rel(rootDir, m); err == nil {
				if valid := validateIconRef(rootDir, filepath.ToSlash(rel)); valid != "" {
					return valid
				}
			}
		}
	}
	return ""
}

// EnrichAuthorAvatars resolves real committer avatars & handles via:
// 1) .catscoop.json authors overrides,
// 2) cached previous snapshot metadata,
// 3) zero-request GitHub noreply email decoding,
// 4) single-batch GitHub commits lookup (GITHUB_TOKEN or `gh api`),
// 5) silent Gravatar d=404 fallback for standard emails.
func EnrichAuthorAvatars(
	repoURL string,
	authors []AuthorSummary,
	commits []store.CommitRow,
	prevAuthors []AuthorSummary,
	spec *RepoSpec,
) {
	if len(authors) == 0 {
		return
	}
	prevByID := make(map[string]AuthorSummary, len(prevAuthors))
	for _, pa := range prevAuthors {
		if pa.Avatar != "" || pa.Handle != "" {
			prevByID[strings.ToLower(pa.ID)] = pa
		}
	}

	var unresolved []int
	for i := range authors {
		a := &authors[i]
		if applyAuthorOverride(a, spec) {
			continue
		}
		if prev, ok := prevByID[strings.ToLower(a.ID)]; ok && prev.Avatar != "" {
			a.Avatar = prev.Avatar
			if a.Handle == "" {
				a.Handle = prev.Handle
			}
			continue
		}
		if decodeZeroReqAvatar(a) {
			continue
		}
		unresolved = append(unresolved, i)
	}

	if len(unresolved) > 0 && os.Getenv("CATSCOOP_NO_NETWORK") == "" {
		if slug := extractGitHubSlug(repoURL); slug != "" {
			resolveGitHubCommitAvatars(slug, authors, unresolved, commits)
		}
	}

	for i := range authors {
		if authors[i].Avatar == "" {
			authors[i].Avatar = gravatarFallbackURL(authors[i].Email)
		}
	}
}

func applyAuthorOverride(a *AuthorSummary, spec *RepoSpec) bool {
	if spec == nil || len(spec.Authors) == 0 {
		return false
	}
	keys := []string{a.ID, a.Email, a.Name, strings.ToLower(a.Email), strings.ToLower(a.Name)}
	for _, k := range keys {
		if k == "" {
			continue
		}
		ov, ok := spec.Authors[k]
		if !ok {
			continue
		}
		if ov.Name != "" {
			a.Name = ov.Name
		}
		if ov.Handle != "" {
			a.Handle = ov.Handle
		}
		if ov.Avatar != "" {
			a.Avatar = ov.Avatar
		}
		return a.Avatar != ""
	}
	return false
}

func decodeZeroReqAvatar(a *AuthorSummary) bool {
	em := strings.ToLower(strings.TrimSpace(a.Email))
	if em == "" {
		return false
	}
	if strings.Contains(em, "github-actions[bot]") {
		a.Handle = "@github-actions"
		a.Avatar = "https://avatars.githubusercontent.com/in/15368?s=80"
		return true
	}
	if m := ghNoReplyIDRe.FindStringSubmatch(em); len(m) == 3 {
		a.Handle = "@" + m[2]
		a.Avatar = fmt.Sprintf("https://avatars.githubusercontent.com/u/%s?s=80&v=4", m[1])
		return true
	}
	if m := ghNoReplyUserRe.FindStringSubmatch(em); len(m) == 2 {
		a.Handle = "@" + m[1]
		a.Avatar = fmt.Sprintf("https://github.com/%s.png?size=80", m[1])
		return true
	}
	return false
}

func extractGitHubSlug(repoURL string) string {
	m := ghRepoSlugRe.FindStringSubmatch(strings.TrimSpace(repoURL))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

type ghCommitAPIItem struct {
	Commit struct {
		Author struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"author"`
	} `json:"commit"`
	Author *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"author"`
	Committer *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"committer"`
}

func resolveGitHubCommitAvatars(slug string, authors []AuthorSummary, unresolved []int, commits []store.CommitRow) {
	raw, err := fetchGitHubJSON(fmt.Sprintf("repos/%s/commits?per_page=100", slug))
	byEmail := map[string]struct{ login, avatar string }{}
	if err == nil {
		var items []ghCommitAPIItem
		if json.Unmarshal(raw, &items) == nil {
			for _, it := range items {
				em := strings.ToLower(strings.TrimSpace(it.Commit.Author.Email))
				if em == "" || it.Author == nil || it.Author.AvatarURL == "" {
					continue
				}
				if _, exists := byEmail[em]; !exists {
					byEmail[em] = struct{ login, avatar string }{
						login:  it.Author.Login,
						avatar: withAvatarSize(it.Author.AvatarURL),
					}
				}
			}
		}
	}

	latestSHA := map[string]string{}
	for _, c := range commits {
		latestSHA[c.AuthorID] = c.SHA
	}

	singleLookups := 0
	for _, idx := range unresolved {
		a := &authors[idx]
		if hit, ok := byEmail[strings.ToLower(a.Email)]; ok {
			a.Avatar = hit.avatar
			if hit.login != "" {
				a.Handle = "@" + hit.login
			}
			continue
		}
		sha := latestSHA[a.ID]
		if sha == "" || singleLookups >= 5 {
			continue
		}
		singleLookups++
		oneRaw, err := fetchGitHubJSON(fmt.Sprintf("repos/%s/commits/%s", slug, sha))
		if err != nil {
			continue
		}
		var one ghCommitAPIItem
		if json.Unmarshal(oneRaw, &one) == nil && one.Author != nil && one.Author.AvatarURL != "" {
			a.Avatar = withAvatarSize(one.Author.AvatarURL)
			if one.Author.Login != "" {
				a.Handle = "@" + one.Author.Login
			}
		}
	}
}

func withAvatarSize(u string) string {
	if strings.Contains(u, "?") {
		return u + "&s=80"
	}
	return u + "?s=80"
}

func fetchGitHubJSON(endpoint string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}
	if token != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/"+endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "catscoop")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("github api %s: status %d", endpoint, resp.StatusCode)
		}
		var raw json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
			return nil, err
		}
		return raw, nil
	}

	if _, err := exec.LookPath("gh"); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "gh", "api", endpoint)
	return cmd.Output()
}

func gravatarFallbackURL(email string) string {
	e := strings.ToLower(strings.TrimSpace(email))
	if e == "" || !strings.Contains(e, "@") || strings.Contains(e, "noreply") ||
		strings.HasSuffix(e, "@example.com") || strings.HasSuffix(e, "@localhost") {
		return ""
	}
	sum := md5.Sum([]byte(e))
	return "https://www.gravatar.com/avatar/" + hex.EncodeToString(sum[:]) + "?s=80&d=404"
}

// resolveScanIdentity computes repo brand metadata and enriches author avatars
// while reusing cached author metadata from previous snapshots when available.
func resolveScanIdentity(
	st *store.Store,
	repoID, absPath string,
	spec *RepoSpec,
	authors []AuthorSummary,
	commits []store.CommitRow,
) RepoBrand {
	brand := ResolveRepoBrand(absPath, spec)
	var prevAuthors []AuthorSummary
	if st != nil {
		if prevSnap, err := st.GetSnapshot(repoID); err == nil && prevSnap != nil && len(prevSnap.Authors) > 0 {
			_ = json.Unmarshal(prevSnap.Authors, &prevAuthors)
		}
	}
	EnrichAuthorAvatars(brand.RepoURL, authors, commits, prevAuthors, spec)
	return brand
}

// ResolveRepoIconFile returns the absolute filesystem path and lowercase extension
// for a repo's local icon file, or ("", "") when using a remote URL or default CatScoop icon.
func ResolveRepoIconFile(repoPath, iconPath string) (string, string) {
	ref := strings.TrimSpace(iconPath)
	if ref == "" || strings.HasPrefix(strings.ToLower(ref), "http://") || strings.HasPrefix(strings.ToLower(ref), "https://") {
		return "", ""
	}
	valid := validateIconRef(repoPath, ref)
	if valid == "" {
		return "", ""
	}
	return filepath.Join(repoPath, filepath.FromSlash(valid)), strings.ToLower(filepath.Ext(valid))
}

// OverlayAuthorDefaults applies zero-network avatar & handle enrichment (.catscoop.json overrides,
// GitHub noreply decoding, Gravatar d=404 fallback) onto cached snapshot authors JSON.
func OverlayAuthorDefaults(raw json.RawMessage, spec *RepoSpec) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var list []AuthorSummary
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		return raw
	}
	changed := false
	for i := range list {
		before := list[i]
		if !applyAuthorOverride(&list[i], spec) && list[i].Avatar == "" {
			if !decodeZeroReqAvatar(&list[i]) {
				list[i].Avatar = gravatarFallbackURL(list[i].Email)
			}
		}
		if list[i] != before {
			changed = true
		}
	}
	if !changed {
		return raw
	}
	if out, err := json.Marshal(list); err == nil {
		return out
	}
	return raw
}

