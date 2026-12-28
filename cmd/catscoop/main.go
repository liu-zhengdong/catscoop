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
	case "scan":
		err = runScan(args)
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
	fmt.Print(`CatScoop（铲屎官）— Go / TypeScript·React / Java 多语言 AST 防腐化工作台

用法:
  catscoop check    [dir] [--ratchet-file .catscoop.ratchet.json] [--json]
  catscoop ratchet  [dir] [--init] [--ratchet-file .catscoop.ratchet.json]
  catscoop hotspots [dir] [--top 15] [--lang all|go|ts|java] [--json]
  catscoop scan     [dir...] [--limit 200] [--force] [--data ~/.catscoop/catscoop.db]
  catscoop serve    [dir...] [--addr 127.0.0.1:7390] [--limit 200] [--data ~/.catscoop/catscoop.db]
`)
}

func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}

	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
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
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"metrics": scan.Metrics,
			"result":  res,
		}, "", "  ")
		fmt.Println(string(b))
	} else {
		status := "PASS"
		if !res.Passed {
			status = "FAIL"
		}
		fmt.Printf("[catscoop] %s (%.1fms) · 文件 %d (%d LOC) · AST红线 %d · 净耦合 %d · 环节点 %d · 重复率 %.1f%% · 债务 %d\n",
			status, scan.ElapsedMs, scan.Metrics.BizFiles, scan.Metrics.BizLOC,
			scan.Metrics.HardFindings, scan.Metrics.NetCouplingEdges, scan.Metrics.CycleNodes,
			scan.Metrics.DupRate, scan.Metrics.DebtMarkers)
		for _, v := range res.Violations {
			fmt.Printf("  FAIL [%s] %s\n", v.Rule, v.Message)
		}
		for _, imp := range res.Improvements {
			fmt.Printf("  UP   %s\n", imp)
		}
		if len(res.Improvements) > 0 && res.Passed {
			fmt.Println("  提示：运行 `catscoop ratchet` 可单向收紧基线")
		}
	}
	if !res.Passed {
		os.Exit(1)
	}
	return nil
}

func runRatchet(args []string) error {
	fs := flag.NewFlagSet("ratchet", flag.ExitOnError)
	ratchetFile := fs.String("ratchet-file", engine.DefaultRatchetFile, "ratchet baseline JSON path")
	initMode := fs.Bool("init", false, "initialize ratchet baseline")
	_ = fs.Parse(args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}

	scan, err := engine.ScanWorkspace(dir)
	if err != nil {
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
	langFilter := fs.String("lang", "all", "filter language: all|go|ts|java")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)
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
		if l == "tsx" {
			l = "ts"
		}
		return l == lf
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
			"metrics":    scan.Metrics,
			"findings":   findings,
			"hotspots":   hotspots,
			"monoliths":  monoliths,
			"duplicates": scan.Duplicates,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Printf("CatScoop 病灶雷达 · %s (%.1fms)\n", scan.RootDir, scan.ElapsedMs)
	fmt.Printf("  语言 %v | 业务 %d 文件 (%d LOC) | 表面积 %d (路由 %d · 表 %d) | 净耦合 %d (环 %d) | AST 红线 %d / 警告 %d | 重复 %.1f%%\n",
		scan.DetectedLangs, scan.Metrics.BizFiles, scan.Metrics.BizLOC, scan.Metrics.Surface,
		scan.Metrics.Routes, scan.Metrics.Tables, scan.Metrics.NetCouplingEdges, scan.Metrics.CycleNodes,
		scan.Metrics.HardFindings, scan.Metrics.WarnFindings, scan.Metrics.DupRate)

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
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	name := fs.String("name", "", "optional repo display name (single repo only)")
	_ = fs.Parse(args)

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
			Limit: *limit,
			Force: *force,
			Name:  n,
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

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7390", "HTTP listen address")
	limit := fs.Int("limit", 200, "max commits when scanning startup repos")
	dbPath := fs.String("data", defaultDBPath(), "SQLite database path")
	_ = fs.Parse(args)

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	for _, d := range fs.Args() {
		stats, err := engine.ScanRepoHistory(st, d, engine.ScanOptions{Limit: *limit})
		if err != nil {
			fmt.Fprintf(os.Stderr, "[catscoop] 跳过 %s：%v\n", d, err)
			continue
		}
		fmt.Printf("[catscoop] 已就绪 %s（%d commits，新解析 %d / 缓存 %d，%.1fms）\n",
			stats.RepoID, stats.Commits, stats.BlobsParsed, stats.BlobsCached, stats.ElapsedMs)
	}

	srv := server.New(st, version)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Printf("[catscoop] 铲屎官工作台已启动：http://%s（数据：%s）\n", ln.Addr().String(), *dbPath)
	return http.Serve(ln, srv.Handler())
}
