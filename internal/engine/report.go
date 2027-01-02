package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// CheckReport aggregates a workspace check verdict with optional PR diff context.
type CheckReport struct {
	Stage        string             `json:"stage"`
	BaseRef      string             `json:"baseRef,omitempty"`
	ChangedFiles []string           `json:"changedFiles,omitempty"`
	DiffFindings []lang.Finding     `json:"diffFindings,omitempty"`
	Scan         *WorkspaceScan     `json:"-"`
	Result       GateResult         `json:"result"`
	Metrics      any                `json:"metrics"`
	Custom       map[string]float64 `json:"custom,omitempty"`
	Probes       []ProbeRunSummary  `json:"probes,omitempty"`
	Hints        []GuidanceHint     `json:"hints,omitempty"`
}

// DiffFilesAgainstBase lists files added/modified compared to baseRef plus uncommitted changes.
func DiffFilesAgainstBase(rootDir, baseRef string) ([]string, error) {
	baseRef = strings.TrimSpace(baseRef)
	if baseRef == "" {
		return nil, nil
	}
	seen := map[string]bool{}
	addLines := func(out []byte) {
		for _, ln := range strings.Split(string(out), "\n") {
			p := strings.TrimSpace(ln)
			if p != "" {
				seen[filepath.ToSlash(p)] = true
			}
		}
	}
	if out, err := runGit(rootDir, "diff", "--name-only", "--diff-filter=ACMR", baseRef+"...HEAD"); err == nil {
		addLines(out)
	} else if out2, err2 := runGit(rootDir, "diff", "--name-only", "--diff-filter=ACMR", baseRef); err2 == nil {
		addLines(out2)
	} else {
		return nil, fmt.Errorf("无法对比基线 %q（如为浅克隆请确保拉取目标分支）：%w", baseRef, err)
	}
	// Include uncommitted working-tree edits for local developer testing.
	if out, err := runGit(rootDir, "status", "--porcelain"); err == nil {
		for _, ln := range strings.Split(string(out), "\n") {
			if len(ln) < 4 {
				continue
			}
			p := strings.TrimSpace(ln[3:])
			if idx := strings.Index(p, " -> "); idx >= 0 {
				p = p[idx+4:]
			}
			if p != "" {
				seen[filepath.ToSlash(strings.Trim(p, `"`))] = true
			}
		}
	}
	files := make([]string, 0, len(seen))
	for f := range seen {
		files = append(files, f)
	}
	sort.Strings(files)
	return files, nil
}

// BuildCheckReport combines scan, ratchet verdict, stage, and optional changed-file diff.
func BuildCheckReport(scan *WorkspaceScan, res GateResult, stage, baseRef string, changed []string) CheckReport {
	changedSet := make(map[string]bool, len(changed))
	for _, f := range changed {
		changedSet[f] = true
	}
	var diffFindings []lang.Finding
	if len(changedSet) > 0 {
		for _, f := range scan.Findings {
			if changedSet[f.File] {
				diffFindings = append(diffFindings, f)
			}
		}
	}
	return CheckReport{
		Stage:        stage,
		BaseRef:      baseRef,
		ChangedFiles: changed,
		DiffFindings: diffFindings,
		Scan:         scan,
		Result:       res,
		Metrics:      scan.Metrics,
		Custom:       scan.CustomMetrics,
		Probes:       scan.ProbeRuns,
		Hints:        BuildCheckHints(scan, res, changed, diffFindings),
	}
}

// FormatCheckReport renders CheckReport in text | json | markdown | github format.
func FormatCheckReport(rep CheckReport, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
		return formatCheckText(rep), nil
	case "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		return string(b) + "\n", err
	case "markdown", "md":
		return formatCheckMarkdown(rep), nil
	case "github", "gha":
		return formatCheckGitHub(rep), nil
	default:
		return "", fmt.Errorf("不支持的输出格式 %q（可选 text | json | markdown | github）", format)
	}
}

func formatCheckText(rep CheckReport) string {
	var b strings.Builder
	m := rep.Scan.Metrics
	status := "PASS"
	if !rep.Result.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "[catscoop:%s] %s (%.1fms) · 文件 %d (%d LOC) · AST红线 %d · 净耦合 %d · 环节点 %d · 重复率 %.1f%% · 债务 %d",
		rep.Stage, status, rep.Scan.ElapsedMs, m.BizFiles, m.BizLOC,
		m.HardFindings, m.NetCouplingEdges, m.CycleNodes, m.DupRate, m.DebtMarkers)
	if m.SharedStateSpread > 0 {
		fmt.Fprintf(&b, " · 状态共享税 %d", m.SharedStateSpread)
	}
	if len(rep.Custom) > 0 {
		fmt.Fprintf(&b, " · 自定义指标 %d", len(rep.Custom))
	}
	b.WriteByte('\n')
	if rep.BaseRef != "" {
		fmt.Fprintf(&b, "  DIFF 基线 %s · 改动 %d 文件 · 改动文件命中 %d 条发现\n", rep.BaseRef, len(rep.ChangedFiles), len(rep.DiffFindings))
	}
	for _, v := range rep.Result.Violations {
		fmt.Fprintf(&b, "  FAIL [%s] %s\n", v.Rule, v.Message)
	}
	for _, f := range rep.DiffFindings {
		if f.Severity == lang.SeverityHard || f.Severity == lang.SeverityWarn {
			fmt.Fprintf(&b, "  DIFF [%s][%s] %s:%d %s\n", strings.ToUpper(string(f.Severity)), f.Rule, f.File, f.Line, f.Detail)
		}
	}
	FormatHintsText(&b, rep.Hints)
	for _, imp := range rep.Result.Improvements {
		fmt.Fprintf(&b, "  UP   %s\n", imp)
	}
	if len(rep.Result.Improvements) > 0 && rep.Result.Passed {
		b.WriteString("  提示：运行 `catscoop ratchet` 可单向收紧基线\n")
	}
	return b.String()
}

func formatCheckMarkdown(rep CheckReport) string {
	var b strings.Builder
	m := rep.Scan.Metrics
	badge := "PASS"
	if !rep.Result.Passed {
		badge = "FAIL"
	}
	fmt.Fprintf(&b, "## CatScoop Check · %s (`%s`)\n\n", badge, rep.Stage)
	b.WriteString("| 业务文件 | 业务行数 | AST 红线 | 净耦合边 | 环节点 | 重复率 | 债务标记 |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---:|---:|\n")
	fmt.Fprintf(&b, "| %d | %d | %d | %d | %d | %.1f%% | %d |\n\n",
		m.BizFiles, m.BizLOC, m.HardFindings, m.NetCouplingEdges, m.CycleNodes, m.DupRate, m.DebtMarkers)

	if len(rep.Custom) > 0 {
		keys := make([]string, 0, len(rep.Custom))
		for k := range rep.Custom {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("### 自定义指标\n\n| 指标 | 当前值 |\n|---|---:|\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "| `%s` | %s |\n", k, strconv.FormatFloat(rep.Custom[k], 'f', -1, 64))
		}
		b.WriteByte('\n')
	}
	if len(rep.Result.Violations) > 0 {
		b.WriteString("### 门禁拦截项\n\n")
		for _, v := range rep.Result.Violations {
			fmt.Fprintf(&b, "- **[%s]** %s\n", v.Rule, v.Message)
		}
		b.WriteByte('\n')
	}
	if rep.BaseRef != "" {
		fmt.Fprintf(&b, "### 变更范围（对比 `%s`，共 %d 文件）\n\n", rep.BaseRef, len(rep.ChangedFiles))
		if len(rep.DiffFindings) == 0 {
			b.WriteString("本次改动文件无新增规则发现。\n\n")
		} else {
			for i, f := range rep.DiffFindings {
				if i >= 20 {
					fmt.Fprintf(&b, "- ……其余 %d 条已省略\n", len(rep.DiffFindings)-20)
					break
				}
				fmt.Fprintf(&b, "- `[%s]` `%s` `%s:%d` — %s\n", f.Severity, f.Rule, f.File, f.Line, f.Detail)
			}
			b.WriteByte('\n')
		}
	}
	FormatHintsMarkdown(&b, rep.Hints)
	if len(rep.Result.Improvements) > 0 {
		b.WriteString("### 可收紧棘轮项\n\n")
		for _, imp := range rep.Result.Improvements {
			fmt.Fprintf(&b, "- %s\n", imp)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func formatCheckGitHub(rep CheckReport) string {
	var b strings.Builder
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "%", "%25")
		s = strings.ReplaceAll(s, "\r", "%0D")
		return strings.ReplaceAll(s, "\n", "%0A")
	}
	for _, v := range rep.Result.Violations {
		file, line := splitTargetFileLine(v.Target)
		if file != "" {
			if line > 0 {
				fmt.Fprintf(&b, "::error file=%s,line=%d,title=CatScoop %s::%s\n", file, line, v.Rule, esc(v.Message))
			} else {
				fmt.Fprintf(&b, "::error file=%s,title=CatScoop %s::%s\n", file, v.Rule, esc(v.Message))
			}
		} else {
			fmt.Fprintf(&b, "::error title=CatScoop %s::%s\n", v.Rule, esc(v.Message))
		}
	}
	// Annotate AST/probe findings on changed files (or all hard findings when no baseRef)
	findings := rep.DiffFindings
	if rep.BaseRef == "" {
		for _, f := range rep.Scan.Findings {
			if f.Severity == lang.SeverityHard {
				findings = append(findings, f)
			}
		}
	}
	for _, f := range findings {
		level := "warning"
		if f.Severity == lang.SeverityHard {
			level = "error"
		} else if f.Severity == lang.SeverityInfo {
			continue
		}
		fmt.Fprintf(&b, "::%s file=%s,line=%d,title=CatScoop %s::%s\n", level, f.File, max(1, f.Line), f.Rule, esc(f.Detail))
	}
	for _, imp := range rep.Result.Improvements {
		fmt.Fprintf(&b, "::notice title=CatScoop Ratchet::%s\n", esc(imp))
	}
	b.WriteString(formatCheckText(rep))
	return b.String()
}

func splitTargetFileLine(target string) (string, int) {
	if !strings.Contains(target, "/") && !strings.Contains(target, ".") {
		return "", 0
	}
	if idx := strings.LastIndex(target, ":"); idx > 0 {
		if ln, err := strconv.Atoi(target[idx+1:]); err == nil && ln > 0 {
			return target[:idx], ln
		}
	}
	return target, 0
}

// WriteSummaryFile appends Markdown summary (compatible with $GITHUB_STEP_SUMMARY).
func WriteSummaryFile(summaryPath string, rep CheckReport) error {
	md := formatCheckMarkdown(rep)
	if err := os.MkdirAll(filepath.Dir(summaryPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(summaryPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(md)
	return err
}

// IngestPayload is sent by `catscoop check --push <url>` to a self-hosted CatScoop server.
type IngestPayload struct {
	Repo    string             `json:"repo"`
	RepoID  string             `json:"repoId,omitempty"`
	SHA     string             `json:"sha"`
	TS      int64              `json:"ts"`
	Stage   string             `json:"stage,omitempty"`
	Passed  bool               `json:"passed"`
	Metrics map[string]float64 `json:"metrics,omitempty"`
	CI      *IngestCI          `json:"ci,omitempty"`
}

type IngestCI struct {
	RunID       int64   `json:"runId,omitempty"`
	Conclusion  string  `json:"conclusion"`
	DurationSec float64 `json:"durationSec"`
}

// PushCheckReport posts custom metrics and CI status from `check --push` to a CatScoop server.
func PushCheckReport(serverURL, token, repoName string, rep CheckReport, ciDurationSec float64) error {
	base := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if base == "" {
		return nil
	}
	absRoot := rep.Scan.RootDir
	if strings.TrimSpace(repoName) == "" {
		repoName = filepath.Base(absRoot)
	}
	sha, ts := headCommitForPush(absRoot)
	if sha == "" {
		return fmt.Errorf("无法获取当前 Git HEAD SHA，跳过推送")
	}
	payload := IngestPayload{
		Repo:    repoName,
		RepoID:  RepoIDForPath(absRoot),
		SHA:     sha,
		TS:      ts,
		Stage:   rep.Stage,
		Passed:  rep.Result.Passed,
		Metrics: rep.Custom,
	}
	if rep.Stage == "ci" || ciDurationSec > 0 {
		concl := "success"
		if !rep.Result.Passed {
			concl = "failure"
		}
		var runID int64
		if v := strings.TrimSpace(os.Getenv("GITHUB_RUN_ID")); v != "" {
			runID, _ = strconv.ParseInt(v, 10, 64)
		}
		dur := ciDurationSec
		if dur <= 0 {
			dur = rep.Scan.ElapsedMs / 1000.0
		}
		payload.CI = &IngestCI{RunID: runID, Conclusion: concl, DurationSec: dur}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/ingest", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func headCommitForPush(absDir string) (string, int64) {
	cmd := exec.Command("git", "-C", absDir, "show", "-s", "--format=%H %ct", "HEAD")
	if out, err := cmd.Output(); err == nil {
		parts := strings.Fields(strings.TrimSpace(string(out)))
		if len(parts) > 0 {
			ts := time.Now().Unix()
			if len(parts) >= 2 {
				if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
					ts = v
				}
			}
			return parts[0], ts
		}
	}
	if sha := strings.TrimSpace(os.Getenv("GITHUB_SHA")); sha != "" {
		return sha, time.Now().Unix()
	}
	return "", time.Now().Unix()
}
