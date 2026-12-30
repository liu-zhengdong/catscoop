package engine

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

func runGit(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

type treeEntry struct {
	BlobSHA string
	Path    string
}

// listTreeBlobs returns all blob entries at a commit via `git ls-tree -r -z`.
func listTreeBlobs(dir, rev string) ([]treeEntry, error) {
	out, err := runGit(dir, "ls-tree", "-r", "-z", rev)
	if err != nil {
		return nil, err
	}
	var entries []treeEntry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) < 3 || meta[1] != "blob" {
			continue
		}
		entries = append(entries, treeEntry{
			BlobSHA: meta[2],
			Path:    string(rec[tab+1:]),
		})
	}
	return entries, nil
}

// batchReadBlobs reads many git blob SHAs in a single `git cat-file --batch` call.
func batchReadBlobs(dir string, shas []string) (map[string][]byte, error) {
	res := make(map[string][]byte, len(shas))
	if len(shas) == 0 {
		return res, nil
	}
	seen := make(map[string]bool, len(shas))
	var uniq []string
	var inBuf bytes.Buffer
	for _, sha := range shas {
		if sha == "" || seen[sha] {
			continue
		}
		seen[sha] = true
		uniq = append(uniq, sha)
		inBuf.WriteString(sha)
		inBuf.WriteByte('\n')
	}
	if len(uniq) == 0 {
		return res, nil
	}

	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = dir
	cmd.Stdin = &inBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	br := bufio.NewReaderSize(stdout, 256*1024)
	for _, sha := range uniq {
		hdr, err := br.ReadString('\n')
		if err != nil {
			_ = cmd.Wait()
			return nil, fmt.Errorf("cat-file header for %s: %w", sha, err)
		}
		hdr = strings.TrimSuffix(hdr, "\n")
		parts := strings.Split(hdr, " ")
		if len(parts) >= 2 && parts[1] == "missing" {
			continue
		}
		if len(parts) < 3 {
			continue
		}
		size, err := strconv.Atoi(parts[2])
		if err != nil || size < 0 {
			continue
		}
		buf := make([]byte, size)
		if _, err := io.ReadFull(br, buf); err != nil {
			_ = cmd.Wait()
			return nil, fmt.Errorf("cat-file body for %s: %w", sha, err)
		}
		// trailing newline
		_, _ = br.ReadByte()
		res[sha] = buf
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git cat-file --batch: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return res, nil
}

type rawFileChange struct {
	Status  string // A, M, D, Rxxx, Cxxx
	OldPath string
	NewPath string
	OldSHA  string
	NewSHA  string
}

type numstatChange struct {
	OldPath string
	NewPath string
	Added   int
	Deleted int
}

type gitCommitEvent struct {
	SHA        string
	Parents    []string
	TS         int64
	AuthorName string
	AuthorMail string
	Subject    string
	Body       string
	RawChanges []rawFileChange
	Numstats   []numstatChange
}

// loadFirstParentHistory reads the last `limit` first-parent commits (oldest first)
// with both `--raw` (new blob SHAs) and `--numstat` (line churn).
func loadFirstParentHistory(dir string, limit int) ([]gitCommitEvent, string, error) {
	branchOut, err := runGit(dir, "rev-parse", "--abbrev-ref", "HEAD")
	branch := "main"
	if err == nil {
		if b := strings.TrimSpace(string(branchOut)); b != "" && b != "HEAD" {
			branch = b
		}
	}

	args := []string{
		"log", "--first-parent",
	}
	if limit > 0 {
		args = append(args, fmt.Sprintf("-%d", limit))
	}
	args = append(args,
		"--raw", "--numstat", "--no-abbrev", "-M", "-z",
		"--format=%x00%x01%H%x1f%P%x1f%ct%x1f%an%x1f%ae%x1f%s%x1f%b",
	)
	raw, err := runGit(dir, args...)
	if err != nil {
		return nil, branch, err
	}

	chunks := bytes.Split(raw, []byte{0, 1})
	if len(chunks) <= 1 {
		return nil, branch, nil
	}
	events := make([]gitCommitEvent, 0, len(chunks)-1)
	for _, ch := range chunks[1:] {
		fields := bytes.Split(ch, []byte{0})
		if len(fields) == 0 {
			continue
		}
		hdrParts := strings.Split(string(fields[0]), "\x1f")
		if len(hdrParts) < 6 {
			continue
		}
		ts, _ := strconv.ParseInt(strings.TrimSpace(hdrParts[2]), 10, 64)
		body := ""
		if len(hdrParts) >= 7 {
			body = hdrParts[6]
		}
		ev := gitCommitEvent{
			SHA:        strings.TrimSpace(hdrParts[0]),
			Parents:    strings.Fields(strings.TrimSpace(hdrParts[1])),
			TS:         ts,
			AuthorName: strings.TrimSpace(hdrParts[3]),
			AuthorMail: strings.TrimSpace(hdrParts[4]),
			Subject:    strings.TrimSpace(hdrParts[5]),
			Body:       body,
		}
		for i := 1; i < len(fields); {
			f := string(fields[i])
			i++
			trimmed := strings.TrimLeft(f, "\r\n")
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, ":") {
				// `:oldMode newMode oldSHA newSHA status` followed by path(s) in next NUL fields
				parts := strings.Fields(trimmed)
				if len(parts) < 5 || i >= len(fields) {
					continue
				}
				oldSHA := normalizeGitBlobSHA(parts[2])
				newSHA := normalizeGitBlobSHA(parts[3])
				status := parts[4]
				p1 := string(fields[i])
				i++
				if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
					p2 := p1
					if i < len(fields) {
						p2 = string(fields[i])
						i++
					}
					ev.RawChanges = append(ev.RawChanges, rawFileChange{
						Status: status, OldPath: p1, NewPath: p2, OldSHA: oldSHA, NewSHA: newSHA,
					})
				} else if status == "D" {
					ev.RawChanges = append(ev.RawChanges, rawFileChange{
						Status: "D", OldPath: p1, NewPath: "", OldSHA: oldSHA, NewSHA: "",
					})
				} else {
					ev.RawChanges = append(ev.RawChanges, rawFileChange{
						Status: status, OldPath: p1, NewPath: p1, OldSHA: oldSHA, NewSHA: newSHA,
					})
				}
				continue
			}
			// numstat entry: `<add>\t<del>\t<path>` (or `<add>\t<del>\t` + oldPath + newPath for rename)
			tab1 := strings.IndexByte(trimmed, '\t')
			if tab1 < 0 {
				continue
			}
			rest := trimmed[tab1+1:]
			tab2 := strings.IndexByte(rest, '\t')
			if tab2 < 0 {
				continue
			}
			addStr := trimmed[:tab1]
			delStr := rest[:tab2]
			pStr := rest[tab2+1:]
			addN, _ := strconv.Atoi(addStr)
			delN, _ := strconv.Atoi(delStr)
			oldP, newP := pStr, pStr
			if pStr == "" && i+1 < len(fields) {
				oldP = string(fields[i])
				newP = string(fields[i+1])
				i += 2
			}
			ev.Numstats = append(ev.Numstats, numstatChange{
				OldPath: oldP, NewPath: newP, Added: addN, Deleted: delN,
			})
		}
		events = append(events, ev)
	}
	// Reverse so events[0] is oldest and events[len-1] is HEAD.
	for l, r := 0, len(events)-1; l < r; l, r = l+1, r-1 {
		events[l], events[r] = events[r], events[l]
	}
	return events, branch, nil
}

func normalizeGitBlobSHA(sha string) string {
	if strings.Trim(sha, "0") == "" {
		return ""
	}
	return sha
}
