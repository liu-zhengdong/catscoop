import { useCallback, useEffect, useState } from "react";
import { AddRepoModal } from "./components/AddRepoModal";
import { AuthorLedger } from "./components/AuthorLedger";
import { CommandDock } from "./components/CommandDock";
import { CustomCabin } from "./components/CustomCabin";
import { ErrorBoundary } from "./components/ErrorBoundary";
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
import type { OuterTopology, OverviewResponse, RepoRecord, ViewSpec } from "./lib/types";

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

function SiteFooter({ activeRepo, repoCount, ciMeasured }: { activeRepo: RepoRecord | null; repoCount: number; ciMeasured?: number }) {
  return (
    <footer className="site-footer">
      <div className="footer-brand">
        <img
          src={activeRepo?.iconUrl || "./icon-192.png"}
          alt=""
          onError={(e) => {
            const img = e.currentTarget;
            if (!img.dataset.fb) {
              img.dataset.fb = "1";
              img.src = "./icon-192.png";
            }
          }}
        />
        <span>CatScoop 铲屎官 · 每次提交自动采样、真实头像归因与单向棘轮守门</span>
      </div>
      {activeRepo ? (
        <div className="mono">
          {activeRepo.defaultBranch} @ {(activeRepo.headSha || "").slice(0, 7)} · {activeRepo.commitCount} commits
          {ciMeasured ? ` · ${ciMeasured} CI 实测` : ""}
        </div>
      ) : (
        <div className="mono">{repoCount} 仓在管 · 零 CGO 单二进制工作台</div>
      )}
    </footer>
  );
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
  onToggleCompare: () => void;
  onClearCompare: () => void;
  onToggleAuthor: (aid: string) => void;
}) {
  const repo = props.overview.repo;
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
        repoUrl={repo.repoUrl}
        onSelectMetric={props.onSetActiveMetric}
        onToggleCompare={props.onToggleCompare}
        onClearCompare={props.onClearCompare}
      />
      <ErrorBoundary resetKey={props.repoId} label="拓扑卡片">
        <TopologyCard repoId={props.repoId} topology={props.topology} />
      </ErrorBoundary>
      <div className="grid-2">
        <ErrorBoundary resetKey={props.repoId} label="热点病灶面板">
          <HotspotsPanel
            repoId={props.repoId}
            availableLangs={repo.langs || []}
            refreshKey={props.refreshKey}
            repoUrl={repo.repoUrl}
            branch={repo.defaultBranch}
          />
        </ErrorBoundary>
        <AuthorLedger
          authors={props.overview.authors}
          commits={props.overview.commits}
          activeAuthor={props.authorFilter}
          onToggleAuthor={props.onToggleAuthor}
        />
      </div>
    </>
  );
}

function CabinRouter(props: {
  activeRepoId: string | null;
  activeRepo: RepoRecord | null;
  repos: RepoRecord[];
  cabin: CabinKey;
  overview: OverviewResponse | null;
  topology: OuterTopology | null;
  activeCustomView: ViewSpec | null;
  loadingRepo: boolean;
  scanningId: string | null;
  axisMode: "commit" | "time";
  activeMetric: NumericMetricKey;
  compareMetric: NumericMetricKey | null;
  authorFilter: string | null;
  refreshKey: number;
  onSelectRepo: (id: string | null) => void;
  onRescanRepo: (id: string) => void;
  onDeleteRepo: (id: string, name: string) => void;
  onOpenAdd: () => void;
  onSelectMetric: (k: NumericMetricKey, shiftKey: boolean) => void;
  onSetActiveMetric: (k: NumericMetricKey) => void;
  onToggleCompare: () => void;
  onClearCompare: () => void;
  onToggleAuthor: (aid: string) => void;
}) {
  const { activeRepoId, activeRepo, cabin, overview, activeCustomView } = props;
  if (!activeRepoId) {
    return (
      <RepoOverview
        repos={props.repos}
        scanningId={props.scanningId}
        onSelectRepo={props.onSelectRepo}
        onRescanRepo={props.onRescanRepo}
        onDeleteRepo={props.onDeleteRepo}
        onOpenAdd={props.onOpenAdd}
      />
    );
  }
  if (cabin === "evo") return <EvoCabin key={activeRepoId} repoId={activeRepoId} refreshKey={props.refreshKey} />;
  if (cabin === "perf") {
    return <PerfCabin key={activeRepoId} repoId={activeRepoId} repoPath={activeRepo?.path || "."} axisMode={props.axisMode} refreshKey={props.refreshKey} />;
  }
  if (activeCustomView && overview) {
    return <CustomCabin key={`${activeRepoId}:${activeCustomView.id}`} repoId={activeRepoId} view={activeCustomView} overview={overview} axisMode={props.axisMode} refreshKey={props.refreshKey} />;
  }
  if (props.loadingRepo && !overview) return <div className="card empty-state">正在按需拉取窗口快照…</div>;
  if (!overview) return null;
  return (
    <StructCabin
      key={activeRepoId}
      repoId={activeRepoId}
      overview={overview}
      topology={props.topology}
      axisMode={props.axisMode}
      activeMetric={props.activeMetric}
      compareMetric={props.compareMetric}
      authorFilter={props.authorFilter}
      refreshKey={props.refreshKey}
      onSelectMetric={props.onSelectMetric}
      onSetActiveMetric={props.onSetActiveMetric}
      onToggleCompare={props.onToggleCompare}
      onClearCompare={props.onClearCompare}
      onToggleAuthor={props.onToggleAuthor}
    />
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
  const [theme, setTheme] = useState<"light" | "dark">(() => (localStorage.getItem("catscoop-theme") === "dark" ? "dark" : "light"));

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("catscoop-theme", theme);
    document.getElementById("themeColorMeta")?.setAttribute("content", theme === "dark" ? "#100f0e" : "#1b1917");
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
      if (urlCabin) setCabin(urlCabin);
      if (urlRepo && list.some((r) => r.id === urlRepo)) setActiveRepoId(urlRepo);
      else if (list.length === 1) setActiveRepoId(list[0].id);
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
      .catch(() => {
        if (!cancelled) {
          setOverview(null);
          setTopology(null);
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingRepo(false);
      });
    return () => { cancelled = true; };
  }, [activeRepoId, range, refreshKey]);

  const activeRepo = overview?.repo || repos.find((r) => r.id === activeRepoId) || null;
  const latest = overview?.commits[overview.commits.length - 1]?.m;
  const customViews = overview?.spec?.views || [];
  const activeCustomView = customViews.find((v) => v.id === cabin) || null;

  useEffect(() => {
    document.title = activeRepo
      ? activeRepo.brandTitle ? `${activeRepo.brandTitle} · ${activeRepo.name}` : `${activeRepo.name} · CatScoop 铲屎官`
      : "CatScoop 铲屎官 · 多语言防腐化工作台";
  }, [activeRepo]);

  const handleSelectRepo = (id: string | null) => {
    if (id !== activeRepoId) {
      setOverview(null);
      setTopology(null);
    }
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

  return (
    <div className="page-shell">
      <div className="bg-layer" aria-hidden="true" />
      <HeroBanner
        repos={repos}
        activeRepo={activeRepo}
        latest={latest}
        theme={theme}
        scanning={Boolean(activeRepo && scanningId === activeRepo.id)}
        onSelectRepo={handleSelectRepo}
        onToggleTheme={() => setTheme((t) => (t === "dark" ? "light" : "dark"))}
        onRescan={() => activeRepo && handleRescan(activeRepo.id)}
        onOpenAdd={() => setShowAdd(true)}
      />

      <main className={`wrap ${!activeRepoId ? "is-overview" : ""}`}>
        {activeRepoId && (
          <CommandDock
            cabin={cabin}
            customViews={customViews}
            axisMode={axisMode}
            range={range}
            authors={overview?.authors || []}
            authorFilter={authorFilter}
            onCabinChange={handleCabinChange}
            onAxisChange={setAxisMode}
            onRangeChange={setRange}
            onToggleAuthor={(aid) => setAuthorFilter((prev) => (prev === aid ? null : aid))}
          />
        )}

        <ErrorBoundary resetKey={`${activeRepoId || "overview"}:${cabin}`}>
          <CabinRouter
            activeRepoId={activeRepoId}
            activeRepo={activeRepo}
            repos={repos}
            cabin={cabin}
            overview={overview}
            topology={topology}
            activeCustomView={activeCustomView}
            loadingRepo={loadingRepo}
            scanningId={scanningId}
            axisMode={axisMode}
            activeMetric={activeMetric}
            compareMetric={compareMetric}
            authorFilter={authorFilter}
            refreshKey={refreshKey}
            onSelectRepo={handleSelectRepo}
            onRescanRepo={handleRescan}
            onDeleteRepo={handleDelete}
            onOpenAdd={() => setShowAdd(true)}
            onSelectMetric={handleSelectMetric}
            onSetActiveMetric={setActiveMetric}
            onToggleCompare={() => setCompareMetric((prev) => (prev ? null : activeMetric === "testCases" ? "complexity" : "testCases"))}
            onClearCompare={() => setCompareMetric(null)}
            onToggleAuthor={(aid) => setAuthorFilter((prev) => (prev === aid ? null : aid))}
          />
        </ErrorBoundary>

        <SiteFooter activeRepo={activeRepo} repoCount={repos.length} ciMeasured={overview?.ciMeasured} />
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
