package engine

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

const ProveClassifierVersion = "v1-title-strict"

// CommitClass classifies a commit subject along one shared upstream rule set
// used by both history replay and `catscoop prove`.
type CommitClass struct {
	Role    string // fix | refactor | other
	IsFix   bool
	FixKind string // conventional | bracket | scoped | cjk | revert | deps | ""
}

var (
	proveNonFixPrefixRe = regexp.MustCompile(`(?i)^(?:feat|perf|docs?|tests?|ci|build|chore|style|refactor|release|merge\s+branch|\[(?:test|perf|docs?|ci|misc|chore)\])(?:\(|:|!|\s|$)`)
	proveRefactorRe     = regexp.MustCompile(`(?i)^(?:refactor|style|chore\(health\))(?:\(|:|!|\s|$)`)
	proveDepsFixRe      = regexp.MustCompile(`(?i)^fix\(deps?(?:[-/][^)]*)?\)(?:!|:)`)
	proveConvFixRe      = regexp.MustCompile(`(?i)^(?:fix|bugfix|hotfix)(?:\(|:|!|\s|$)`)
	proveBracketFixRe   = regexp.MustCompile(`(?i)^\[(?:bugfix|fix|hotfix)\]`)
	proveScopedFixRe    = regexp.MustCompile(`(?i)^[a-z0-9_./-]+\s*:\s*(?:fix|fixes|bugfix|hotfix)\b`)
	proveRevertRe       = regexp.MustCompile(`(?i)^revert(?:\(|:|!|\s|$)`)
	proveHunkHeaderRe   = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
)

// ClassifyCommitSubject returns the canonical role and fix sub-kind from a commit subject.
func ClassifyCommitSubject(subject string) CommitClass {
	s := strings.TrimSpace(subject)
	if proveRefactorRe.MatchString(s) {
		return CommitClass{Role: "refactor"}
	}
	if proveRevertRe.MatchString(s) {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "revert"}
	}
	if proveDepsFixRe.MatchString(s) {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "deps"}
	}
	if proveNonFixPrefixRe.MatchString(s) {
		return CommitClass{Role: "other"}
	}
	if proveConvFixRe.MatchString(s) {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "conventional"}
	}
	if proveBracketFixRe.MatchString(s) {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "bracket"}
	}
	if proveScopedFixRe.MatchString(s) {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "scoped"}
	}
	if strings.Contains(s, "修复") {
		return CommitClass{Role: "fix", IsFix: true, FixKind: "cjk"}
	}
	return CommitClass{Role: "other"}
}

// buildFirstParentMap maps every first-parent commit SHA and all branch commits merged
// by merge commits onto their landing first-parent index.
func buildFirstParentMap(repoDir string, events []gitCommitEvent) map[string]int {
	shaToFP := make(map[string]int, len(events)*2)
	for i, ev := range events {
		shaToFP[ev.SHA] = i
		if len(ev.Parents) > 1 {
			out, err := runGit(repoDir, "rev-list", ev.Parents[0]+".."+ev.SHA)
			if err != nil {
				continue
			}
			for _, ln := range strings.Split(string(out), "\n") {
				msha := strings.TrimSpace(ln)
				if msha != "" {
					if _, exists := shaToFP[msha]; !exists {
						shaToFP[msha] = i
					}
				}
			}
		}
	}
	return shaToFP
}

func isSZZNoiseLine(line string) bool {
	s := strings.TrimSpace(line)
	if s == "" {
		return true
	}
	for _, p := range []string{"//", "/*", "*", "*/", "#", "--"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	switch s {
	case "{", "}", "});", ");", "],", "]", "(", ")", "else {", "} else {":
		return true
	}
	return false
}

type szzDeletedLine struct {
	line int
	text string
}

type szzFileDiff struct {
	deleted  []szzDeletedLine
	delCount map[string]int
	addCount map[string]int
}

type lineRange struct {
	start int
	end   int
}

type szzFixResult struct {
	linkedIntros       map[int]bool
	addOnly            bool
	skippedLarge       bool
	truncatedFiles     int
	sameFileMoveFilter int
}

const (
	proveMaxFilesPerFix  = 25
	proveMaxHunksPerFile = 20
)

func parseFirstParentBizDiff(diffText string, spec *RepoSpec) map[string]*szzFileDiff {
	byFile := map[string]*szzFileDiff{}
	var oldPath string
	var curFD *szzFileDiff
	curOldLine := 0
	inHunk := false

	for _, raw := range strings.Split(diffText, "\n") {
		switch {
		case strings.HasPrefix(raw, "diff --git "):
			oldPath = ""
			curFD = nil
			inHunk = false
		case strings.HasPrefix(raw, "--- "):
			p := strings.TrimSpace(raw[4:])
			if strings.HasPrefix(p, "a/") {
				oldPath = strings.TrimPrefix(p, "a/")
			} else if p != "/dev/null" {
				oldPath = p
			}
			curFD = nil
			if oldPath != "" && spec.includesSource(oldPath) && !registry.IsTestFile(oldPath) {
				curFD = byFile[oldPath]
				if curFD == nil {
					curFD = &szzFileDiff{delCount: map[string]int{}, addCount: map[string]int{}}
					byFile[oldPath] = curFD
				}
			}
		case strings.HasPrefix(raw, "@@ "):
			m := proveHunkHeaderRe.FindStringSubmatch(raw)
			if len(m) >= 2 {
				curOldLine, _ = strconv.Atoi(m[1])
				inHunk = curFD != nil
			} else {
				inHunk = false
			}
		case inHunk && strings.HasPrefix(raw, "-") && !strings.HasPrefix(raw, "---"):
			txt := strings.TrimSpace(raw[1:])
			if !isSZZNoiseLine(txt) {
				curFD.deleted = append(curFD.deleted, szzDeletedLine{line: curOldLine, text: txt})
				curFD.delCount[txt]++
			}
			curOldLine++
		case inHunk && strings.HasPrefix(raw, "+") && !strings.HasPrefix(raw, "+++"):
			txt := strings.TrimSpace(raw[1:])
			if !isSZZNoiseLine(txt) {
				curFD.addCount[txt]++
			}
		case inHunk && strings.HasPrefix(raw, " "):
			curOldLine++
		}
	}
	return byFile
}

func buildBlameRanges(fd *szzFileDiff) ([]lineRange, int) {
	lines := make([]int, 0, len(fd.deleted))
	moveFiltered := 0
	for _, dl := range fd.deleted {
		// Exclude lines re-added verbatim in the same file (e.g., method extraction / reorder).
		if fd.addCount[dl.text] >= fd.delCount[dl.text] {
			moveFiltered++
			continue
		}
		lines = append(lines, dl.line)
	}
	if len(lines) == 0 {
		return nil, moveFiltered
	}
	sort.Ints(lines)
	ranges := make([]lineRange, 0, len(lines))
	s, e := lines[0], lines[0]
	for _, ln := range lines[1:] {
		if ln <= e+1 {
			if ln > e {
				e = ln
			}
			continue
		}
		ranges = append(ranges, lineRange{start: s, end: e})
		s, e = ln, ln
	}
	ranges = append(ranges, lineRange{start: s, end: e})
	return ranges, moveFiltered
}

func traceFixCommitSZZ(repoDir string, fixIdx int, events []gitCommitEvent, spec *RepoSpec, shaToFP map[string]int, horizon int) szzFixResult {
	res := szzFixResult{linkedIntros: map[int]bool{}}
	ev := events[fixIdx]
	if fixIdx <= 1 || len(ev.Parents) == 0 {
		return res
	}
	p1 := ev.Parents[0]
	diffBytes, err := runGit(repoDir, "diff", "-M", "-U0", "--no-color", p1, ev.SHA)
	if err != nil {
		return res
	}
	byFile := parseFirstParentBizDiff(string(diffBytes), spec)
	activeFiles := make([]string, 0, len(byFile))
	for p, fd := range byFile {
		if len(fd.deleted) > 0 {
			activeFiles = append(activeFiles, p)
		}
	}
	if len(activeFiles) == 0 {
		res.addOnly = true
		return res
	}
	if len(activeFiles) > proveMaxFilesPerFix {
		res.skippedLarge = true
		return res
	}
	sort.Strings(activeFiles)

	// Bound git blame strictly to the observation horizon to avoid walking full repo history.
	boundIdx := max(0, fixIdx-horizon-1)
	revSpec := p1
	if boundSHA := events[boundIdx].SHA; boundSHA != "" && boundSHA != p1 {
		revSpec = boundSHA + ".." + p1
	}

	for _, p := range activeFiles {
		ranges, filtered := buildBlameRanges(byFile[p])
		res.sameFileMoveFilter += filtered
		if len(ranges) == 0 {
			continue
		}
		if len(ranges) > proveMaxHunksPerFile {
			ranges = ranges[:proveMaxHunksPerFile]
			res.truncatedFiles++
		}
		args := make([]string, 0, 6+len(ranges)*2)
		args = append(args, "blame", "--line-porcelain", "-w", "-C")
		for _, r := range ranges {
			args = append(args, "-L", strconv.Itoa(r.start)+","+strconv.Itoa(r.end))
		}
		args = append(args, revSpec, "--", p)
		bout, err := runGit(repoDir, args...)
		if err != nil {
			continue
		}
		collectBlameIntros(string(bout), fixIdx, horizon, shaToFP, res.linkedIntros)
	}
	return res
}

func collectBlameIntros(blameText string, fixIdx, horizon int, shaToFP map[string]int, out map[int]bool) {
	var curSHA string
	isBoundary := false
	flush := func() {
		if curSHA == "" || isBoundary {
			curSHA = ""
			isBoundary = false
			return
		}
		introIdx, ok := shaToFP[curSHA]
		// Strictly exclude boundary commit (introIdx == 0) and out-of-window commits.
		if ok && introIdx > 0 && introIdx < fixIdx && fixIdx-introIdx <= horizon {
			out[introIdx] = true
		}
		curSHA = ""
		isBoundary = false
	}
	for _, ln := range strings.Split(blameText, "\n") {
		if len(ln) >= 44 && ln[40] == ' ' && isHexSHA40(ln[:40]) {
			flush()
			curSHA = ln[:40]
			continue
		}
		if ln == "boundary" {
			isBoundary = true
		}
	}
	flush()
}

func isHexSHA40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < 40; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// resolveFixModules resolves canonical FileIR.Module for every business file touched by
// each candidate fix commit, reusing optional SQLite blob_ir cache and falling back to
// git cat-file + registry.Analyze for cache misses.
func resolveFixModules(
	repoDir string,
	events []gitCommitEvent,
	fixIndices []int,
	spec *RepoSpec,
	st *store.Store,
) (map[int][]string, map[int]bool) {
	type fileRef struct {
		blobSHA string
		relPath string
	}
	perFixRefs := make(map[int][]fileRef, len(fixIndices))
	allKeysMap := map[store.BlobCacheKey]bool{}

	for _, idx := range fixIndices {
		ev := events[idx]
		seenPath := map[string]bool{}
		for _, ch := range ev.RawChanges {
			rel := ch.NewPath
			sha := ch.NewSHA
			if ch.Status == "D" || rel == "" {
				rel = ch.OldPath
				sha = ch.OldSHA
			}
			rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
			if !spec.includesSource(rel) || registry.IsTestFile(rel) || seenPath[rel] {
				continue
			}
			seenPath[rel] = true
			perFixRefs[idx] = append(perFixRefs[idx], fileRef{blobSHA: sha, relPath: rel})
			if sha != "" {
				allKeysMap[store.BlobCacheKey{BlobSHA: sha, RelPath: rel}] = true
			}
		}
	}

	keys := make([]store.BlobCacheKey, 0, len(allKeysMap))
	for k := range allKeysMap {
		keys = append(keys, k)
	}
	cached := map[store.BlobCacheKey]*lang.FileIR{}
	if st != nil && len(keys) > 0 {
		if m, err := st.GetCachedBlobIRs(keys); err == nil {
			cached = m
		}
	}

	var missSHAs []string
	var missKeys []store.BlobCacheKey
	for _, k := range keys {
		if _, ok := cached[k]; !ok {
			missSHAs = append(missSHAs, k.BlobSHA)
			missKeys = append(missKeys, k)
		}
	}
	if len(missSHAs) > 0 {
		if blobs, err := batchReadBlobs(repoDir, missSHAs); err == nil {
			for _, k := range missKeys {
				src, ok := blobs[k.BlobSHA]
				if !ok {
					continue
				}
				if ir, parsed := registry.Analyze(k.RelPath, src); parsed {
					cp := ir
					cached[k] = &cp
				}
			}
		}
	}

	fixModules := make(map[int][]string, len(fixIndices))
	fixComplete := make(map[int]bool, len(fixIndices))
	for _, idx := range fixIndices {
		refs := perFixRefs[idx]
		if len(refs) == 0 {
			continue
		}
		mods := map[string]bool{}
		complete := true
		for _, ref := range refs {
			ir := cached[store.BlobCacheKey{BlobSHA: ref.blobSHA, RelPath: ref.relPath}]
			if ir == nil || strings.TrimSpace(ir.Module) == "" {
				complete = false
				continue
			}
			mods[ir.Module] = true
		}
		list := make([]string, 0, len(mods))
		for m := range mods {
			list = append(list, m)
		}
		sort.Strings(list)
		fixModules[idx] = list
		fixComplete[idx] = complete
	}
	return fixModules, fixComplete
}
