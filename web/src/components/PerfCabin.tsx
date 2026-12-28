import { useEffect, useMemo, useState } from "react";
import { fetchPerf } from "../lib/api";
import type { NormalizedBenchRow, PerfReport } from "../lib/types";
import { DeltaPill, PerfDetailTables, PerfTrendSvg, type PerfMetricSpec } from "./PerfTrendSvg";

interface PerfCabinProps {
  repoId: string;
  repoPath: string;
  axisMode: "commit" | "time";
  refreshKey: number;
}

function buildPerfSpecs(report: PerfReport | null): PerfMetricSpec[] {
  const out: PerfMetricSpec[] = [
    { id: "perfIdx", group: "综合", name: "性能总指数", color: "var(--green)", read: (r) => r.perfIdx, fmt: (v) => `${v.toFixed(2)}x` },
    { id: "memIdx", group: "综合", name: "后端内存指数", color: "var(--purple)", read: (r) => r.memIdx, fmt: (v) => `${v.toFixed(2)}x` },
    { id: "memWorstRatio", group: "综合", name: "内存最差单项", color: "var(--danger)", read: (r) => r.memWorstRatio, fmt: (v) => `${v.toFixed(2)}x` },
  ];
  for (const k of (report?.goKeys || []).slice(0, 8)) {
    out.push({ id: `${k}:ns`, group: "后端 CPU", name: k, color: "var(--blue)", read: (r) => (r.go?.[k]?.ns ? r.go[k].ns! / 1e6 : null), fmt: (v) => `${v.toFixed(2)} ms` });
  }
  for (const k of (report?.goKeys || []).slice(0, 8)) {
    out.push({ id: `${k}:bytes`, group: "后端内存", name: `${k} (alloc)`, color: "var(--purple)", read: (r) => (r.go?.[k]?.bytes ? r.go[k].bytes! / 1024 : null), fmt: (v) => (v >= 1024 ? `${(v / 1024).toFixed(2)} MB` : `${v.toFixed(1)} KB`) });
  }
  const webLabels: Record<string, [string, string]> = {
    streamTtftMs: ["流式首字 TTFT", " ms"],
    streamScriptMs: ["流式 JS 脚本耗时", " ms"],
    streamHeapPeakMB: ["流式 JS 堆峰值", " MB"],
    bootDomNodes: ["首屏 DOM 节点数", ""],
  };
  for (const wk of report?.webKeys || []) {
    if (!webLabels[wk]) continue;
    const [lbl, unit] = webLabels[wk];
    out.push({ id: `web:${wk}`, group: "前端体感", name: lbl, color: "var(--amber)", read: (r) => (typeof r.web?.[wk] === "number" ? r.web[wk] : null), fmt: (v) => (unit ? `${v.toFixed(1)}${unit}` : String(Math.round(v))) });
  }
  return out;
}

export function PerfCabin({ repoId, repoPath, axisMode, refreshKey }: PerfCabinProps) {
  const [report, setReport] = useState<PerfReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [metricId, setMetricId] = useState("perfIdx");
  const [fromIdx, setFromIdx] = useState(0);
  const [toIdx, setToIdx] = useState(-1);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    fetchPerf(repoId)
      .then((d) => {
        if (!cancelled) {
          setReport(d);
          setFromIdx(0);
          setToIdx(Math.max(0, (d.records?.length || 1) - 1));
        }
      })
      .catch(() => {
        if (!cancelled) setReport(null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, refreshKey]);

  const specs = useMemo(() => buildPerfSpecs(report), [report]);
  const records = report?.records || [];

  if (loading && !report) return <div className="card empty-state">正在按需加载性能基准历史…</div>;
  if (records.length === 0) {
    return (
      <div className="card card-pad empty-state" style={{ padding: "42px 24px" }}>
        <div style={{ fontSize: 15, fontWeight: 620, color: "var(--ink-strong)", marginBottom: 8 }}>该仓库尚未采集性能基准数据</div>
        <div style={{ marginBottom: 14 }}>在仓库本地执行一次基准采样或导入已有 JSON 历史，即刻点亮性能与内存演化趋势：</div>
        <div className="mono" style={{ display: "inline-block", textAlign: "left", background: "var(--seg-bg)", padding: "10px 14px", borderRadius: 8, fontSize: 12.5, color: "var(--ink-strong)" }}>
          <div>catscoop bench record {repoPath}</div>
          <div style={{ marginTop: 4, color: "var(--ink-2)" }}># 或导入历史 JSON（兼容猫咖 bench-history.json）：</div>
          <div>catscoop bench import {repoPath} --file bench-history.json</div>
        </div>
      </div>
    );
  }

  const effFrom = Math.max(0, Math.min(fromIdx, records.length - 1));
  const effTo = toIdx >= 0 && toIdx < records.length ? toIdx : records.length - 1;
  const fromR = records[effFrom];
  const toR = records[effTo];
  const activeSpec = specs.find((s) => s.id === metricId) || specs[0];
  const latestVal = (idx: number, fn: (r: NormalizedBenchRow) => number | null) => {
    for (let i = idx; i >= 0; i--) { const v = fn(records[i]); if (v !== null) return v; }
    return null;
  };
  const firstVal = (idx: number, fn: (r: NormalizedBenchRow) => number | null) => {
    for (let i = idx; i < records.length; i++) { const v = fn(records[i]); if (v !== null) return v; }
    return null;
  };
  const pickIndices =
    records.length <= 5
      ? records.map((_, i) => i)
      : [...new Set([0, Math.floor(records.length / 2), records.length - 3, records.length - 2, records.length - 1])].filter((i) => i >= 0 && i < records.length);

  const latestGo = [...records].slice(0, effTo + 1).reverse().find((r) => r.go && Object.keys(r.go).length > 0) || toR;
  const baseGo = records.slice(effFrom).find((r) => r.go && Object.keys(r.go).length > 0) || fromR;
  const latestWeb = [...records].slice(0, effTo + 1).reverse().find((r) => r.web && Object.keys(r.web).length > 0);
  const baseWeb = records.slice(effFrom).find((r) => r.web && Object.keys(r.web).length > 0);

  return (
    <div>
      <div className="overview-summary">
        {[
          { id: "perfIdx", name: "性能总指数", ov: firstVal(effFrom, (r) => r.perfIdx), nv: latestVal(effTo, (r) => r.perfIdx), fmt: (v: number | null) => (v == null ? "—" : `${v.toFixed(2)}x`), sub: `Go ${report!.goCount}/${records.length} · Web ${report!.webCount}/${records.length}` },
          { id: "memIdx", name: "后端内存指数", ov: firstVal(effFrom, (r) => r.memIdx), nv: latestVal(effTo, (r) => r.memIdx), fmt: (v: number | null) => (v == null ? "—" : `${v.toFixed(2)}x`), sub: "热路径堆分配几何均值（<1.0x 为优化）" },
          { id: "memWorstRatio", name: "内存最差单项", ov: firstVal(effFrom, (r) => r.memWorstRatio), nv: latestVal(effTo, (r) => r.memWorstRatio), fmt: (v: number | null) => (v == null ? "—" : `${v.toFixed(2)}x`), sub: toR.memWorstKey ? `关注：${toR.memWorstKey}` : "无单项回归" },
          { id: specs[3]?.id || "perfIdx", name: specs[3]?.name || "核心样本", ov: specs[3] ? firstVal(effFrom, specs[3].read) : null, nv: specs[3] ? latestVal(effTo, specs[3].read) : null, fmt: (v: number | null) => (v == null ? "—" : specs[3] ? specs[3].fmt(v) : String(v)), sub: `对比 ${fromR.tag || fromR.hash} → ${toR.tag || toR.hash}` },
        ].map((card) => (
          <button key={card.name} className={`kpi-tile ${metricId === card.id ? "is-selected" : ""}`} onClick={() => setMetricId(card.id)}>
            <div className="kpi-head"><span className="kpi-label">{card.name}</span><DeltaPill oldV={card.ov} newV={card.nv} /></div>
            <div className="kpi-val num">{card.fmt(card.nv)}</div>
            <div className="kpi-sub">{card.sub}</div>
          </button>
        ))}
      </div>

      <div className="grid-2" style={{ marginBottom: 14 }}>
        <div className="card chart-card" style={{ marginBottom: 0 }}>
          <div className="chart-toolbar">
            <div><span className="chart-title">{activeSpec.name} · 演化趋势</span><span className="chart-subtitle" style={{ marginLeft: 8 }}>点击圆点切换目标节点</span></div>
          </div>
          <PerfTrendSvg records={records} activeSpec={activeSpec} effFrom={effFrom} effTo={effTo} axisMode={axisMode} onSelectTo={setToIdx} />
          <div className="inspector-bar">
            <div className="insp-head">
              <span className="badge badge-blue mono">{toR.hash}</span>
              {toR.tag && <span className="badge badge-green">{toR.tag}</span>}
              <span className="insp-title">{toR.msg || "性能基准采样"}</span>
              <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>{toR.env || ""}</span>
            </div>
          </div>
        </div>

        <div className="card card-pad">
          <div className="section-head"><span className="section-title">区间前后实测对比</span><span style={{ fontSize: 12, color: "var(--ink-3)" }}>点击行切左侧趋势</span></div>
          <div style={{ display: "flex", flexDirection: "column", gap: 6, marginBottom: 12 }}>
            {([["基准", effFrom, setFromIdx], ["目标", effTo, setToIdx]] as const).map(([lbl, cur, setFn]) => (
              <div key={lbl} style={{ display: "flex", alignItems: "center", gap: 6, flexWrap: "wrap" }}>
                <span style={{ fontSize: 11.5, color: "var(--ink-3)", width: 32 }}>{lbl}</span>
                {pickIndices.map((i) => (
                  <button key={i} className={`factor-btn mono ${cur === i ? "is-active" : ""}`} onClick={() => setFn(i)}>
                    {records[i].tag || records[i].hash}
                  </button>
                ))}
              </div>
            ))}
          </div>
          <div className="clean-list" style={{ maxHeight: 270, overflowY: "auto" }}>
            {specs.filter((s) => s.group !== "综合").slice(0, 14).map((s) => {
              const ov = firstVal(effFrom, s.read);
              const nv = latestVal(effTo, s.read);
              if (ov === null && nv === null) return null;
              return (
                <button key={s.id} className={`clean-row ${metricId === s.id ? "is-selected" : ""}`} style={{ width: "100%", textAlign: "left" }} onClick={() => setMetricId(s.id)}>
                  <div className="row-main">
                    <div className="row-title">{s.name}</div>
                    <div className="row-sub mono">{ov !== null ? s.fmt(ov) : "—"} → <strong>{nv !== null ? s.fmt(nv) : "—"}</strong></div>
                  </div>
                  <DeltaPill oldV={ov} newV={nv} />
                </button>
              );
            })}
          </div>
        </div>
      </div>

      <PerfDetailTables latestGo={latestGo} baseGo={baseGo} latestWeb={latestWeb} baseWeb={baseWeb} webCount={report!.webCount} totalRecords={records.length} onSelectMetric={setMetricId} />
    </div>
  );
}
