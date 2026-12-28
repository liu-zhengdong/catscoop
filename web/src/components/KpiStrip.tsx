import { Activity, AlertTriangle, Code2, Copy, GitFork, Repeat } from "lucide-react";
import { KPI_METRICS, type MetricKey } from "../lib/metrics";
import type { CommitRow } from "../lib/types";

interface KpiStripProps {
  commits: CommitRow[];
  activeMetric: MetricKey;
  compareMetric: MetricKey | null;
  onSelectMetric: (k: MetricKey, shiftKey: boolean) => void;
}

const ICONS: Record<string, typeof Activity> = {
  complexity: Activity,
  hardFindings: AlertTriangle,
  couplingEdges: GitFork,
  churnRate: Repeat,
  dupRate: Copy,
  bizLoc: Code2,
};

export function KpiStrip({ commits, activeMetric, compareMetric, onSelectMetric }: KpiStripProps) {
  const latest = commits[commits.length - 1]?.m;
  const first = commits[0]?.m;
  if (!latest) return null;

  return (
    <div className="kpi-strip">
      {KPI_METRICS.map((def) => {
        const cur = latest[def.key];
        const prev = first ? first[def.key] : cur;
        const diff = Number((cur - prev).toFixed(3));
        const warn = def.threshold !== undefined && cur >= def.threshold && cur > 0;
        const pct =
          def.threshold && def.threshold > 0
            ? Math.min(100, Math.max(5, Math.round((Math.max(0, cur) / def.threshold) * 100)))
            : 100;
        const railColor = warn ? "var(--danger)" : pct >= 78 ? "var(--amber)" : def.color;
        const Icon = ICONS[def.key] || Activity;
        const isSel = activeMetric === def.key;
        const isCmp = compareMetric === def.key;

        let badgeCls = "badge-neutral";
        if (Math.abs(diff) > 0.0005) {
          const good = def.lowerIsBetter ? diff < 0 : diff > 0;
          badgeCls = good ? "badge-green" : "badge-red";
        }
        const diffLabel =
          Math.abs(diff) < 0.0005
            ? "持平"
            : `${diff > 0 ? "+" : ""}${def.key === "complexity" ? diff.toFixed(2) + "x" : def.key.endsWith("Rate") ? diff.toFixed(1) + "%" : Math.round(diff)}`;

        return (
          <button
            key={def.key}
            className={`kpi-tile ${isSel ? "is-selected" : ""} ${isCmp ? "is-compare" : ""}`}
            onClick={(e) => onSelectMetric(def.key, e.shiftKey)}
            title="点击切换主曲线 · Shift+点击叠加对比"
          >
            <div className="kpi-head">
              <span className="kpi-label">{def.name}</span>
              <Icon size={14} color={warn ? "var(--danger)" : def.color} />
            </div>
            <div className="kpi-val-row">
              <span className="kpi-val num">{def.fmt(cur)}</span>
              <span className={`badge ${badgeCls} mono`}>{diffLabel}</span>
            </div>
            <div className="kpi-sub">{def.sub(latest)}</div>
            <div className="kpi-rail">
              <div
                className="kpi-rail-fill"
                style={{
                  width: `${pct}%`,
                  background: railColor,
                  opacity: def.threshold ? 0.78 : 0.25,
                }}
              />
            </div>
          </button>
        );
      })}
    </div>
  );
}
