import { useEffect, useId, useMemo, useRef, useState } from "react";
import { GitCompare, User, X } from "lucide-react";
import {
  ALL_METRIC_MAP,
  COMPLEXITY_FACTORS,
  COMPLEXITY_FACTOR_KEYS,
  CONSERVED_FACTORS,
  CONSERVED_FACTOR_KEYS,
  fmtDate,
  fmtSignedK,
  getMetricValue,
  type MetricDef,
  type NumericMetricKey,
} from "../lib/metrics";
import type { AuthorSummary, CommitRow } from "../lib/types";
import { Avatar } from "./Avatar";
import { CommitInspector } from "./CommitInspector";
import {
  CHART_H,
  CHART_PAD,
  CHART_W,
  computeChartGeometry,
  readCommitMetric,
  type AuthorPin,
  type ChartGeometry,
} from "./chartMath";

interface TrendChartProps {
  commits: CommitRow[];
  authors: AuthorSummary[];
  axisMode: "commit" | "time";
  activeMetric: NumericMetricKey;
  compareMetric: NumericMetricKey | null;
  authorFilter: string | null;
  repoUrl?: string;
  onSelectMetric: (k: NumericMetricKey) => void;
  onToggleCompare?: () => void;
  onClearCompare: () => void;
  catalog?: Record<string, MetricDef>;
  customFactors?: MetricDef[];
  titleOverride?: string;
  subtitleOverride?: string;
}

function SvgAvatarCircle({ cx, cy, r, pin, clipId }: { cx: number; cy: number; r: number; pin: AuthorPin; clipId: string }) {
  return (
    <>
      <clipPath id={clipId}>
        <circle cx={cx} cy={cy} r={r} />
      </clipPath>
      <circle cx={cx} cy={cy} r={r} fill={pin.color} />
      <text x={cx} y={cy + r * 0.36} textAnchor="middle" fill="#fff" fontSize={r > 8 ? 8.8 : 8} fontWeight="620">
        {pin.initials}
      </text>
      {pin.avatar && (
        <image href={pin.avatar} x={cx - r} y={cy - r} width={r * 2} height={r * 2} clipPath={`url(#${clipId})`} preserveAspectRatio="xMidYMid slice" />
      )}
    </>
  );
}

function AuthorPinsLayer({ pins, plotH, prefix, onSelectPin }: { pins: AuthorPin[]; plotH: number; prefix: string; onSelectPin: (pin: AuthorPin) => void }) {
  return (
    <>
      {pins.map((pin, idx) => {
        const ringCol = pin.isGood ? "var(--green)" : pin.color;
        const clipId = `${prefix}-cp-${idx}`;
        const onClick = (e: React.MouseEvent) => {
          e.stopPropagation();
          onSelectPin(pin);
        };
        if (pin.mode === "dot") {
          return (
            <g key={`${pin.authorId}-${pin.anchorIdx}`} style={{ cursor: "pointer" }} onClick={onClick}>
              <title>{pin.summary}</title>
              <circle cx={pin.x} cy={pin.y} r="10" fill="var(--pin-bg)" stroke={ringCol} strokeWidth="1.5" />
              <SvgAvatarCircle cx={pin.x} cy={pin.y} r={7.8} pin={pin} clipId={clipId} />
            </g>
          );
        }
        const pinY = Math.max(19, Math.min(pin.y - 28, CHART_PAD.top + plotH - 34));
        return (
          <g key={`${pin.authorId}-${pin.anchorIdx}`} style={{ cursor: "pointer" }} onClick={onClick}>
            <title>{pin.summary}</title>
            <line x1={pin.x} y1={pinY + 12} x2={pin.x} y2={pin.y} stroke={ringCol} strokeWidth="1" strokeDasharray="2 2" opacity="0.55" />
            <circle cx={pin.x} cy={pin.y} r="3.6" fill={ringCol} stroke="var(--pin-bg)" strokeWidth="1.5" />
            <rect x={pin.pillX} y={pinY - 12} width={pin.pillW} height="24" rx="12" fill="var(--pin-bg)" stroke="var(--pin-border)" strokeWidth="1" />
            <SvgAvatarCircle cx={pin.pillX + 12} cy={pinY} r={8.8} pin={pin} clipId={clipId} />
            <text x={pin.pillX + 25} y={pinY + 3.6} fill={pin.isGood ? "var(--green-ink)" : "var(--ink-strong)"} fontSize="10.8" fontWeight="600" className="num">
              {pin.valLabel}
            </text>
          </g>
        );
      })}
    </>
  );
}

function ChartTooltip({ commit, author, m1, m2, alignLeft }: { commit: CommitRow; author?: AuthorSummary; m1: MetricDef; m2: MetricDef | null; alignLeft: boolean }) {
  return (
    <div className="chart-tooltip" style={{ top: 12, left: alignLeft ? 18 : undefined, right: alignLeft ? undefined : 18 }}>
      <div className="tt-top">
        <Avatar author={author} fallbackName={commit.authorName} size="sm" />
        <span className="tt-author">{author?.name || commit.authorName}</span>
        <span className="tt-meta mono">#{commit.i} · {commit.h}</span>
      </div>
      <div className="tt-subj">{commit.s}</div>
      <div className="tt-grid mono">
        <div className="tt-kv"><span className="tt-k">{m1.short}</span><span className="tt-v" style={{ color: m1.color }}>{m1.fmt(readCommitMetric(commit, m1.key))}</span></div>
        <div className="tt-kv"><span className="tt-k">工作集</span><span className="tt-v">{(commit.m.wsKB ?? 0).toFixed(1)} KB</span></div>
        <div className="tt-kv"><span className="tt-k">认知负荷</span><span className="tt-v">~{(commit.m.cogTokK ?? 0).toFixed(1)}k</span></div>
        {m2 ? (
          <div className="tt-kv"><span className="tt-k">{m2.short}</span><span className="tt-v" style={{ color: m2.color }}>{m2.fmt(readCommitMetric(commit, m2.key))}</span></div>
        ) : (
          <div className="tt-kv"><span className="tt-k">净增删</span><span className="tt-v">{fmtSignedK(commit.bizNet)}</span></div>
        )}
      </div>
    </div>
  );
}

function TrendPlotSvg(props: {
  uid: string;
  svgRef: React.RefObject<SVGSVGElement | null>;
  commits: CommitRow[];
  geom: ChartGeometry;
  m1: MetricDef;
  m2: MetricDef | null;
  axisMode: "commit" | "time";
  authorFilter: string | null;
  authorMap: Record<string, AuthorSummary>;
  effSelected: number;
  hoverIdx: number | null;
  brush: { start: number; end: number } | null;
  onMouseDown: (e: React.MouseEvent<SVGSVGElement>) => void;
  onMouseMove: (e: React.MouseEvent<SVGSVGElement>) => void;
  onMouseUp: () => void;
  onMouseLeave: () => void;
  onSelectPin: (pin: AuthorPin) => void;
}) {
  const { uid, svgRef, commits, geom, m1, m2, axisMode, authorFilter, authorMap, effSelected, hoverIdx, brush } = props;
  const plotH = CHART_H - CHART_PAD.top - CHART_PAD.bottom;
  const xTicks = [0, Math.floor((commits.length - 1) / 4), Math.floor((commits.length - 1) / 2), Math.floor(((commits.length - 1) * 3) / 4), commits.length - 1]
    .filter((v, i, arr) => arr.indexOf(v) === i && commits[v]);

  return (
    <svg ref={svgRef} className="chart-svg" viewBox={`0 0 ${CHART_W} ${CHART_H}`} onMouseDown={props.onMouseDown} onMouseMove={props.onMouseMove} onMouseUp={props.onMouseUp} onMouseLeave={props.onMouseLeave}>
      <defs>
        <linearGradient id={`csArea-${uid}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={m1.color} stopOpacity="0.16" />
          <stop offset="100%" stopColor={m1.color} stopOpacity="0.01" />
        </linearGradient>
      </defs>
      {geom.validCount === 0 ? (
        <text x={CHART_W / 2} y={CHART_H / 2} textAnchor="middle" fill="var(--axis-ink)" fontSize="13">
          当前窗口内暂无「{m1.name}」实测样本（可运行 `catscoop ci sync` 同步或切换全量）
        </text>
      ) : (
        <>
          {geom.y1Ticks.map((val, idx) => {
            const y = CHART_PAD.top + plotH - (idx / (geom.y1Ticks.length - 1)) * plotH;
            return (
              <g key={idx}>
                <line x1={CHART_PAD.left} y1={y} x2={CHART_W - CHART_PAD.right} y2={y} stroke="var(--grid-line)" strokeDasharray={idx === 0 ? undefined : "2 3"} />
                <text x={CHART_PAD.left - 8} y={y + 4} textAnchor="end" fontSize="11" fill="var(--axis-ink)" className="mono">{m1.fmt(val)}</text>
                {m2 && geom.y2Ticks[idx] !== undefined && (
                  <text x={CHART_W - CHART_PAD.right + 8} y={y + 4} textAnchor="start" fontSize="11" fill={m2.color} className="mono">{m2.fmt(geom.y2Ticks[idx])}</text>
                )}
              </g>
            );
          })}
          {geom.zeroY !== null && <line x1={CHART_PAD.left} y1={geom.zeroY} x2={CHART_W - CHART_PAD.right} y2={geom.zeroY} stroke="var(--axis-ink)" strokeDasharray="3 3" opacity="0.55" />}
          {geom.threshY !== null && (
            <g>
              <line x1={CHART_PAD.left} y1={geom.threshY} x2={CHART_W - CHART_PAD.right} y2={geom.threshY} stroke="var(--danger)" strokeWidth="1.2" strokeDasharray="5 4" opacity="0.72" />
              <rect x={CHART_W - CHART_PAD.right - 92} y={geom.threshY - 19} width="90" height="16" rx="4" fill="var(--danger-tint)" />
              <text x={CHART_W - CHART_PAD.right - 47} y={geom.threshY - 7} textAnchor="middle" fill="var(--danger-ink)" fontSize="10.5" fontWeight="600">{m1.thresholdLabel}</text>
            </g>
          )}
          {brush && <rect x={geom.xs[brush.start]} y={CHART_PAD.top} width={Math.max(4, geom.xs[brush.end] - geom.xs[brush.start])} height={plotH} fill="var(--blue-tint)" stroke="var(--blue)" strokeOpacity="0.4" rx="3" />}
          {geom.area1 && <path d={geom.area1} fill={`url(#csArea-${uid})`} />}
          {commits.length === 1 && geom.ys1[0] !== null ? (
            <g>
              <circle cx={geom.xs[0]} cy={geom.ys1[0]!} r="5.5" fill={m1.color} />
              <text x={geom.xs[0]} y={geom.ys1[0]! - 14} textAnchor="middle" fontSize="12" fill="var(--ink-2)">当前仅含 1 条历史提交（浅克隆），完整仓库将渲染演化趋势线</text>
            </g>
          ) : (
            geom.line1 && <path d={geom.line1} fill="none" stroke={m1.color} strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          )}
          {m2 && geom.line2 && <path d={geom.line2} fill="none" stroke={m2.color} strokeWidth="1.8" strokeDasharray="4 3" opacity="0.88" />}
          {commits.map((c, idx) => {
            const y = geom.ys1[idx];
            if (y === null) return null;
            if (m1.sparse) return <circle key={c.hash} cx={geom.xs[idx]} cy={y} r="3.8" fill={authorMap[c.a]?.color || m1.color} stroke="var(--pin-bg)" strokeWidth="1.4" />;
            if (CONSERVED_FACTOR_KEYS.has(m1.key) && c.m.adrChanged) return <circle key={c.hash} cx={geom.xs[idx]} cy={y} r="4.2" fill="var(--danger)" stroke="var(--pin-bg)" strokeWidth="1.5"><title>改动规则/ADR</title></circle>;
            if (authorFilter && c.a === authorFilter) return <circle key={c.hash} cx={geom.xs[idx]} cy={y} r="3.5" fill={authorMap[c.a]?.color || "var(--blue)"} stroke="var(--pin-bg)" strokeWidth="1.2" />;
            if (c.bizNet < -300) return <circle key={c.hash} cx={geom.xs[idx]} cy={y} r="3.1" fill="var(--green)" stroke="var(--pin-bg)" strokeWidth="1.2"><title>显著瘦身 {fmtSignedK(c.bizNet)}</title></circle>;
            return null;
          })}
          <AuthorPinsLayer pins={geom.pins} plotH={plotH} prefix={uid} onSelectPin={props.onSelectPin} />
          {geom.xs[effSelected] !== undefined && <line x1={geom.xs[effSelected]} y1={CHART_PAD.top} x2={geom.xs[effSelected]} y2={CHART_H - CHART_PAD.bottom} stroke="var(--crosshair)" strokeDasharray="3 3" />}
          {hoverIdx !== null && geom.xs[hoverIdx] !== undefined && <line x1={geom.xs[hoverIdx]} y1={CHART_PAD.top} x2={geom.xs[hoverIdx]} y2={CHART_H - CHART_PAD.bottom} stroke="var(--blue)" strokeOpacity="0.45" strokeWidth="1.2" />}
          {xTicks.map((idx) => (
            <text key={idx} x={geom.xs[idx]} y={CHART_H - 8} textAnchor={idx === 0 ? "start" : idx === commits.length - 1 ? "end" : "middle"} fontSize="11" fill="var(--axis-ink)" className="mono">
              {axisMode === "time" ? fmtDate(commits[idx].ts) : `#${commits[idx].i} (${fmtDate(commits[idx].ts)})`}
            </text>
          ))}
        </>
      )}
    </svg>
  );
}

export function TrendChart({
  commits,
  authors,
  axisMode,
  activeMetric,
  compareMetric,
  authorFilter,
  repoUrl,
  onSelectMetric,
  onToggleCompare,
  onClearCompare,
  catalog,
  customFactors,
  titleOverride,
  subtitleOverride,
}: TrendChartProps) {
  const uid = useId().replace(/:/g, "");
  const svgRef = useRef<SVGSVGElement | null>(null);
  const [selectedIdx, setSelectedIdx] = useState(-1);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const [brush, setBrush] = useState<{ start: number; end: number } | null>(null);
  const [dragStart, setDragStart] = useState<number | null>(null);
  const [showAvatars, setShowAvatars] = useState(true);

  useEffect(() => {
    setBrush(null);
    setHoverIdx(null);
    setDragStart(null);
  }, [commits]);

  const authorMap = useMemo(() => Object.fromEntries(authors.map((a) => [a.id, a])), [authors]);
  const map = catalog || ALL_METRIC_MAP;
  const m1 = map[activeMetric] || COMPLEXITY_FACTORS[0];
  const m2 = compareMetric ? map[compareMetric] || null : null;
  const effSelected = selectedIdx >= 0 && selectedIdx < commits.length ? selectedIdx : commits.length - 1;
  const latest = commits[commits.length - 1];

  const geom = useMemo(
    () => computeChartGeometry(commits, axisMode, m1, m2, showAvatars, authorFilter, authorMap),
    [commits, axisMode, m1, m2, showAvatars, authorFilter, authorMap],
  );

  if (commits.length === 0) return <div className="card chart-card empty-state">暂无历史提交快照</div>;

  const nearestIndex = (clientX: number) => {
    const svg = svgRef.current;
    if (!svg || geom.xs.length === 0) return 0;
    const rect = svg.getBoundingClientRect();
    const xSvg = ((clientX - rect.left) / rect.width) * CHART_W;
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < geom.xs.length; i++) {
      if (m1.sparse && geom.ys1[i] === null) continue;
      const d = Math.abs(geom.xs[i] - xSvg);
      if (d < bestDist) {
        bestDist = d;
        best = i;
      }
    }
    return best;
  };

  const hoveredCommit = hoverIdx !== null ? commits[hoverIdx] : null;
  const factorList =
    customFactors && customFactors.length > 1
      ? customFactors
      : COMPLEXITY_FACTOR_KEYS.has(activeMetric)
        ? COMPLEXITY_FACTORS
        : CONSERVED_FACTOR_KEYS.has(activeMetric)
          ? CONSERVED_FACTORS
          : null;

  return (
    <div className="card chart-card">
      <div className="chart-toolbar">
        <div style={{ display: "flex", alignItems: "baseline", gap: 10, flexWrap: "wrap" }}>
          <span className="chart-title">
            {titleOverride ? `${titleOverride} · ${m1.name}` : m2 ? `${m1.name} vs ${m2.name}` : m1.name}
          </span>
          <span className="chart-subtitle">
            {subtitleOverride || m1.desc}
            {m1.sparse ? ` · 实测 ${geom.validCount} 次` : ""}
            {authorFilter && authorMap[authorFilter] ? ` · 仅高亮 ${authorMap[authorFilter].name}` : ""}
          </span>
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: 7, flexWrap: "wrap" }}>
          <span className="badge badge-neutral"><span className="kpi-dot" style={{ background: m1.color }} />{m1.name}</span>
          <button className={`pill-btn ${showAvatars ? "is-on" : ""}`} onClick={() => setShowAvatars((v) => !v)}>
            <User size={13} />节点头像
          </button>
          {m2 ? (
            <button className="pill-btn is-on" onClick={onClearCompare}>
              <GitCompare size={13} />对比：{m2.name}<X size={12} />
            </button>
          ) : onToggleCompare ? (
            <button className="pill-btn" onClick={onToggleCompare} title="或按住 Shift 点击上方任意 KPI 卡叠加对比">
              <GitCompare size={13} />叠加对比
            </button>
          ) : null}
        </div>
      </div>

      {factorList && (
        <div className="factor-tray">
          {factorList.map((fm) => {
            const val = fm.sparse
              ? [...commits].reverse().map((c) => getMetricValue(c.m, fm.key)).find((v) => v !== null)
              : getMetricValue(latest.m, fm.key);
            return (
              <button key={fm.key} className={`factor-btn ${activeMetric === fm.key ? "is-active" : ""}`} onClick={() => onSelectMetric(fm.key)}>
                <span>{fm.short}</span>
                <span className="factor-val mono">{fm.fmt(val)}</span>
              </button>
            );
          })}
        </div>
      )}

      <div className="chart-stage">
        <TrendPlotSvg
          uid={uid}
          svgRef={svgRef}
          commits={commits}
          geom={geom}
          m1={m1}
          m2={m2}
          axisMode={axisMode}
          authorFilter={authorFilter}
          authorMap={authorMap}
          effSelected={effSelected}
          hoverIdx={hoverIdx}
          brush={brush}
          onMouseDown={(e) => setDragStart(nearestIndex(e.clientX))}
          onMouseMove={(e) => {
            const idx = nearestIndex(e.clientX);
            setHoverIdx(idx);
            if (dragStart !== null && idx !== dragStart) setBrush({ start: Math.min(dragStart, idx), end: Math.max(dragStart, idx) });
          }}
          onMouseUp={() => {
            if (dragStart !== null) {
              if (!brush || brush.start === brush.end) {
                setSelectedIdx(dragStart);
                setBrush(null);
              }
              setDragStart(null);
            }
          }}
          onMouseLeave={() => {
            setHoverIdx(null);
            setDragStart(null);
          }}
          onSelectPin={(pin) => {
            setBrush(pin.count > 1 ? { start: Math.max(0, pin.localStart - 1), end: pin.anchorIdx } : null);
            setSelectedIdx(pin.anchorIdx);
          }}
        />
        {hoveredCommit && hoverIdx !== null && (
          <ChartTooltip commit={hoveredCommit} author={authorMap[hoveredCommit.a]} m1={m1} m2={m2} alignLeft={hoverIdx > commits.length * 0.62} />
        )}
      </div>

      <CommitInspector commits={commits} effSelected={effSelected} brush={brush} authorMap={authorMap} repoUrl={repoUrl} onSelectIdx={setSelectedIdx} onClearBrush={() => setBrush(null)} />
    </div>
  );
}
