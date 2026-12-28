package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

func runProbe(args []string) error {
	if len(args) == 0 || args[0] != "run" {
		return fmt.Errorf("用法：catscoop probe run [dir] [--save] [--commit HEAD] [--data ~/.catscoop/catscoop.db]")
	}
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	save := fs.Bool("save", false, "persist probe metrics to SQLite for the target commit")
	stage := fs.String("stage", "all", "probe stage filter: all | local | ci")
	commitRef := fs.String("commit", "HEAD", "git commit ref to attach saved metrics")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	_ = parseFlexible(fs, args[1:])

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	spec, hasSpec, err := engine.LoadRepoSpec(absDir)
	if err != nil {
		return err
	}
	if !hasSpec || len(spec.Probes) == 0 {
		return fmt.Errorf("未在 %s 中配置任何探针（probes）", filepath.Join(absDir, engine.DefaultSpecFile))
	}
	res, err := engine.RunProbes(absDir, spec, "all", *stage)
	if err != nil {
		return err
	}
	if *save && len(res.Metrics) > 0 {
		if err := persistCustomMetrics(*dbPath, absDir, *commitRef, res.Metrics); err != nil {
			return err
		}
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(b))
	return nil
}

func runMetric(args []string) error {
	if len(args) == 0 || args[0] != "push" {
		return fmt.Errorf("用法：catscoop metric push [dir] key=val [key2=val2...] [--commit HEAD] [--data ~/.catscoop/catscoop.db]")
	}
	fs := flag.NewFlagSet("metric", flag.ExitOnError)
	commitRef := fs.String("commit", "HEAD", "git commit ref to attach metrics")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	_ = parseFlexible(fs, args[1:])

	dir := "."
	values := map[string]float64{}
	for _, a := range fs.Args() {
		if strings.Contains(a, "=") {
			parts := strings.SplitN(a, "=", 2)
			k := strings.TrimSpace(parts[0])
			v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			if err != nil || k == "" {
				return fmt.Errorf("无效指标参数 %q（期望 key=number）", a)
			}
			values[k] = v
		} else {
			dir = a
		}
	}
	if len(values) == 0 {
		return fmt.Errorf("请至少提供一个 key=value 指标，例如：catscoop metric push . bundle_kb=305.2")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := persistCustomMetrics(*dbPath, absDir, *commitRef, values); err != nil {
		return err
	}
	fmt.Printf("[catscoop] 已写入 %d 项自定义指标到 %s\n", len(values), absDir)
	return nil
}

func runQuery(args []string) error {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes from .catscoop.json")
	ciMode := fs.Bool("ci", false, "run CI-stage probes")
	localMode := fs.Bool("local", false, "force local-stage probes")
	top := fs.Int("top", 10, "max hotspots/findings to include")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
		return err
	}
	if err := engine.ApplyWorkspaceSpec(scan, !*noProbes, engine.DetectStage(*ciMode, *localMode)); err != nil {
		return err
	}
	var gate *engine.GateResult
	rPath := *ratchetFile
	if !filepath.IsAbs(rPath) {
		rPath = filepath.Join(scan.RootDir, rPath)
	}
	if r, err := engine.LoadRatchet(rPath); err == nil {
		res := engine.EvaluateRatchet(scan, r)
		gate = &res
	}
	hot := scan.Hotspots
	if len(hot) > *top {
		hot = hot[:*top]
	}
	finds := scan.Findings
	if len(finds) > *top {
		finds = finds[:*top]
	}
	out := map[string]any{
		"root":     scan.RootDir,
		"langs":    scan.DetectedLangs,
		"metrics":  scan.Metrics,
		"custom":   scan.CustomMetrics,
		"spec":     scan.Spec.Summary(scan.HasSpec),
		"probes":   scan.ProbeRuns,
		"ratchet":  gate,
		"hotspots": hot,
		"findings": finds,
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	return nil
}

func runSkill(args []string) error {
	fs := flag.NewFlagSet("skill", flag.ExitOnError)
	install := fs.Bool("install", false, "write SKILL.md into <dir>/.agents/skills/catscoop/SKILL.md")
	_ = parseFlexible(fs, args)

	if !*install {
		fmt.Print(engine.AgentSkillMarkdown)
		return nil
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	target := filepath.Join(absDir, ".agents", "skills", "catscoop", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target, []byte(engine.AgentSkillMarkdown), 0o644); err != nil {
		return err
	}
	fmt.Printf("[catscoop] 已写入 Agent 共建协议：%s\n", target)
	return nil
}

func persistCustomMetrics(dbPath, absDir, commitRef string, values map[string]float64) error {
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	repoID := engine.RepoIDForPath(absDir)
	if existing, err := st.GetRepoByPath(absDir); err == nil && existing != nil {
		repoID = existing.ID
	}
	sha, ts := resolveGitCommit(absDir, commitRef)
	if sha == "" {
		if existing, err := st.GetRepo(repoID); err == nil && existing != nil && existing.HeadSHA != "" {
			sha = existing.HeadSHA
		} else {
			return fmt.Errorf("无法解析提交 %q，且数据库尚未扫描该仓库", commitRef)
		}
	}
	return st.UpsertCustomMetrics(repoID, sha, ts, values)
}

func resolveGitCommit(absDir, ref string) (string, int64) {
	if strings.TrimSpace(ref) == "" {
		ref = "HEAD"
	}
	cmd := exec.Command("git", "-C", absDir, "show", "-s", "--format=%H %ct", ref)
	out, err := cmd.Output()
	if err != nil {
		return "", time.Now().Unix()
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) == 0 {
		return "", time.Now().Unix()
	}
	ts := time.Now().Unix()
	if len(parts) >= 2 {
		if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
			ts = v
		}
	}
	return parts[0], ts
}
