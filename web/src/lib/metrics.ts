import type { CommitMetrics } from "./types";

export type MetricKey = keyof CommitMetrics;

export interface MetricDef {
  key: MetricKey;
  name: string;
  short: string;
  desc: string;
  color: string;
  lowerIsBetter: boolean;
  threshold?: number;
  thresholdLabel?: string;
  fmt: (v: number | undefined | null) => string;
  sub: (m: CommitMetrics) => string;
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
      return "TS·React";
    case "java":
      return "Java";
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
      return "var(--lang-ts)";
    case "java":
      return "var(--lang-java)";
    default:
      return "var(--ink-2)";
  }
}

export const KPI_METRICS: MetricDef[] = [
  {
    key: "complexity",
    name: "系统复杂度",
    short: "复杂度",
    desc: "表面积、分支、细依赖与加权文件长的归一化复合指数（基线 1.00x）",
    color: "var(--blue)",
    lowerIsBetter: true,
    threshold: 1.5,
    thresholdLabel: "1.50x",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(3)}x`),
    sub: (m) => `表面积 ${fmtInt(m.surface)} · 加权 ${fmtInt(m.wFileLoc)} 行`,
  },
  {
    key: "hardFindings",
    name: "AST 红线发现",
    short: "AST 红线",
    desc: "Go / TS·React / Java 语言级 AST 专项红线（N+1、泄漏、越层、事务陷阱）",
    color: "var(--danger)",
    lowerIsBetter: true,
    threshold: 10,
    thresholdLabel: "0",
    fmt: fmtInt,
    sub: (m) => `警告 ${fmtInt(m.warnFindings)} · 债务标记 ${fmtInt(m.debtMarkers)}`,
  },
  {
    key: "couplingEdges",
    name: "净跨模块耦合",
    short: "净耦合",
    desc: "剔除总装入口与健康底座依赖后的横向/反向模块耦合边数",
    color: "var(--amber)",
    lowerIsBetter: true,
    threshold: 30,
    thresholdLabel: "30 边",
    fmt: fmtInt,
    sub: (m) => `成环节点 ${fmtInt(m.cycleNodes)} (${m.cycleRate.toFixed(1)}%)`,
  },
  {
    key: "churnRate",
    name: "短期返工率",
    short: "返工率",
    desc: "近 20 次提交中，在 15 次提交内被迅速删改的业务代码占比",
    color: "var(--purple)",
    lowerIsBetter: true,
    threshold: 15,
    thresholdLabel: "15%",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    sub: (m) => `20 提交净增 ${fmtSignedK(m.mass20)} 行`,
  },
  {
    key: "dupRate",
    name: "跨文件重复率",
    short: "重复率",
    desc: "跨文件 12 行归一化代码窗口的重复占比（排除常见惯用语）",
    color: "var(--green)",
    lowerIsBetter: true,
    threshold: 5,
    thresholdLabel: "5%",
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    sub: (m) => `重复 ${fmtInt(m.dupLines)} 归一化行`,
  },
  {
    key: "bizLoc",
    name: "业务代码规模",
    short: "业务规模",
    desc: "非测试业务源码总行数、巨石文件与超长函数数",
    color: "var(--ink-strong)",
    lowerIsBetter: true,
    fmt: fmtK,
    sub: (m) => `测试 ${fmtK(m.testLoc)} · 巨石 ${m.bigFiles} · 长函 ${m.longFuncs}`,
  },
];

export const FACTOR_METRICS: MetricDef[] = [
  KPI_METRICS[0],
  {
    key: "surface",
    name: "系统表面积",
    short: "表面积",
    desc: "暴露的 HTTP 路由与数据表/实体总数",
    color: "var(--blue)",
    lowerIsBetter: true,
    fmt: fmtInt,
    sub: (m) => `路由 ${m.routes} · 表/实体 ${m.tables}`,
  },
  {
    key: "branches",
    name: "逻辑分支数",
    short: "逻辑分支",
    desc: "业务源码全部条件与循环分支总数",
    color: "var(--amber)",
    lowerIsBetter: true,
    fmt: fmtK,
    sub: (m) => `${fmtInt(m.branches)} 个分支节点`,
  },
  {
    key: "depEdges",
    name: "细粒度依赖边",
    short: "细依赖边",
    desc: "跨文件/跨包内部 import 引用边数",
    color: "var(--green)",
    lowerIsBetter: true,
    fmt: fmtInt,
    sub: (m) => `${fmtInt(m.depEdges)} 条内部引用`,
  },
  {
    key: "cycleRate",
    name: "模块成环率",
    short: "成环率",
    desc: "卷入强连通循环依赖的模块占比",
    color: "var(--danger)",
    lowerIsBetter: true,
    fmt: (v) => (v == null ? "—" : `${v.toFixed(1)}%`),
    sub: (m) => `${m.cycleNodes} 个环模块`,
  },
  {
    key: "mass20",
    name: "20 提交净增",
    short: "20提交净增",
    desc: "滚动 20 次提交的非测试业务源码净增行数",
    color: "var(--purple)",
    lowerIsBetter: true,
    fmt: fmtSignedK,
    sub: (m) => `返工率 ${m.churnRate.toFixed(1)}%`,
  },
];

export const ALL_METRIC_MAP: Record<string, MetricDef> = Object.fromEntries(
  [...KPI_METRICS, ...FACTOR_METRICS].map((m) => [m.key, m]),
);
