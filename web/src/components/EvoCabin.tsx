import { useEffect, useState } from "react";
import { fetchEvo } from "../lib/api";
import { langColor, langDisplay } from "../lib/metrics";
import type { EvoReport } from "../lib/types";

interface EvoCabinProps {
  repoId: string;
  refreshKey: number;
}

const KIND_META: Record<string, { cls: string; label: string }> = {
  "hard-ast": { cls: "badge-red", label: "AST 红线" },
  "cycle-module": { cls: "badge-red", label: "循环依赖" },
  "ratchet-tight": { cls: "badge-amber", label: "棘轮贴线" },
  "rework-hotspot": { cls: "badge-blue", label: "高频返修" },
  "conserved-spike": { cls: "badge-purple", label: "守恒陡增" },
};

function EvoSummaryStrip({ evo }: { evo: EvoReport }) {
  const { ratchet: r, meta } = evo;
  return (
    <div className="evo-summary-grid">
      <div className="kpi-tile">
        <div className="kpi-label">{r.hasFile ? "棘轮豁免文件" : "超 800 行文件"}</div>
        <div className="kpi-val num">{r.hasFile ? r.exemptFiles : (r.files?.length ?? 0)}</div>
        <div className="kpi-sub">{r.hasFile ? `缓冲 +${r.fileBuffer} 行 · 紧绷 ${r.headroomZero} 份` : "未初始化 .catscoop.ratchet.json"}</div>
      </div>
      <div className="kpi-tile">
        <div className="kpi-label">巨石文件 ≥1k</div>
        <div className="kpi-val num" style={{ color: r.monoliths > 0 ? "var(--amber)" : "var(--green)" }}>{r.monoliths}</div>
        <div className="kpi-sub">单文件超千行待按职责拆分</div>
      </div>
      <div className="kpi-tile">
        <div className="kpi-label">AST 守卫红线 / 规则</div>
        <div className="kpi-val num" style={{ color: meta.hardFindings > 0 ? "var(--danger)" : "var(--green)" }}>
          {meta.hardFindings} <span style={{ fontSize: 13, color: "var(--ink-3)" }}>/ {meta.activeRules} 规则</span>
        </div>
        <div className="kpi-sub">警告 {meta.warnFindings} · 循环节点 {meta.cycleNodes}</div>
      </div>
      <div className="kpi-tile">
        <div className="kpi-label">近 100 提交修复热点</div>
        <div className="kpi-val num">{meta.fixHotspotCount}</div>
        <div className="kpi-sub">非测试业务源码高频 fix/覆写</div>
      </div>
      <div className="kpi-tile">
        <div className="kpi-label">基准 / CI 实测样本</div>
        <div className="kpi-val num">{meta.benchCount} <span style={{ fontSize: 13, color: "var(--ink-3)" }}>/ {meta.ciCount}</span></div>
        <div className="kpi-sub">性能基准点 · CI 耗时记录</div>
      </div>
    </div>
  );
}

export function EvoCabin({ repoId, refreshKey }: EvoCabinProps) {
  const [evo, setEvo] = useState<EvoReport | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    fetchEvo(repoId)
      .then((d) => {
        if (!cancelled) setEvo(d);
      })
      .catch(() => {
        if (!cancelled) setEvo(null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, refreshKey]);

  if (loading && !evo) {
    return <div className="card empty-state">正在加载进化闭环快照…</div>;
  }
  if (!evo) {
    return <div className="card empty-state">暂无进化闭环数据，请点击顶栏「增量扫描」生成。</div>;
  }

  const r = evo.ratchet;
  const meta = evo.meta;

  return (
    <div>
      <EvoSummaryStrip evo={evo} />

      {/* Row 1: Ratchet Headroom + Next Evolution Targets */}
      <div className="grid-2" style={{ marginBottom: 14 }}>
        <div className="card card-pad">
          <div className="section-head">
            <span className="section-title">棘轮豁免与单文件余量</span>
            <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>
              {r.hasFile ? `实读基线 · 缓冲 +${r.fileBuffer} 行` : "按默认 800 行红线估算"}
            </span>
          </div>
          <div className="clean-list" style={{ maxHeight: 360, overflowY: "auto" }}>
            {!r.files || r.files.length === 0 ? (
              <div className="empty-state" style={{ padding: 24 }}>
                当前无超限/豁免巨石文件，结构清爽
              </div>
            ) : (
              r.files.map((f) => {
                const pct = f.limit > 0 ? Math.min(100, Math.round((f.loc / f.limit) * 100)) : 100;
                const bCls = f.headroom <= 0 ? "badge-red" : f.headroom <= 15 ? "badge-amber" : "badge-green";
                const fillCol = f.headroom <= 0 ? "var(--danger)" : f.headroom <= 15 ? "var(--amber)" : "var(--green)";
                return (
                  <div key={f.path} className="clean-row">
                    <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(f.lang) }}>
                      {langDisplay(f.lang)}
                    </span>
                    <div className="row-main">
                      <div className="row-title mono" title={f.path}>
                        {f.path}
                      </div>
                    </div>
                    <div className="headroom-bar" title={`${pct}% (${f.loc}/${f.limit})`}>
                      <div style={{ width: `${pct}%`, height: "100%", background: fillCol, borderRadius: 99 }} />
                    </div>
                    <span className="mono" style={{ fontSize: 12, color: "var(--ink-2)", minWidth: 84, textAlign: "right" }}>
                      {f.loc}/{f.limit}
                    </span>
                    <span className={`badge ${bCls} mono`} style={{ minWidth: 68, justifyContent: "center" }}>
                      {f.headroom <= 0 ? `超 ${Math.abs(f.headroom)} 行` : `余 ${f.headroom} 行`}
                    </span>
                  </div>
                );
              })
            )}
          </div>
        </div>

        <div className="card card-pad">
          <div className="section-head">
            <span className="section-title">下一进化靶点 Top {evo.targets?.length || 0}</span>
            <span style={{ fontSize: 12, color: "var(--ink-3)" }}>确定性只读筛选 · 无假总分</span>
          </div>
          <div className="clean-list" style={{ maxHeight: 360, overflowY: "auto" }}>
            {!evo.targets || evo.targets.length === 0 ? (
              <div className="empty-state" style={{ padding: 24 }}>
                当前无高优进化靶点
              </div>
            ) : (
              evo.targets.map((t, i) => {
                const km = KIND_META[t.kind] || { cls: "badge-blue", label: t.kind };
                return (
                  <div key={`${t.kind}-${t.path}-${i}`} className="clean-row">
                    <span className={`badge ${km.cls}`}>{km.label}</span>
                    <div className="row-main">
                      <div className="row-title mono" title={t.path}>
                        {t.path}
                        {t.line && t.line > 1 ? `:${t.line}` : ""}
                      </div>
                      <div className="row-sub">{t.reason}</div>
                      {t.evidence && t.evidence[0] && (
                        <div className="row-sub mono" style={{ color: "var(--ink-3)" }}>
                          {t.evidence[0]}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </div>

      {/* Row 2: Fix Hotspots + AST Rule Breakdown */}
      <div className="grid-2">
        <div className="card card-pad">
          <div className="section-head">
            <span className="section-title">高频修复热点 Top {evo.fixHotspots?.length || 0}</span>
            <span style={{ fontSize: 12, color: "var(--ink-3)" }}>近 100 提交 · 仅非测试业务源码</span>
          </div>
          <div className="clean-list" style={{ maxHeight: 320, overflowY: "auto" }}>
            {!evo.fixHotspots || evo.fixHotspots.length === 0 ? (
              <div className="empty-state" style={{ padding: 24 }}>
                近 100 次提交无高频修复聚集
              </div>
            ) : (
              evo.fixHotspots.map((h) => (
                <div key={h.path} className="clean-row">
                  <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(h.lang) }}>
                    {langDisplay(h.lang)}
                  </span>
                  <div className="row-main">
                    <div className="row-title mono" title={h.path}>
                      {h.path}
                    </div>
                  </div>
                  <span className="badge badge-amber mono">修复 {h.fixCount}</span>
                  {h.reworkCount > 0 && <span className="badge badge-purple mono">覆写 {h.reworkCount}</span>}
                  <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)", minWidth: 56, textAlign: "right" }}>
                    {h.loc} 行
                  </span>
                </div>
              ))
            )}
          </div>
        </div>

        <div className="card card-pad">
          <div className="section-head">
            <span className="section-title">AST 守卫规则命中分布</span>
            <span style={{ fontSize: 12, color: "var(--ink-3)" }}>支持 `// catscoop:allow &lt;原因&gt;` 豁免</span>
          </div>
          <div className="clean-list" style={{ maxHeight: 320, overflowY: "auto" }}>
            {!evo.ruleBreakdown || evo.ruleBreakdown.length === 0 ? (
              <div className="empty-state" style={{ padding: 24 }}>
                全部 {meta.activeRules} 条 AST 守卫规则零命中
              </div>
            ) : (
              evo.ruleBreakdown.map((rb) => (
                <div key={rb.rule} className="clean-row">
                  <span className={`badge ${rb.severity === "hard" ? "badge-red" : rb.severity === "warn" ? "badge-amber" : "badge-neutral"}`}>
                    {rb.severity === "hard" ? "严重" : rb.severity === "warn" ? "警告" : "提示"}
                  </span>
                  <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(rb.lang) }}>
                    {langDisplay(rb.lang)}
                  </span>
                  <div className="row-main">
                    <div className="row-title mono">{rb.rule}</div>
                  </div>
                  <span className="mono" style={{ fontWeight: 620, color: "var(--ink-strong)" }}>
                    {rb.count} 处
                  </span>
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
