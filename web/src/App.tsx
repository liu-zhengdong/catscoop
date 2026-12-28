import { useCallback, useEffect, useState } from "react";
import { AddRepoModal } from "./components/AddRepoModal";
import { AuthorLedger } from "./components/AuthorLedger";
import { CustomCabin } from "./components/CustomCabin";
import { EvoCabin } from "./components/EvoCabin";
import { HeroBanner, type CabinKey } from "./components/HeroBanner";
import { HotspotsPanel } from "./components/HotspotsPanel";
import { KpiStrip } from "./components/KpiStrip";
import { PerfCabin } from "./components/PerfCabin";
import { RepoOverview } from "./components/RepoOverview";
import { TopologyCard } from "./components/TopologyCard";
import { TrendChart } from "./components/TrendChart";
import { deleteRepo, fetchOuterTopology, fetchOverview, fetchRepos, triggerScan } from "./lib/api";
import type { NumericMetricKey } from "./lib/metrics";
import type { OuterTopology, OverviewResponse, RepoRecord } from "./lib/types";

function syncUrlParams(nextRepo: string | null, nextCabin: CabinKey) {
  const url = new URL(window.location.href);
  if (nextRepo) {
    url.searchParams.set("repo", nextRepo);
    if (nextCabin !== "struct") url.searchParams.set("cabin", nextCabin);
    else url.searchParams.delete("cabin");
  } else {
    url.searchParams.delete("repo");
    url.searchParams.delete("cabin");
  }
  window.history.replaceState(null, "", url.toString());
}

function StructCabin(props: {
  repoId: string;
  overview: OverviewResponse;
  topology: OuterTopology | null;
  axisMode: "commit" | "time";
  activeMetric: NumericMetricKey;
  compareMetric: NumericMetricKey | null;
  authorFilter: string | null;
  refreshKey: number;
  onSelectMetric: (k: NumericMetricKey, shiftKey: boolean) => void;
  onSetActiveMetric: (k: NumericMetricKey) => void;
  onClearCompare: () => void;
  onToggleAuthor: (aid: string) => void;
}) {
  return (
    <>
      <KpiStrip
        commits={props.overview.commits}
        activeMetric={props.activeMetric}
        compareMetric={props.compareMetric}
        onSelectMetric={props.onSelectMetric}
      />

      <TrendChart
        commits={props.overview.commits}
        authors={props.overview.authors}
        axisMode={props.axisMode}
        activeMetric={props.activeMetric}
        compareMetric={props.compareMetric}
        authorFilter={props.authorFilter}
        onSelectMetric={props.onSetActiveMetric}
        onClearCompare={props.onClearCompare}
      />

      <TopologyCard repoId={props.repoId} topology={props.topology} />

      <div className="grid-2">
        <HotspotsPanel
          repoId={props.repoId}
          availableLangs={props.overview.repo.langs || []}
          refreshKey={props.refreshKey}
        />
        <AuthorLedger
          authors={props.overview.authors}
          activeAuthor={props.authorFilter}
          onToggleAuthor={props.onToggleAuthor}
        />
      </div>
    </>
  );
}

export function App() {
  const [repos, setRepos] = useState<RepoRecord[]>([]);
  const [activeRepoId, setActiveRepoId] = useState<string | null>(null);
  const [cabin, setCabin] = useState<CabinKey>("struct");
  const [overview, setOverview] = useState<OverviewResponse | null>(null);
  const [topology, setTopology] = useState<OuterTopology | null>(null);
  const [loadingRepo, setLoadingRepo] = useState(false);

  const [axisMode, setAxisMode] = useState<"commit" | "time">("commit");
  const [range, setRange] = useState<"60" | "180" | "all">("180");
  const [activeMetric, setActiveMetric] = useState<NumericMetricKey>("complexity");
  const [compareMetric, setCompareMetric] = useState<NumericMetricKey | null>(null);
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
      const params = new URLSearchParams(window.location.search);
      const urlRepo = params.get("repo");
      const urlCabin = params.get("cabin");
      if (urlCabin) {
        setCabin(urlCabin);
      }
      if (urlRepo && list.some((r) => r.id === urlRepo)) {
        setActiveRepoId(urlRepo);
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
    setCabin("struct");
    setAuthorFilter(null);
    setCompareMetric(null);
    syncUrlParams(id, "struct");
  };

  const handleCabinChange = (next: CabinKey) => {
    setCabin(next);
    syncUrlParams(activeRepoId, next);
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

  const handleSelectMetric = (k: NumericMetricKey, shiftKey: boolean) => {
    if (shiftKey && k !== activeMetric) {
      setCompareMetric((prev) => (prev === k ? null : k));
      return;
    }
    if (compareMetric === k) setCompareMetric(null);
    setActiveMetric(k);
  };

  const activeRepo = repos.find((r) => r.id === activeRepoId) || overview?.repo || null;
  const latest = overview?.commits[overview.commits.length - 1]?.m;
  const customViews = overview?.spec?.views || [];
  const activeCustomView = customViews.find((v) => v.id === cabin) || null;

  return (
    <div className="page-shell">
      <HeroBanner
        repos={repos}
        activeRepo={activeRepo}
        latest={latest}
        cabin={cabin}
        customViews={customViews}
        axisMode={axisMode}
        range={range}
        theme={theme}
        scanning={Boolean(activeRepo && scanningId === activeRepo.id)}
        onSelectRepo={handleSelectRepo}
        onCabinChange={handleCabinChange}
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
        ) : cabin === "evo" ? (
          <EvoCabin repoId={activeRepoId} refreshKey={refreshKey} />
        ) : cabin === "perf" ? (
          <PerfCabin
            repoId={activeRepoId}
            repoPath={activeRepo?.path || "."}
            axisMode={axisMode}
            refreshKey={refreshKey}
          />
        ) : activeCustomView && overview ? (
          <CustomCabin
            repoId={activeRepoId}
            view={activeCustomView}
            overview={overview}
            axisMode={axisMode}
            refreshKey={refreshKey}
          />
        ) : loadingRepo && !overview ? (
          <div className="card empty-state">正在按需拉取窗口快照…</div>
        ) : overview ? (
          <StructCabin
            repoId={activeRepoId}
            overview={overview}
            topology={topology}
            axisMode={axisMode}
            activeMetric={activeMetric}
            compareMetric={compareMetric}
            authorFilter={authorFilter}
            refreshKey={refreshKey}
            onSelectMetric={handleSelectMetric}
            onSetActiveMetric={(k) => setActiveMetric(k)}
            onClearCompare={() => setCompareMetric(null)}
            onToggleAuthor={(aid) => setAuthorFilter((prev) => (prev === aid ? null : aid))}
          />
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
