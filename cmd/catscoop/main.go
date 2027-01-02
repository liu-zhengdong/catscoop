package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/engine"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/server"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

var version = "0.1.0-dev"

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".catscoop.db"
	}
	return filepath.Join(home, ".catscoop", "catscoop.db")
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}
	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "check":
		err = runCheck(args)
	case "ratchet":
		err = runRatchet(args)
	case "hotspots":
		err = runHotspots(args)
	case "targets":
		err = runTargets(args)
	case "judge":
		err = runJudge(args)
	case "prove":
		err = runProve(args)
	case "probe":
		err = runProbe(args)
	case "metric":
		err = runMetric(args)
	case "query":
		err = runQuery(args)
	case "schema":
		err = runSchema(args)
	case "skill":
		err = runSkill(args)
	case "scan":
		err = runScan(args)
	case "bench":
		err = runBench(args)
	case "ci":
		err = runCI(args)
	case "export":
		err = runExport(args)
	case "serve":
		err = runServe(args)
	case "version", "-v", "--version":
		fmt.Printf("catscoop %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "未知子命令：%s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[catscoop] %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`CatScoop（铲屎官）— 面向人机共建与 RSI 的多语言 AST 工程度量工作台

用法:
  catscoop check    [dir] [--ci|--local] [--base origin/main] [--format text|json|markdown|github] [--summary-file path] [--push url]
  catscoop judge    [dir] [--against HEAD|main|<sha>] [--format text|json|markdown] [--allow-test-drop]
  catscoop prove    [dir] [--limit 300] [--horizon 50] [--min-add 10] [--since auto|<ref|YYYY-MM-DD>] [--format text|json|markdown] [--data ~/.catscoop/catscoop.db]
  catscoop targets  [dir] [--top 12] [--min-severity hard|warn|info] [--prompt] [--exit-if-empty] [--ci|--local] [--json]
  catscoop ratchet  [dir] [--init] | merge <base> <ours> <theirs> [-o out] | install-driver [dir]
  catscoop hotspots [dir] [--top 15] [--lang all|go|ts|java|python|rust|swift] [--json]
  catscoop probe    run|verify [dir] [--stage all|local|ci] [--save] [--runs 2] [--strict] [--json]
  catscoop metric   push [dir] key=val [key2=val2...] [--commit HEAD] [--data ~/.catscoop/catscoop.db]
  catscoop query    [dir] [--ci|--local] [--no-probes] [--ratchet-file .catscoop.ratchet.json]
  catscoop schema   [dir] [--json]
  catscoop skill    [--install [dir]]
  catscoop scan     [dir...] [--limit 200] [--force] [--no-probes] [--data ~/.catscoop/catscoop.db]
  catscoop bench    record|import [dir] [--file bench-history.json] [--bench .] [--data ~/.catscoop/catscoop.db]
  catscoop ci       sync [dir] [--limit 60] [--data ~/.catscoop/catscoop.db]
  catscoop export   [dir...] --out dist/health [--limit 200] [--bench-file path] [--ci-cache path] [--ci-sync]
  catscoop serve    [dir...] [--addr 127.0.0.1:7390] [--token ...] [--limit 200] [--data ~/.catscoop/catscoop.db]
`)
}

// parseFlexible allows flags both before and after positional arguments.
func parseFlexible(fs *flag.FlagSet, args []string) error {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") {
				if f := fs.Lookup(name); f != nil {
					if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
						if i+1 < len(args) {
							i++
							flags = append(flags, args[i])
						}
					}
				}
			}
		} else {
			pos = append(pos, a)
		}
	}
	return fs.Parse(append(flags, pos...))
}

func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes from .catscoop.json")
	ciMode := fs.Bool("ci", false, "run CI-stage probes (auto-enabled when CI=true)")
	localMode := fs.Bool("local", false, "force local-stage probes even when CI=true")
	baseRef := fs.String("base", "", "optional base git ref for PR diff highlights (e.g. origin/main)")
	format := fs.String("format", "text", "output format: text | json | markdown | github")
	asJSON := fs.Bool("json", false, "shorthand for --format json")
	summaryFile := fs.String("summary-file", "", "append Markdown summary to file (e.g. $GITHUB_STEP_SUMMARY)")
	pushURL := fs.String("push", strings.TrimSpace(os.Getenv("CATSCOOP_SERVER")), "optional CatScoop server URL to push results")
	pushToken := fs.String("token", strings.TrimSpace(os.Getenv("CATSCOOP_TOKEN")), "optional Bearer token for --push")
	repoName := fs.String("repo", "", "optional repo name override for --push")
	ciDuration := fs.Float64("ci-duration", 0, "optional measured CI duration in seconds for --push")
	_ = parseFlexible(fs, args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	stage := engine.DetectStage(*ciMode, *localMode)
	outFmt := *format
	if *asJSON {
		outFmt = "json"
	}

	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
		return err
	}
	if err := engine.ApplyWorkspaceSpec(scan, !*noProbes, stage); err != nil {
		return err
	}
	rPath := *ratchetFile
	if !filepath.IsAbs(rPath) {
		rPath = filepath.Join(scan.RootDir, rPath)
	}
	r, err := engine.LoadRatchet(rPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("未找到棘轮基线 %s；请先运行 `catscoop ratchet --init` 初始化基线", rPath)
		}
		return err
	}
	res := engine.EvaluateRatchet(scan, r)
	var changed []string
	if strings.TrimSpace(*baseRef) != "" {
		changed, err = engine.DiffFilesAgainstBase(scan.RootDir, *baseRef)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[catscoop] 提示：%v\n", err)
		}
	}
	rep := engine.BuildCheckReport(scan, res, stage, *baseRef, changed)
	out, err := engine.FormatCheckReport(rep, outFmt)
	if err != nil {
		return err
	}
	fmt.Print(out)
	if strings.TrimSpace(*summaryFile) != "" {
		if err := engine.WriteSummaryFile(*summaryFile, rep); err != nil {
			fmt.Fprintf(os.Stderr, "[catscoop] 写入 summary 失败：%v\n", err)
		}
	}
	if strings.TrimSpace(*pushURL) != "" {
		if err := engine.PushCheckReport(*pushURL, *pushToken, *repoName, rep, *ciDuration); err != nil {
			fmt.Fprintf(os.Stderr, "[catscoop] 推送至看板失败（不影响门禁裁决）：%v\n", err)
		}
	}
	if !res.Passed {
		os.Exit(1)
	}
	return nil
}

func runRatchet(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "merge":
			return runRatchetMerge(args[1:])
		case "install-driver":
			return runRatchetInstallDriver(args[1:])
		}
	}
	fs := flag.NewFlagSet("ratchet", flag.ExitOnError)
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	initMode := fs.Bool("init", false, "initialize ratchet baseline")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes from .catscoop.json")
	ciMode := fs.Bool("ci", false, "include CI-stage probes")
	localMode := fs.Bool("local", false, "force local-stage probes")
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
	rPath := *ratchetFile
	if !filepath.IsAbs(rPath) {
		rPath = filepath.Join(scan.RootDir, rPath)
	}
	if *initMode {
		r := engine.BuildInitialRatchet(scan)
		if err := engine.SaveRatchet(rPath, r); err != nil {
			return err
		}
		fmt.Printf("[catscoop] 已初始化基线 %s（巨石 %d、长函数 %d、净耦合 %d、环节点 %d、AST红线 %d、重复行 %d）\n",
			rPath, len(r.Files), len(r.Funcs), r.Limits.MaxCouplingEdges, r.Limits.MaxCycleNodes, r.Limits.MaxHardFindings, r.Limits.MaxDupLines)
		return nil
	}
	cur, err := engine.LoadRatchet(rPath)
	if err != nil {
		return fmt.Errorf("读取基线失败（若首次使用请加 --init）：%w", err)
	}
	next, tightened := engine.TightenRatchet(scan, cur)
	if tightened == 0 {
		fmt.Println("[catscoop] 当前基线已是最紧水位，无需更新。")
		return nil
	}
	if err := engine.SaveRatchet(rPath, next); err != nil {
		return err
	}
	fmt.Printf("[catscoop] 已单向收紧 %d 项指标并写回 %s\n", tightened, rPath)
	return nil
}

func runHotspots(args []string) error {
	fs := flag.NewFlagSet("hotspots", flag.ExitOnError)
	top := fs.Int("top", 15, "max items per section")
	langFilter := fs.String("lang", "all", "filter language: all|go|ts|java|python|rust|swift")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = parseFlexible(fs, args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}

	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
		return err
	}
	lf := strings.ToLower(strings.TrimSpace(*langFilter))
	matchL := func(l string) bool {
		if lf == "" || lf == "all" {
			return true
		}
		return lang.CanonicalLang(l) == lf
	}

	var findings []any
	var hotspots []engine.HotspotItem
	var monoliths []engine.MonolithItem
	for _, f := range scan.Findings {
		if matchL(f.Lang) {
			findings = append(findings, f)
		}
	}
	for _, h := range scan.Hotspots {
		if matchL(h.Lang) {
			hotspots = append(hotspots, h)
		}
	}
	for _, m := range scan.Monoliths {
		if matchL(m.Lang) {
			monoliths = append(monoliths, m)
		}
	}
	if len(hotspots) > *top {
		hotspots = hotspots[:*top]
	}
	if len(monoliths) > *top {
		monoliths = monoliths[:*top]
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"metrics":     scan.Metrics,
			"findings":    findings,
			"hotspots":    hotspots,
			"monoliths":   monoliths,
			"duplicates":  scan.Duplicates,
			"stateSpread": scan.StateSpread,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Printf("CatScoop 病灶雷达 · %s (%.1fms)\n", scan.RootDir, scan.ElapsedMs)
	fmt.Printf("  语言 %v | 业务 %d 文件 (%d LOC) | 表面积 %d (路由 %d · 表 %d) | 净耦合 %d (环 %d) | AST 红线 %d / 警告 %d | 重复 %.1f%%",
		scan.DetectedLangs, scan.Metrics.BizFiles, scan.Metrics.BizLOC, scan.Metrics.Surface,
		scan.Metrics.Routes, scan.Metrics.Tables, scan.Metrics.NetCouplingEdges, scan.Metrics.CycleNodes,
		scan.Metrics.HardFindings, scan.Metrics.WarnFindings, scan.Metrics.DupRate)
	if scan.Metrics.SharedStateSpread > 0 {
		fmt.Printf(" | 状态共享税 %d (单态峰 %d · 宿主峰 %d)",
			scan.Metrics.SharedStateSpread, scan.Metrics.MaxStateFileSpread, scan.Metrics.MaxHostFileSpread)
	}
	fmt.Println()

	if len(scan.Findings) > 0 {
		fmt.Printf("\nAST 专项发现 (前 %d / 共 %d):\n", min(*top, len(scan.Findings)), len(scan.Findings))
		for i, f := range scan.Findings {
			if i >= *top {
				break
			}
			if !matchL(f.Lang) {
				continue
			}
			fmt.Printf("  [%s][%s] %s:%d  %s\n", strings.ToUpper(string(f.Severity)), f.Rule, f.File, f.Line, f.Detail)
		}
	}
	if len(hotspots) > 0 {
		fmt.Printf("\nTop %d 复杂度病灶:\n", len(hotspots))
		for i, h := range hotspots {
			fmt.Printf("  %2d. [%s] %s:%d  %s -> %s\n", i+1, h.Lang, h.Path, h.Line, h.Symbol, h.Metric)
		}
	}
	if len(monoliths) > 0 {
		fmt.Printf("\nTop %d 巨石文件:\n", min(10, len(monoliths)))
		for i, m := range monoliths {
			if i >= 10 {
				break
			}
			fmt.Printf("  %2d. [%s] %s (%d 行)\n", i+1, m.Lang, m.Path, m.LOC)
		}
	}
	return nil
}

func runScan(args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	limit := fs.Int("limit", 200, "max first-parent commits to replay")
	force := fs.Bool("force", false, "force re-scan even if HEAD unchanged")
	noProbes := fs.Bool("no-probes", false, "skip executing custom probes on HEAD")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	name := fs.String("name", "", "optional repo display name (single repo only)")
	_ = parseFlexible(fs, args)

	dirs := fs.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	for _, d := range dirs {
		n := ""
		if len(dirs) == 1 {
			n = *name
		}
		stats, err := engine.ScanRepoHistory(st, d, engine.ScanOptions{
			Limit:     *limit,
			Force:     *force,
			Name:      n,
			RunProbes: !*noProbes,
		})
		if err != nil {
			return err
		}
		if stats.SkippedNoDiff {
			fmt.Printf("[catscoop] %s 无新提交（已缓存 %d commits，%.1fms）\n", stats.RepoID, stats.Commits, stats.ElapsedMs)
		} else {
			fmt.Printf("[catscoop] %s 扫描完成：%d commits · Blobs %d（命中缓存 %d / 新解析 %d）· %.1fms\n",
				stats.RepoID, stats.Commits, stats.BlobsTotal, stats.BlobsCached, stats.BlobsParsed, stats.ElapsedMs)
		}
	}
	return nil
}

func runBench(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：catscoop bench record [dir] [--bench .] 或 catscoop bench import [dir] --file <bench.json>")
	}
	sub := args[0]
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	file := fs.String("file", "", "benchmark JSON file to import")
	benchPat := fs.String("bench", ".", "Go benchmark regex")
	benchTime := fs.String("benchtime", "300ms", "Go benchtime")
	_ = parseFlexible(fs, args[1:])
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "record":
		rec, err := engine.RecordGoBench(st, dir, *benchPat, *benchTime)
		if err != nil {
			return err
		}
		fmt.Printf("[catscoop] 已记录 %s Go 基准（%d 项 @ %s）\n", rec.RepoID, len(rec.Go), rec.SHA)
		return nil
	case "import":
		if *file == "" {
			return fmt.Errorf("请指定 --file <bench-history.json>")
		}
		n, err := engine.ImportBenchFile(st, dir, *file)
		if err != nil {
			return err
		}
		fmt.Printf("[catscoop] 已导入 %d 条性能基准记录\n", n)
		return nil
	default:
		return fmt.Errorf("未知 bench 子命令：%s（支持 record / import）", sub)
	}
}

func runCI(args []string) error {
	if len(args) == 0 || args[0] != "sync" {
		return fmt.Errorf("用法：catscoop ci sync [dir] [--limit 60] [--data ~/.catscoop/catscoop.db]")
	}
	fs := flag.NewFlagSet("ci", flag.ExitOnError)
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	limit := fs.Int("limit", 60, "max workflow runs to fetch")
	_ = parseFlexible(fs, args[1:])
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := engine.SyncGitHubCI(st, dir, *limit)
	if err != nil {
		return err
	}
	fmt.Printf("[catscoop] 已同步 %d 条 GitHub Actions CI 耗时记录\n", n)
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7390", "HTTP listen address")
	limit := fs.Int("limit", 200, "max commits when scanning startup repos")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	token := fs.String("token", strings.TrimSpace(os.Getenv("CATSCOOP_TOKEN")), "optional Bearer token protecting CI ingest APIs")
	_ = parseFlexible(fs, args)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败：%w（如需分享给他人，推荐改用 `catscoop export <仓> --out report.html` 导出单文件报告）", *addr, err)
	}
	defer ln.Close()

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if dirs := fs.Args(); len(dirs) > 0 {
		go func() {
			for _, d := range dirs {
				stats, err := engine.ScanRepoHistory(st, d, engine.ScanOptions{Limit: *limit})
				if err != nil {
					fmt.Fprintf(os.Stderr, "[catscoop] 跳过 %s：%v\n", d, err)
					continue
				}
				fmt.Printf("[catscoop] 已就绪 %s（%d commits，新解析 %d / 缓存 %d，%.1fms）\n",
					stats.RepoID, stats.Commits, stats.BlobsParsed, stats.BlobsCached, stats.ElapsedMs)
			}
		}()
	}

	srv := server.New(st, version).WithAuthToken(*token)
	fmt.Printf("[catscoop] 只读预览已启动：http://%s（数据：%s）\n", ln.Addr().String(), *dbPath)
	return http.Serve(ln, srv.Handler())
}
