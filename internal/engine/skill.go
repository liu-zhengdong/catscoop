package engine

// AgentSkillMarkdown is the built-in co-building & RSI skill printed by `catscoop skill`.
const AgentSkillMarkdown = `---
name: catscoop
description: >-
  用 CatScoop（铲屎官）与人类共建领域指标、结构查询与依赖边界守卫、自定义探针、单向棘轮门禁、声明式专属看板，并开展工程防腐化 RSI（递归自进化）。
  当用户反馈需要跟踪自定义指标、定制看板视角、收紧质量红线，或让 Agent 基于物理尺子重构瘦身时使用。
---

# CatScoop（铲屎官）人机共建与 RSI 协议

CatScoop 内核提供 Go / TypeScript·React / Java 的零编译 AST 底座、Git 历史缓存、单向棘轮与动态工作台。
你不需要修改 CatScoop 源码，只需在目标仓库维护纯文本 ` + "`.catscoop.json`" + ` 与 ` + "`.catscoop.ratchet.json`" + `，就能按用户反馈即时组合任意指标、拼出新看板，并用同一把物理尺子推进瘦身演进。

## 1. 常用 CLI 原语

` + "```sh" + `
catscoop schema [dir] --json                        # 第一步必跑：查当前仓真实模块、内置标量、IR 字段与探针菜单
catscoop query [dir]                                # 查当前结构/自定义指标、实体明细与棘轮余量（JSON）
catscoop hotspots [dir] --json                      # 查 AST 红线、复杂度病灶、巨石与重复
catscoop targets [dir] [--top 12] [--min-severity hard|warn|info] [--prompt] [--exit-if-empty] [--json] # 确定性输出高杠杆靶点与即用减法提示词
catscoop judge [dir] --against main [--json]        # 对比基线客观裁决 PROMOTE(0) / REJECT(1) / NOOP(2)
catscoop check [dir] [--ci|--local] [--base origin/main] [--format text|json|markdown|github] [--summary-file path] [--push url]
catscoop ratchet [dir] [--init]                     # 初始化或单向收紧棘轮基线（支持标量与实体级存量豁免）
catscoop ratchet install-driver [dir]               # 一键配置 Git 无冲突单调合并驱动
catscoop probe run [dir] --save                     # 跑自定义探针并落库到当前 commit
catscoop probe verify [dir] [--runs 2] [--strict]   # 尺子体检：测公式语法、确定性漂移、本地耗时与元数据闭环
catscoop metric push [dir] key=val [key2=val2...]   # 推入外部实测指标（包体/冷启/评测分等）
catscoop scan [dir] [--limit 200]                   # 增量回放 Git 历史（ir_query/dep_guard 自动全历史回放）
catscoop serve [dir]                                # 启动动态工作台（改 .catscoop.json 刷新即生效）
` + "```" + `

## 2. 构造任意指标的 3 级阶梯（写配置前先跑 ` + "`catscoop schema --json`" + `）

### A. 派生与时序窗口公式（零脚本、自动回填全部历史）
在 ` + "`.catscoop.json`" + ` 的 ` + "`metrics`" + ` 中写 ` + "`expr`" + `：
- 单点算术：` + "`+ - * / ( )`" + ` 与 ` + "`min / max / abs / round`" + `（可用于单点 ` + "`check`" + ` / ` + "`ratchet`" + `）
- 历史窗口：` + "`prev(k)`" + `、` + "`base(k)`" + `、` + "`delta(k, n)`" + `、` + "`avg(k, n)`" + `（支持跨 commit 链式派生，如 ` + "`delta(branchDensity, 20)`" + `、` + "`avg(ciSec, 10)`" + `）

### B. 零脚本 IR 结构查询 & 架构边界守卫（纯内存吃缓存 · 全历史回放 · Judge 自动双端对账）
优先使用这两类内置纯内存探针，**绝不为了查代码结构写脆弱正则脚本**：
- **` + "`ir_query`" + `**：按 ` + "`paths / exclude / lang / module / scope(biz|test|all)`" + ` 过滤已解析的 ` + "`FileIR`" + ` 与模块拓扑，对 ` + "`field`" + `（` + "`loc, kb, branches, funcLoc, funcBranches, hookStateTotal, hookEffects, testCases, findings, modFanIn, modNetOut...`" + `）按 ` + "`min`" + ` 过滤后做 ` + "`agg(sum|count|max|avg|p95)`" + `；加上 ` + "`groupBy: \"file\"|\"module\"`" + ` 自动输出实体级明细并支持存量豁免棘轮！
- **` + "`dep_guard`" + `**：声明 ` + "`from`" + ` 与 ` + "`forbid`" + `（匹配文件路径/模块名/外部包 import），直接产出违规边数指标 + 精确代码 ` + "`findings`" + `。

### C. 外部命令探针与打点（图灵完备兜底 + IR Stdin + 降噪采样 + 实体级棘轮）
- **跨平台内置产物探针**：` + "`glob_size`" + `、` + "`file_count`" + `、` + "`web_entry_gzip`" + `。
- **任意外部命令（` + "`kind: \"cmd\"`" + `）**：
  - 声明 ` + "`input: \"ir\"`" + ` 可直接从 stdin 读取已解析的 ` + "`{rootDir, metrics, topology, files}`" + ` JSON，免重造解析器；
  - 对含噪指标（耗时/内存/评测分）配 ` + "`repeat: 3`" + `（自动多次采样取中位数）+ 指标侧 ` + "`ratchetBufferPct: 5`" + `（相对容差防抖动误杀）；
  - 输出可选 ` + "`items: {\"metricKey\": {\"entityA\": 42}}`" + `，配合指标 ` + "`threshold`" + ` + ` + "`ratchet: true`" + ` 自动开启「老实体冻住、新实体严守红线」的实体级棘轮：

` + "```json" + `
{
  "metrics": { "routeMaxKB": 62.4 },
  "items": { "routeMaxKB": { "/api/overview": 62.4, "/api/evo": 14.2 } },
  "findings": [
    { "rule": "api/oversize", "severity": "warn", "file": "internal/server/server.go", "line": 250, "detail": "响应偏大" }
  ]
}
` + "```" + `

### D. 拼出专属看板（声明式仓位，刷新即出）
在 ` + "`.catscoop.json`" + ` 的 ` + "`views`" + `（或 ` + "`.catscoop/views/<id>.json`" + `）组合 ` + "`kpi_strip`" + `、` + "`trend_chart`" + `、` + "`findings`" + `、` + "`hotspots`" + `。

## 3. 棘轮、体检与 RSI 纪律

1. **改完配置先体检**：新增或调整任何指标/探针后，必跑 ` + "`catscoop probe verify`" + ` 核验公式无误、确定性零漂移（或已配 ` + "`repeat`" + `/` + "`ratchetBufferPct`" + `）、本地探针不拖慢 ` + "`check`" + `。
2. **只紧不松 & 防多人冲突**：绝不手动调宽 ` + "`.catscoop.ratchet.json`" + ` 躲避红灯；普通开发 PR 对棘轮只读不写，本机多 worktree 并行启用 ` + "`catscoop ratchet install-driver`" + `。
3. **三步自动演进与场景引导闭环**：` + "`catscoop check`" + ` / ` + "`targets`" + ` / ` + "`judge`" + ` 在命中腐化问题时会自动附带去重后的减法引导（` + "`.catscoop.json`" + ` 的 ` + "`metrics`" + ` / ` + "`probes`" + ` 支持可选 ` + "`guide`" + ` 字段自定义领域引导，全绿静默零噪音）；定时巡检可直接用 ` + "`catscoop targets --min-severity warn --prompt --exit-if-empty`" + `（无事退出码 1 静默，有事直接吐出可喂给 Agent 的治理提示词），改完跑 ` + "`catscoop judge --against main`" + ` 客观裁决（` + "`PROMOTE`" + ` 退出码 0 后合入并 ` + "`catscoop ratchet`" + ` 锁死新高度）。
`
