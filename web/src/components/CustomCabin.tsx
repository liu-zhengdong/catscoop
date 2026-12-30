import { useEffect, useMemo, useState } from "react";
import { fetchHotspots } from "../lib/api";
import { buildMetricCatalog, type MetricDef } from "../lib/metrics";
import type { OverviewResponse, ViewBlockSpec, ViewSpec } from "../lib/types";
import { renderHotspotRows, type HotspotTabKey } from "./HotspotsPanel";
import { KpiStrip } from "./KpiStrip";
import { TrendChart } from "./TrendChart";

interface CustomCabinProps {
  repoId: string;
  view: ViewSpec;
  overview: OverviewResponse;
  axisMode: "commit" | "time";
  refreshKey: number;
}

function FilteredListBlock({
  repoId,
  block,
  refreshKey,
  repoUrl,
  branch,
}: {
  repoId: string;
  block: ViewBlockSpec;
  refreshKey: number;
  repoUrl?: string;
  branch?: string;
}) {
  const tab: HotspotTabKey = block.type === "findings" ? "findings" : block.tab || "hotspots";
  const [data, setData] = useState<{ tab: HotspotTabKey; items: unknown[]; total: number }>({
    tab,
    items: [],
    total: 0,
  });
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    fetchHotspots<unknown>(repoId, {
      tab,
      lang: block.lang || "all",
      severity: tab === "findings" ? block.severity || "all" : undefined,
      rulePrefix: block.rulePrefix,
      pathPrefix: block.pathPrefix,
      limit: block.limit || 20,
    })
      .then((res) => {
        if (!cancelled) {
          setData({ tab, items: res.items || [], total: res.total || 0 });
        }
      })
      .catch(() => {
        if (!cancelled) {
          setData({ tab, items: [], total: 0 });
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, tab, block.lang, block.severity, block.rulePrefix, block.pathPrefix, block.limit, refreshKey]);

  const synced = data.tab === tab;
  const items = synced ? data.items : [];
  const total = synced ? data.total : 0;
  const fallbackTitle = tab === "findings" ? "规则与探针发现" : "病灶排行";

  return (
    <section className="card card-pad">
      <div className="section-head">
        <div>
          <div className="section-title">{block.title || fallbackTitle}</div>
          {block.subtitle && (
            <div style={{ fontSize: 12, color: "var(--ink-3)", marginTop: 2 }}>{block.subtitle}</div>
          )}
        </div>
        <span className="mono" style={{ fontSize: 12, color: "var(--ink-3)", whiteSpace: "nowrap" }}>
          {loading || !synced ? "加载中…" : `共 ${total} 项`}
        </span>
      </div>
      <div className="clean-list" style={{ maxHeight: 400, overflowY: "auto" }}>
        {!synced || items.length === 0 ? (
          <div className="empty-state">{loading || !synced ? "正在查询…" : "当前筛选条件下零告警"}</div>
        ) : (
          renderHotspotRows(tab, items, repoUrl, branch)
        )}
      </div>
    </section>
  );
}

export function CustomCabin({ repoId, view, overview, axisMode, refreshKey }: CustomCabinProps) {
  const catalog = useMemo(() => buildMetricCatalog(overview.spec?.metrics), [overview.spec?.metrics]);
  const resolveDefs = (keys?: string[]): MetricDef[] =>
    (keys || []).map((k) => catalog[k]).filter((d): d is MetricDef => Boolean(d));

  // Prefer the first trend_chart metric so sparse probe KPIs don't open on a single dot.
  const firstMetric = useMemo(() => {
    for (const b of view.blocks) {
      if (b.type === "trend_chart" && b.metrics?.length) {
        const found = b.metrics.find((k) => Boolean(catalog[k]));
        if (found) return found;
      }
    }
    for (const b of view.blocks) {
      if (b.type === "kpi_strip" && b.metrics?.length) {
        const found = b.metrics.find((k) => Boolean(catalog[k]));
        if (found) return found;
      }
    }
    return "complexity";
  }, [view.blocks, catalog]);

  const [activeMetric, setActiveMetric] = useState(firstMetric);
  const [compareMetric, setCompareMetric] = useState<string | null>(null);

  useEffect(() => {
    setActiveMetric(firstMetric);
    setCompareMetric(null);
  }, [view.id, firstMetric]);

  const handleSelectMetric = (k: string, shiftKey: boolean) => {
    if (shiftKey && k !== activeMetric) {
      setCompareMetric((prev) => (prev === k ? null : k));
      return;
    }
    if (compareMetric === k) setCompareMetric(null);
    setActiveMetric(k);
  };

  const kpiBlock = view.blocks.find((b) => b.type === "kpi_strip");
  const chartBlocks = view.blocks.filter((b) => b.type === "trend_chart");
  const listBlocks = view.blocks.filter((b) => b.type === "findings" || b.type === "hotspots");

  return (
    <>
      {kpiBlock && (
        <KpiStrip
          commits={overview.commits}
          defs={resolveDefs(kpiBlock.metrics)}
          activeMetric={activeMetric}
          compareMetric={compareMetric}
          onSelectMetric={handleSelectMetric}
        />
      )}

      {chartBlocks.map((b, idx) => {
        const defs = resolveDefs(b.metrics);
        const effActive = defs.some((d) => d.key === activeMetric) ? activeMetric : defs[0]?.key || activeMetric;
        return (
          <TrendChart
            key={`chart-${idx}`}
            commits={overview.commits}
            authors={overview.authors}
            axisMode={axisMode}
            activeMetric={effActive}
            compareMetric={compareMetric || b.compare || null}
            authorFilter={null}
            repoUrl={overview.repo.repoUrl}
            catalog={catalog}
            customFactors={defs}
            titleOverride={b.title}
            subtitleOverride={b.subtitle}
            onSelectMetric={(k) => setActiveMetric(k)}
            onClearCompare={() => setCompareMetric(null)}
          />
        );
      })}

      {listBlocks.length > 0 && (
        <div
          className={listBlocks.length >= 2 ? "grid-2" : undefined}
          style={listBlocks.length === 1 ? { display: "grid", gap: 14 } : undefined}
        >
          {listBlocks.map((b, idx) => (
            <FilteredListBlock
              key={`list-${idx}`}
              repoId={repoId}
              block={b}
              refreshKey={refreshKey}
              repoUrl={overview.repo.repoUrl}
              branch={overview.repo.defaultBranch}
            />
          ))}
        </div>
      )}
    </>
  );
}
