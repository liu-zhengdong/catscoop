package engine

// AgentSkillMarkdown is the built-in co-building & RSI skill printed by `catscoop skill`.
const AgentSkillMarkdown = `---
name: catscoop
description: >-
  用 CatScoop（铲屎官）与人类共建领域指标、自定义探针、单向棘轮门禁、声明式专属看板，并开展工程防腐化 RSI（递归自进化）。
  当用户反馈需要跟踪自定义指标、定制看板视角、收紧质量红线，或让 Agent 基于物理尺子重构瘦身时使用。
---

# CatScoop（铲屎官）人机共建与 RSI 协议

CatScoop 内核提供 Go / TypeScript·React / Java 的零编译 AST 底座、Git 历史缓存、单向棘轮与动态工作台。
你不需要修改 CatScoop 源码，只需在目标仓库维护纯文本 ` + "`.catscoop.json`" + ` 与 ` + "`.catscoop.ratchet.json`" + `，就能按用户反馈即时组合指标、拼出新看板，并用同一把物理尺子推进瘦身演进。

## 1. 常用 CLI 原语

` + "```sh" + `
catscoop query [dir]                                # 查当前结构/自定义指标与棘轮余量（JSON）
catscoop hotspots [dir] --json                      # 查 AST 红线、复杂度病灶、巨石与重复
catscoop targets [dir] [--top 12] [--json]          # 确定性输出最高杠杆重构靶点
catscoop judge [dir] --against main [--json]        # 对比基线客观裁决 PROMOTE(0) / REJECT(1) / NOOP(2)
catscoop check [dir] [--ci|--local] [--base origin/main] [--format text|json|markdown|github] [--summary-file path] [--push url]
catscoop ratchet [dir] [--init]                     # 初始化或单向收紧棘轮基线（只许变好）
catscoop ratchet install-driver [dir]               # 一键配置 Git 无冲突单调合并驱动
catscoop ratchet merge <base> <ours> <theirs>       # 三方单调合并棘轮文件（供 Git %O %A %B 调用）
catscoop probe run [dir] --save                     # 单独跑自定义探针并落库到当前 commit
catscoop metric push [dir] key=val [key2=val2...]   # 推入外部实测指标（包体/冷启/评测分等）
catscoop scan [dir] [--limit 200]                   # 增量回放 Git 历史并执行 HEAD 探针
catscoop serve [dir]                                # 启动动态工作台（改 .catscoop.json 刷新即生效）
` + "```" + `

## 2. 响应用户反馈的三板斧

### A. 组合派生指标（零脚本、自动回填全部历史曲线）
在仓库根目录 ` + "`.catscoop.json`" + ` 的 ` + "`metrics`" + ` 中加一条 ` + "`expr`" + `（支持 ` + "`+ - * / ( )`" + ` 与 ` + "`min/max/abs/round`" + `，可引用任意内置指标如 ` + "`bizLoc, testLoc, totalLoc, testCases, testRatio, branches, depEdges, surface, routes, tables, complexity, couplingEdges, cycleNodes, cycleRate, hardFindings, warnFindings, debtMarkers, dupLines, dupRate, bootKB, cogTokK, mass20, churnRate, reworkRate, ciSec`" + ` 以及自定义探针指标）：

` + "```json" + `
{
  "key": "testDensity",
  "name": "千行测试密度",
  "short": "测试密度",
  "unit": "/kLOC",
  "direction": "higher",
  "expr": "testCases / max(bizLoc / 1000, 0.1)",
  "ratchet": true
}
` + "```" + `

### B. 新增自定义探针（优先用跨平台内置探针，复杂逻辑再用脚本）
在 ` + "`.catscoop.json`" + ` 的 ` + "`probes`" + ` 中声明：
- **跨平台纯 Go 内置探针**（Mac / Linux / Windows 零依赖一致运行）：` + "`kind: \"glob_size\"`" + `（算包体/文档体积，` + "`unit: bytes|kb|mb`" + `，` + "`missingOk: false`" + ` 未构建自动跳过）或 ` + "`kind: \"file_count\"`" + `（数匹配文件数）；均支持 ` + "`stage: \"local\"|\"ci\"|\"both\"`" + ` 分档。
- **自定义命令探针**（` + "`kind: \"cmd\"`" + `，支持可选 ` + "`cmdWin`" + `）：任意脚本只要往 stdout 输出标准 JSON 即可同时产出指标与代码定位病灶：

` + "```json" + `
{
  "metrics": { "bundleJsKB": 309.7, "txNested": 0 },
  "findings": [
    { "rule": "spring/tx-nested", "severity": "hard", "file": "src/OrderService.java", "line": 42, "detail": "事务嵌套" }
  ]
}
` + "```" + `

### C. 为用户拼出专属看板（声明式仓位，刷新即出）
在 ` + "`.catscoop.json`" + ` 的 ` + "`views`" + `（或拆分到 ` + "`.catscoop/views/<id>.json`" + `）里组合 4 种原生积木：
- ` + "`kpi_strip`" + `：` + "`metrics`" + ` 填入 2–6 个内置或自定义指标 key
- ` + "`trend_chart`" + `：` + "`title`, `subtitle`, `metrics`" + `（可切换折线）与可选 ` + "`compare`" + `
- ` + "`findings`" + `：` + "`title`, `rulePrefix`, `pathPrefix`, `lang`, `severity`" + `
- ` + "`hotspots`" + `：` + "`title`, `tab` (`hotspots`|`monoliths`|`subsystems`|`duplicates`), `pathPrefix`, `lang`, `limit`" + `

## 3. 棘轮与 RSI 纪律

1. **只紧不松 & 防多人冲突**：绝不通过手动调大 ` + "`.catscoop.ratchet.json`" + ` 躲避红灯；普通开发 PR 对棘轮只读不写，合入 ` + "`main`" + ` 后由单线流水线自动收紧；本机多 worktree 并行可运行 ` + "`catscoop ratchet install-driver`" + ` 启用三方单调无冲突合并驱动。
2. **反馈即升尺**：用户每指出一类漏网隐患，优先沉淀为一条探针 + ` + "`ratchet: true`" + `（或 ` + "`severity: hard`" + ` 发现），确保换下一只 Agent 也能被同一把尺子兜住。
3. **三步自动演进闭环**：
   - 选题：跑 ` + "`catscoop targets --json`" + ` 挑最高杠杆靶点（硬红线 > 棘轮贴线 > 警告/重复 > 复杂病灶）；
   - 改造：在独立分支动手重构并跑通项目单测；
   - 裁决：跑 ` + "`catscoop judge --against main`" + `（` + "`PROMOTE`" + ` 退出码 0 → 合入并 ` + "`catscoop ratchet`" + ` 锁死新高度；` + "`REJECT`" + ` 退出码 1 或 ` + "`NOOP`" + ` 退出码 2 → 记录死因并丢弃实验分支）。
`
