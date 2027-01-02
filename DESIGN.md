# CatScoop（铲屎官）架构设计

## 愿景与定位

CatScoop 是面向 **人机共建与 RSI（递归自进化）** 的工程度量 CLI 与自托管工作台（纯 Go 零 CGO + SQLite WAL + 内嵌 React 前端）。

传统静态分析工具（SonarQube 等）把规则与页面写死，换一个业务场景就改不动；通用 BI（Grafana 等）过于沉重且与 Git / 代码结构脱节；而让 Agent 临时写一次性脚本和静态页面，换会话即遗忘、无历史曲线也无物理门禁。

CatScoop 将边界切在最薄的四个正交原语上：
1. **多语言 AST 底座**：内置 Go / TypeScript·React·Vue·ArkTS / Java / Python / Rust / Swift / C·C++·CUDA·AscendC 零编译结构分析、拓扑图、循环依赖、AST 红线、基准与 CI 时序（含 GPU/NPU 设备热核识别与可选 `newKernelFuncMaxLoc` 独立棘轮）。
2. **自定义指标与探针（`.catscoop.json`）**：形成「派生与时序窗口公式（`prev/base/delta/avg`）→ 零脚本纯内存 IR 查询与架构边界守卫（`ir_query` / `dep_guard`，全历史自动回放）→ 跨平台产物探针与外部命令探针（支持 `input:"ir"` stdin 喂入 `FileIR+Topology`、`repeat` 多次采样中位数、实体级 `items` 输出与 `metric push` 打点）」三档完整指标基建，与内置指标同路径进入曲线与病灶表。
3. **单向物理棘轮（`.catscoop.ratchet.json`）**：内置结构指标、自定义标量指标与自定义实体级指标（`items` 存量豁免 + `itemLimit` 新实体红线 + `bufferPct` 相对噪声容差）共享同一单向门禁与三方无冲突单调合并驱动，充当 Agent 递归自进化（RSI）的客观尺子。
4. **声明式看板、自定义场景引导与自检协议**：通过 `.catscoop.json` / `.catscoop/views/*.json` 组合内置渲染积木零编译动态长出专属监控仓；通过 `.catscoop.json` 的 `guides`（或 `.catscoop/guides/*.json` 与 `hintFile` 外链 Markdown）自定义各场景给 Agent 的提示词——支持覆写/禁用内置 6 类引导、按规则（`match`）/路径（`paths`）/指标条件（`when`）触发，以及用 `on: ["prompt"]` 或 `id: "targets-prompt"` 定制 `targets --prompt` 的约束段落与整段模板；通过 `catscoop schema --json`、`catscoop probe verify` 与 `catscoop skill` 完成菜单自发现、配置自检与协议交付。

## 调用方用法

```sh
# 1. 本地测试 / 流水线统一单向棘轮门禁（自动识别 CI=true，支持跨平台探针、PR 增量与推看板）
catscoop check    [dir] [--ci|--local] [--base origin/main] [--format text|json|markdown|github] [--summary-file path] [--push url]
catscoop ratchet  [dir] [--init] [--ci|--local]

# 2. RSI 递归自进化客观裁决与自动选题（纯内存扫描基线 ref，不污染工作区）
catscoop targets  [dir] [--top 12] [--min-severity hard|warn|info] [--prompt] [--exit-if-empty] [--json]
catscoop judge    [dir] --against main [--format text|json|markdown]  # 退出码: 0=PROMOTE 1=REJECT 2=NOOP
catscoop prove    [dir] [--limit 300] [--horizon 50] [--min-add 10] [--since auto|<ref|YYYY-MM-DD>] [--format text|json|markdown]

# 3. 自定义探针、尺子体检、菜单导出与外部打点
catscoop schema     [dir] [--json]
catscoop probe run  [dir] [--save] [--commit HEAD]
catscoop probe verify [dir] [--runs 2] [--strict] [--json]
catscoop metric push [dir] binary_mb=18.2 cold_start_ms=420 [--commit HEAD]
catscoop query      [dir] [--range 60]
catscoop skill      [--install [dir]]

# 4. 历史回放、基准/CI 同步与动态工作台
catscoop scan   [dir...] [--limit 200]
catscoop bench  record|import [dir] [--file bench-history.json]
catscoop ci     sync [dir] [--limit 60]
catscoop export [dir...] --out dist/health [--bench-file path] [--ci-cache path] [--ci-sync]
catscoop serve  [dir...] [--addr 127.0.0.1:7390] [--data ~/.catscoop/catscoop.db]
```

## 仓库共建契约（`.catscoop.json`）

仓库根目录可选放置 `.catscoop.json`（视图亦可拆至 `.catscoop/views/*.json`，按文件名排序合并）：

```json
{
  "version": 1,
  "metrics": [
    {
      "key": "testDensity",
      "name": "千行测试密度",
      "short": "测试密度",
      "unit": "/kLOC",
      "direction": "higher",
      "expr": "testCases / max(bizLoc / 1000, 0.1)",
      "ratchet": true
    },
    {
      "key": "bundleJsKB",
      "name": "前端 JS 包体",
      "short": "JS 包体",
      "unit": "KB",
      "direction": "lower",
      "threshold": 400,
      "ratchet": true
    }
  ],
  "probes": [
    {
      "id": "web-bundle",
      "kind": "glob_size",
      "metric": "bundleJsKB",
      "paths": ["web/dist/assets/*.js"],
      "unit": "kb",
      "missingOk": false,
      "stage": "both",
      "runOn": "both"
    }
  ],
  "views": [
    {
      "id": "quality",
      "title": "质量洞察",
      "subtitle": "自定义派生指标与探针组合视图",
      "blocks": [
        { "type": "kpi_strip", "metrics": ["testDensity", "bundleJsKB", "complexity", "churnRate"] },
        { "type": "trend_chart", "title": "关键指标演化", "metrics": ["testDensity", "bundleJsKB", "branches"] },
        { "type": "findings", "title": "规则与探针发现", "rulePrefix": "" },
        { "type": "hotspots", "title": "高频病灶", "tab": "hotspots", "limit": 20 }
      ]
    }
  ]
}
```

可执行探针遵循最小 stdout JSON 协议：

```json
{
  "metrics": { "bundleJsKB": 309.7 },
  "findings": [
    { "rule": "bundle/oversize", "severity": "warn", "file": "web/dist/app.js", "line": 1, "detail": "..." }
  ]
}
```

## 系统形状

```text
cmd/catscoop/            # 单二进制入口：check | ratchet | hotspots | probe | metric | query | skill | scan | bench | ci | serve
internal/
├── lang/                # 语言注册表 + 统一 FileIR（所有语言输出同构摘要）
│   ├── golang/          # go/parser + go/ast 原生分析与性能红线
│   ├── tsreact/         # gotreesitter(ts/tsx) + React/Vue/ArkTS 分析
│   ├── java/            # gotreesitter(java) + Spring/JPA 分层、循环DAO、事务、宽实体
│   ├── python/          # gotreesitter(python) + 路由、可变默认参数与异常红线
│   ├── rust/            # gotreesitter(rust) + crate 拓扑、#[cfg(test)] 与 todo! 红线
│   ├── swift/           # gotreesitter(swift) + 模块拓扑、force-try 与空 catch 红线
│   └── cpp/             # 纯 Go 零依赖 C/C++/CUDA/AscendC 词法结构扫描器（#include 拓扑、宏/限定符与设备热核识别）
├── graph/               # 语言无关图与度量：模块拓扑、Tarjan 环、分层越权、归一化查重、复杂度指数
├── store/               # SQLite WAL：repos / blob_ir / commits / repo_snapshots / bench_runs / ci_runs / custom_metrics
├── engine/              # Git 增量回放、并发解析、单向棘轮、.catscoop.json 规约、安全公式求值、跨平台探针、CI 报告/推送、Agent 协议
└── server/              # 分片 REST API（实时叠加 custom_metrics/公式/声明式视图、POST /api/ingest 与可选 Bearer 鉴权）+ embed 前端
web/                     # React 19 + TypeScript + Vite + Lucide（统一指标目录 + 内置三仓 + CustomCabin 积木渲染器）
```

### 关键不变量

1. **统一结构与指标主路径**：内置 AST 指标、派生公式指标与外部探针指标共享同一指标命名空间、历史曲线（`CommitMetrics.Custom`）、单向棘轮（`.catscoop.ratchet.json`）与前端渲染组件，无双轨实现。
2. **零代码执行实时重载视图**：`catscoop serve` 读取 `.catscoop.json` 的公式与声明式视图为纯 JSON 解析（不执行外部命令），Agent 修改配置文件后浏览器刷新即见新看板；外部 shell 探针仅在显式 CLI（`check` / `probe run` / `scan`）执行，防止 Web 侧意外触发不可信脚本。
3. **安全确定性公式引擎**：派生公式使用无副作用的递归下降算术解析器（`+ - * / ( )`、`min/max/abs/round` 与历史窗口函数 `prev/base/delta/avg`），除零安全兜底，无 `eval` 与图灵完备 DSL 负担。
4. **内容寻址 Blob 缓存与分片加载**：`blob_ir(analyzer_ver, blob_sha)` 按 Git 哈希持久化；前端按仓、按模块、按分页拉取，避免巨石 JSON 阻塞首屏。
5. **纯 Go 零 CGO**：标准库 `go/parser` + `gotreesitter`（`grammar_subset` 构建标签）+ `modernc.org/sqlite`，一条命令交叉编译 macOS / Linux / Windows 单二进制。

## 选型取舍与接受的代价

- **选择声明式 JSON 视图 + Unix 探针管道，否决 WASM 插件 SDK 与网页拖拽 BI 编辑器**：换取 Agent 10–30 行纯文本即可组合新指标和新看板、零编译、天然随 Git 版本演进的极简协作体验。
- **选择统一 `FileIR` + `blob_ir` 缓存**，否决按语言分表存完整 AST，避免 schema 随语言膨胀。
- **接受语法级 AST 探针的静态边界**：不做编译期全程序类型推导，换取零编译依赖、毫秒级扫描与数百提交历史回放；领域深度检查交由项目自定义探针补齐，并通过 `// catscoop:allow <reason>` 支持显式豁免。
