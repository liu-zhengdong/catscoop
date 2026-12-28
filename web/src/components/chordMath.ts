import type { InnerTopology, ModuleNode, OuterTopology } from "../lib/types";

export interface ChordNode {
  id: string;
  short: string;
  deg: number;
  color: string;
  lang: string;
  files?: number;
  loc?: number;
  warn?: boolean;
}

export interface ChordEdge {
  src: string;
  dst: string;
  color: string;
  op: number;
  sw: number;
  dash?: boolean;
  rank: number;
}

export interface PositionedArc {
  node: ChordNode;
  d: string;
  midX: number;
  midY: number;
  label?: { x: number; y: number; anchor: "start" | "end" | "middle"; text: string };
}

export interface ChordLayout {
  arcs: PositionedArc[];
  edges: (ChordEdge & { d: string; key: string })[];
  groupRings: { d: string; color: string }[];
}

export interface TopoViewModel {
  title: string;
  badgeText: string;
  badgeCls: string;
  subText: string;
  nodes: ChordNode[];
  edges: ChordEdge[];
  groupSplitAt: number;
  centerBig: string;
  centerSub: string;
  centerCol: string;
  stats: [string, string, string, string][];
  listTitle: string;
  listRows: { key: string; badgeCls: string; badgeText: string; label: string; tag: string; symbols?: string[] }[];
}

const LANG_COLORS: Record<string, string> = {
  go: "var(--blue)",
  ts: "var(--purple)",
  tsx: "var(--purple)",
  java: "var(--amber)",
};

const LANG_TAGS: Record<string, string> = { go: "Go", java: "Java", ts: "Web", tsx: "Web" };

const EDGE_STYLE_BY_KIND: Record<number, { op: number; sw: number; badgeCls: string; badgeText: string; color?: string }> = {
  0: { op: 0.14, sw: 0.9, badgeCls: "badge-blue", badgeText: "依赖" },
  1: { op: 0.54, sw: 1.4, badgeCls: "badge-amber", badgeText: "净耦合", color: "var(--amber)" },
  2: { op: 0.65, sw: 1.7, badgeCls: "badge-red", badgeText: "循环环", color: "var(--danger)" },
};

export function shortModLabel(id: string): string {
  return String(id || "")
    .replace(/^internal\//, "")
    .replace(/^web\/src\/components\//, "ui/")
    .replace(/^web\/src\//, "web/")
    .replace(/^web\/src$/, "web/root");
}

export function moduleLangColor(lang: string): string {
  return LANG_COLORS[lang] || "var(--green)";
}

export function pickQuickDrills(modules: ModuleNode[]): { id: string; color: string }[] {
  const picks: { id: string; color: string }[] = [];
  const seen = new Set<string>();
  const add = (m: ModuleNode, color: string) => {
    if (m.files < 2 || seen.has(m.id) || picks.length >= 4) return;
    seen.add(m.id);
    picks.push({ id: m.id, color });
  };
  const ts = modules.filter((m) => m.lang === "ts" || m.lang === "tsx");
  const go = modules.filter((m) => m.lang === "go");
  const java = modules.filter((m) => m.lang === "java");
  ts.sort((a, b) => b.innerWarn - a.innerWarn || b.allCycles - a.allCycles || b.files - a.files)
    .slice(0, 2)
    .forEach((m) => add(m, m.innerWarn > 0 ? "var(--danger)" : "var(--purple)"));
  go.sort((a, b) => b.netIn + b.netOut - (a.netIn + a.netOut) || b.files - a.files)
    .slice(0, 2)
    .forEach((m) => add(m, m.inCycle ? "var(--danger)" : "var(--blue)"));
  java.sort((a, b) => b.files - a.files)
    .slice(0, 1)
    .forEach((m) => add(m, "var(--amber)"));
  return picks;
}

export function computeChordLayout(
  nodes: ChordNode[],
  edges: ChordEdge[],
  groupSplitAt: number,
  cx = 222,
  cy = 204,
  R = 136,
): ChordLayout {
  if (nodes.length === 0) return { arcs: [], edges: [], groupRings: [] };
  const innerR = R - 10;
  const hasTwo = groupSplitAt > 0 && groupSplitAt < nodes.length;
  const gGap = hasTwo ? 0.14 : 0.04;
  const nGap = nodes.length > 48 ? 0.008 : 0.014;
  const avail = Math.max(0.5, Math.PI * 2 - (nGap * nodes.length + (hasTwo ? gGap * 2 : gGap)));
  const weights = nodes.map((n) => Math.max(1.2, Math.sqrt(n.deg + 1)));
  const sumW = weights.reduce((s, w) => s + w, 0) || 1;

  const pt = (a: number, r: number): [number, number] => [cx + Math.cos(a) * r, cy + Math.sin(a) * r];
  const arcD = (a0: number, a1: number, r: number) => {
    const [x1, y1] = pt(a0, r);
    const [x2, y2] = pt(a1, r);
    return `M${x1.toFixed(1)},${y1.toFixed(1)} A${r},${r} 0 ${Number(a1 - a0 > Math.PI)} 1 ${x2.toFixed(1)},${y2.toFixed(1)}`;
  };

  let ang = -Math.PI / 2 + gGap / 2;
  const groupBounds: [number, number][] = [
    [Infinity, -Infinity],
    [Infinity, -Infinity],
  ];
  const meta = new Map<string, { a0: number; a1: number; mid: number; ix: number; iy: number }>();

  nodes.forEach((n, i) => {
    if (hasTwo && i === groupSplitAt) ang += gGap;
    const span = (weights[i] / sumW) * avail;
    const a0 = ang;
    const a1 = ang + span;
    if (hasTwo) {
      const gb = groupBounds[Number(i >= groupSplitAt)];
      gb[0] = Math.min(gb[0], a0);
      gb[1] = Math.max(gb[1], a1);
    }
    const mid = (a0 + a1) / 2;
    const [ix, iy] = pt(mid, innerR - 2);
    meta.set(n.id, { a0, a1, mid, ix, iy });
    ang = a1 + nGap;
  });

  const degCut = nodes.length <= 16 ? 0 : 6;
  const placed: { x0: number; x1: number; y0: number; y1: number }[] = [];
  const labelRadius = R + (hasTwo ? 19 : 15);
  const arcs: PositionedArc[] = nodes.map((node) => {
    const m = meta.get(node.id)!;
    let label: PositionedArc["label"];
    if (node.deg >= degCut || node.warn) {
      const [lx, ly] = pt(m.mid, labelRadius);
      const cos = Math.cos(m.mid);
      const anchor: "start" | "end" | "middle" = cos > 0.18 ? "start" : cos < -0.18 ? "end" : "middle";
      const text = node.short.slice(0, 18);
      const w = Math.max(24, text.length * 6.2);
      const x0 = anchor === "start" ? lx : anchor === "end" ? lx - w : lx - w / 2;
      const box = { x0: x0 - 4, x1: x0 + w + 4, y0: ly - 7, y1: ly + 7 };
      if (!placed.some((b) => box.x0 < b.x1 && box.x1 > b.x0 && box.y0 < b.y1 && box.y1 > b.y0)) {
        placed.push(box);
        label = { x: lx, y: ly + 3.5, anchor, text };
      }
    }
    return { node, d: arcD(m.a0, m.a1, R), midX: m.ix, midY: m.iy, label };
  });

  const laidEdges = [...edges]
    .sort((a, b) => a.rank - b.rank)
    .flatMap((e) => {
      const s = meta.get(e.src);
      const d = meta.get(e.dst);
      return s && d ? [{ ...e, key: `${e.src}->${e.dst}`, d: `M${s.ix.toFixed(1)},${s.iy.toFixed(1)} Q${cx},${cy} ${d.ix.toFixed(1)},${d.iy.toFixed(1)}` }] : [];
    });

  const groupRings = hasTwo
    ? [
        { d: arcD(groupBounds[0][0], groupBounds[0][1], R + 9), color: "var(--blue)" },
        { d: arcD(groupBounds[1][0], groupBounds[1][1], R + 9), color: "var(--purple)" },
      ]
    : [];
  return { arcs, edges: laidEdges, groupRings };
}

export function buildOuterTopoModel(
  topology: OuterTopology,
  langFilter: string,
  netOnly: boolean,
  lockedId: string | null,
): TopoViewModel {
  const ordered = [
    ...topology.modules.filter((m) => m.lang === "go"),
    ...topology.modules.filter((m) => m.lang !== "go"),
  ];
  const scoped = (langFilter === "all" ? ordered : ordered.filter((m) => m.lang === langFilter)).slice(0, 68);
  const idxToId = new Map(topology.modules.map((m, i) => [i, m.id]));
  const keepSet = new Set(scoped.map((m) => m.id));
  const langOf = new Map(scoped.map((m) => [m.id, m.lang]));
  const scopedEdges = topology.edges
    .map((e) => ({ src: idxToId.get(e.src) || "", dst: idxToId.get(e.dst) || "", kind: e.kind }))
    .filter((e) => keepSet.has(e.src) && keepSet.has(e.dst));

  const visEdges = netOnly ? scopedEdges.filter((e) => e.kind > 0) : scopedEdges;
  const netN = scopedEdges.filter((e) => e.kind === 1).length;
  const cycN = scopedEdges.filter((e) => e.kind === 2).length;
  const cycMods = scoped.filter((m) => m.inCycle).length;
  const rate = ((cycMods / Math.max(1, scoped.length)) * 100).toFixed(1);
  const goCount = scoped.filter((m) => m.lang === "go").length;
  const webRtCyc = topology.modules.filter((m) => m.lang === "ts" || m.lang === "tsx").reduce((s, m) => s + m.innerWarn, 0);
  const cycColor = cycMods > 0 ? "var(--danger-ink)" : "var(--green-ink)";

  const pri = (
    lockedId
      ? scopedEdges.filter((e) => e.src === lockedId || e.dst === lockedId)
      : scopedEdges.filter((e) => e.kind > 0).sort((a, b) => b.kind - a.kind)
  ).slice(0, 36);

  return {
    title: "模块耦合拓扑",
    badgeText: `外层 ${rate}%`,
    badgeCls: cycMods > 0 ? "badge-red" : "badge-green",
    subText: `${scoped.length} 模块 · ${scopedEdges.length} 跨模块边（${netN} 净耦合 · ${cycN} 循环边）`,
    nodes: scoped.map((m) => ({
      id: m.id,
      short: shortModLabel(m.id),
      deg: m.fanIn + m.fanOut,
      color: m.inCycle ? "var(--danger)" : moduleLangColor(m.lang),
      lang: m.lang,
      files: m.files,
      loc: m.loc,
      warn: m.inCycle,
    })),
    edges: visEdges.map((e) => {
      const st = EDGE_STYLE_BY_KIND[e.kind] || EDGE_STYLE_BY_KIND[0];
      return {
        src: e.src,
        dst: e.dst,
        rank: e.kind,
        color: st.color || moduleLangColor(langOf.get(e.src) || "go"),
        op: st.op,
        sw: st.sw,
      };
    }),
    groupSplitAt: langFilter === "all" && goCount > 0 && goCount < scoped.length ? goCount : 0,
    centerBig: `${rate}%`,
    centerSub: `${cycMods}/${scoped.length} 外层模块成环`,
    centerCol: cycColor,
    stats: [
      ["外层成环率（硬门禁）", `${rate}%`, cycColor, `${cycMods} / ${scoped.length} 模块`],
      ["净跨模块耦合", String(netN), "var(--amber-ink)", `总边 ${scopedEdges.length} 条`],
      ["Web 内层运行时环", String(webRtCyc), webRtCyc > 0 ? "var(--danger-ink)" : "var(--green-ink)", "已精确剥离 import type"],
    ],
    listTitle: lockedId ? `${shortModLabel(lockedId)} 上下游依赖（${pri.length} 条）` : `净跨模块耦合与环（${pri.length} 条）`,
    listRows: pri.map((e) => {
      const st = EDGE_STYLE_BY_KIND[e.kind] || EDGE_STYLE_BY_KIND[0];
      return {
        key: `${e.src}->${e.dst}`,
        badgeCls: st.badgeCls,
        badgeText: st.badgeText,
        label: `${shortModLabel(e.src)} → ${shortModLabel(e.dst)}`,
        tag: LANG_TAGS[langOf.get(e.src) || ""] || "Code",
      };
    }),
  };
}

export function buildInnerTopoModel(inner: InnerTopology, includeTypeOnly: boolean, lockedId: string | null): TopoViewModel {
  const isTS = inner.lang === "ts" || inner.lang === "tsx";
  const rtSet = new Set((inner.runtimeCycles || []).flat());
  const allSet = new Set((inner.allCycles || []).flat());
  const activeSet = includeTypeOnly || !isTS ? allSet : rtSet;

  const filtEdges = inner.edges.filter((e) => !isTS || includeTypeOnly || e.runtime);
  const degs = new Array<number>(inner.nodes.length).fill(0);
  filtEdges.forEach((e) => {
    degs[e.src] = (degs[e.src] || 0) + 1;
    degs[e.dst] = (degs[e.dst] || 0) + 1;
  });

  const activeIdx = inner.nodes.map((_, i) => i).filter((i) => degs[i] > 0);
  const keepIdx = (activeIdx.length > 0 ? activeIdx : inner.nodes.map((_, i) => i)).slice(0, 68);
  const keepSet = new Set(keepIdx);
  const rtEdgesN = inner.edges.filter((e) => e.runtime).length;
  const typeEdgesN = inner.edges.length - rtEdgesN;
  const rate = ((activeSet.size / Math.max(1, inner.nodes.length)) * 100).toFixed(1);
  const typeOnly = isTS && includeTypeOnly && rtSet.size === 0;
  const highlightCol = !isTS ? "var(--amber)" : typeOnly ? "var(--purple)" : "var(--danger)";
  const centerCol = !isTS ? "var(--amber-ink)" : activeSet.size === 0 ? "var(--green-ink)" : typeOnly ? "var(--purple)" : "var(--danger-ink)";

  const listSrc = lockedId
    ? filtEdges.filter((e) => inner.nodes[e.src]?.path === lockedId || inner.nodes[e.dst]?.path === lockedId)
    : filtEdges;

  return {
    title: `内部文件拓扑 · ${inner.module}`,
    badgeText: isTS ? `${includeTypeOnly ? "含类型" : "运行时环"} ${rate}%` : `同包互调 ${allSet.size}/${inner.nodes.length}`,
    badgeCls: !isTS ? "badge-amber" : activeSet.size === 0 ? "badge-green" : typeOnly ? "badge-purple" : "badge-red",
    subText: isTS
      ? `${inner.nodes.length} 文件 · ${rtEdgesN} 运行时 import · ${typeEdgesN} 纯类型 import`
      : `${inner.nodes.length} 个文件 · ${inner.edges.length} 条内部引用边`,
    nodes: keepIdx.map((i) => ({
      id: inner.nodes[i].path,
      short: inner.nodes[i].label.replace(/\.(tsx?|go|java)$/, ""),
      deg: degs[i],
      color: activeSet.has(i) ? highlightCol : "var(--blue)",
      lang: inner.lang,
      loc: inner.nodes[i].loc,
      warn: isTS && activeSet.has(i) && !typeOnly,
    })),
    edges: filtEdges
      .filter((e) => keepSet.has(e.src) && keepSet.has(e.dst))
      .map((e) => {
        const isType = isTS && !e.runtime;
        const inC = activeSet.has(e.src) && activeSet.has(e.dst);
        return {
          src: inner.nodes[e.src].path,
          dst: inner.nodes[e.dst].path,
          rank: isType ? 0 : inC ? 2 : 1,
          dash: isType,
          color: isType ? "var(--purple)" : inC ? highlightCol : "var(--blue)",
          op: isType ? 0.44 : inC ? 0.58 : 0.25,
          sw: inC ? 1.45 : 0.95,
        };
      }),
    groupSplitAt: 0,
    centerBig: isTS ? `${rate}%` : `${allSet.size}/${inner.nodes.length}`,
    centerSub: isTS ? `${activeSet.size}/${inner.nodes.length} ${includeTypeOnly ? "含类型环" : "运行时环"}` : "同包互调参考",
    centerCol,
    stats: isTS
      ? [
          ["运行时环（真缺陷）", `${rtSet.size} / ${inner.nodes.length}`, rtSet.size > 0 ? "var(--danger-ink)" : "var(--green-ink)", "已剥离 import type"],
          ["含纯类型环（参考）", `${allSet.size} / ${inner.nodes.length}`, allSet.size > 0 ? "var(--purple)" : "var(--ink-strong)", `纯类型 ${typeEdgesN} 条边`],
          ["模块内活跃文件", String(keepIdx.length), "var(--ink-strong)", `运行时边 ${rtEdgesN} 条`],
        ]
      : [
          ["内部互调文件", `${allSet.size} / ${inner.nodes.length}`, "var(--amber-ink)", "拆包参考，非违规"],
          ["内部调用边", String(inner.edges.length), "var(--ink-strong)", "剔除共享 struct/type"],
          ["模块内活跃文件", String(keepIdx.length), "var(--ink-strong)", `总计 ${inner.nodes.length} 文件`],
        ],
    listTitle: `模块内引用明细（${listSrc.length} 条）`,
    listRows: listSrc.slice(0, 32).map((e) => ({
      key: `${inner.nodes[e.src]?.path}->${inner.nodes[e.dst]?.path}`,
      badgeCls: isTS && !e.runtime ? "badge-purple" : "badge-blue",
      badgeText: isTS && !e.runtime ? "type" : isTS ? "import" : "call",
      label: `${inner.nodes[e.src]?.label} → ${inner.nodes[e.dst]?.label}`,
      tag: "",
      symbols: e.symbols,
    })),
  };
}
