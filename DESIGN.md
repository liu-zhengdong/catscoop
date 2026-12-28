# CatScoop（铲屎官）架构设计

## 问题

AI 编程与高频团队协作让代码库在数周内悄悄膨胀：巨石文件、跨层耦合、循环依赖、短期反复返工和框架级 N+1 / 生命周期陷阱远比单行语法错误致命。现有静态单页看板把全量历史与内部拓扑塞进单个 JSON，仓库稍大就会加载卡顿；且规则与目录约定耦合于单一项目。

CatScoop 是面向 **Go / TypeScript·React / Java** 的自托管单二进制防腐化引擎与监控工作台（纯 Go 零 CGO + SQLite WAL + 内嵌前端）。

## 调用方用法

```sh
# 1. CI / 本地单向棘轮门禁（毫秒级，不启服务）
catscoop check
catscoop ratchet [--init]
catscoop hotspots [--top 15] [--json]

# 2. 增量回放 Git 历史并落盘（按 blob_sha 缓存 AST 摘要）
catscoop scan [repo_path] [--limit 240]

# 3. 启动自托管多仓工作台（自动打开/监听局域网）
catscoop serve [repo_path...] [--addr :7390] [--data ~/.catscoop/catscoop.db]
```

## 系统形状

```text
cmd/catscoop/            # 单二进制入口：check | ratchet | hotspots | scan | serve
internal/
├── lang/                # 语言注册表 + 统一 FileIR（所有语言输出同构摘要）
│   ├── golang/          # go/parser + go/ast 原生分析与性能红线
│   ├── tsreact/         # gotreesitter(ts/tsx) + React Hook/Effect/import type 分析
│   └── java/            # gotreesitter(java) + Spring/JPA 分层、循环DAO、事务、宽实体
├── graph/               # 语言无关图与度量：模块拓扑、Tarjan 环、分层越权、归一化查重、复杂度指数
├── store/               # SQLite WAL（modernc.org/sqlite）：repos / blob_ir / commits / repo_snapshots
├── engine/              # Git 增量回放（cat-file --batch）、并发 Blob 解析、返工/守恒量、单向棘轮
└── server/              # 分片 REST API + Webhook 触发 + embed 前端静态资源
web/                     # React 19 + TypeScript + Vite + Lucide（编译嵌入 internal/server/webdist）
```

### 关键不变量

1. **统一结构 IR**：`lang.Analyzer` 仅接受 `(relPath, src)` 并返回 `FileIR`，不感知 Git、SQLite 或 HTTP；新增语言只需实现该接口并登记在 `lang/registry.go`。
2. **内容寻址 Blob 缓存**：`blob_ir(analyzer_ver, blob_sha)` 按 Git 对象哈希持久化，历史回放与增量同步对未变动文件零重复解析。
3. **分片按需读取**：前端首屏仅拉 `/overview`（摘要指标 + 当前窗口标量曲线）；外层模块拓扑走 `/topology`，点击模块才按需拉 `/topology/{module}` 文件子图；病灶/巨石/重复走 `/hotspots` 分页查询。
4. **纯 Go 零 CGO**：使用标准库 `go/parser` + 纯 Go `gotreesitter`（配合 `grammar_subset` 构建标签）+ 纯 Go `modernc.org/sqlite`，一条命令交叉编译 macOS / Linux / Windows 单二进制。

## 选型取舍与接受的代价

- **选择统一 `FileIR` + `blob_ir` 缓存**，否决按语言分表存完整 AST（避免 schema 随语言膨胀与磁盘暴涨）。
- **接受语法级 AST 探针的静态边界**：不做完整 Maven/Gradle/tsc 编译期全程序类型推导，换取**零编译依赖、毫秒级扫描、可回放数百个历史 commit** 的核心能力；规则严格收敛在结构级、低误报高杠杆项，并通过 `// catscoop:allow <reason>` 支持显式豁免。
