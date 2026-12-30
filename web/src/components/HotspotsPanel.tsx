import { useEffect, useState, type ReactNode } from "react";
import { Search } from "lucide-react";
import { fetchHotspots, type HotspotParams } from "../lib/api";
import { fmtSignedK, langDisplay } from "../lib/metrics";
import type { DupPairItem, FindingItem, HotspotItem, HotspotsResponse, MonolithItem, SubsystemGrowthItem } from "../lib/types";

interface HotspotsPanelProps {
  repoId: string;
  availableLangs: string[];
  refreshKey: number;
  repoUrl?: string;
  branch?: string;
}

export type HotspotTabKey = "hotspots" | "findings" | "subsystems" | "monoliths" | "duplicates";

const LANG_BADGE: Record<string, string> = { go: "badge-blue", ts: "badge-purple", tsx: "badge-purple" };
const SEV_BADGE: Record<string, [string, string]> = {
  hard: ["badge-red", "严重"],
  warn: ["badge-amber", "警告"],
  info: ["badge-neutral", "提示"],
};

function fileHref(repoUrl?: string, branch?: string, filePath?: string, line?: number): string {
  if (!repoUrl || !filePath) return "";
  const hash = line && line > 1 ? `#L${line}` : "";
  return `${repoUrl}/blob/${encodeURIComponent(branch || "main")}/${encodeURI(filePath)}${hash}`;
}

function RowShell({ href, children }: { href?: string; children: ReactNode }) {
  if (href) {
    return (
      <a className="clean-row" href={href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    );
  }
  return <div className="clean-row">{children}</div>;
}

export function renderHotspotRows(tab: HotspotTabKey, items: unknown[], repoUrl?: string, branch?: string) {
  if (tab === "hotspots") {
    const list = items as HotspotItem[];
    const maxScore = Math.max(1, list[0]?.score || 1);
    return list.map((h, i) => {
      const score = h.score ?? 0;
      const pct = Math.max(8, Math.round((score / maxScore) * 100));
      return (
        <RowShell key={`${h.path}:${h.line}:${i}`} href={fileHref(repoUrl, branch, h.path, h.line)}>
          <span className={`badge ${LANG_BADGE[h.lang] || "badge-amber"}`}>{langDisplay(h.lang || "")}</span>
          <div className="file-main">
            <span className="file-path" title={`${h.path}:${h.line}`}>{h.path}</span>
            <span className="file-sym">{h.symbol}</span>
          </div>
          <div className="bar-track">
            <div className="bar-fill" style={{ width: `${pct}%`, background: pct >= 75 ? "var(--danger)" : "var(--amber)" }} />
          </div>
          <span className="loc-num mono">{h.metric}</span>
        </RowShell>
      );
    });
  }

  if (tab === "findings") {
    return (items as FindingItem[]).map((f, i) => {
      const [sevCls, sevLbl] = SEV_BADGE[f.severity] || SEV_BADGE.info;
      return (
        <RowShell key={`${f.file}:${f.line}:${f.rule}:${i}`} href={fileHref(repoUrl, branch, f.file, f.line)}>
          <span className={`badge ${sevCls}`}>{sevLbl}</span>
          <span className={`badge ${LANG_BADGE[f.lang] || "badge-amber"} mono`}>{f.rule}</span>
          <div className="row-main">
            <div className="row-title mono" title={`${f.file}:${f.line}`}>{f.file}:{f.line}</div>
            <div className="row-sub">{f.detail}</div>
          </div>
        </RowShell>
      );
    });
  }

  if (tab === "subsystems") {
    const list = items as SubsystemGrowthItem[];
    const maxAbs = Math.max(1, ...list.map((s) => Math.abs(s.deltaLoc ?? 0)));
    return list.map((s, i) => {
      const deltaLoc = s.deltaLoc ?? 0;
      const deltaPct = s.deltaPct ?? 0;
      const loc = s.loc ?? 0;
      const pct = Math.max(6, Math.round((Math.abs(deltaLoc) / maxAbs) * 100));
      const barCol = deltaLoc < 0 ? "var(--green)" : "var(--amber)";
      return (
        <RowShell key={s.module || i}>
          <span className={`badge ${LANG_BADGE[s.lang] || "badge-amber"}`}>{langDisplay(s.lang || "")}</span>
          <div className="file-main">
            <span className="file-path" title={s.module}>{s.module}</span>
            <span className="file-sym">现 {loc.toLocaleString("en-US")} 行</span>
          </div>
          <div className="bar-track">
            <div className="bar-fill" style={{ width: `${pct}%`, background: barCol }} />
          </div>
          <span className="loc-num mono" style={{ color: deltaLoc < 0 ? "var(--green-ink)" : "var(--ink-strong)" }}>
            {fmtSignedK(deltaLoc)} ({deltaPct > 0 ? `+${deltaPct}%` : `${deltaPct}%`})
          </span>
        </RowShell>
      );
    });
  }

  if (tab === "monoliths") {
    const list = items as MonolithItem[];
    const maxLoc = Math.max(1, list[0]?.loc || 1);
    return list.map((m, i) => {
      const loc = m.loc ?? 0;
      const pct = Math.max(8, Math.round((loc / maxLoc) * 100));
      const over = loc >= 1000;
      return (
        <RowShell key={m.path || i} href={fileHref(repoUrl, branch, m.path)}>
          <span className={`badge ${LANG_BADGE[m.lang] || "badge-amber"}`}>{langDisplay(m.lang || "")}</span>
          <div className="file-main">
            <span className="file-path" title={m.path}>{m.path}</span>
          </div>
          <div className="bar-track">
            <div className="bar-fill" style={{ width: `${pct}%`, background: over ? "var(--danger)" : "var(--amber)" }} />
          </div>
          <span className="loc-num mono" style={{ color: over ? "var(--danger-ink)" : "var(--ink-strong)" }}>
            {loc.toLocaleString("en-US")} 行
          </span>
        </RowShell>
      );
    });
  }

  const list = items as DupPairItem[];
  return list.map((d, i) => {
    const dupLines = d.dupLines ?? 0;
    const similarity = d.similarity ?? 0;
    return (
      <RowShell key={`${d.fileA}-${d.fileB}-${i}`}>
        <span className="badge badge-purple mono">{dupLines} 行</span>
        <div className="file-main">
          <span className="file-path" title={`${d.fileA}:${d.sampleLineA} ↔ ${d.fileB}:${d.sampleLineB}`}>
            {d.fileA} ↔ {d.fileB}
          </span>
        </div>
        <div className="bar-track">
          <div className="bar-fill" style={{ width: `${similarity}%`, background: similarity >= 45 ? "var(--danger)" : "var(--amber)" }} />
        </div>
        <span className="loc-num mono" title="两文件重复行数的较小值 ÷ 较短文件的归一化行数">占较短文件 {similarity}%</span>
      </RowShell>
    );
  });
}

// Keep the tab and its rows together. React renders a newly selected tab
// before its request starts, when rows from the previous tab still exist.
export function useHotspotRows(repoId: string, refreshKey: number, params: HotspotParams) {
  const { tab, lang, severity, q, limit, offset, rulePrefix, pathPrefix } = params;
  const [result, setResult] = useState<HotspotsResponse<unknown> | null>();

  useEffect(() => {
    let cancelled = false;
    setResult(undefined);
    fetchHotspots(repoId, { tab, lang, severity, q, limit, offset, rulePrefix, pathPrefix })
      .then((res) => { if (!cancelled) setResult(res); })
      .catch(() => { if (!cancelled) setResult(null); });
    return () => { cancelled = true; };
  }, [repoId, refreshKey, tab, lang, severity, q, limit, offset, rulePrefix, pathPrefix]);

  const current = result?.tab === tab ? result : undefined;
  const status = result === null ? "加载失败" : current ? `共 ${current.total ?? 0} 项` : "加载中…";
  return { status, items: current?.items ?? [], empty: current ? "当前筛选条件下无命中的项目" : status };
}

export function HotspotsPanel({ repoId, availableLangs, refreshKey, repoUrl, branch }: HotspotsPanelProps) {
  const [tab, setTab] = useState<HotspotTabKey>("hotspots");
  const [lang, setLang] = useState("all");
  const [severity, setSeverity] = useState("all");
  const [query, setQuery] = useState("");
  const { status, items, empty } = useHotspotRows(repoId, refreshKey, {
    tab, lang, severity: tab === "findings" ? severity : "all", q: query.trim(), limit: 30,
  });

  return (
    <div className="card card-pad">
      <div className="section-head">
        <div className="seg seg-sm" role="tablist">
          {(
            [
              ["hotspots", "复杂度病灶"],
              ["findings", "AST 红线"],
              ["subsystems", "子系统增速"],
              ["monoliths", "巨石文件"],
              ["duplicates", "跨文件重复"],
            ] as const
          ).map(([k, lbl]) => (
            <button key={k} className={`seg-btn ${tab === k ? "is-active" : ""}`} onClick={() => setTab(k)} role="tab" aria-selected={tab === k}>
              {lbl}
            </button>
          ))}
        </div>
        <span className="mono section-sub">{status}</span>
      </div>

      <div className="filter-row">
        {availableLangs.length > 1 && (
          <div className="seg seg-sm">
            <button className={`seg-btn ${lang === "all" ? "is-active" : ""}`} onClick={() => setLang("all")}>全部</button>
            {availableLangs.map((l) => (
              <button key={l} className={`seg-btn ${lang === l ? "is-active" : ""}`} onClick={() => setLang(l)}>{langDisplay(l)}</button>
            ))}
          </div>
        )}
        {tab === "findings" && (
          <div className="seg seg-sm">
            {(
              [
                ["all", "全级别"],
                ["hard", "严重"],
                ["warn", "警告"],
                ["info", "提示"],
              ] as const
            ).map(([k, lbl]) => (
              <button key={k} className={`seg-btn ${severity === k ? "is-active" : ""}`} onClick={() => setSeverity(k)}>{lbl}</button>
            ))}
          </div>
        )}
        <div style={{ position: "relative", flex: 1, minWidth: 160 }}>
          <Search size={13} style={{ position: "absolute", left: 9, top: "50%", transform: "translateY(-50%)", color: "var(--ink-3)" }} />
          <input className="search-input" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="过滤文件路径、规则或符号…" aria-label="过滤列表" />
        </div>
      </div>

      <div className="clean-list" style={{ maxHeight: 420, overflowY: "auto" }}>
        {items.length === 0 ? (
          <div className="empty-state">{empty}</div>
        ) : (
          renderHotspotRows(tab, items, repoUrl, branch)
        )}
      </div>
    </div>
  );
}
