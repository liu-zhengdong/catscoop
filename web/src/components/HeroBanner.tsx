import { useEffect, useRef, useState } from "react";
import { ChevronDown, Github, LayoutGrid, Moon, Plus, RefreshCw, Sun } from "lucide-react";
import { IS_STATIC_MODE } from "../lib/api";
import { fmtDate } from "../lib/metrics";
import type { CommitMetrics, RepoRecord } from "../lib/types";

export type CabinKey = string;

const DEFAULT_ICON = "./icon-192.png";

interface HeroBannerProps {
  repos: RepoRecord[];
  activeRepo: RepoRecord | null;
  latest?: CommitMetrics;
  theme: "light" | "dark";
  scanning: boolean;
  onSelectRepo: (id: string | null) => void;
  onToggleTheme: () => void;
  onRescan: () => void;
  onOpenAdd: () => void;
}

function HeroBackdrop({ watermarkSrc }: { watermarkSrc: string }) {
  const [wmErr, setWmErr] = useState(false);
  useEffect(() => setWmErr(false), [watermarkSrc]);

  return (
    <div className="hero-art" aria-hidden="true">
      <svg width="100%" height="100%" viewBox="0 0 1440 220" preserveAspectRatio="none" fill="none">
        <defs>
          <radialGradient id="csGlow1" cx="12%" cy="10%" r="55%">
            <stop offset="0%" stopColor="#d4845a" stopOpacity="0.24" />
            <stop offset="100%" stopColor="#d4845a" stopOpacity="0" />
          </radialGradient>
          <radialGradient id="csGlow2" cx="84%" cy="18%" r="48%">
            <stop offset="0%" stopColor="#4dab9a" stopOpacity="0.2" />
            <stop offset="100%" stopColor="#4dab9a" stopOpacity="0" />
          </radialGradient>
        </defs>
        <rect width="1440" height="220" fill="url(#csGlow1)" />
        <rect width="1440" height="220" fill="url(#csGlow2)" />
        <path d="M-40 165 C 210 110, 420 195, 710 132 C 980 74, 1210 156, 1490 96" stroke="#e4a474" strokeOpacity="0.16" strokeWidth="1.2" />
        <path d="M-40 190 C 260 132, 470 212, 740 156 C 1010 100, 1220 174, 1490 124" stroke="#e4a474" strokeOpacity="0.11" strokeWidth="1" />
        <path d="M-40 134 C 190 88, 390 164, 690 104 C 960 50, 1180 128, 1490 66" stroke="#68c9b8" strokeOpacity="0.14" strokeWidth="1" strokeDasharray="4 5" />
        <path d="M-40 96 C 240 52, 450 126, 750 72 C 1020 24, 1230 92, 1490 38" stroke="#ffffff" strokeOpacity="0.06" strokeWidth="1" />
      </svg>
      {!wmErr && <img className="hero-watermark" src={watermarkSrc} alt="" onError={() => setWmErr(true)} />}
    </div>
  );
}

function RepoSwitcher({
  repos,
  activeRepo,
  titleText,
  onSelectRepo,
}: {
  repos: RepoRecord[];
  activeRepo: RepoRecord | null;
  titleText: string;
  onSelectRepo: (id: string | null) => void;
}) {
  const [open, setOpen] = useState(false);
  const ddRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ddRef.current && !ddRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div className="repo-dd-wrap" ref={ddRef}>
      <button
        className="brand-title-btn"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-haspopup="menu"
        title="点击切换仓库或返回多仓总览"
      >
        <span>{titleText}</span>
        <ChevronDown size={15} style={{ opacity: 0.65 }} />
      </button>
      {open && (
        <div className="repo-dd" role="menu">
          <button
            className={`repo-dd-item ${!activeRepo ? "is-active" : ""}`}
            role="menuitem"
            onClick={() => {
              setOpen(false);
              onSelectRepo(null);
            }}
          >
            <LayoutGrid size={15} color="var(--ink-2)" />
            <span style={{ flex: 1 }}>全部仓库总览</span>
            <span className="mono" style={{ fontSize: 11.5, color: "var(--ink-3)" }}>{repos.length}</span>
          </button>
          <div className="repo-dd-sep" />
          {repos.map((r) => (
            <button
              key={r.id}
              className={`repo-dd-item ${activeRepo?.id === r.id ? "is-active" : ""}`}
              role="menuitem"
              onClick={() => {
                setOpen(false);
                onSelectRepo(r.id);
              }}
            >
              <span className="repo-dd-icon">
                {r.iconUrl ? <img src={r.iconUrl} alt="" /> : r.name.slice(0, 1).toUpperCase()}
              </span>
              <span style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                {r.brandTitle || r.name}
              </span>
              <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)" }}>
                {(r.langs || []).join("/")}
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function HeroBanner({
  repos,
  activeRepo,
  latest,
  theme,
  scanning,
  onSelectRepo,
  onToggleTheme,
  onRescan,
  onOpenAdd,
}: HeroBannerProps) {
  const [iconSrc, setIconSrc] = useState(activeRepo?.iconUrl || DEFAULT_ICON);
  useEffect(() => setIconSrc(activeRepo?.iconUrl || DEFAULT_ICON), [activeRepo?.iconUrl, activeRepo?.id]);

  const isWarn = latest ? latest.complexity >= 1.5 || latest.hardFindings > 0 || latest.cycleNodes > 0 : false;
  const canSwitchRepo = repos.length > 0 && (!IS_STATIC_MODE || repos.length > 1);
  const titleText = activeRepo ? activeRepo.brandTitle || activeRepo.name : "CatScoop · 铲屎官";
  const repoSlug = activeRepo?.repoUrl ? activeRepo.repoUrl.replace(/^https?:\/\/[^/]+\//, "").replace(/\/$/, "") : "";

  return (
    <header className={`hero-banner ${!activeRepo ? "is-overview" : ""}`}>
      <HeroBackdrop watermarkSrc={iconSrc} />
      <div className="hero-inner">
        <div className="brand">
          <button
            className="brand-emblem"
            onClick={() => onSelectRepo(null)}
            title={activeRepo ? "返回多仓总览" : "CatScoop 铲屎官"}
            aria-label="CatScoop 铲屎官 · 返回总览"
          >
            <div className="brand-emblem-in">
              <img
                src={iconSrc}
                alt={titleText}
                onError={() => {
                  if (iconSrc !== DEFAULT_ICON) setIconSrc(DEFAULT_ICON);
                }}
              />
            </div>
          </button>

          <div style={{ minWidth: 0 }}>
            <div className="brand-title-row">
              {canSwitchRepo ? (
                <RepoSwitcher repos={repos} activeRepo={activeRepo} titleText={titleText} onSelectRepo={onSelectRepo} />
              ) : (
                <span className="brand-title-static">{titleText}</span>
              )}
              {activeRepo && latest ? (
                <span className={`health-chip ${isWarn ? "is-warn" : ""}`}>
                  <span className="health-chip-dot" />
                  {isWarn
                    ? `警戒 · ${(latest.complexity ?? 0).toFixed(3)}x · ${latest.hardFindings ?? 0} 红线`
                    : `状态健康 · ${(latest.complexity ?? 0).toFixed(3)}x / 1.50x`}
                </span>
              ) : (
                <span className="health-chip">
                  <span className="health-chip-dot" />
                  多语言 AST 防腐化工作台 · {repos.length} 仓
                </span>
              )}
            </div>

            <div className="brand-meta mono">
              {activeRepo ? (
                <>
                  {activeRepo.repoUrl ? (
                    <a href={activeRepo.repoUrl} target="_blank" rel="noopener noreferrer">{repoSlug || activeRepo.name}</a>
                  ) : (
                    <span className="brand-meta-path" title={activeRepo.path}>{activeRepo.path}</span>
                  )}
                  <span>·</span>
                  <span>{activeRepo.defaultBranch}@{(activeRepo.headSha || "").slice(0, 7)}</span>
                  <span>·</span>
                  <span>{activeRepo.commitCount} commits</span>
                  <span>·</span>
                  <span>更新于 {fmtDate(activeRepo.updatedAt, true)}</span>
                </>
              ) : (
                <span>Go · TypeScript/React · Java 零编译 AST 扫描 · 按需分片加载</span>
              )}
            </div>
          </div>
        </div>

        <div className="topbar-right">
          {activeRepo ? (
            !IS_STATIC_MODE && (
              <button className="pill-btn" onClick={onRescan} disabled={scanning} title="触发增量扫描">
                <RefreshCw size={13} className={scanning ? "spin" : ""} />
                {scanning ? "扫描中…" : "增量扫描"}
              </button>
            )
          ) : !IS_STATIC_MODE ? (
            <button className="pill-btn" onClick={onOpenAdd}>
              <Plus size={14} />
              添加本地仓库
            </button>
          ) : null}

          {activeRepo?.repoUrl && (
            <a className="icon-btn" href={activeRepo.repoUrl} target="_blank" rel="noopener noreferrer" title="前往代码仓库" aria-label="前往代码仓库">
              <Github size={15} />
            </a>
          )}

          <button className="icon-btn" onClick={onToggleTheme} title={theme === "dark" ? "切换浅色主题" : "切换深色主题"} aria-label="切换主题">
            {theme === "dark" ? <Sun size={15} /> : <Moon size={15} />}
          </button>
        </div>
      </div>
    </header>
  );
}
