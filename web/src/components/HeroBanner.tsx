import { LayoutGrid, Moon, Plus, RefreshCw, Sun } from "lucide-react";
import { IS_STATIC_MODE } from "../lib/api";
import { fmtDate } from "../lib/metrics";
import type { CommitMetrics, RepoRecord, ViewSpec } from "../lib/types";

export type CabinKey = string;

interface HeroBannerProps {
  repos: RepoRecord[];
  activeRepo: RepoRecord | null;
  latest?: CommitMetrics;
  cabin: CabinKey;
  customViews?: ViewSpec[];
  axisMode: "commit" | "time";
  range: "60" | "180" | "all";
  theme: "light" | "dark";
  scanning: boolean;
  onSelectRepo: (id: string | null) => void;
  onCabinChange: (c: CabinKey) => void;
  onAxisChange: (mode: "commit" | "time") => void;
  onRangeChange: (r: "60" | "180" | "all") => void;
  onToggleTheme: () => void;
  onRescan: () => void;
  onOpenAdd: () => void;
}

function HeroBackdrop() {
  return (
    <div className="hero-art" aria-hidden="true">
      <svg width="100%" height="100%" viewBox="0 0 1440 220" preserveAspectRatio="none" fill="none">
        <defs>
          <radialGradient id="csGlow1" cx="12%" cy="10%" r="55%">
            <stop offset="0%" stopColor="#d4845a" stopOpacity="0.22" />
            <stop offset="100%" stopColor="#d4845a" stopOpacity="0" />
          </radialGradient>
          <radialGradient id="csGlow2" cx="84%" cy="18%" r="48%">
            <stop offset="0%" stopColor="#4dab9a" stopOpacity="0.18" />
            <stop offset="100%" stopColor="#4dab9a" stopOpacity="0" />
          </radialGradient>
        </defs>
        <rect width="1440" height="220" fill="url(#csGlow1)" />
        <rect width="1440" height="220" fill="url(#csGlow2)" />
        <path d="M-40 165 C 210 110, 420 195, 710 132 C 980 74, 1210 156, 1490 96" stroke="#e4a474" strokeOpacity="0.16" strokeWidth="1.2" />
        <path d="M-40 134 C 190 88, 390 164, 690 104 C 960 50, 1180 128, 1490 66" stroke="#68c9b8" strokeOpacity="0.14" strokeWidth="1" strokeDasharray="4 5" />
      </svg>
    </div>
  );
}

export function HeroBanner({
  repos,
  activeRepo,
  latest,
  cabin,
  customViews,
  axisMode,
  range,
  theme,
  scanning,
  onSelectRepo,
  onCabinChange,
  onAxisChange,
  onRangeChange,
  onToggleTheme,
  onRescan,
  onOpenAdd,
}: HeroBannerProps) {
  const isWarn = latest ? latest.complexity >= 1.5 || latest.hardFindings > 0 || latest.cycleNodes > 0 : false;

  return (
    <header className="hero-banner">
      <HeroBackdrop />

      <div className="hero-inner">
        <div className="brand">
          <button
            className="brand-emblem"
            onClick={() => onSelectRepo(null)}
            title="返回多仓总览"
            aria-label="CatScoop 铲屎官 · 返回总览"
          >
            <div className="brand-emblem-in">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none">
                <path
                  d="M4.5 9.5L6.2 4.5L9.8 7.4C10.5 7.1 11.2 7 12 7C12.8 7 13.5 7.1 14.2 7.4L17.8 4.5L19.5 9.5C20 10.6 20.2 11.8 20.2 13C20.2 17.2 16.6 20 12 20C7.4 20 3.8 17.2 3.8 13C3.8 11.8 4 10.6 4.5 9.5Z"
                  stroke="#e4a474"
                  strokeWidth="1.6"
                  strokeLinejoin="round"
                />
                <path d="M8.5 13.5V16.2M12 13.5V16.8M15.5 13.5V16.2" stroke="#68c9b8" strokeWidth="1.6" strokeLinecap="round" />
                <circle cx="9.2" cy="11.2" r="1" fill="#f8f5ef" />
                <circle cx="14.8" cy="11.2" r="1" fill="#f8f5ef" />
              </svg>
            </div>
          </button>

          <div>
            <div className="brand-title-row">
              <span className="brand-title">CatScoop · 铲屎官</span>
              {activeRepo && latest ? (
                <span className={`health-chip ${isWarn ? "is-warn" : ""}`}>
                  <span className="health-chip-dot" />
                  {isWarn
                    ? `警戒 · ${latest.complexity.toFixed(3)}x · ${latest.hardFindings} 红线`
                    : `状态健康 · ${latest.complexity.toFixed(3)}x`}
                </span>
              ) : (
                <span className="health-chip">
                  <span className="health-chip-dot" />
                  多语言 AST 防腐化工作台 · {repos.length} 仓
                </span>
              )}

              {repos.length > 0 && (!IS_STATIC_MODE || repos.length > 1) && (
                <select
                  className="hero-select"
                  value={activeRepo?.id ?? ""}
                  onChange={(e) => onSelectRepo(e.target.value || null)}
                  aria-label="切换监控仓库"
                >
                  <option value="">全部仓库总览 ({repos.length})</option>
                  {repos.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name} ({r.langs.join("/") || "code"})
                    </option>
                  ))}
                </select>
              )}

              {activeRepo && (
                <div className="seg" role="tablist" aria-label="监控视角">
                  {[
                    ["struct", "工程结构"],
                    ["perf", "性能基准"],
                    ["evo", "进化闭环"],
                    ...(customViews || []).map((v) => [v.id, v.title] as const),
                  ].map(([k, lbl]) => (
                    <button
                      key={k}
                      className={`seg-btn ${cabin === k ? "is-active" : ""}`}
                      onClick={() => onCabinChange(k)}
                      role="tab"
                      aria-selected={cabin === k}
                    >
                      {lbl}
                    </button>
                  ))}
                </div>
              )}
            </div>

            <div className="brand-meta mono">
              {activeRepo ? (
                <>
                  <span>{activeRepo.defaultBranch}@{activeRepo.headSha.slice(0, 7)}</span>
                  <span>·</span>
                  <span>{activeRepo.commitCount} commits</span>
                  <span>·</span>
                  <span className="brand-meta-path" title={activeRepo.path}>{activeRepo.path}</span>
                  <span>·</span>
                  <span>{fmtDate(activeRepo.updatedAt, true)}</span>
                </>
              ) : (
                <span>Go · TypeScript/React · Java 零编译 AST 扫描 · 按需分片加载</span>
              )}
            </div>
          </div>
        </div>

        <div className="topbar-right">
          {activeRepo ? (
            <>
              {repos.length > 1 && (
                <button className="pill-btn" onClick={() => onSelectRepo(null)} title="回到全部仓库卡片总览">
                  <LayoutGrid size={14} />
                  全部仓库
                </button>
              )}
              <div className="seg" role="group" aria-label="横轴模式">
                <button
                  className={`seg-btn ${axisMode === "commit" ? "is-active" : ""}`}
                  onClick={() => onAxisChange("commit")}
                >
                  Commit 序
                </button>
                <button
                  className={`seg-btn ${axisMode === "time" ? "is-active" : ""}`}
                  onClick={() => onAxisChange("time")}
                >
                  时间轴
                </button>
              </div>
              {cabin !== "perf" && cabin !== "evo" && (
                <div className="seg" role="group" aria-label="显示范围">
                  {(["60", "180", "all"] as const).map((r) => (
                    <button
                      key={r}
                      className={`seg-btn ${range === r ? "is-active" : ""}`}
                      onClick={() => onRangeChange(r)}
                    >
                      {r === "all" ? "全量" : `近 ${r}`}
                    </button>
                  ))}
                </div>
              )}
              {!IS_STATIC_MODE && (
                <button
                  className="pill-btn"
                  onClick={onRescan}
                  disabled={scanning}
                  title="触发增量扫描（命中 SQLite blob 缓存毫秒级更新）"
                >
                  <RefreshCw size={13} className={scanning ? "spin" : ""} />
                  {scanning ? "扫描中…" : "增量扫描"}
                </button>
              )}
            </>
          ) : !IS_STATIC_MODE ? (
            <button className="pill-btn" onClick={onOpenAdd}>
              <Plus size={14} />
              添加本地仓库
            </button>
          ) : null}

          <button
            className="icon-btn"
            onClick={onToggleTheme}
            title={theme === "dark" ? "切换浅色主题" : "切换深色主题"}
            aria-label="切换主题"
          >
            {theme === "dark" ? <Sun size={15} /> : <Moon size={15} />}
          </button>
        </div>
      </div>
    </header>
  );
}
