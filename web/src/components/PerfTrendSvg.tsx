import { fmtDate } from "../lib/metrics";
import type { NormalizedBenchRow } from "../lib/types";

export interface PerfMetricSpec {
  id: string;
  group: string;
  name: string;
  color: string;
  read: (r: NormalizedBenchRow) => number | null;
  fmt: (v: number) => string;
}

export function fmtNs(ns: number | undefined): string {
  if (!ns) return "—";
  if (ns >= 1e6) return `${(ns / 1e6).toFixed(2)} ms`;
  if (ns >= 1e3) return `${(ns / 1e3).toFixed(1)} µs`;
  return `${Math.round(ns)} ns`;
}

export function fmtBytes(b: number | undefined): string {
  if (b == null) return "—";
  if (b >= 1048576) return `${(b / 1048576).toFixed(2)} MB`;
  if (b >= 1024) return `${(b / 1024).toFixed(1)} KB`;
  return `${Math.round(b)} B`;
}

export function DeltaPill({ oldV, newV }: { oldV: number | null; newV: number | null }) {
  if (oldV == null || newV == null || oldV === 0) return <span className="badge badge-neutral mono">—</span>;
  const pct = ((newV - oldV) / oldV) * 100;
  if (Math.abs(pct) < 0.5) return <span className="badge badge-neutral mono">0.0%</span>;
  return (
    <span className={`badge ${pct < 0 ? "badge-green" : "badge-red"} mono`}>
      {pct > 0 ? "+" : ""}
      {pct.toFixed(1)}%
    </span>
  );
}

export function PerfTrendSvg({
  records,
  activeSpec,
  effFrom,
  effTo,
  axisMode,
  onSelectTo,
}: {
  records: NormalizedBenchRow[];
  activeSpec: PerfMetricSpec;
  effFrom: number;
  effTo: number;
  axisMode: "commit" | "time";
  onSelectTo: (idx: number) => void;
}) {
  const pts = records
    .map((r, idx) => ({ idx, r, v: activeSpec.read(r) }))
    .filter((p): p is { idx: number; r: NormalizedBenchRow; v: number } => p.v !== null);

  const W = 760;
  const H = 286;
  const PAD = { t: 28, r: 22, b: 32, l: 64 };
  const plotW = W - PAD.l - PAD.r;
  const plotH = H - PAD.t - PAD.b;
  let lo = pts.length ? Math.min(...pts.map((p) => p.v)) : 0;
  let hi = pts.length ? Math.max(...pts.map((p) => p.v)) : 1;
  if (lo === hi) {
    lo = Math.max(0, lo * 0.8);
    hi = hi * 1.2 || 1;
  }
  const pad = (hi - lo) * 0.14;
  lo = Math.max(0, lo - pad);
  hi = hi + pad;

  const minTs = pts[0]?.r.ts || 0;
  const maxTs = Math.max(minTs + 1, pts[pts.length - 1]?.r.ts || minTs + 1);
  const coords = pts.map((p, pos) => {
    const x =
      pts.length === 1
        ? PAD.l + plotW / 2
        : axisMode === "time"
          ? PAD.l + ((p.r.ts - minTs) / (maxTs - minTs)) * plotW
          : PAD.l + (pos / (pts.length - 1)) * plotW;
    const y = PAD.t + plotH - ((p.v - lo) / Math.max(1e-6, hi - lo)) * plotH;
    return { ...p, x, y };
  });
  const lineD = coords.map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(" ");
  const areaD =
    coords.length > 1
      ? `${lineD} L${coords[coords.length - 1].x.toFixed(1)},${PAD.t + plotH} L${coords[0].x.toFixed(1)},${PAD.t + plotH} Z`
      : "";
  const dense = coords.length > 40;

  return (
    <svg className="chart-svg" viewBox={`0 0 ${W} ${H}`}>
      <defs>
        <linearGradient id="csPerfGrad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={activeSpec.color} stopOpacity="0.18" />
          <stop offset="100%" stopColor={activeSpec.color} stopOpacity="0.01" />
        </linearGradient>
      </defs>
      {[0, 0.25, 0.5, 0.75, 1].map((r, i) => {
        const v = lo + (hi - lo) * r;
        const y = PAD.t + plotH - r * plotH;
        return (
          <g key={i}>
            <line x1={PAD.l} y1={y} x2={W - PAD.r} y2={y} stroke="var(--grid-line)" />
            <text x={PAD.l - 8} y={y + 4} textAnchor="end" fontSize="11" fill="var(--axis-ink)" className="mono">
              {activeSpec.fmt(v)}
            </text>
          </g>
        );
      })}
      {areaD && <path d={areaD} fill="url(#csPerfGrad)" />}
      {coords.length > 1 && <path d={lineD} fill="none" stroke={activeSpec.color} strokeWidth="2.3" strokeLinejoin="round" />}
      {coords.map((p, pos) => {
        const isTo = p.idx === effTo;
        const isFrom = p.idx === effFrom;
        const showLbl = pos % Math.max(1, Math.ceil(coords.length / 7)) === 0 || pos === coords.length - 1 || isTo;
        return (
          <g key={p.idx} style={{ cursor: "pointer" }} onClick={() => onSelectTo(p.idx)}>
            <circle
              cx={p.x}
              cy={p.y}
              r={isTo ? 5.2 : isFrom ? 4.2 : dense ? 2.1 : 3.2}
              fill={isTo || isFrom || !dense ? "var(--card)" : activeSpec.color}
              stroke={activeSpec.color}
              strokeWidth={isTo ? 2.5 : dense ? 1 : 1.8}
            />
            {showLbl && (
              <text x={p.x} y={H - 8} textAnchor="middle" fontSize="10.5" fill={isTo ? "var(--ink-strong)" : "var(--axis-ink)"} className="mono">
                {axisMode === "time" ? fmtDate(p.r.ts) : p.r.tag || p.r.hash}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

export function PerfDetailTables({
  latestGo,
  baseGo,
  latestWeb,
  baseWeb,
  webCount,
  totalRecords,
  onSelectMetric,
}: {
  latestGo: NormalizedBenchRow;
  baseGo: NormalizedBenchRow;
  latestWeb?: NormalizedBenchRow;
  baseWeb?: NormalizedBenchRow;
  webCount: number;
  totalRecords: number;
  onSelectMetric: (id: string) => void;
}) {
  return (
    <div className="grid-2">
      <div className="card card-pad">
        <div className="section-head">
          <span className="section-title">后端核心热路径明细 ({Object.keys(latestGo.go || {}).length} 项)</span>
          <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>{latestGo.hash}</span>
        </div>
        <div className="clean-list" style={{ maxHeight: 300, overflowY: "auto" }}>
          {Object.entries(latestGo.go || {}).map(([k, cur]) => (
            <button key={k} className="clean-row" style={{ width: "100%", textAlign: "left" }} onClick={() => onSelectMetric(`${k}:ns`)}>
              <div className="row-main"><div className="row-title mono">{k}</div></div>
              <span className="mono" style={{ fontSize: 12, color: "var(--ink-strong)" }}>{fmtNs(cur.ns)}</span>
              <span className="mono" style={{ fontSize: 12, color: "var(--ink-2)", minWidth: 68, textAlign: "right" }}>{fmtBytes(cur.bytes)}</span>
              <DeltaPill oldV={baseGo.go?.[k]?.ns ?? null} newV={cur.ns ?? null} />
            </button>
          ))}
        </div>
      </div>

      <div className="card card-pad">
        <div className="section-head">
          <span className="section-title">前端渲染体感明细</span>
          <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>Web {webCount}/{totalRecords}</span>
        </div>
        <div className="clean-list" style={{ maxHeight: 300, overflowY: "auto" }}>
          {latestWeb?.web ? (
            Object.entries(latestWeb.web).map(([k, v]) => (
              <div key={k} className="clean-row">
                <div className="row-main"><div className="row-title mono">{k}</div></div>
                <span className="mono" style={{ fontWeight: 600, color: "var(--ink-strong)" }}>
                  {typeof v === "number" ? Number(v.toFixed(2)) : String(v)}
                </span>
                <DeltaPill oldV={baseWeb?.web?.[k] ?? null} newV={v} />
              </div>
            ))
          ) : (
            <div className="empty-state" style={{ padding: 24 }}>当前未采集前端渲染体感基准</div>
          )}
        </div>
      </div>
    </div>
  );
}
