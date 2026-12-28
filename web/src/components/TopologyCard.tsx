import { useMemo, useState } from "react";
import { ArrowLeft, Network } from "lucide-react";
import { fetchInnerTopology } from "../lib/api";
import { langColor, langDisplay } from "../lib/metrics";
import type { InnerTopology, OuterTopology } from "../lib/types";

interface TopologyCardProps {
  repoId: string;
  topology: OuterTopology | null;
}

export function TopologyCard({ repoId, topology }: TopologyCardProps) {
  const [selectedMod, setSelectedMod] = useState<string | null>(null);
  const [inner, setInner] = useState<InnerTopology | null>(null);
  const [loadingInner, setLoadingInner] = useState(false);
  const [includeTypeOnly, setIncludeTypeOnly] = useState(false);
  const [langFilter, setLangFilter] = useState<string>("all");
  const [hoveredIdx, setHoveredIdx] = useState<number | null>(null);

  const openDrill = async (modId: string) => {
    setSelectedMod(modId);
    setLoadingInner(true);
    setHoveredIdx(null);
    try {
      const data = await fetchInnerTopology(repoId, modId);
      setInner(data);
    } catch {
      setInner(null);
    } finally {
      setLoadingInner(false);
    }
  };

  const exitDrill = () => {
    setSelectedMod(null);
    setInner(null);
    setHoveredIdx(null);
  };

  const langs = useMemo(() => {
    if (!topology) return [];
    return [...new Set(topology.modules.map((m) => m.lang))];
  }, [topology]);

  // Filter outer modules by language if selected (and keep top 36 for crisp chord readability)
  const visibleOuter = useMemo(() => {
    if (!topology) return { modules: [], edges: [] as { src: number; dst: number; kind: number }[] };
    const keepIdx: number[] = [];
    const oldToNew = new Map<number, number>();
    topology.modules.forEach((m, i) => {
      if (langFilter !== "all" && m.lang !== langFilter) return;
      if (keepIdx.length >= 42) return;
      oldToNew.set(i, keepIdx.length);
      keepIdx.push(i);
    });
    const mods = keepIdx.map((i) => topology.modules[i]);
    const edges = topology.edges
      .filter((e) => oldToNew.has(e.src) && oldToNew.has(e.dst))
      .map((e) => ({ src: oldToNew.get(e.src)!, dst: oldToNew.get(e.dst)!, kind: e.kind }));
    return { modules: mods, edges };
  }, [topology, langFilter]);

  if (!topology || topology.modules.length === 0) {
    return null;
  }

  // Render circular chord graph (either outer modules or drilled-down inner files)
  const isInner = Boolean(selectedMod && inner);
  const items = isInner
    ? inner!.nodes.slice(0, 42).map((n) => ({
        id: n.path,
        label: n.label,
        sub: `${n.loc} 行`,
        color: langColor(inner!.lang),
        warn: false,
      }))
    : visibleOuter.modules.map((m) => ({
        id: m.id,
        label: m.label,
        sub: `${m.files} 文件 · ${m.loc} 行`,
        color: m.inCycle ? "var(--danger)" : langColor(m.lang),
        warn: m.inCycle,
      }));

  const edges = isInner
    ? inner!.edges
        .filter((e) => e.src < items.length && e.dst < items.length && (includeTypeOnly || e.runtime))
        .map((e) => ({
          src: e.src,
          dst: e.dst,
          kind: !e.runtime ? 3 : 1, // 3 = purple type-only, 1 = runtime
          symbols: e.symbols,
        }))
    : visibleOuter.edges.map((e) => ({ ...e, symbols: undefined as string[] | undefined }));

  const R = 152;
  const CX = 280;
  const CY = 260;
  const n = Math.max(1, items.length);
  const pos = items.map((_, i) => {
    const angle = (i / n) * Math.PI * 2 - Math.PI / 2;
    return {
      x: CX + Math.cos(angle) * R,
      y: CY + Math.sin(angle) * R,
      lx: CX + Math.cos(angle) * (R + 12),
      ly: CY + Math.sin(angle) * (R + 12),
      angle,
    };
  });

  const edgeColor = (kind: number) => {
    if (kind === 2) return "var(--danger)";
    if (kind === 1) return "var(--amber)";
    if (kind === 3) return "var(--purple)";
    return "var(--ink-3)";
  };

  return (
    <div className="card topo-card">
      <div className="topo-head">
        <div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
          <Network size={16} color="var(--blue)" />
          <span className="section-title">
            {isInner ? `模块内部下钻 · ${selectedMod}` : "模块耦合拓扑与循环依赖"}
          </span>
          {!isInner && (
            <span style={{ fontSize: 12.5, color: "var(--ink-2)" }}>
              点击任意节点或右侧模块按需下钻文件级依赖
            </span>
          )}
          {isInner && inner?.lang === "ts" && (
            <label style={{ display: "inline-flex", alignItems: "center", gap: 5, fontSize: 12, color: "var(--ink-2)", cursor: "pointer" }}>
              <input
                type="checkbox"
                checked={includeTypeOnly}
                onChange={(e) => setIncludeTypeOnly(e.target.checked)}
              />
              显示纯 import type（紫色参考）
            </label>
          )}
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
          {isInner ? (
            <button className="pill-btn" onClick={exitDrill}>
              <ArrowLeft size={13} />
              返回模块总览
            </button>
          ) : (
            langs.length > 1 && (
              <div className="seg">
                <button
                  className={`seg-btn ${langFilter === "all" ? "is-active" : ""}`}
                  onClick={() => setLangFilter("all")}
                >
                  全部语言
                </button>
                {langs.map((l) => (
                  <button
                    key={l}
                    className={`seg-btn ${langFilter === l ? "is-active" : ""}`}
                    onClick={() => setLangFilter(l)}
                  >
                    {langDisplay(l)}
                  </button>
                ))}
              </div>
            )
          )}
        </div>
      </div>

      <div className="topo-grid">
        {/* Left: SVG Ring / Chord Graph */}
        <div className="topo-svg-wrap">
          {loadingInner ? (
            <div className="empty-state">正在按需加载模块内部子图…</div>
          ) : (
            <svg width="100%" viewBox="0 0 560 520" style={{ maxWidth: 540 }}>
              {/* Chords */}
              {edges.map((e, i) => {
                const a = pos[e.src];
                const b = pos[e.dst];
                if (!a || !b) return null;
                const active = hoveredIdx === null || hoveredIdx === e.src || hoveredIdx === e.dst;
                const op = active ? (e.kind === 2 ? 0.85 : e.kind === 1 ? 0.52 : e.kind === 3 ? 0.45 : 0.16) : 0.04;
                return (
                  <path
                    key={i}
                    d={`M ${a.x.toFixed(1)} ${a.y.toFixed(1)} Q ${CX} ${CY} ${b.x.toFixed(1)} ${b.y.toFixed(1)}`}
                    fill="none"
                    stroke={edgeColor(e.kind)}
                    strokeWidth={e.kind === 2 ? 2.1 : 1.3}
                    strokeDasharray={e.kind === 3 ? "4 3" : undefined}
                    strokeOpacity={op}
                  />
                );
              })}

              {/* Nodes with radial non-overlapping labels */}
              {items.map((it, i) => {
                const p = pos[i];
                const deg = (p.angle * 180) / Math.PI;
                const flip = deg > 90 || deg < -90;
                const rot = flip ? deg + 180 : deg;
                const shortLabel = it.label.length > 16 ? "…" + it.label.slice(-15) : it.label;
                return (
                  <g
                    key={it.id}
                    style={{ cursor: isInner ? "default" : "pointer" }}
                    onMouseEnter={() => setHoveredIdx(i)}
                    onMouseLeave={() => setHoveredIdx(null)}
                    onClick={() => {
                      if (!isInner) openDrill(it.id);
                    }}
                  >
                    <circle
                      cx={p.x}
                      cy={p.y}
                      r={hoveredIdx === i ? 6 : 4}
                      fill={it.color}
                      stroke="var(--card)"
                      strokeWidth="1.4"
                    />
                    <text
                      x={p.lx}
                      y={p.ly}
                      dy="0.32em"
                      fontSize="9.5"
                      fill={hoveredIdx === i ? "var(--ink-strong)" : "var(--ink-2)"}
                      fontWeight={hoveredIdx === i ? 620 : 450}
                      textAnchor={flip ? "end" : "start"}
                      transform={`rotate(${rot.toFixed(1)}, ${p.lx.toFixed(1)}, ${p.ly.toFixed(1)})`}
                      className="mono"
                    >
                      {shortLabel}
                    </text>
                  </g>
                );
              })}
            </svg>
          )}
        </div>

        {/* Right: 3-up Stats + Interactive Module / Inner Edge List */}
        <div>
          {isInner ? (
            <>
              <div className="topo-stats">
                <div className="topo-stat">
                  <div className="topo-stat-k">模块内文件</div>
                  <div className="topo-stat-v mono">{inner!.nodes.length}</div>
                </div>
                <div className="topo-stat">
                  <div className="topo-stat-k">内部引用边</div>
                  <div className="topo-stat-v mono">{edges.length}</div>
                </div>
                <div className="topo-stat">
                  <div className="topo-stat-k">{inner!.lang === "ts" ? "运行时环" : "同包互调团"}</div>
                  <div className="topo-stat-v mono">
                    {(inner!.lang === "ts" ? inner!.runtimeCycles?.length : inner!.allCycles?.length) || 0}
                  </div>
                </div>
              </div>
              <div className="clean-list" style={{ maxHeight: 280, overflowY: "auto" }}>
                {edges.length === 0 ? (
                  <div className="empty-state" style={{ padding: 20 }}>
                    当前模块内部无跨文件引用边（结构内聚）
                  </div>
                ) : (
                  edges.slice(0, 24).map((e, i) => (
                    <div key={i} className="clean-row">
                      <span className={`badge ${e.kind === 3 ? "badge-purple" : "badge-blue"}`}>
                        {e.kind === 3 ? "type" : "ref"}
                      </span>
                      <div className="row-main">
                        <div className="row-title mono">
                          {items[e.src]?.label} → {items[e.dst]?.label}
                        </div>
                        {e.symbols && e.symbols.length > 0 && (
                          <div className="row-sub mono">调用符号：{e.symbols.join(", ")}</div>
                        )}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </>
          ) : (
            <>
              <div className="topo-stats">
                <div className="topo-stat">
                  <div className="topo-stat-k">模块总数</div>
                  <div className="topo-stat-v mono">{topology.modules.length}</div>
                </div>
                <div className="topo-stat">
                  <div className="topo-stat-k">净耦合边 / 总边</div>
                  <div className="topo-stat-v mono">
                    {topology.netEdges} <span style={{ fontSize: 13, color: "var(--ink-3)" }}>/ {topology.totalEdges}</span>
                  </div>
                </div>
                <div className="topo-stat">
                  <div className="topo-stat-k">模块成环率</div>
                  <div
                    className="topo-stat-v mono"
                    style={{ color: topology.cycleNodes > 0 ? "var(--danger)" : "var(--green)" }}
                  >
                    {topology.cycleRate.toFixed(1)}%
                  </div>
                </div>
              </div>

              {topology.cycles && topology.cycles.length > 0 && (
                <div style={{ marginBottom: 10, padding: "8px 10px", borderRadius: 8, background: "var(--danger-tint)", fontSize: 12, color: "var(--danger-ink)" }}>
                  <strong>检测到 {topology.cycles.length} 组循环依赖：</strong>
                  {topology.cycles.slice(0, 2).map((c) => c.join(" ↔ ")).join(" ｜ ")}
                </div>
              )}

              <div className="clean-list" style={{ maxHeight: 270, overflowY: "auto" }}>
                {visibleOuter.modules.slice(0, 20).map((m) => (
                  <button
                    key={m.id}
                    className="clean-row"
                    style={{ width: "100%", textAlign: "left" }}
                    onClick={() => openDrill(m.id)}
                  >
                    <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(m.lang) }}>
                      {langDisplay(m.lang)}
                    </span>
                    <div className="row-main">
                      <div className="row-title mono">{m.label}</div>
                      <div className="row-sub mono">
                        {m.files} 文件 · {m.loc} 行 · 被依赖 {m.fanIn} / 依赖 {m.fanOut}
                      </div>
                    </div>
                    {m.inCycle ? (
                      <span className="badge badge-red">成环</span>
                    ) : m.netOut + m.netIn > 0 ? (
                      <span className="badge badge-amber mono">净耦合 {m.netOut + m.netIn}</span>
                    ) : (
                      <span className="badge badge-green">健康</span>
                    )}
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
