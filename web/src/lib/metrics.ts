import type { CommitMetrics, CustomMetricSpec } from "./types";

export type NumericMetricKey = string;

export interface MetricDef {
  key: NumericMetricKey;
  name: string;
  short: string;
  desc: string;
  color: string;
  higherIsWorse?: boolean;
  higherIsGood?: boolean;
  allowNegative?: boolean;
  sparse?: boolean;
  threshold?: number;
  thresholdLabel?: string;
  fmt: (v: number | undefined | null) => string;
  fmtDelta: (d: number) => string;
  sub: (m: CommitMetrics, measuredCount?: number) => string;
}

export function fmtInt(v: number | undefined | null): string {
  if (v == null || Number.isNaN(v)) return "—";
  return Math.round(v).toLocaleString("en-US");
}

export function fmtK(v: number | undefined | null): string {
  if (v == null || Number.isNaN(v)) return "—";
  const abs = Math.abs(v);
  if (abs >= 100000) return `${(v / 1000).toFixed(0)}k`;
  if (abs >= 1000) return `${(v / 1000).toFixed(1)}k`;
  return String(Math.round(v));
}

export function fmtSignedK(v: number | undefined | null): string {
  if (v == null || Number.isNaN(v)) return "—";
  const s = v > 0 ? "+" : "";
  return `${s}${fmtK(v)}`;
}

export function fmtSec(s: number | undefined | null): string {
  if (s == null || Number.isNaN(s)) return "—";
  if (s >= 60) {
    const m = Math.floor(s / 60);
    const rem = Math.round(s % 60);
    return rem > 0 ? `${m}m${String(rem).padStart(2, "0")}s` : `${m}m`;
  }
  return `${Math.round(s)}s`;
}

export function fmtDate(ts: number, withTime = false): string {
  if (!ts) return "—";
  const d = new Date(ts * 1000);
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  if (!withTime) return `${mm}-${dd}`;
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}`;
}

export function langDisplay(l: string): string {
  switch (l) {
    case "go":
      return "Go";
    case "ts":
    case "tsx":
      return "TS·Web";
    case "vue":
      return "Vue";
    case "ets":
      return "ArkTS";
    case "js":
    case "jsx":
      return "JS";
    case "java":
      return "Java";
    case "python":
      return "Python";
    case "rust":
      return "Rust";
    case "swift":
      return "Swift";
    case "cpp":
      return "C/C++";
    case "c":
      return "C";
    case "cuda":
      return "CUDA";
    case "ascendc":
      return "AscendC";
    case "css":
      return "CSS";
    default:
      return l.toUpperCase();
  }
}

export function langColor(l: string): string {
  switch (l) {
    case "go":
      return "var(--lang-go)";
    case "ts":
    case "tsx":
    case "vue":
    case "ets":
    case "js":
    case "jsx":
      return "var(--lang-ts)";
    case "java":
      return "var(--lang-java)";
    case "python":
      return "var(--lang-python)";
    case "rust":
      return "var(--lang-rust)";
    case "swift":
      return "var(--lang-swift)";
    case "cpp":
    case "c":
    case "cuda":
    case "ascendc":
      return "var(--lang-cpp)";
    case "css":
      return "var(--lang-css)";
    default:
      return "var(--ink-2)";
  }
}

const sign = (d: number) => (d > 0 ? "+" : "");

export const KPI_METRICS: MetricDef[] = [
  {
    key: "complexity",
    name: "系统复杂度",
    short: "综合指数",
    desc: "公共表面积 + 全仓分支 + 细粒度依赖边 + 加权文件长的归一化复合指数（基线 1.00x）",
    color: "var(--purple)",
    higherIsWorse: true,
    threshold: 1.5,
    thresholdLabel: "1.50x 过载线",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(3)}x`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(3)}x`,
    sub: (m) => `表面积 ${fmtInt(m.surface)} · 分支 ${fmtK(m.branches)} · 细依赖 ${fmtInt(m.depEdges)}`,
  },
  {
    key: "totalLoc",
    name: "代码总量",
    short: "代码总量",
    desc: "全语言业务源码与测试源码总行数（含重复率与巨石文件统计）",
    color: "var(--blue)",
    fmt: fmtK,
    fmtDelta: fmtSignedK,
    sub: (m) => `业务 ${fmtK(m.bizLoc)} · 测试 ${m.testRatio.toFixed(0)}% · 重复 ${m.dupRate.toFixed(1)}%`,
  },
  {
    key: "testCases",
    name: "测试防线 · AST",
    short: "测试总数",
    desc: "Go Test* / TS it·test / Java @Test 静态声明数与 AST 硬红线发现数",
    color: "var(--green)",
    higherIsGood: true,
    fmt: fmtInt,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}`,
    sub: (m) => `AST 红线 ${m.hardFindings} · 警告 ${m.warnFindings} · 跳过 ${m.testSkips}`,
  },
  {
    key: "ciSec",
    name: "CI 测试耗时",
    short: "CI 耗时",
    desc: "GitHub Actions 实测 CI 总耗时（可通过 catscoop ci sync 增量同步）",
    color: "var(--amber)",
    higherIsWorse: true,
    sparse: true,
    threshold: 240,
    thresholdLabel: "4m 警戒线",
    fmt: fmtSec,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}s`,
    sub: (_m, cnt) => (cnt && cnt > 0 ? `窗口内实测 ${cnt} 次` : "运行 catscoop ci sync 同步"),
  },
  {
    key: "mass20",
    name: "扩容质量 · 20提交",
    short: "20提交扩容",
    desc: "守恒量：近 20 次提交非测试源码净增行数（切文件与换语言均无法洗白）",
    color: "var(--danger)",
    higherIsWorse: true,
    allowNegative: true,
    threshold: 12000,
    thresholdLabel: "12k 爆发线",
    fmt: fmtSignedK,
    fmtDelta: fmtSignedK,
    sub: (m) => `路由 ${m.routes} · 表 ${m.tables} · 改红线 ${m.adrChanges20}`,
  },
  {
    key: "churnRate",
    name: "物理短期覆写率",
    short: "物理覆写率",
    desc: "守恒量：近 20 次提交对 15 次提交内刚改过文件的删改行 ÷ 同期新增行（Squash 洗不掉）",
    color: "#84684c",
    higherIsWorse: true,
    threshold: 25,
    thresholdLabel: "25% 返工线",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(1)}%`,
    sub: (m) => `标题返修 ${m.reworkRate.toFixed(0)}% · 债务 ${m.debtMarkers}`,
  },
];

export const COMPLEXITY_FACTORS: MetricDef[] = [
  KPI_METRICS[0],
  {
    key: "branches",
    name: "全仓业务控制流分支",
    short: "全仓分支",
    desc: "Go / TS·React / Java 业务代码的条件与循环决策点总数（拆函数守恒）",
    color: "#bd3b1a",
    higherIsWorse: true,
    fmt: fmtK,
    fmtDelta: fmtSignedK,
    sub: (m) => `${fmtInt(m.branches)} 个分支节点`,
  },
  {
    key: "depEdges",
    name: "细粒度依赖边",
    short: "细粒度依赖",
    desc: "跨文件/跨包内部 import 引用边数（乱拆文件反而上升）",
    color: "var(--blue)",
    higherIsWorse: true,
    fmt: fmtInt,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}`,
    sub: (m) => `净耦合 ${m.couplingEdges} 边`,
  },
  {
    key: "surface",
    name: "公共表面积",
    short: "公共表面积",
    desc: "按方法和路径去重的路由数，加上各模块内去重的表和实体声明数",
    color: "var(--purple)",
    higherIsWorse: true,
    fmt: fmtInt,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}`,
    sub: (m) => `路由 ${m.routes} · 表/实体 ${m.tables}`,
  },
  {
    key: "cycleRate",
    name: "外层模块成环率",
    short: "模块成环率",
    desc: "外层模块卷入 Tarjan 强连通循环依赖的比例（硬红线 0%）",
    color: "var(--green)",
    higherIsWorse: true,
    threshold: 10,
    thresholdLabel: "硬红线 0%",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(1)}%`,
    sub: (m) => `${m.cycleNodes} 个成环模块`,
  },
  {
    key: "bootKB",
    name: "开机规则文档体积",
    short: "开机规则税",
    desc: "AGENTS.md / CLAUDE.md / DESIGN.md / CONTRIBUTING.md 等热启动规则体积",
    color: "var(--amber)",
    higherIsWorse: true,
    threshold: 24,
    thresholdLabel: "24 KB 红线",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)} KB`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(1)} KB`,
    sub: (m) => `单次估算负荷 ~${m.cogTokK.toFixed(1)}k tok`,
  },
  {
    key: "cogTokK",
    name: "单次作业认知负荷",
    short: "单次认知负荷",
    desc: "开机规则 + 近 20 提交触碰源码整文件字节中位数换算（k tokens/次）",
    color: "var(--green)",
    higherIsWorse: true,
    threshold: 40,
    thresholdLabel: "40k 参考线",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}k`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(1)}k`,
    sub: (m) => `本次工作集 ${m.wsKB.toFixed(1)} KB`,
  },
  {
    key: "wFileLoc",
    name: "加权平均文件长",
    short: "加权文件长",
    desc: "ΣL²/ΣL：随机踩进某行代码时所在文件的期望行数（基线 600 行）",
    color: "#84684c",
    higherIsWorse: true,
    threshold: 600,
    thresholdLabel: "600 行基线",
    fmt: (v) => (v == null ? "—" : `${Math.round(v)} 行`),
    fmtDelta: (d) => `${sign(d)}${Math.round(d)} 行`,
    sub: (m) => `巨石 ${m.bigFiles} · 长函 ${m.longFuncs}`,
  },
  {
    key: "dupRate",
    name: "跨文件重复率",
    short: "跨文件重复",
    desc: "全仓重复行数 ÷ 全仓归一化行数，按 12 行滑动窗口匹配并合并重叠行",
    color: "var(--danger)",
    higherIsWorse: true,
    threshold: 5,
    thresholdLabel: "5% 警戒线",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    fmtDelta: (d) => `${sign(d)}${d.toFixed(1)}%`,
    sub: (m) => `重复 ${fmtInt(m.dupLines)} 归一化行`,
  },
  {
    key: "sharedStateSpread",
    name: "同包状态共享税",
    short: "状态共享税",
    desc: "超出健康局部窗口（>3 文件或 >2 处写）的同包可变状态/锁超额扩散税（只读配置与纯 DTO 免税）",
    color: "#c05621",
    higherIsWorse: true,
    fmt: fmtInt,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}`,
    sub: (m) => `单态峰 ${m.maxStateFileSpread ?? 0} · 宿主峰 ${m.maxHostFileSpread ?? 0}`,
  },
];

export const CONSERVED_FACTORS: MetricDef[] = [
  KPI_METRICS[4],
  KPI_METRICS[5],
  {
    key: "hardFindings",
    name: "AST 严重红线发现",
    short: "AST 红线",
    desc: "Go / TS·React / Java 语言级高危 AST 反模式总数",
    color: "var(--danger)",
    higherIsWorse: true,
    fmt: fmtInt,
    fmtDelta: (d) => `${sign(d)}${Math.round(d)}`,
    sub: (m) => `警告 ${m.warnFindings}`,
  },
  {
    key: "routes",
    name: "HTTP API 路由总数",
    short: "HTTP 路由",
    desc: "静态 AST 提取的 HTTP 路由表面积",
    color: "var(--blue)",
    higherIsWorse: true,
    fmt: (v) => (v == null ? "—" : `${Math.round(v)} 条`),
    fmtDelta: (d) => `${sign(d)}${Math.round(d)} 条`,
    sub: (m) => `表/实体 ${m.tables}`,
  },
  {
    key: "adrChanges20",
    name: "近 20 提交规则/ADR 变动",
    short: "规则/ADR变动",
    desc: "近 20 次提交改动 AGENTS.md / CLAUDE.md / docs/ADR.md 的次数",
    color: "var(--amber)",
    higherIsWorse: true,
    threshold: 3,
    thresholdLabel: "3 次留意线",
    fmt: (v) => (v == null ? "—" : `${Math.round(v)} 次`),
    fmtDelta: (d) => `${sign(d)}${Math.round(d)} 次`,
    sub: () => "防规则与安全边界悄悄放宽",
  },
];

export const COMPLEXITY_FACTOR_KEYS = new Set<NumericMetricKey>(COMPLEXITY_FACTORS.map((f) => f.key));
export const CONSERVED_FACTOR_KEYS = new Set<NumericMetricKey>(CONSERVED_FACTORS.map((f) => f.key));

export const ALL_METRIC_MAP: Record<string, MetricDef> = Object.fromEntries(
  [...KPI_METRICS, ...COMPLEXITY_FACTORS, ...CONSERVED_FACTORS].map((m) => [m.key, m]),
);

const CUSTOM_PALETTE = ["var(--blue)", "var(--green)", "var(--purple)", "var(--amber)", "#84684c", "var(--danger)"];

export function getMetricValue(m: CommitMetrics | undefined | null, key: string): number | null {
  if (!m) return null;
  const direct = (m as unknown as Record<string, unknown>)[key];
  if (typeof direct === "number" && !Number.isNaN(direct)) return direct;
  const custom = m.custom?.[key];
  if (typeof custom === "number" && !Number.isNaN(custom)) return custom;
  return null;
}

function fmtUnitVal(v: number | undefined | null, unit: string, decimals?: number): string {
  if (v == null || Number.isNaN(v)) return "—";
  const d = decimals ?? (Math.abs(v) >= 100 || Number.isInteger(v) ? 0 : Math.abs(v) >= 10 ? 1 : 2);
  const num = v.toFixed(d);
  if (!unit) return num;
  if (unit === "%" || unit === "x") return `${num}${unit}`;
  return `${num} ${unit}`;
}

export function buildMetricCatalog(customSpecs?: CustomMetricSpec[]): Record<string, MetricDef> {
  const out: Record<string, MetricDef> = { ...ALL_METRIC_MAP };
  if (!customSpecs?.length) return out;
  customSpecs.forEach((cs, idx) => {
    if (!cs.key) return;
    const unit = cs.unit || "";
    const color = cs.color || CUSTOM_PALETTE[idx % CUSTOM_PALETTE.length];
    const isSparse = !cs.expr && !cs.dense;
    const dir = cs.direction || "lower";
    out[cs.key] = {
      key: cs.key,
      name: cs.name || cs.key,
      short: cs.short || cs.name || cs.key,
      desc: cs.desc || (cs.expr ? `公式：${cs.expr}` : cs.dense ? "IR 结构查询指标（全历史回放）" : "自定义探针/打点指标"),
      color,
      higherIsWorse: dir === "lower",
      higherIsGood: dir === "higher",
      sparse: isSparse,
      threshold: cs.threshold,
      thresholdLabel: cs.thresholdLabel || (cs.threshold !== undefined ? `阈值 ${fmtUnitVal(cs.threshold, unit, cs.decimals)}` : undefined),
      fmt: (v) => fmtUnitVal(v, unit, cs.decimals),
      fmtDelta: (d) => `${sign(d)}${fmtUnitVal(d, unit, cs.decimals)}`,
      sub: (_m, cnt) =>
        cs.expr
          ? `派生公式 · ${cs.ratchet ? "已入棘轮" : "自定义指标"}`
          : cs.dense
            ? `IR 结构指标 · ${cs.ratchet ? "已入棘轮" : "全历史回放"}`
            : cnt && cnt > 0
              ? `已采集 ${cnt} 个节点${cs.ratchet ? " · 已入棘轮" : ""}`
              : "运行 catscoop probe run --save 采集",
    };
  });
  return out;
}
