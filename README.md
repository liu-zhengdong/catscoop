# CatScoop · 铲屎官

> **面向人机共建与 RSI（递归自进化）的工程度量 CLI 与自托管动态工作台。**
> 纯 Go 零 CGO 单二进制 · Go / TypeScript·React / Java · 自定义探针与派生公式 · 单向棘轮门禁 · 声明式专属看板

AI 辅助开发与高频迭代下，代码库真正的杀手往往不是单行语法报错，而是数周内悄悄堆积的**系统性腐化**：巨石文件、跨层耦合、循环依赖、短期反复返工，以及业务场景独有的退化隐患（包体膨胀、冷启变慢、事务嵌套、提示词税暴涨）。

**CatScoop（铲屎官）**把**多语言 AST 底座**、**单向物理棘轮（Ratchet）**与**可组合动态工作台**打包进一个 ~18 MB 单二进制：开箱即用监控工程结构、性能基准与进化闭环；更关键的是，用户只管提业务反馈，任何编码 Agent（Claude Code / Codex / AGY / Cursor）只需维护纯文本 `.catscoop.json`，即可零编译为你**组合派生指标、接入任意语言探针、锁进棘轮红线、拼出专属看板**，并以此作为客观尺子反复推进代码自进化。

---

## 核心能力

- **开箱即用的三仓观测台**：
  - **工程结构仓**：6 张核心 KPI + 9 项复杂度细项 + 5 项守恒量、连续提交者头像锚点趋势图、两层模块耦合拓扑下钻、5 切页热点（AST 红线 / 复杂度病灶 / 子系统增速 / 巨石文件 / 相似重复）。
  - **性能基准仓**：Go / Web 混合基准几何均值指数、任意提交对比与热路径明细（`catscoop bench record|import`）。
  - **进化闭环仓**：棘轮豁免余量条、确定性下一进化靶点 Top 12、高频修复热点与 AST 规则命中分布。
- **人机共建原语（零编译、全文本随 Git 演进）**：
  - **派生公式指标**：在 `.catscoop.json` 里用安全四则公式（`+ - * / ( )` + `min/max/abs/round`）组合已有指标，**自动回填全部历史提交曲线**。
  - **自定义探针 & 外部打点**：任意 10 行脚本只要往 stdout 输出 `{"metrics": {...}, "findings": [...]}` 即可接入，或用 `catscoop metric push key=val` 打点；与内置指标同路径进入曲线、病灶与棘轮。
  - **声明式专属看板**：通过 `.catscoop.json`（或 `.catscoop/views/*.json`）组合 `kpi_strip`、`trend_chart`、`findings`、`hotspots` 原生积木，刷新页面顶栏立刻长出新监控仓。
  - **一键交付 Agent 协议**：`catscoop skill --install` 将共建与 RSI 操作规约写入 `.agents/skills/catscoop/SKILL.md`，任何编码 Agent 读完即会按用户反馈加指标、拼看板、跑棘轮。
- **零编译依赖真 AST + 单向棘轮**：
  - **Go**（`go/parser`）+ **TypeScript·React / Java**（纯 Go `gotreesitter`，零 CGO 交叉编译 macOS / Linux / Windows）；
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

> 所有探针均支持在源码对应行或上一行添加 `// catscoop:allow <原因>` 进行有理由的显式豁免。

---

## 快速开始

### 从源码构建

需要 Go 1.24+ 与 Node.js 20+ / pnpm（仅构建前端时需要）：

```sh
git clone https://github.com/liu-zhengdong/catscoop.git
cd catscoop
make build
```

产物为单二进制 `bin/catscoop`（纯 Go，零 CGO）。

### 1. 启动多仓自托管工作台

```sh
./bin/catscoop serve /path/to/go-repo /path/to/java-repo --addr 127.0.0.1:7390
```

浏览器打开 `http://127.0.0.1:7390`。修改目标仓库的 `.catscoop.json` 或 `.catscoop/views/*.json` 后刷新即可看到新指标与专属监控仓。

### 2. 人机共建：自定义探针、打点与 Agent 协议

```sh
# 导出或安装 Agent 共建协议（让 Claude Code / Codex / AGY 按你的反馈组合指标与看板）
./bin/catscoop skill --install /path/to/repo

# 让 Agent 毫秒级读取全仓指标、自定义指标、棘轮余量与热点
./bin/catscoop query /path/to/repo

# 运行 .catscoop.json 里的自定义探针并落库到当前 commit
./bin/catscoop probe run /path/to/repo --save

# 从 CI 或脚本直接推入任意业务实测指标（如 APK 体积、冷启耗时、评测得分）
./bin/catscoop metric push /path/to/repo apk_mb=18.4 cold_start_ms=420
```

参考本仓库自带的 [.catscoop.json](.catscoop.json) 狗粮配置（定义了前端包体探针、控制流/测试/表面积密度公式，以及声明式「质量洞察」仓）。

### 3. 性能基准、CI 耗时与单向棘轮门禁

```sh
# 首次接入：锁定当前水位（含内置指标 + .catscoop.json 中 ratchet:true 的自定义指标）
./bin/catscoop ratchet --init /path/to/repo

# 日常提交或 CI 门禁检查（自动执行 AST + 自定义探针与公式）
./bin/catscoop check /path/to/repo

# 瘦身改进后单向收紧基线
./bin/catscoop ratchet /path/to/repo

# 采集性能基准与 GitHub Actions CI 耗时
./bin/catscoop bench record /path/to/repo
./bin/catscoop bench import /path/to/repo --file bench-history.json
./bin/catscoop ci sync /path/to/repo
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
