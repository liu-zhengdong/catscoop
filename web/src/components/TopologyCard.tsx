import { useMemo, useRef, useState } from "react";
import { ArrowLeft } from "lucide-react";
import { fetchInnerTopology } from "../lib/api";
import { langDisplay } from "../lib/metrics";
import type { InnerTopology, OuterTopology } from "../lib/types";
import {
  buildInnerTopoModel,
  buildOuterTopoModel,
  computeChordLayout,
  pickQuickDrills,
  type ChordLayout,
  type TopoViewModel,
} from "./chordMath";

interface TopologyCardProps {
  repoId: string;
  topology: OuterTopology | null;
}

function ChordRingSvg({
  model,
  layout,
  isInner,
  innerLang,
  lockedId,
  hoverEdge,
  onToggleLock,
  onDrill,
}: {
  model: TopoViewModel;
  layout: ChordLayout;
  isInner: boolean;
  innerLang?: string;
  lockedId: string | null;
  hoverEdge: string | null;
  onToggleLock: (id: string) => void;
  onDrill: (id: string) => void;
}) {
  const connected = new Set<string>();
  if (lockedId) {
    connected.add(lockedId);
    model.edges.forEach((e) => {
      if (e.src === lockedId) connected.add(e.dst);
      if (e.dst === lockedId) connected.add(e.src);
    });
  }
  const hiPair = hoverEdge ? hoverEdge.split("->") : null;

  return (
    <>
      <svg className="chord-svg" viewBox="0 0 444 408">
        {layout.groupRings.map((r, i) => (
          <path key={i} d={r.d} fill="none" stroke={r.color} strokeWidth="2" opacity="0.26" strokeLinecap="round" />
        ))}
        <g>
          {layout.edges.map((e, i) => {
            let op = e.op;
            let sw = e.sw;
            if (hoverEdge) {
              op = hoverEdge === e.key ? 0.96 : 0.035;
              sw = hoverEdge === e.key ? 2.5 : 0.7;
            } else if (lockedId) {
              const hit = e.src === lockedId || e.dst === lockedId;
              op = hit ? 0.88 : 0.035;
              sw = hit ? 1.9 : 0.65;
            }
            return (
              <path
                key={i}
                className="chord-edge"
                d={e.d}
                stroke={e.color}
                strokeWidth={sw}
                opacity={op}
                strokeDasharray={e.dash ? "3 2.5" : undefined}
              />
            );
          })}
        </g>
        <g>
          {layout.arcs.map((a) => {
            const isSel = lockedId === a.node.id;
            const dim = (lockedId && !connected.has(a.node.id)) || (hiPair && !hiPair.includes(a.node.id));
            return (
              <g key={a.node.id}>
                <path
                  className="chord-arc"
                  d={a.d}
                  fill="none"
                  stroke={a.node.color}
                  strokeWidth={isSel ? 13 : 9.5}
                  opacity={dim ? 0.22 : isSel ? 1 : 0.88}
                  onClick={() => onToggleLock(a.node.id)}
                  onDoubleClick={() => { if (!isInner) onDrill(a.node.id); }}
                >
                  <title>{`${a.node.id}（连接度 ${a.node.deg}${a.node.files ? ` · ${a.node.files} 文件` : ""}${!isInner ? " · 双击下钻" : ""}）`}</title>
                </path>
                {a.label && (
                  <text className={`chord-lbl ${isSel ? "is-hi" : a.node.warn ? "is-cyc" : ""}`} x={a.label.x} y={a.label.y} textAnchor={a.label.anchor}>
                    {a.label.text}
                  </text>
                )}
              </g>
            );
          })}
        </g>
        <circle cx="222" cy="204" r="56" fill="var(--card)" opacity="0.94" />
        <text x="222" y="200" textAnchor="middle" fill={model.centerCol} fontSize="25" fontWeight="740" className="mono">{model.centerBig}</text>
        <text x="222" y="218" textAnchor="middle" fill="var(--ink-2)" fontSize="11" fontWeight="540">{model.centerSub}</text>
      </svg>

      <div className="chord-legend">
        {isInner ? (
          <>
            <span><i className="chord-swatch" style={{ background: "var(--blue)" }} />运行时引用</span>
            {innerLang === "ts" ? (
              <span><i className="chord-swatch is-dash" />纯 import type</span>
            ) : (
              <span><i className="chord-swatch" style={{ background: "var(--amber)" }} />互调聚类</span>
            )}
          </>
        ) : (
          <>
            <span><i className="kpi-dot" style={{ background: "var(--blue)", marginRight: 4 }} />Go</span>
            <span><i className="kpi-dot" style={{ background: "var(--purple)", marginRight: 4 }} />TS·React</span>
            <span><i className="chord-swatch" style={{ background: "var(--amber)" }} />净耦合</span>
            <span><i className="chord-swatch" style={{ background: "var(--danger)" }} />循环环</span>
          </>
        )}
      </div>
    </>
  );
}

export function TopologyCard({ repoId, topology }: TopologyCardProps) {
  const [selectedMod, setSelectedMod] = useState<string | null>(null);
  const [inner, setInner] = useState<InnerTopology | null>(null);
  const [loadingInner, setLoadingInner] = useState(false);
  const [includeTypeOnly, setIncludeTypeOnly] = useState(false);
  const [langFilter, setLangFilter] = useState<string>("all");
  const [netOnly, setNetOnly] = useState(false);
  const [lockedId, setLockedId] = useState<string | null>(null);
  const [hoverEdge, setHoverEdge] = useState<string | null>(null);

  const drillSeqRef = useRef(0);

  const openDrill = async (modId: string) => {
    const seq = ++drillSeqRef.current;
    setSelectedMod(modId);
    setInner(null);
    setLoadingInner(true);
    setLockedId(null);
    setHoverEdge(null);
    try {
      const res = await fetchInnerTopology(repoId, modId);
      if (drillSeqRef.current === seq) setInner(res);
    } catch {
      if (drillSeqRef.current === seq) setInner(null);
    } finally {
      if (drillSeqRef.current === seq) setLoadingInner(false);
    }
  };

  const exitDrill = () => {
    drillSeqRef.current++;
    setSelectedMod(null);
    setInner(null);
    setLoadingInner(false);
    setLockedId(null);
    setHoverEdge(null);
  };

  const modules = topology?.modules || [];
  const langs = useMemo(() => [...new Set(modules.map((m) => m.lang))], [modules]);
  const quickDrills = useMemo(() => pickQuickDrills(modules), [modules]);
  const isInner = Boolean(selectedMod && inner);

  const model = useMemo(() => {
    if (!topology || modules.length === 0) return null;
    if (isInner && inner) return buildInnerTopoModel(inner, includeTypeOnly, lockedId);
    return buildOuterTopoModel(topology, langFilter, netOnly, lockedId);
  }, [topology, modules.length, isInner, inner, includeTypeOnly, langFilter, netOnly, lockedId]);

  const layout = useMemo(() => (model ? computeChordLayout(model.nodes, model.edges, model.groupSplitAt) : null), [model]);
  if (!topology || modules.length === 0 || !model || !layout) return null;

  const lockedOuter = !isInner && lockedId ? modules.find((m) => m.id === lockedId) : null;

  return (
    <div className="card topo-card">
      <div className="topo-head">
        <div style={{ display: "flex", alignItems: "center", gap: 9, flexWrap: "wrap" }}>
          <span className="section-title">{model.title}</span>
          <span className={`badge ${model.badgeCls}`}>{model.badgeText}</span>
          <span className="section-sub">{model.subText}</span>
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: 7, flexWrap: "wrap" }}>
          {isInner ? (
            inner?.lang === "ts" && (
              <button className={`pill-btn ${includeTypeOnly ? "is-on" : ""}`} onClick={() => setIncludeTypeOnly((v) => !v)}>
                含 import type（紫色参考）
              </button>
            )
          ) : (
            <>
              {langs.length > 1 && (
                <div className="seg seg-sm">
                  <button className={`seg-btn ${langFilter === "all" ? "is-active" : ""}`} onClick={() => { setLangFilter("all"); setLockedId(null); }}>
                    全仓 ({topology.modules.length})
                  </button>
                  {langs.map((l) => (
                    <button key={l} className={`seg-btn ${langFilter === l ? "is-active" : ""}`} onClick={() => { setLangFilter(l); setLockedId(null); }}>
                      {langDisplay(l)}
                    </button>
                  ))}
                </div>
              )}
              <button className={`pill-btn ${netOnly ? "is-on" : ""}`} onClick={() => setNetOnly((v) => !v)}>仅看净耦合与环</button>
            </>
          )}
        </div>
      </div>

      <div className="topo-crumb">
        {isInner ? (
          <>
            <div style={{ display: "flex", alignItems: "center", gap: 7, flexWrap: "wrap" }}>
              <button className="topo-crumb-btn" onClick={exitDrill}><ArrowLeft size={12} />全仓模块</button>
              <span>/</span>
              <strong className="mono" style={{ color: "var(--ink-strong)" }}>{selectedMod}</strong>
              <span className={`badge ${inner?.lang === "ts" ? "badge-purple" : "badge-blue"}`}>
                {inner?.lang === "ts" ? "Web 文件级" : `${langDisplay(inner?.lang || "")} 内部调用`}
              </span>
            </div>
            <span style={{ fontSize: 11.5, color: "var(--ink-3)" }}>
              {inner?.lang === "ts" ? "默认剥离纯类型 import type，只标红运行时真环" : "同包内部引用聚类（拆包参考，非违规）"}
            </span>
          </>
        ) : (
          <>
            <div>
              <strong className="mono" style={{ color: "var(--ink-strong)" }}>全仓模块视图（{topology.modules.length}）</strong>
              {" · 单击弧段锁定上下游，双击或点右侧入口下钻内部文件"}
            </div>
            {quickDrills.length > 0 && (
              <div style={{ display: "flex", alignItems: "center", gap: 6, flexWrap: "wrap" }}>
                <span>试钻:</span>
                {quickDrills.map((q) => (
                  <button key={q.id} className="topo-crumb-btn mono" onClick={() => openDrill(q.id)}>
                    <span className="kpi-dot" style={{ background: q.color }} />{q.id}
                  </button>
                ))}
              </div>
            )}
          </>
        )}
      </div>

      <div className="topo-grid">
        <div className="topo-canvas">
          {loadingInner ? (
            <div className="empty-state">正在按需加载模块内部子图…</div>
          ) : (
            <ChordRingSvg
              model={model}
              layout={layout}
              isInner={isInner}
              innerLang={inner?.lang}
              lockedId={lockedId}
              hoverEdge={hoverEdge}
              onToggleLock={(id) => setLockedId((prev) => (prev === id ? null : id))}
              onDrill={openDrill}
            />
          )}
        </div>

        <div style={{ display: "flex", flexDirection: "column", minWidth: 0 }}>
          <div className="topo-stats">
            {model.stats.map(([k, v, col, s]) => (
              <div key={k} className="topo-stat">
                <div className="topo-stat-k">{k}</div>
                <div className="topo-stat-v mono" style={{ color: col }}>{v}</div>
                <div className="topo-stat-s">{s}</div>
              </div>
            ))}
          </div>

          {lockedOuter && (
            <div className="topo-focus">
              <span className="mono">
                <strong>{lockedOuter.id}</strong>（{lockedOuter.files} 文件 · 依赖 {lockedOuter.fanOut} / 被依赖 {lockedOuter.fanIn}）
              </span>
              <span style={{ display: "inline-flex", gap: 6 }}>
                <button className="pill-btn is-primary" style={{ height: 24, fontSize: 11.5 }} onClick={() => openDrill(lockedOuter.id)}>下钻内部 ↳</button>
                <button className="pill-btn" style={{ height: 24, fontSize: 11.5 }} onClick={() => setLockedId(null)}>清除</button>
              </span>
            </div>
          )}

          {!isInner && topology.cycles && topology.cycles.length > 0 && (
            <div style={{ marginBottom: 10, padding: "8px 10px", borderRadius: 8, background: "var(--danger-tint)", fontSize: 12, color: "var(--danger-ink)" }}>
              <strong>检测到 {topology.cycles.length} 组循环依赖：</strong>
              {topology.cycles.slice(0, 2).map((c) => c.join(" ↔ ")).join(" ｜ ")}
            </div>
          )}

          <div className="section-head" style={{ marginBottom: 6 }}>
            <span style={{ fontSize: 12.5, fontWeight: 620, color: "var(--ink-strong)" }}>{model.listTitle}</span>
            <span style={{ fontSize: 11.5, color: "var(--ink-3)" }}>悬停行高亮弦线</span>
          </div>

          <div className="topo-edges">
            {model.listRows.length === 0 ? (
              <div className="empty-state" style={{ padding: 20 }}>当前视图下无跨模块净耦合或循环边（结构清爽）</div>
            ) : (
              model.listRows.map((r, i) => (
                <div key={`${r.key}-${i}`} className={`topo-edge ${hoverEdge === r.key ? "is-hi" : ""}`} onMouseEnter={() => setHoverEdge(r.key)} onMouseLeave={() => setHoverEdge(null)}>
                  <div className="topo-edge-main">
                    <span className={`badge ${r.badgeCls}`}>{r.badgeText}</span>
                    <span className="topo-edge-path" title={r.label}>{r.label}</span>
                    {r.tag && <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)" }}>{r.tag}</span>}
                  </div>
                  {r.symbols && r.symbols.length > 0 && <div className="topo-edge-syms">调用：{r.symbols.join(", ")}</div>}
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
