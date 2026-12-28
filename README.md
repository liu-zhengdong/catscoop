# CatScoop · 铲屎官

> **面向 AI 编程时代的多语言 AST 代码防腐化引擎与自托管监控工作台。**
> 纯 Go 零 CGO 单二进制 · Go / TypeScript·React / Java · SQLite WAL Blob 缓存 · 按需分片动态看板

AI 辅助开发与高频迭代下，代码库真正的杀手往往不是单行语法报错，而是数周内悄悄堆积的**系统性腐化**：巨石文件、跨层耦合、循环依赖、短期反复返工，以及循环内 N+1 查库、Hook/定时器泄漏、Spring `@Transactional` 静默失效等架构级隐患。

CatScoop（铲屎官）把**单向棘轮门禁（Ratchet）**、**零编译依赖 AST 专项探针**与**多仓动态观测台**打包进一个 ~17 MB 单二进制文件：无需搭建重型服务器，也不要求配置 Maven/Gradle/tsc 编译环境，毫秒级扫描当前工作区或回放数百个历史 Git commit。

---

## 核心特性

- **单向棘轮（Ratchet）**：承认老仓库历史欠账，锁死当前水位「只降不升」+ 新增文件与长函数严格卡线，专治 AI 写码的「加法病」与「补丁链」。
- **零编译依赖真 AST 引擎**：
  - **Go**：原生标准库 `go/parser` + `go/ast`
  - **TypeScript / React / Java**：纯 Go [`gotreesitter`](https://github.com/odvcencio/gotreesitter)（零 CGO，一条命令交叉编译 macOS / Linux / Windows）
- **SQLite Blob 级增量缓存 + 分片动态加载**：
  - 按 `(analyzer_ver, blob_sha, rel_path)` 持久化单文件结构摘要（`FileIR`），历史回放与增量同步自动跳过未改动文件；
  - 服务端按接口分片下发（`/overview`、`/topology`、`/topology/inner?module=...`、`/hotspots`），彻底告别静态单页 JSON 动辄数 MB 导致的打开卡顿。
- **两层模块拓扑真实下钻**：外层圆环弦图定位跨模块耦合与 Tarjan 强连通环；点击任意模块按需下钻文件级子图（TS 自动剥离 `import type` 防误报，Go/Java 展示同包符号调用聚类）。

---

## 内置 AST 专项防腐化探针

| 语言 | 规则 ID | 级别 | 检测内容 |
|---|---|---|---|
| **Go** | `go/loop-sql-query` | `hard` | 循环内调用 `.Query/.QueryContext/.QueryRow`（N+1 查询） |
| **Go** | `go/loop-regexp-compile` | `hard` | 循环内反复 `regexp.Compile/MustCompile` |
| **Go** | `go/ticker-no-stop` | `hard` | `time.NewTicker` 缺少配对 `Stop()` 释放 |
| **Go** | `go/loop-subprocess` | `hard` | 循环内反复拉起外部子进程 |
| **Go** | `go/loop-string-concat` | `warn` | 循环内 `string +=` 拼接（建议改用 `strings.Builder`） |
| **Go** | `go/serial-test` | `info` | 可并行单元测试缺少 `t.Parallel()` |
| **TS·React** | `react/effect-no-cleanup` | `hard` | `useEffect` 注册 `addEventListener`/`setInterval`/`Observer`/`subscribe` 缺少清理 `return` |
| **TS·React** | `react/state-overload` | `warn` | 单组件/Hook 含 ≥25 个 `useState` + `useRef` |
| **TS·React** | `ts/barrel-star-reexport` | `warn` | 桶文件含 ≥3 条 `export *` 再导出 |
| **TS·React** | `ts/explicit-any-cluster` | `info` | 单文件含 ≥6 处显式 `any` 类型 |
| **Java·Spring** | `java/loop-dao-call` | `hard` | 循环内调用 `*Mapper`/`*Repository`/`*Dao`（N+1 读写放大） |
| **Java·Spring** | `java/controller-direct-dao` | `hard` | `@Controller`/`@RestController` 越过 Service 层直接依赖本仓持久层 |
| **Java·Spring** | `java/tx-non-public` | `hard` | 具体类非 `public` 方法标注 `@Transactional`（Spring AOP 静默失效，自动忽略接口） |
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

产物为单二进制 `bin/catscoop`（纯 Go，无需 CGO）。

### 1. 启动多仓自托管工作台

```sh
# 直接带上任意本地 Git 仓库路径启动（支持同时挂载多个 Go / TS·React / Java 仓）
./bin/catscoop serve /path/to/go-repo /path/to/java-repo --addr 127.0.0.1:7390
```

浏览器打开 `http://127.0.0.1:7390`，支持在界面继续添加仓库、触发增量扫描、拖拽框选提交区间体检，以及点击模块按需下钻文件级依赖图。

也支持通过 Webhook 触发异步增量扫描：

```sh
curl -X POST http://127.0.0.1:7390/api/repos/<repo_id>/webhook
```

### 2. 采集性能基准与 CI 实测耗时（点亮「性能基准」与 CI 曲线）

```sh
# 跑一次 Go Benchmark 并记录到当前 HEAD
./bin/catscoop bench record /path/to/repo

# 或导入已有基准历史 JSON（兼容 Go/Web 混合指标）
./bin/catscoop bench import /path/to/repo --file bench-history.json

# 通过 gh CLI 自动同步 GitHub Actions CI 耗时
./bin/catscoop ci sync /path/to/repo
```

### 3. 作为零服务端 CI / 本地棘轮门禁

```sh
# 首次接入：锁定当前历史水位（写入 .catscoop.ratchet.json）
./bin/catscoop ratchet --init /path/to/repo

# 日常提交或 CI 门禁检查（毫秒级，只许降、不许涨）
./bin/catscoop check /path/to/repo

# 重构瘦身后单向收紧基线
./bin/catscoop ratchet /path/to/repo

# 输出病灶雷达（可加 --json 直接供 AI Agent 消费领重构单）
./bin/catscoop hotspots --top 15 /path/to/repo
```

---

## 架构概览

详见 [DESIGN.md](DESIGN.md)。

```text
cmd/catscoop/         单二进制 CLI（check | ratchet | hotspots | scan | serve）
internal/
├── lang/             统一 FileIR 契约 + Go / TS·React / Java AST 分析器
├── graph/            跨语言模块耦合拓扑、Tarjan 环检测、分层越权、归一化查重
├── store/            SQLite WAL（repos / blob_ir / commits / repo_snapshots / repo_inner_topology）
├── engine/           Git 增量回放（cat-file --batch）、Blob 并发解析、返工守恒、单向棘轮
└── server/           分片 REST API + Webhook 触发 + embed 前端静态资源
web/                  React 19 + TypeScript + Vite + Lucide 动态看板
```

## License

[MIT](LICENSE)
