import { useCallback, useEffect, useState } from "react";
import { AddRepoModal } from "./components/AddRepoModal";
import { AuthorLedger } from "./components/AuthorLedger";
import { HeroBanner } from "./components/HeroBanner";
import { HotspotsPanel } from "./components/HotspotsPanel";
import { KpiStrip } from "./components/KpiStrip";
import { RepoOverview } from "./components/RepoOverview";
import { TopologyCard } from "./components/TopologyCard";
import { TrendChart } from "./components/TrendChart";
import { deleteRepo, fetchOuterTopology, fetchOverview, fetchRepos, triggerScan } from "./lib/api";
import type { MetricKey } from "./lib/metrics";
import type { OuterTopology, OverviewResponse, RepoRecord } from "./lib/types";

export function App() {
  const [repos, setRepos] = useState<RepoRecord[]>([]);
  const [activeRepoId, setActiveRepoId] = useState<string | null>(null);
  const [overview, setOverview] = useState<OverviewResponse | null>(null);
  const [topology, setTopology] = useState<OuterTopology | null>(null);
  const [loadingRepo, setLoadingRepo] = useState(false);

  const [axisMode, setAxisMode] = useState<"commit" | "time">("commit");
  const [range, setRange] = useState<"60" | "180" | "all">("180");
  const [activeMetric, setActiveMetric] = useState<MetricKey>("complexity");
  const [compareMetric, setCompareMetric] = useState<MetricKey | null>(null);
  const [authorFilter, setAuthorFilter] = useState<string | null>(null);

  const [scanningId, setScanningId] = useState<string | null>(null);
  const [showAdd, setShowAdd] = useState(false);
  const [refreshKey, setRefreshKey] = useState(0);
  const [theme, setTheme] = useState<"light" | "dark">(() => {
    return localStorage.getItem("catscoop-theme") === "dark" ? "dark" : "light";
  });

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("catscoop-theme", theme);
  }, [theme]);

  const reloadRepos = useCallback(async () => {
    const list = await fetchRepos();
    setRepos(list);
    return list;
  }, []);

  useEffect(() => {
    reloadRepos().then((list) => {
      const hashRepo = new URLSearchParams(window.location.search).get("repo");
      if (hashRepo && list.some((r) => r.id === hashRepo)) {
        setActiveRepoId(hashRepo);
      } else if (list.length === 1) {
        setActiveRepoId(list[0].id);
      }
    });
  }, [reloadRepos]);

  useEffect(() => {
    if (!activeRepoId) {
      setOverview(null);
      setTopology(null);
      return;
    }
    let cancelled = false;
    setLoadingRepo(true);
    Promise.all([fetchOverview(activeRepoId, range), fetchOuterTopology(activeRepoId)])
      .then(([ov, topo]) => {
        if (!cancelled) {
          setOverview(ov);
          setTopology(topo);
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingRepo(false);
      });
    return () => {
      cancelled = true;
    };
  }, [activeRepoId, range, refreshKey]);

  const handleSelectRepo = (id: string | null) => {
    setActiveRepoId(id);
    setAuthorFilter(null);
    setCompareMetric(null);
    const url = new URL(window.location.href);
    if (id) url.searchParams.set("repo", id);
    else url.searchParams.delete("repo");
    window.history.replaceState(null, "", url.toString());
  };

  const handleRescan = async (id: string) => {
    setScanningId(id);
    try {
      await triggerScan(id, false);
      await reloadRepos();
      setRefreshKey((k) => k + 1);
    } finally {
      setScanningId(null);
    }
  };

  const handleDelete = async (id: string, name: string) => {
    if (!window.confirm(`确定从 CatScoop 工作台移除「${name}」？（不会删除本地源码）`)) return;
    await deleteRepo(id);
    if (activeRepoId === id) handleSelectRepo(null);
    await reloadRepos();
  };

  const handleSelectMetric = (k: MetricKey, shiftKey: boolean) => {
    if (shiftKey && k !== activeMetric) {
      setCompareMetric((prev) => (prev === k ? null : k));
      return;
    }
    if (compareMetric === k) setCompareMetric(null);
    setActiveMetric(k);
  };

  const activeRepo = repos.find((r) => r.id === activeRepoId) || overview?.repo || null;
  const latest = overview?.commits[overview.commits.length - 1]?.m;

  return (
    <div className="page-shell">
      <HeroBanner
        repos={repos}
        activeRepo={activeRepo}
        latest={latest}
        axisMode={axisMode}
        range={range}
        theme={theme}
        scanning={Boolean(activeRepo && scanningId === activeRepo.id)}
        onSelectRepo={handleSelectRepo}
        onAxisChange={setAxisMode}
        onRangeChange={setRange}
        onToggleTheme={() => setTheme((t) => (t === "dark" ? "light" : "dark"))}
        onRescan={() => activeRepo && handleRescan(activeRepo.id)}
        onOpenAdd={() => setShowAdd(true)}
      />

      <main className="wrap">
        {!activeRepoId ? (
          <RepoOverview
            repos={repos}
            scanningId={scanningId}
            onSelectRepo={(id) => handleSelectRepo(id)}
            onRescanRepo={handleRescan}
            onDeleteRepo={handleDelete}
            onOpenAdd={() => setShowAdd(true)}
          />
        ) : loadingRepo && !overview ? (
          <div className="card empty-state">正在按需拉取窗口快照…</div>
        ) : overview ? (
          <>
            <KpiStrip
              commits={overview.commits}
              activeMetric={activeMetric}
              compareMetric={compareMetric}
              onSelectMetric={handleSelectMetric}
            />

            <TrendChart
              commits={overview.commits}
              authors={overview.authors}
              axisMode={axisMode}
              activeMetric={activeMetric}
              compareMetric={compareMetric}
              authorFilter={authorFilter}
              onSelectMetric={(k) => setActiveMetric(k)}
              onClearCompare={() => setCompareMetric(null)}
            />

            <TopologyCard repoId={activeRepoId} topology={topology} />

            <div className="grid-2">
              <HotspotsPanel
                repoId={activeRepoId}
                availableLangs={overview.repo.langs || []}
                refreshKey={refreshKey}
              />
              <AuthorLedger
                authors={overview.authors}
                activeAuthor={authorFilter}
                onToggleAuthor={(aid) => setAuthorFilter((prev) => (prev === aid ? null : aid))}
              />
            </div>
          </>
        ) : null}
      </main>

      {showAdd && (
        <AddRepoModal
          onClose={() => setShowAdd(false)}
          onAdded={async (repo) => {
            setShowAdd(false);
            await reloadRepos();
            handleSelectRepo(repo.id);
          }}
        />
      )}
    </div>
  );
}
