import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { ALL_METRIC_MAP, fmtDate, fmtSec, fmtSignedK, type NumericMetricKey } from "../lib/metrics";
import type { AuthorSummary, CommitRow } from "../lib/types";
import { readCommitMetric } from "./chartMath";

interface CommitInspectorProps {
  commits: CommitRow[];
  effSelected: number;
  brush: { start: number; end: number } | null;
  authorMap: Record<string, AuthorSummary>;
  onSelectIdx: (idx: number) => void;
  onClearBrush: () => void;
}

const INSP_KEYS: NumericMetricKey[] = ["complexity", "branches", "depEdges", "surface", "mass20", "churnRate", "totalLoc"];

function deltaBadgeClass(k: NumericMetricKey, d: number | null): string {
  const def = ALL_METRIC_MAP[k];
  if (d === null || Math.abs(d) < 0.001) return "badge-neutral";
  if (def.higherIsWorse) return d > 0 ? "badge-red" : "badge-green";
  return d > 0 ? "badge-blue" : "badge-green";
}

export function CommitInspector({
  commits,
  effSelected,
  brush,
  authorMap,
  onSelectIdx,
  onClearBrush,
}: CommitInspectorProps) {
  const activeCommit = commits[effSelected];
  const prevCommit = commits[Math.max(0, effSelected - 1)];
  const brushC0 = brush ? commits[brush.start] : null;
  const brushC1 = brush ? commits[brush.end] : null;

  if (brush && brushC0 && brushC1) {
    return (
      <div className="inspector-bar">
        <div className="insp-head">
          <span className="badge badge-blue">区间体检</span>
          <span className="insp-title mono">
            #{brushC0.i} ({brushC0.h}) → #{brushC1.i} ({brushC1.h}) · 共 {brush.end - brush.start} 次提交
          </span>
          <button className="pill-btn" onClick={onClearBrush}>
            <X size={13} />
            清除框选
          </button>
        </div>
        <div className="insp-deltas">
          {INSP_KEYS.map((k) => {
            const def = ALL_METRIC_MAP[k];
            const v0 = readCommitMetric(brushC0, k);
            const v1 = readCommitMetric(brushC1, k);
            const d = v0 !== null && v1 !== null ? Number((v1 - v0).toFixed(3)) : null;
            return (
              <div key={k} className="delta-chip">
                <span className="dk">{def.short}</span>
                <span className="dv mono">
                  {def.fmt(v0)} → {def.fmt(v1)}
                </span>
                {d !== null && <span className={`badge ${deltaBadgeClass(k, d)} mono`}>{def.fmtDelta(d)}</span>}
              </div>
            );
          })}
        </div>
      </div>
    );
  }

  return (
    <div className="inspector-bar">
      <div className="insp-head">
        <span className="av" style={{ background: authorMap[activeCommit.a]?.color || "var(--blue)" }}>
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
          +{activeCommit.add} / -{activeCommit.del}
        </span>
        <span className="badge badge-neutral mono">
          {activeCommit.files} 文件 · 工作集 {activeCommit.m.wsKB.toFixed(1)} KB
        </span>
        {activeCommit.m.adrChanged && <span className="badge badge-red">改红线/ADR</span>}
        {activeCommit.bizNet >= 800 && <span className="badge badge-amber mono">大净增 {fmtSignedK(activeCommit.bizNet)}</span>}
        {(activeCommit.m.innerFixes ?? 0) > 0 && (
          <span className="badge badge-amber mono">内含 {activeCommit.m.innerFixes} fix</span>
        )}
        {typeof activeCommit.m.ciSec === "number" && (
          <span className={`badge ${activeCommit.m.ciConclusion && activeCommit.m.ciConclusion !== "success" ? "badge-red" : "badge-amber"} mono`}>
            CI {fmtSec(activeCommit.m.ciSec)}
          </span>
        )}
        <div style={{ display: "inline-flex", gap: 2 }}>
          <button
            className="icon-btn"
            disabled={effSelected <= 0}
            onClick={() => onSelectIdx(Math.max(0, effSelected - 1))}
            title="上一条提交"
            aria-label="上一条提交"
          >
            <ChevronLeft size={15} />
          </button>
          <button
            className="icon-btn"
            disabled={effSelected >= commits.length - 1}
            onClick={() => onSelectIdx(Math.min(commits.length - 1, effSelected + 1))}
            title="下一条提交"
            aria-label="下一条提交"
          >
            <ChevronRight size={15} />
          </button>
        </div>
      </div>
      <div className="insp-deltas">
        {INSP_KEYS.map((k) => {
          const def = ALL_METRIC_MAP[k];
          const v0 = readCommitMetric(prevCommit, k);
          const v1 = readCommitMetric(activeCommit, k);
          const d = v0 !== null && v1 !== null ? Number((v1 - v0).toFixed(3)) : null;
          return (
            <div key={k} className="delta-chip">
              <span className="dk">{def.short}</span>
              <span className="dv mono">{def.fmt(v1)}</span>
              {d !== null && Math.abs(d) >= 0.001 && (
                <span className={`badge ${deltaBadgeClass(k, d)} mono`}>{def.fmtDelta(d)}</span>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}
