import { useEffect, useState } from "react";
import { Search } from "lucide-react";
import { fetchHotspots } from "../lib/api";
import { langColor, langDisplay } from "../lib/metrics";
import type { DupPairItem, FindingItem, HotspotItem, MonolithItem } from "../lib/types";

interface HotspotsPanelProps {
  repoId: string;
  availableLangs: string[];
  refreshKey: number;
}

type TabKey = "findings" | "hotspots" | "monoliths" | "duplicates";

export function HotspotsPanel({ repoId, availableLangs, refreshKey }: HotspotsPanelProps) {
  const [tab, setTab] = useState<TabKey>("findings");
  const [lang, setLang] = useState("all");
  const [severity, setSeverity] = useState("all");
  const [query, setQuery] = useState("");
  const [loading, setLoading] = useState(false);
  const [total, setTotal] = useState(0);
  const [items, setItems] = useState<unknown[]>([]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    fetchHotspots(repoId, {
      tab,
      lang,
      severity: tab === "findings" ? severity : "all",
      q: query.trim(),
      limit: 30,
      offset: 0,
    })
      .then((res) => {
        if (!cancelled) {
          setTotal(res.total);
          setItems(res.items || []);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setTotal(0);
          setItems([]);
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, tab, lang, severity, query, refreshKey]);

  const sevBadge = (s: FindingItem["severity"]) => {
    if (s === "hard") return <span className="badge badge-red">严重</span>;
    if (s === "warn") return <span className="badge badge-amber">警告</span>;
    return <span className="badge badge-neutral">提示</span>;
  };

  return (
    <div className="card card-pad">
      <div className="section-head">
        <div className="seg" role="tablist">
          {(
            [
              ["findings", "AST 红线"],
              ["hotspots", "复杂度病灶"],
              ["monoliths", "巨石文件"],
              ["duplicates", "相似重复"],
            ] as const
          ).map(([k, lbl]) => (
            <button
              key={k}
              className={`seg-btn ${tab === k ? "is-active" : ""}`}
              onClick={() => setTab(k)}
              role="tab"
              aria-selected={tab === k}
            >
              {lbl}
            </button>
          ))}
        </div>
        <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)" }}>
          {loading ? "加载中…" : `共 ${total} 项`}
        </span>
      </div>

      <div className="filter-row">
        {availableLangs.length > 1 && (
          <div className="seg">
            <button className={`seg-btn ${lang === "all" ? "is-active" : ""}`} onClick={() => setLang("all")}>
              全部
            </button>
            {availableLangs.map((l) => (
              <button
                key={l}
                className={`seg-btn ${lang === l ? "is-active" : ""}`}
                onClick={() => setLang(l)}
              >
                {langDisplay(l)}
              </button>
            ))}
          </div>
        )}
        {tab === "findings" && (
          <div className="seg">
            {(
              [
                ["all", "全级别"],
                ["hard", "严重"],
                ["warn", "警告"],
                ["info", "提示"],
              ] as const
            ).map(([k, lbl]) => (
              <button
                key={k}
                className={`seg-btn ${severity === k ? "is-active" : ""}`}
                onClick={() => setSeverity(k)}
              >
                {lbl}
              </button>
            ))}
          </div>
        )}
        <div style={{ position: "relative", flex: 1, minWidth: 160 }}>
          <Search
            size={13}
            style={{ position: "absolute", left: 9, top: "50%", transform: "translateY(-50%)", color: "var(--ink-3)" }}
          />
          <input
            className="search-input"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="过滤文件路径、规则或符号…"
            aria-label="过滤列表"
          />
        </div>
      </div>

      <div className="clean-list" style={{ maxHeight: 420, overflowY: "auto" }}>
        {items.length === 0 ? (
          <div className="empty-state">{loading ? "正在查询…" : "当前筛选条件下无命中的问题项"}</div>
        ) : tab === "findings" ? (
          (items as FindingItem[]).map((f, i) => (
            <div key={`${f.file}:${f.line}:${f.rule}:${i}`} className="clean-row">
              {sevBadge(f.severity)}
              <span className="badge mono" style={{ background: "var(--seg-bg)", color: langColor(f.lang) }}>
                {f.rule}
              </span>
              <div className="row-main">
                <div className="row-title mono" title={`${f.file}:${f.line}`}>
                  {f.file}:{f.line}
                </div>
                <div className="row-sub">{f.detail}</div>
              </div>
            </div>
          ))
        ) : tab === "hotspots" ? (
          (items as HotspotItem[]).map((h, i) => (
            <div key={`${h.path}:${h.line}:${i}`} className="clean-row">
              <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(h.lang) }}>
                {langDisplay(h.lang)}
              </span>
              <div className="row-main">
                <div className="row-title mono" title={`${h.path}:${h.line}`}>
                  {h.path}:{h.line}
                </div>
                <div className="row-sub mono">{h.symbol}</div>
              </div>
              <span className="badge badge-amber mono">{h.metric}</span>
            </div>
          ))
        ) : tab === "monoliths" ? (
          (items as MonolithItem[]).map((m) => (
            <div key={m.path} className="clean-row">
              <span className="badge" style={{ background: "var(--seg-bg)", color: langColor(m.lang) }}>
                {langDisplay(m.lang)}
              </span>
              <div className="row-main">
                <div className="row-title mono" title={m.path}>
                  {m.path}
                </div>
                <div className="row-sub mono">{m.module}</div>
              </div>
              <span className={`badge ${m.loc >= 1000 ? "badge-red" : m.loc >= 800 ? "badge-amber" : "badge-neutral"} mono`}>
                {m.loc} 行
              </span>
            </div>
          ))
        ) : (
          (items as DupPairItem[]).map((d, i) => (
            <div key={`${d.fileA}-${d.fileB}-${i}`} className="clean-row">
              <span className="badge badge-purple mono">{d.dupLines} 行</span>
              <div className="row-main">
                <div className="row-title mono" title={`${d.fileA} ↔ ${d.fileB}`}>
                  {d.fileA}:{d.sampleLineA} ↔ {d.fileB}:{d.sampleLineB}
                </div>
                <div className="row-sub mono">
                  相似度 {d.similarity}% · {langDisplay(d.lang)}
                </div>
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
