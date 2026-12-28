import { Activity, Clock, Code2, Repeat, ShieldCheck, TrendingUp } from "lucide-react";
import {
  COMPLEXITY_FACTOR_KEYS,
  CONSERVED_FACTOR_KEYS,
  KPI_METRICS,
  type NumericMetricKey,
} from "../lib/metrics";
import type { CommitRow } from "../lib/types";

interface KpiStripProps {
  commits: CommitRow[];
  activeMetric: NumericMetricKey;
  compareMetric: NumericMetricKey | null;
  onSelectMetric: (k: NumericMetricKey, shiftKey: boolean) => void;
}

const ICONS: Record<string, typeof Activity> = {
  complexity: Activity,
  totalLoc: Code2,
  testCases: ShieldCheck,
  ciSec: Clock,
  mass20: TrendingUp,
  churnRate: Repeat,
};

export function KpiStrip({ commits, activeMetric, compareMetric, onSelectMetric }: KpiStripProps) {
  const latest = commits[commits.length - 1]?.m;
  const first = commits[0]?.m;
  if (!latest) return null;

  const measuredCI = commits.filter((c) => typeof c.m.ciSec === "number");
  const latestCI = measuredCI[measuredCI.length - 1]?.m.ciSec ?? null;
  const firstCI = measuredCI[0]?.m.ciSec ?? null;

  return (
    <div className="kpi-strip">
      {KPI_METRICS.map((def) => {
        const curVal = def.sparse ? latestCI : (latest[def.key] as number | undefined);
        const prevVal = def.sparse ? firstCI : (first?.[def.key] as number | undefined);
        const diff =
          curVal != null && prevVal != null && (!def.sparse || measuredCI.length >= 2)
            ? Number((curVal - prevVal).toFixed(3))
            : null;
        const warn = def.threshold !== undefined && curVal != null && curVal >= def.threshold && curVal > 0;
        const pct =
          def.threshold && curVal != null
            ? Math.min(100, Math.max(5, Math.round((Math.max(0, curVal) / def.threshold) * 100)))
            : 100;
        const railColor = warn ? "var(--danger)" : pct >= 78 ? "var(--amber)" : def.color;
        const Icon = ICONS[def.key] || Activity;
        const isSel =
          activeMetric === def.key ||
          (def.key === "complexity" && COMPLEXITY_FACTOR_KEYS.has(activeMetric)) ||
          (def.key === "mass20" && CONSERVED_FACTOR_KEYS.has(activeMetric) && activeMetric !== "churnRate");
        const isCmp = compareMetric === def.key;

        let badgeCls = "badge-neutral";
        if (diff !== null && Math.abs(diff) > 0.0005) {
          if (def.higherIsWorse) badgeCls = diff > 0 ? "badge-red" : "badge-green";
          else if (def.higherIsGood) badgeCls = diff > 0 ? "badge-green" : "badge-red";
          else badgeCls = diff > 0 ? "badge-blue" : "badge-green";
        }
        const diffLabel =
          diff === null ? "—" : Math.abs(diff) < 0.0005 ? "0" : def.fmtDelta(diff);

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
              <span className="kpi-val num">{def.fmt(curVal)}</span>
              <span className={`badge ${badgeCls} mono`}>{diffLabel}</span>
            </div>
            <div className="kpi-sub">{def.sub(latest, measuredCI.length)}</div>
            <div className="kpi-rail">
              <div
                className="kpi-rail-fill"
                style={{
                  width: `${pct}%`,
                  background: railColor,
                  opacity: def.threshold && curVal != null ? 0.78 : 0.25,
                }}
              />
            </div>
          </button>
        );
      })}
    </div>
  );
}
