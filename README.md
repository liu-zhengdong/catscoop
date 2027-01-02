# CatScoop · 铲屎官

> **面向人机共建与 RSI（递归自进化）的工程度量 CLI 与自托管动态工作台。**
> 纯 Go 零 CGO 单二进制 · Go / TypeScript·React·Vue·ArkTS / Java / Python / Rust / Swift / C·C++·CUDA·AscendC · 自定义探针与派生公式 · 单向棘轮门禁 · 声明式专属看板

AI 辅助开发与高频迭代下，代码库真正的杀手往往不是单行语法报错，而是数周内悄悄堆积的**系统性腐化**：巨石文件、跨层耦合、循环依赖、短期反复返工，以及业务场景独有的退化隐患（包体膨胀、冷启变慢、事务嵌套、提示词税暴涨）。

**CatScoop（铲屎官）**把**多语言 AST 底座**、**单向物理棘轮（Ratchet）**与**可组合动态工作台**打包进一个 ~18 MB 单二进制：开箱即用监控工程结构、性能基准与进化闭环；更关键的是，用户只管提业务反馈，任何编码 Agent（Claude Code / Codex / AGY / Cursor）只需维护纯文本 `.catscoop.json`，即可零编译为你**组合派生指标、接入任意语言探针、锁进棘轮红线、拼出专属看板**，并以此作为客观尺子反复推进代码自进化。

---

## 核心能力

- **开箱即用的三仓观测台**：
  - **工程结构仓**：6 张核心 KPI + 9 项复杂度细项 + 5 项守恒量、连续提交者头像锚点趋势图、两层模块耦合拓扑下钻、5 切页热点（AST 红线 / 复杂度病灶 / 子系统增速 / 巨石文件 / 跨文件重复）。
  - **性能基准仓**：Go / Web 混合基准几何均值指数、任意提交对比与热路径明细（`catscoop bench record|import`）。
  - **进化闭环仓**：棘轮豁免余量条、确定性下一进化靶点 Top 12、高频修复热点与 AST 规则命中分布。
- **人机共建完整指标基建（零编译、全文本随 Git 演进）**：
  - **派生与时序窗口公式**：在 `.catscoop.json` 中用安全公式（`+ - * / ( )` + `min/max/abs/round` + 历史窗口 `prev/base/delta/avg`）组合已有指标，**自动回填全部历史提交曲线**。
  - **零脚本纯内存 IR 查询与架构边界守卫**：内置 `ir_query`（按路径/语言/模块/阈值对已解析 `FileIR` 与拓扑做 `sum/count/max/avg/p95` 聚合与 `groupBy` 实体拆分）和 `dep_guard`（声明式架构禁连边，直出指标与 `findings`），复用 `blob_ir` 缓存自动全历史回放，`judge --against` 纯内存双端对账。
  - **跨平台产物探针、IR 管道、降噪与实体级棘轮**：内置 `glob_size` / `file_count` / `web_entry_gzip`；`cmd` 探针支持 `input: "ir"` 直接从 stdin 读取已解析 `FileIR + Topology` JSON、`repeat: N` 多次采样取中位数、`ratchetBufferPct` 相对容差，以及返回 `items` 开启「老实体冻住、新实体卡线」的实体级存量豁免棘轮（兼容三方无冲突单调合并）。
  - **菜单自发现 & 尺子体检**：`catscoop schema --json` 吐出当前仓真实模块、内置标量、IR 字段与探针原语；`catscoop probe verify` 连跑检验公式合法性、确定性漂移与本地耗时预算，防止造出慢或飘的假尺子。
  - **本机 + 流水线双端合一**：开发者本机 `catscoop check` 毫秒级离线零污染；流水线跑 `catscoop check --ci --format github --base origin/main --summary-file "$GITHUB_STEP_SUMMARY" --push "$CATSCOOP_URL"`，同时给出 PR 行级标红、Markdown 摘要并把指标与 CI 耗时回传团队自托管看板（支持 `CATSCOOP_TOKEN` Bearer 鉴权）。
  - **声明式专属看板**：通过 `.catscoop.json`（或 `.catscoop/views/*.json`）组合 `kpi_strip`、`trend_chart`、`findings`、`hotspots` 原生积木，刷新页面顶栏立刻长出新监控仓。
  - **一键交付 Agent 协议**：`catscoop skill --install` 将共建与 RSI 操作规约写入 `.agents/skills/catscoop/SKILL.md`，任何编码 Agent 读完即会按用户反馈加指标、拼看板、跑棘轮。
  - **可自定义场景引导提示词与客观裁决**：`catscoop check` / `targets` / `judge` 在命中腐化问题或自定义场景时即时附带去重引导（全绿且无自定义条件命中时零噪音）；在 `.catscoop.json` 的 `guides`（或 `.catscoop/guides/*.json` 与 `hintFile` 外链 Markdown）中可覆写/禁用内置 6 类引导，按 `match`（规则/指标通配符）、`paths`（高危目录 glob）、`when`（指标条件如 `branchDensity > 15.5`）触发，并用 `on: ["prompt"]` 或 `id: "targets-prompt"` 定制 `targets --prompt` 的项目铁律或整段模板；`catscoop targets --prompt --min-severity warn --exit-if-empty` 无事静默退出（退出码 1）、有事直出治理提示词；`catscoop judge --against <ref>` 纯内存对账给出 `PROMOTE (0)` / `REJECT (1)` / `NOOP (2)` 硬裁决。
- **零编译依赖真 AST + 单向棘轮**：
  - **Go**（`go/parser`）+ **TypeScript·React·Vue·ArkTS / Java / Python / Rust / Swift**（纯 Go `gotreesitter`）+ **C / C++ / CUDA / AscendC**（纯 Go 零依赖词法结构扫描器，覆盖 `.c/.cc/.cpp/.cxx/.h/.hh/.hpp/.hxx/.cu/.cuh/.asc`），零 CGO 交叉编译 macOS / Linux / Windows；
  - **设备热核不误伤**：自动识别 `__global__` / `__aicore__` / `__device__` / `__simd_vf__` / `__simd_callee__` 及其宏别名修饰的 GPU/NPU 热核函数，默认豁免于业务侧 `newFuncMaxLoc`（避免强拆热循环导致寄存器溢出或流水线断裂），按需可在 `.catscoop.ratchet.json` 中配置 `limits.newKernelFuncMaxLoc` 单独锁线；
  - **单向棘轮**：锁定老仓库水位「只许变好、退步硬拦」，内置结构指标与自定义指标共享同一门禁；
  - **SQLite WAL Blob 缓存 + 按需分片 API**：未改动文件零重复解析，大仓首屏毫秒级响应。

---

## 内置 AST 专项防腐化探针

| 语言 | 规则 ID | 级别 | 检测内容 |
|---|---|---|---|
| **Go** | `go/loop-sql-query` | `hard` | 循环内调用 `.Query/.QueryContext/.QueryRow`（N+1 查询） |
| **Go** | `go/loop-regexp-compile` | `hard` | 循环内反复 `regexp.Compile/MustCompile`（自动跳过包初始化） |
| **Go** | `go/ticker-no-stop` | `hard` | `time.NewTicker` 缺少配对 `Stop()` 释放 |
| **Go** | `go/loop-subprocess` | `hard` | 循环内反复拉起外部子进程 |
| **Go** | `go/loop-string-concat` | `warn` | 循环内 `string +=` 拼接（建议改用 `strings.Builder`） |
| **Go** | `go/serial-test` | `info` | 可并行单元测试缺少 `t.Parallel()` |
| **TS·React** | `react/effect-no-cleanup` | `hard` | `useEffect` 注册监听/定时器/Observer 缺少清理 `return` |
| **TS·React** | `react/state-overload` | `warn` | 单组件/Hook 含 ≥25 个 `useState` + `useRef` |
| **TS·React** | `ts/barrel-star-reexport` | `warn` | 桶文件含 ≥3 条 `export *` 再导出 |
| **TS·React** | `ts/explicit-any-cluster` | `info` | 单文件含 ≥6 处显式 `any` 类型 |
| **Java·Spring** | `java/loop-dao-call` | `hard` | 循环内调用 `*Mapper`/`*Repository`/`*Dao`（N+1 读写放大） |
| **Java·Spring** | `java/controller-direct-dao` | `hard` | `@Controller`/`@RestController` 越过 Service 层直接依赖持久层 |
| **Java·Spring** | `java/tx-non-public` | `hard` | 具体类非 `public` 方法标注 `@Transactional`（Spring AOP 静默失效） |
| **Java·Spring** | `java/tx-no-rollback` | `warn` | `@Transactional` 未显式声明 `rollbackFor` |
| **Java·Spring** | `java/wide-class` | `warn` | 类/实体字段数 ≥30 |
| **Java·Spring** | `java/empty-catch` | `warn` | 空 `catch` 块静默吞异常 |
| **Java / Go** | `*/unguarded-claim` | `warn` | `Set.add()` 占位后异步提交缺少 `RuntimeException/Throwable` 清理，或手动 `Lock()` 存在未解锁早退 |
| **C / C++ / CUDA / AscendC** | `cpp/wide-struct` | `warn` | `struct` / `class` 数据成员字段数 ≥30 |
| **全语言** | `*/dual-state-fallback` | `warn` | 同文件同时维护远端状态（Redis/Lua/Etcd）与 ≥2 个本地可变并发容器（双写漂移与双持锁风险） |
| **全语言** | `*/flag-explosion` | `warn` | 函数含 ≥3 个布尔开关参数（隐式状态机爆炸，覆盖 Go/Java/TS/Vue/Python/Rust/Swift/C++ 非热核函数） |
| **全语言（模块级）** | `state-sprawl` 热点 | `info` | 跨文件聚合模块运行时可变态、远端态与异步驱动入口（拆文件无法隐藏状态机密度） |

> 所有探针均支持在源码对应行或上一行添加 `// catscoop:allow <原因>` 进行有理由的显式豁免。

---

## 快速开始

### 零依赖安装（预编译单二进制 / `go install`）

```sh
# macOS / Linux 一行安装预编译单二进制（发版后生效）
curl -fsSL https://raw.githubusercontent.com/liu-zhengdong/catscoop/main/scripts/install.sh | sh

# Windows PowerShell 一行安装
irm https://raw.githubusercontent.com/liu-zhengdong/catscoop/main/scripts/install.ps1 | iex

# 或纯 CLI 模式直接 go install（不依赖 Node）
go install github.com/liu-zhengdong/catscoop/cmd/catscoop@latest
```

### 从源码构建完整工作台（含内嵌 Web UI）

需要 Go 1.24+ 与 Node.js 20+ / pnpm（仅构建前端时需要）：

```sh
git clone https://github.com/liu-zhengdong/catscoop.git
cd catscoop
make build
```

产物为单二进制 `bin/catscoop`（纯 Go，零 CGO）。

### 1. 本机测试与 CI 流水线一键接入

```sh
# 首次接入：锁定当前水位（含内置指标 + .catscoop.json 中 ratchet:true 的自定义指标）
catscoop ratchet --init

# 开发者本机测试（直接放进 make test / pnpm test / pre-push，毫秒级离线零污染）
catscoop check

# 流水线 CI（自动识别 CI=true，PR 增量对比 + 行级标红 + Step Summary + 推回自托管看板）
catscoop check --ci --base origin/main --format github \
  --summary-file "$GITHUB_STEP_SUMMARY" \
  --push "$CATSCOOP_URL"
```

在 GitHub Actions 中可直接复用仓库自带的 Composite Action（也兼容 GitLab CI / Jenkins）：

```yaml
# .github/workflows/catscoop.yml
- uses: liu-zhengdong/catscoop@v0.2.0
  with:
    base: origin/${{ github.base_ref }}
    format: github
    push-url: ${{ vars.CATSCOOP_URL }}        # 可选：回传团队自托管看板
    push-token: ${{ secrets.CATSCOOP_TOKEN }} # 可选：与 serve --token 配套
```

```yaml
# .gitlab-ci.yml（任意 Linux 流水线通用）
catscoop_check:
  stage: test
  script:
    - curl -fsSL https://raw.githubusercontent.com/liu-zhengdong/catscoop/main/scripts/install.sh | sh
    - ~/.local/bin/catscoop check --ci --base "origin/${CI_MERGE_REQUEST_TARGET_BRANCH_NAME:-main}" --format markdown
```

### 2. 导出单文件离线报告（推荐分享）与本机只读预览

```sh
# 导出单文件离线 HTML 报告（双击即开，发群/静态托管/笔记页永不挂、零端口、零鉴权）
catscoop export /path/to/repo --out report.html

# 本机前台只读预览（先开端口再后台扫仓，增删与扫描一律走 CLI）
catscoop serve /path/to/repo --addr 127.0.0.1:7390
```

浏览器打开导出的 `report.html` 或本机预览地址 `http://127.0.0.1:7390`。修改目标仓库的 `.catscoop.json` 或 `.catscoop/views/*.json` 后重新扫描/导出即可看到新指标与专属监控仓。

### 3. 人机共建：自定义探针、打点与 Agent 协议

```sh
# 让 Agent 确定性挑选当前最高杠杆重构靶点（或直出即用治理提示词，兼容定时任务无事静默）
catscoop targets /path/to/repo --json
catscoop targets /path/to/repo --min-severity warn --prompt --exit-if-empty

# Agent 改完代码后，对比基线做客观裁决（退出码: 0=PROMOTE 1=REJECT 2=NOOP）
catscoop judge /path/to/repo --against main

# 独立于 AST 规则的 Git 稳定性证据体检（规模分层后续修复关联率 + 跨模块修复占比 + 证据覆盖与边界）
catscoop prove /path/to/repo --limit 300 --horizon 50

# 导出或安装 Agent 共建协议（让 Claude Code / Codex / AGY 按你的反馈组合指标与看板）
catscoop skill --install /path/to/repo

# 让 Agent 毫秒级读取全仓指标、自定义指标、棘轮余量与热点
catscoop query /path/to/repo

# 让 Agent 查看当前仓库真实模块、可用字段与探针原语菜单（写配置前必跑）
catscoop schema /path/to/repo --json

# 校验 .catscoop.json 公式语法、探针确定性漂移、本地耗时与元数据闭环
catscoop probe verify /path/to/repo --runs 2

# 运行 .catscoop.json 里的自定义探针并落库到当前 commit
catscoop probe run /path/to/repo --save

# 从 CI 或脚本直接推入任意业务实测指标（如 APK 体积、冷启耗时、评测得分）
catscoop metric push /path/to/repo apk_mb=18.4 cold_start_ms=420
```

本仓库的 [.catscoop.json](.catscoop.json) 包含函数行数、禁连边、分支密度趋势和前端包体示例。

### 源码范围与指标口径

在仓库根目录的 `.catscoop.json` 中设置顶层 `exclude`，可以从源码分析中排除演示、生成代码等文件。

```json
{ "exclude": ["examples/", "packages/*/generated/**", "**/*.gen.ts"] }
```

路径相对仓库根目录，使用 `/` 分隔。`*` 匹配单层，独立的 `**` 匹配零层或多层目录。默认跳过各级 `docs/prototype/` 和 `docs/prototypes/`，保留其他文档站代码和业务目录中的同名包。
工作区、`judge` 两侧和 Git 历史都按当前配置选取源码。修改后重新执行 `catscoop scan` 即可刷新历史。原始 Git 增删统计和显式读取产物的文件探针仍保持各自的范围。

- **公共表面积**等于路由数加表或实体声明数。路由按方法和路径去重，表名在每个模块内去重。TS/JS 识别 `app`、`router`、`*Router`、`server`、`fastify` 的静态注册，支持路径数组和 `.route(path).get(handler)`。动态拼接的路径和挂载前缀不做求值。Go 和 TS/JS 从字符串字面量提取 `CREATE TABLE`，包括临时表和虚拟表。
- **跨文件重复**按 12 个归一化行的窗口匹配，重叠的命中行只计一次。每对文件取两侧命中行数的较小值，除以较短文件的归一化行数。JSON 沿用 `similarity` 字段表示这个百分比。全仓 `dupRate` 则取各文件的重复行数总和除以归一化行数总和。

- **回放范围**。修改结构查询或依赖规则后运行 `catscoop scan`。即使 HEAD 未变，扫描也会复用源码缓存并重算已选历史区间。默认回放最近 200 条第一父提交，使用 `--limit` 调整。指定 `runOn: "check"` 的探针只参与单点检查。
- **历史窗口**。`base(k)` 取回放区间内截至当前的首个有效值。`prev(k)` 取前一个有效值，没有前值时取当前值。`delta(k,n)` 用当前值减去从前 n 次提交到当前的首个有效值。`avg(k,n)` 取含当前提交在内的最近 n 次提交的有效值均值。n 为正整数。切换看板显示范围不会重置窗口。历史窗口公式无法用于单点棘轮。
- **采样与实体**。`cmd` 的 `repeat` 支持 1 至 15 次。每次须返回相同的指标键、实体键和发现，数值逐项取中位数。明确返回 `{"items":{"size":{}}}` 表示实体已清空。只返回实体时，曲线使用最大值，空集合记为 0。同时返回 `metrics` 可指定自己的标量。标量与实体分别受棘轮约束。新实体遵守 `threshold`，超限存量按基线加绝对和相对容差检查。外部命令历史只保存标量，实体基线随棘轮文件保存。

### 4. 多人协作防棘轮冲突（双保险）

1. **上游消除并发写（推荐）**：普通功能 PR 只跑 `catscoop check`（只读门禁），不手动修改 `.catscoop.ratchet.json`；合入 `main` 后由单写者 CI 自动运行 `catscoop ratchet` 维护唯一滚动收紧 PR，彻底消灭 PR 合并打架。
2. **本机单调合并驱动**。并发收紧同一指标时取更严的水位。两个分支独立新增同名指标且方向相反时，需先统一方向。在仓库根目录安装驱动后，Git 在合并时自动调用它。

```sh
catscoop ratchet install-driver
# 或手动三方合并：
catscoop ratchet merge base.json ours.json theirs.json -o .catscoop.ratchet.json
```

### 5. 导出分片静态站点（GitHub Pages / 内网静态托管）与基准/CI 同步

```sh
# 导出为按仓、按模块分片加载的静态站点（不塞单块巨型 JSON，直接放进 gh-pages/health/ 即可访问）
catscoop export /path/to/repo --out dist/health --bench-file bench-history.json --ci-sync

# 单独采集性能基准与 GitHub Actions CI 耗时
catscoop bench record /path/to/repo
catscoop bench import /path/to/repo --file bench-history.json
catscoop ci sync /path/to/repo
```

---

## 架构概览

详见 [DESIGN.md](DESIGN.md)。

```text
cmd/catscoop/         单二进制 CLI（check | ratchet | hotspots | probe | metric | query | skill | scan | bench | ci | serve）
internal/
├── lang/             统一 FileIR 契约 + Go / TS·React / Java AST 分析器
├── graph/            跨语言模块耦合拓扑、Tarjan 环检测、分层越权、归一化查重
├── store/            SQLite WAL（repos / blob_ir / commits / repo_snapshots / bench_runs / ci_runs / custom_metrics）
├── engine/           Git 增量回放、并发解析、单向棘轮、.catscoop.json 规约、安全公式求值、探针执行、Agent 协议
└── server/           分片 REST API（实时叠加 custom_metrics、公式与声明式视图）+ embed 前端
web/                  React 19 + TypeScript + Vite + Lucide（统一指标目录 + 内置三仓 + CustomCabin）
```

## License

[MIT](LICENSE)
