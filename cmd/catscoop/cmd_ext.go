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
	"github.com/liu-zhengdong/catscoop/internal/server"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

func runProbe(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：catscoop probe run|verify [dir] [--stage all|local|ci] [--save|--runs 2 --strict --json]")
	}
	switch args[0] {
	case "run":
		return runProbeExec(args[1:])
	case "verify":
		return runProbeVerify(args[1:])
	default:
		return fmt.Errorf("未知 probe 子命令 %q（可选 run | verify）", args[0])
	}
}

func runProbeExec(args []string) error {
	fs := flag.NewFlagSet("probe run", flag.ExitOnError)
	save := fs.Bool("save", false, "persist probe metrics to SQLite for the target commit")
	stage := fs.String("stage", "all", "probe stage filter: all | local | ci")
	commitRef := fs.String("commit", "HEAD", "git commit ref to attach saved metrics")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	_ = parseFlexible(fs, args)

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

func runProbeVerify(args []string) error {
	fs := flag.NewFlagSet("probe verify", flag.ExitOnError)
	probeID := fs.String("id", "", "verify only a single probe ID")
	runs := fs.Int("runs", 2, "repeat runs per probe to check determinism")
	stage := fs.String("stage", "all", "probe stage filter: all | local | ci")
	maxLocalMs := fs.Float64("max-local-ms", 1000, "latency budget (ms) for local-stage probes")
	strict := fs.Bool("strict", false, "exit 1 when warnings are present")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	rep, err := engine.VerifyRepoSpec(dir, engine.VerifyOptions{
		ProbeID:    *probeID,
		Runs:       *runs,
		Stage:      *stage,
		MaxLocalMs: *maxLocalMs,
	})
	if err != nil {
		return err
	}
	out, err := engine.FormatVerifyReport(rep, *asJSON)
	if err != nil {
		return err
	}
	fmt.Print(out)
	if !rep.Passed || (*strict && rep.WarnCount > 0) {
		os.Exit(1)
	}
	return nil
}

func runSchema(args []string) error {
	fs := flag.NewFlagSet("schema", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output machine-readable JSON")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	sc, err := engine.BuildRepoSchema(dir)
	if err != nil {
		return err
	}
	if *asJSON {
		b, err := json.MarshalIndent(sc, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("CatScoop Schema · %s\n", sc.RootDir)
	fmt.Printf("  语言: %v · 外层模块 (%d): %s\n", sc.Langs, len(sc.Modules), strings.Join(sc.Modules, ", "))
	fmt.Printf("  内置标量: %d 项 · IR 查询字段: %d 项（聚合: %s · 分组: %s）· 场景引导家族: %d 项\n",
		len(sc.BuiltinMetrics), len(sc.IRFields), strings.Join(sc.IRAggs, "|"), strings.Join(sc.IRGroupBy, "|"), len(sc.GuideCategories))
	fmt.Printf("  公式函数: %s\n", strings.Join(sc.FormulaFuncs, "  "))
	fmt.Println("  探针原语:")
	for _, pk := range sc.ProbeKinds {
		bf := "单点"
		if pk.Backfill {
			bf = "全历史回放"
		}
		fmt.Printf("    - %-14s [%s · %s] %s\n", pk.Kind, pk.Mode, bf, pk.Desc)
	}
	fmt.Println("  提示：运行 `catscoop schema --json` 获取完整机器可读菜单。")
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
	if len(scan.CustomItems) > 0 {
		out["customItems"] = scan.CustomItems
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

func runTargets(args []string) error {
	fs := flag.NewFlagSet("targets", flag.ExitOnError)
	top := fs.Int("top", 12, "max prioritized targets to return")
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes from .catscoop.json")
	ciMode := fs.Bool("ci", false, "run CI-stage probes")
	localMode := fs.Bool("local", false, "force local-stage probes")
	minSeverity := fs.String("min-severity", "info", "minimum severity to include: hard | warn | info")
	asPrompt := fs.Bool("prompt", false, "output ready-to-feed Agent task prompt with subtraction guidance")
	exitIfEmpty := fs.Bool("exit-if-empty", false, "exit 1 silently with no stdout when no targets match (cron/schedule gate)")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	stage := engine.DetectStage(*ciMode, *localMode)
	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
		return err
	}
	if err := engine.ApplyWorkspaceSpec(scan, !*noProbes, stage); err != nil {
		return err
	}
	var ratchet *engine.Ratchet
	rPath := *ratchetFile
	if !filepath.IsAbs(rPath) {
		rPath = filepath.Join(scan.RootDir, rPath)
	}
	if r, err := engine.LoadRatchet(rPath); err == nil {
		ratchet = r
	}
	rep := engine.CollectTargets(scan, ratchet, stage, *top)
	if err := engine.FilterTargetsBySeverity(&rep, scan.Spec, *minSeverity); err != nil {
		return err
	}
	if len(rep.Targets) == 0 && *exitIfEmpty {
		os.Exit(1)
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if *asPrompt {
		if len(rep.Targets) == 0 {
			fmt.Println("当前无满足条件的待治理靶点。")
			return nil
		}
		fmt.Print(engine.FormatTargetsPrompt(rep, scan.Spec))
		return nil
	}
	fmt.Printf("CatScoop 进化靶点 Top %d · %s (%.1fms)\n", rep.Total, rep.RootDir, rep.ElapsedMs)
	if len(rep.Targets) == 0 {
		fmt.Println("  当前无待治理靶点（红线 0、棘轮宽裕、无高复杂度热点）")
		return nil
	}
	for i, t := range rep.Targets {
		loc := t.Path
		if t.Line > 0 {
			loc = fmt.Sprintf("%s:%d", t.Path, t.Line)
		}
		fmt.Printf("  %2d. [%s][%s] %s — %s\n", i+1, strings.ToUpper(t.Severity), t.Kind, loc, t.Reason)
		for _, ev := range t.Evidence {
			fmt.Printf("      %s\n", ev)
		}
	}
	if len(rep.Hints) > 0 {
		var hb strings.Builder
		engine.FormatHintsText(&hb, rep.Hints)
		fmt.Print("\n" + hb.String())
	}
	return nil
}

func runJudge(args []string) error {
	fs := flag.NewFlagSet("judge", flag.ExitOnError)
	against := fs.String("against", "HEAD", "baseline git ref to compare against (e.g. HEAD, main, origin/main, <sha>)")
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes from .catscoop.json")
	ciMode := fs.Bool("ci", false, "run CI-stage probes")
	localMode := fs.Bool("local", false, "force local-stage probes")
	allowTestDrop := fs.Bool("allow-test-drop", false, "do not reject when AST test count decreases")
	format := fs.String("format", "text", "output format: text | json | markdown")
	asJSON := fs.Bool("json", false, "shorthand for --format json")
	dbPath := fs.String("data", defaultDBPath(), "optional SQLite DB path for baseline probe metrics")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	rPath := *ratchetFile
	if rPath != "" && !filepath.IsAbs(rPath) {
		rPath = filepath.Join(absDir, rPath)
	}
	outFmt := *format
	if *asJSON {
		outFmt = "json"
	}
	rep, err := engine.JudgeWorkspace(absDir, engine.JudgeOptions{
		BaseRef:       *against,
		Stage:         engine.DetectStage(*ciMode, *localMode),
		RunProbes:     !*noProbes,
		AllowTestDrop: *allowTestDrop,
		RatchetPath:   rPath,
		DBPath:        *dbPath,
	})
	if err != nil {
		return err
	}
	out, err := engine.FormatJudgeReport(rep, outFmt)
	if err != nil {
		return err
	}
	fmt.Print(out)
	switch rep.Verdict {
	case engine.VerdictReject:
		os.Exit(1)
	case engine.VerdictNoop:
		os.Exit(2)
	}
	return nil
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	outDir := fs.String("out", "dist/health", "output directory for sliced static site, or *.html for a single offline report")
	limit := fs.Int("limit", 200, "max first-parent commits to replay when scanning dirs")
	dbPath := fs.String("data", "", "optional SQLite cache DB (uses temp DB when dirs are given without --data)")
	benchFile := fs.String("bench-file", "", "optional bench-history.json to import for single exported repo")
	ciCache := fs.String("ci-cache", "", "optional ci-cache.json to import for single exported repo")
	ciSync := fs.Bool("ci-sync", false, "sync GitHub Actions CI timings via gh CLI before export")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes on HEAD")
	name := fs.String("name", "", "optional repo display name (single repo only)")
	_ = parseFlexible(fs, args)

	dirs := fs.Args()
	useDB := strings.TrimSpace(*dbPath)
	var cleanupDir string
	if useDB == "" {
		if len(dirs) > 0 {
			tmp, err := os.MkdirTemp("", "catscoop-export-*")
			if err != nil {
				return err
			}
			cleanupDir = tmp
			defer os.RemoveAll(cleanupDir)
			useDB = filepath.Join(tmp, "export.db")
		} else {
			useDB = defaultDBPath()
		}
	}

	st, err := store.Open(useDB)
	if err != nil {
		return err
	}
	defer st.Close()

	var repoIDs []string
	for _, d := range dirs {
		n := ""
		if len(dirs) == 1 {
			n = *name
		}
		stats, err := engine.ScanRepoHistory(st, d, engine.ScanOptions{
			Limit:     *limit,
			Name:      n,
			RunProbes: !*noProbes,
		})
		if err != nil {
			return err
		}
		repoIDs = append(repoIDs, stats.RepoID)
		if *benchFile != "" && len(dirs) == 1 {
			if _, err := engine.ImportBenchFile(st, d, *benchFile); err != nil {
				fmt.Fprintf(os.Stderr, "[catscoop] 跳过基准导入：%v\n", err)
			}
		}
		if *ciCache != "" && len(dirs) == 1 {
			if _, err := engine.ImportCICacheFile(st, d, *ciCache); err != nil {
				fmt.Fprintf(os.Stderr, "[catscoop] 跳过 CI 缓存导入：%v\n", err)
			}
		}
		if *ciSync {
			if _, err := engine.SyncGitHubCI(st, d, 60); err != nil {
				fmt.Fprintf(os.Stderr, "[catscoop] 跳过 CI 同步：%v\n", err)
			}
		}
	}

	exp, err := server.ExportStaticSite(st, *outDir, version, repoIDs)
	if err != nil {
		return err
	}
	fmt.Printf("[catscoop] 已导出分片静态站点至 %s（%d 仓 · %d 文件 · 总计 %.1f KB）\n",
		exp.OutDir, len(exp.Repos), exp.FilesCount, exp.TotalKB)
	for _, r := range exp.Repos {
		fmt.Printf("  · %s (%s) · %d commits · 首屏 overview-180.json %.1f KB · CI %d · 基准 %d\n",
			r.Name, r.HeadSHA[:min(7, len(r.HeadSHA))], r.CommitCount, r.OverviewKB, r.CIMeasured, r.BenchCount)
	}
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

func runRatchetMerge(args []string) error {
	fs := flag.NewFlagSet("ratchet merge", flag.ExitOnError)
	outPath := fs.String("o", "", "optional output file (defaults to overwriting <ours>, matching Git %O %A %B)")
	verbose := fs.Bool("v", false, "print concurrent resolution summary to stderr")
	_ = parseFlexible(fs, args)
	if fs.NArg() != 3 {
		return fmt.Errorf("用法：catscoop ratchet merge <base> <ours> <theirs> [-o <out>]")
	}
	notes, err := engine.MergeRatchetFiles(fs.Arg(0), fs.Arg(1), fs.Arg(2), *outPath)
	if err != nil {
		return err
	}
	if *verbose && len(notes) > 0 {
		for _, n := range notes {
			fmt.Fprintf(os.Stderr, "[catscoop:merge] %s\n", n)
		}
	}
	return nil
}

func runRatchetInstallDriver(args []string) error {
	fs := flag.NewFlagSet("ratchet install-driver", flag.ExitOnError)
	cmdOverride := fs.String("cmd", "", "custom merge driver command (defaults to node scripts/catscoop.mjs or catscoop)")
	noAttr := fs.Bool("no-gitattributes", false, "only configure .git/config without touching .gitattributes")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	topOut, err := exec.Command("git", "-C", absDir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("未在 Git 仓库中（%s）：%w", absDir, err)
	}
	root := strings.TrimSpace(string(topOut))

	driver := strings.TrimSpace(*cmdOverride)
	if driver == "" {
		if _, err := os.Stat(filepath.Join(root, "scripts", "catscoop.mjs")); err == nil {
			driver = "node scripts/catscoop.mjs ratchet merge %O %A %B"
		} else {
			driver = "catscoop ratchet merge %O %A %B"
		}
	}
	if out, err := exec.Command("git", "-C", root, "config", "merge.catscoop-ratchet.name", "CatScoop monotonic ratchet merge driver").CombinedOutput(); err != nil {
		return fmt.Errorf("写入 git config name 失败：%w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("git", "-C", root, "config", "merge.catscoop-ratchet.driver", driver).CombinedOutput(); err != nil {
		return fmt.Errorf("写入 git config driver 失败：%w (%s)", err, strings.TrimSpace(string(out)))
	}

	attrNote := "已跳过 .gitattributes"
	if !*noAttr {
		attrPath := filepath.Join(root, ".gitattributes")
		line := "/" + engine.DefaultRatchetFile + " merge=catscoop-ratchet"
		raw, _ := os.ReadFile(attrPath)
		if !strings.Contains(string(raw), "merge=catscoop-ratchet") {
			prefix := string(raw)
			if len(prefix) > 0 && !strings.HasSuffix(prefix, "\n") {
				prefix += "\n"
			}
			if err := os.WriteFile(attrPath, []byte(prefix+line+"\n"), 0o644); err != nil {
				return fmt.Errorf("写入 %s 失败：%w", attrPath, err)
			}
			attrNote = "已更新 .gitattributes"
		} else {
			attrNote = ".gitattributes 已配置"
		}
	}
	fmt.Printf("[catscoop] 已启用棘轮无冲突合并驱动（%s）\n  driver: %s\n", attrNote, driver)
	return nil
}

func runProve(args []string) error {
	fs := flag.NewFlagSet("prove", flag.ExitOnError)
	limit := fs.Int("limit", 300, "max first-parent commits to inspect")
	horizon := fs.Int("horizon", 50, "forward commit observation window H")
	minAdd := fs.Int("min-add", 10, "unified minimum added business lines for fix and non-fix commits")
	since := fs.String("since", "auto", "optional era split: auto (.catscoop.ratchet.json) | none | <git-ref> | YYYY-MM-DD")
	format := fs.String("format", "text", "output format: text | json | markdown")
	asJSON := fs.Bool("json", false, "shorthand for --format json")
	dbPath := fs.String("data", defaultDBPath(), "optional CatScoop SQLite DB for cached FileIR module resolution")
	_ = parseFlexible(fs, args)

	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	outFmt := *format
	if *asJSON {
		outFmt = "json"
	}
	rep, err := engine.ProveRepo(dir, engine.ProveOptions{
		Limit:   *limit,
		Horizon: *horizon,
		MinAdd:  *minAdd,
		Since:   *since,
		DBPath:  *dbPath,
	})
	if err != nil {
		return err
	}
	out, err := engine.FormatProveReport(rep, outFmt)
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}
