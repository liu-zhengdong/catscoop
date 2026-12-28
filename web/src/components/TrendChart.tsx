import { useMemo, useRef, useState } from "react";
import { ChevronLeft, ChevronRight, GitCompare, X } from "lucide-react";
import { ALL_METRIC_MAP, FACTOR_METRICS, fmtDate, fmtSignedK, type MetricKey } from "../lib/metrics";
import type { AuthorSummary, CommitRow } from "../lib/types";

interface TrendChartProps {
  commits: CommitRow[];
  authors: AuthorSummary[];
  axisMode: "commit" | "time";
  activeMetric: MetricKey;
  compareMetric: MetricKey | null;
  authorFilter: string | null;
  onSelectMetric: (k: MetricKey) => void;
  onClearCompare: () => void;
}

const W = 1240;
const H = 300;
const PAD = { top: 22, right: 56, bottom: 32, left: 56 };

export function TrendChart({
  commits,
  authors,
  axisMode,
  activeMetric,
  compareMetric,
  authorFilter,
  onSelectMetric,
  onClearCompare,
}: TrendChartProps) {
  const svgRef = useRef<SVGSVGElement | null>(null);
  const [selectedIdx, setSelectedIdx] = useState<number>(-1);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const [brush, setBrush] = useState<{ start: number; end: number } | null>(null);
  const [dragStart, setDragStart] = useState<number | null>(null);

  const authorMap = useMemo(() => {
    const m: Record<string, AuthorSummary> = {};
    for (const a of authors) m[a.id] = a;
    return m;
  }, [authors]);

  const m1 = ALL_METRIC_MAP[activeMetric] || FACTOR_METRICS[0];
  const m2 = compareMetric ? ALL_METRIC_MAP[compareMetric] : null;
  const effSelected = selectedIdx >= 0 && selectedIdx < commits.length ? selectedIdx : commits.length - 1;
  const latest = commits[commits.length - 1];

  const { pts1, pts2, y1Ticks, y2Ticks, xs } = useMemo(() => {
    const n = commits.length;
    if (n === 0) return { pts1: "", pts2: "", y1Ticks: [] as number[], y2Ticks: [] as number[], xs: [] as number[] };
    const plotW = W - PAD.left - PAD.right;
    const plotH = H - PAD.top - PAD.bottom;

    const minTs = commits[0].ts;
    const maxTs = Math.max(minTs + 1, commits[n - 1].ts);
    const xArr = commits.map((c, idx) => {
      if (n === 1) return PAD.left + plotW / 2;
      const t = axisMode === "time" ? (c.ts - minTs) / (maxTs - minTs) : idx / (n - 1);
      return PAD.left + t * plotW;
    });

    const scale = (key: MetricKey) => {
      const vals = commits.map((c) => c.m[key]);
      let lo = Math.min(...vals);
      let hi = Math.max(...vals);
      if (lo === hi) {
        lo = Math.max(0, lo - 1);
        hi = hi + 1;
      } else {
        const pad = (hi - lo) * 0.1;
        lo = Math.max(0, lo - pad);
        hi = hi + pad;
      }
      const ticks = [0, 0.33, 0.66, 1].map((r) => lo + (hi - lo) * r);
      const pts = commits.map((c, i) => {
        const y = PAD.top + plotH - ((c.m[key] - lo) / (hi - lo)) * plotH;
        return `${xArr[i].toFixed(1)},${y.toFixed(1)}`;
      });
      return { pts: pts.join(" "), ticks };
    };

    const s1 = scale(m1.key);
    const s2 = m2 ? scale(m2.key) : null;
    return { pts1: s1.pts, pts2: s2?.pts || "", y1Ticks: s1.ticks, y2Ticks: s2?.ticks || [], xs: xArr };
  }, [commits, axisMode, m1.key, m2]);

  if (commits.length === 0) {
    return <div className="card chart-card empty-state">暂无历史提交快照</div>;
  }

  const nearestIndex = (clientX: number) => {
    const svg = svgRef.current;
    if (!svg || xs.length === 0) return 0;
    const rect = svg.getBoundingClientRect();
    const xSvg = ((clientX - rect.left) / rect.width) * W;
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < xs.length; i++) {
      const d = Math.abs(xs[i] - xSvg);
      if (d < bestDist) {
        bestDist = d;
        best = i;
      }
    }
    return best;
  };

  const handleMouseDown = (e: React.MouseEvent<SVGSVGElement>) => {
    const idx = nearestIndex(e.clientX);
    setDragStart(idx);
  };

  const handleMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const idx = nearestIndex(e.clientX);
    setHoverIdx(idx);
    if (dragStart !== null && idx !== dragStart) {
      setBrush({ start: Math.min(dragStart, idx), end: Math.max(dragStart, idx) });
    }
  };

  const handleMouseUp = () => {
    if (dragStart !== null) {
      if (!brush || brush.start === brush.end) {
        setSelectedIdx(dragStart);
        setBrush(null);
      }
      setDragStart(null);
    }
  };

  const plotH = H - PAD.top - PAD.bottom;
  const activeCommit = commits[effSelected];
  const prevCommit = commits[Math.max(0, effSelected - 1)];
  const hoveredCommit = hoverIdx !== null ? commits[hoverIdx] : null;
  const inspKeys: MetricKey[] = ["complexity", "hardFindings", "couplingEdges", "churnRate", "dupRate", "bizLoc"];

  const brushC0 = brush ? commits[brush.start] : null;
  const brushC1 = brush ? commits[brush.end] : null;

  return (
    <div className="card chart-card">
      <div className="chart-toolbar">
        <div style={{ display: "flex", alignItems: "baseline", gap: 10, flexWrap: "wrap" }}>
          <span className="chart-title">{m2 ? `${m1.name} vs ${m2.name}` : m1.name}</span>
          <span className="chart-subtitle">{m1.desc} · 拖拽图表可框选区间体检</span>
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span className="badge badge-neutral">
            <span style={{ width: 7, height: 7, borderRadius: 99, background: m1.color }} />
            {m1.name}
          </span>
          {m2 && (
            <button className="pill-btn is-on" onClick={onClearCompare}>
              <GitCompare size={13} />
              对比：{m2.name}
              <X size={12} />
            </button>
          )}
        </div>
      </div>

      {/* Sub-factor drill-down bar */}
      <div className="factor-bar">
        {FACTOR_METRICS.map((fm) => (
          <button
            key={fm.key}
            className={`factor-btn ${activeMetric === fm.key ? "is-active" : ""}`}
            onClick={() => onSelectMetric(fm.key)}
          >
            <span>{fm.short}</span>
            <span className="mono">{fm.fmt(latest.m[fm.key])}</span>
          </button>
        ))}
      </div>

      <div className="chart-stage">
        <svg
          ref={svgRef}
          className="chart-svg"
          viewBox={`0 0 ${W} ${H}`}
          onMouseDown={handleMouseDown}
          onMouseMove={handleMouseMove}
          onMouseUp={handleMouseUp}
          onMouseLeave={() => {
            setHoverIdx(null);
            setDragStart(null);
          }}
        >
          {/* Horizontal grid & Y1 ticks */}
          {y1Ticks.map((val, idx) => {
            const y = PAD.top + plotH - (idx / (y1Ticks.length - 1)) * plotH;
            return (
              <g key={idx}>
                <line x1={PAD.left} y1={y} x2={W - PAD.right} y2={y} stroke="var(--grid-line)" strokeWidth="1" />
                <text
                  x={PAD.left - 8}
                  y={y + 4}
                  textAnchor="end"
                  fontSize="11"
                  fill="var(--axis-ink)"
                  className="mono"
                >
                  {m1.fmt(val)}
                </text>
                {m2 && y2Ticks[idx] !== undefined && (
                  <text
                    x={W - PAD.right + 8}
                    y={y + 4}
                    textAnchor="start"
                    fontSize="11"
                    fill={m2.color}
                    className="mono"
                  >
                    {m2.fmt(y2Ticks[idx])}
                  </text>
                )}
              </g>
            );
          })}

          {/* Brush selection band */}
          {brush && (
            <rect
              x={xs[brush.start]}
              y={PAD.top}
              width={Math.max(4, xs[brush.end] - xs[brush.start])}
              height={plotH}
              fill="var(--blue-tint)"
              rx="4"
            />
          )}

          {/* Primary line or single-point marker */}
          {commits.length === 1 && xs[0] !== undefined ? (
            <g>
              <circle cx={xs[0]} cy={PAD.top + plotH / 2} r="5.5" fill={m1.color} />
              <text
                x={xs[0]}
                y={PAD.top + plotH / 2 - 14}
                textAnchor="middle"
                fontSize="12"
                fill="var(--ink-2)"
              >
                当前仅含 1 条历史提交（浅克隆），完整仓库将渲染演化趋势线
              </text>
            </g>
          ) : (
            pts1 && (
              <polyline
                fill="none"
                stroke={m1.color}
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
                points={pts1}
              />
            )
          )}

          {/* Secondary overlay line */}
          {m2 && pts2 && (
            <polyline
              fill="none"
              stroke={m2.color}
              strokeWidth="1.9"
              strokeDasharray="5 4"
              strokeLinecap="round"
              strokeLinejoin="round"
              points={pts2}
            />
          )}

          {/* Author highlight dots when filtered */}
          {authorFilter &&
            commits.map((c, idx) => {
              if (c.a !== authorFilter) return null;
              const lo = y1Ticks[0];
              const hi = y1Ticks[y1Ticks.length - 1];
              const y = PAD.top + plotH - ((c.m[m1.key] - lo) / Math.max(0.0001, hi - lo)) * plotH;
              return <circle key={c.hash} cx={xs[idx]} cy={y} r="3.5" fill={authorMap[c.a]?.color || "var(--blue)"} />;
            })}

          {/* Selected commit vertical marker */}
          {xs[effSelected] !== undefined && (
            <line
              x1={xs[effSelected]}
              y1={PAD.top}
              x2={xs[effSelected]}
              y2={H - PAD.bottom}
              stroke="var(--crosshair)"
              strokeDasharray="3 3"
              strokeWidth="1"
            />
          )}

          {/* Hover crosshair */}
          {hoverIdx !== null && xs[hoverIdx] !== undefined && (
            <line
              x1={xs[hoverIdx]}
              y1={PAD.top}
              x2={xs[hoverIdx]}
              y2={H - PAD.bottom}
              stroke="var(--blue)"
              strokeOpacity="0.45"
              strokeWidth="1.2"
            />
          )}

          {/* X-axis labels */}
          {[0, Math.floor((commits.length - 1) / 2), commits.length - 1].map((idx) => {
            const c = commits[idx];
            if (!c) return null;
            return (
              <text
                key={idx}
                x={xs[idx]}
                y={H - 8}
                textAnchor={idx === 0 ? "start" : idx === commits.length - 1 ? "end" : "middle"}
                fontSize="11"
                fill="var(--axis-ink)"
                className="mono"
              >
                {axisMode === "time" ? fmtDate(c.ts) : `#${c.i} (${c.h})`}
              </text>
            );
          })}
        </svg>

        {hoveredCommit && hoverIdx !== null && (
          <div
            className="chart-tooltip"
            style={{
              top: 12,
              left: hoverIdx > commits.length * 0.65 ? 18 : undefined,
              right: hoverIdx <= commits.length * 0.65 ? 18 : undefined,
            }}
          >
            <div style={{ display: "flex", justifyContent: "space-between", gap: 8, marginBottom: 4 }}>
              <span style={{ fontWeight: 620, color: "var(--ink-strong)" }}>{hoveredCommit.authorName}</span>
              <span className="mono" style={{ color: "var(--ink-3)" }}>
                #{hoveredCommit.i} · {hoveredCommit.h}
              </span>
            </div>
            <div style={{ color: "var(--ink)", marginBottom: 6, lineHeight: 1.35 }}>{hoveredCommit.s}</div>
            <div style={{ display: "flex", justifyContent: "space-between" }} className="mono">
              <span style={{ color: "var(--ink-2)" }}>{m1.name}</span>
              <strong style={{ color: m1.color }}>{m1.fmt(hoveredCommit.m[m1.key])}</strong>
            </div>
            {m2 && (
              <div style={{ display: "flex", justifyContent: "space-between", marginTop: 2 }} className="mono">
                <span style={{ color: "var(--ink-2)" }}>{m2.name}</span>
                <strong style={{ color: m2.color }}>{m2.fmt(hoveredCommit.m[m2.key])}</strong>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Commit / Brush Inspector Bar */}
      <div className="inspector-bar">
        {brush && brushC0 && brushC1 ? (
          <>
            <div className="insp-head">
              <span className="badge badge-blue">区间体检</span>
              <span className="insp-title mono">
                #{brushC0.i} ({brushC0.h}) → #{brushC1.i} ({brushC1.h}) · 共 {brush.end - brush.start} 次提交
              </span>
              <button className="pill-btn" onClick={() => setBrush(null)}>
                <X size={13} />
                清除框选
              </button>
            </div>
            <div className="insp-deltas">
              {inspKeys.map((k) => {
                const def = ALL_METRIC_MAP[k];
                const v0 = brushC0.m[k];
                const v1 = brushC1.m[k];
                const d = Number((v1 - v0).toFixed(3));
                const cls = Math.abs(d) < 0.001 ? "badge-neutral" : d < 0 ? "badge-green" : "badge-red";
                return (
                  <div key={k} className="delta-chip">
                    <span className="dk">{def.short}</span>
                    <span className="dv mono">
                      {def.fmt(v0)} → {def.fmt(v1)}
                    </span>
                    <span className={`badge ${cls} mono`}>{d > 0 ? `+${d}` : d}</span>
                  </div>
                );
              })}
            </div>
          </>
        ) : (
          <>
            <div className="insp-head">
              <span
                className="av"
                style={{ background: authorMap[activeCommit.a]?.color || "var(--blue)" }}
              >
                {authorMap[activeCommit.a]?.initials || activeCommit.authorName.slice(0, 1)}
              </span>
              <span style={{ fontWeight: 620, color: "var(--ink-strong)" }}>{activeCommit.authorName}</span>
              <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>
                #{activeCommit.i} · {activeCommit.h} · {fmtDate(activeCommit.ts, true)}
              </span>
              <span className="insp-title" title={activeCommit.s}>
                {activeCommit.s}
              </span>
              <span className={`badge ${activeCommit.bizNet < 0 ? "badge-green" : "badge-blue"} mono`}>
                业务 {fmtSignedK(activeCommit.bizNet)}
              </span>
              <span className="badge badge-neutral mono">
                +{activeCommit.add} / -{activeCommit.del} ({activeCommit.files} 文件)
              </span>
              <div style={{ display: "inline-flex", gap: 2 }}>
                <button
                  className="icon-btn"
                  disabled={effSelected <= 0}
                  onClick={() => setSelectedIdx(Math.max(0, effSelected - 1))}
                  title="上一条提交"
                  aria-label="上一条提交"
                >
                  <ChevronLeft size={15} />
                </button>
                <button
                  className="icon-btn"
                  disabled={effSelected >= commits.length - 1}
                  onClick={() => setSelectedIdx(Math.min(commits.length - 1, effSelected + 1))}
                  title="下一条提交"
                  aria-label="下一条提交"
                >
                  <ChevronRight size={15} />
                </button>
              </div>
            </div>
            <div className="insp-deltas">
              {inspKeys.map((k) => {
                const def = ALL_METRIC_MAP[k];
                const v0 = prevCommit.m[k];
                const v1 = activeCommit.m[k];
                const d = Number((v1 - v0).toFixed(3));
                const cls = Math.abs(d) < 0.001 ? "badge-neutral" : d < 0 ? "badge-green" : "badge-red";
                return (
                  <div key={k} className="delta-chip">
                    <span className="dk">{def.short}</span>
                    <span className="dv mono">{def.fmt(v1)}</span>
                    {Math.abs(d) >= 0.001 && (
                      <span className={`badge ${cls} mono`}>{d > 0 ? `+${d}` : d}</span>
                    )}
                  </div>
                );
              })}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
