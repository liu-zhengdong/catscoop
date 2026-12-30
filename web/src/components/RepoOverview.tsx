import { useState } from "react";
import { Code2, FolderGit2, GitBranch, Plus, RefreshCw, ShieldAlert, Trash2 } from "lucide-react";
import { IS_STATIC_MODE } from "../lib/api";
import { fmtDate, fmtInt, fmtK, langColor, langDisplay } from "../lib/metrics";
import type { RepoRecord } from "../lib/types";

interface RepoOverviewProps {
  repos: RepoRecord[];
  scanningId: string | null;
  onSelectRepo: (id: string) => void;
  onRescanRepo: (id: string) => void;
  onDeleteRepo: (id: string, name: string) => void;
  onOpenAdd: () => void;
}

function MiniSparkline({ points, warn }: { points?: number[]; warn: boolean }) {
  if (!points || points.length < 2) {
    return (
      <svg width="92" height="26" viewBox="0 0 92 26" aria-hidden="true">
        <line x1="2" y1="13" x2="90" y2="13" stroke="var(--hairline)" strokeWidth="1.5" strokeDasharray="3 3" />
      </svg>
    );
  }
  const min = Math.min(...points);
  const max = Math.max(...points);
  const span = Math.max(0.05, max - min);
  const coords = points.map((v, i) => {
    const x = 2 + (i / (points.length - 1)) * 88;
    const y = 22 - ((v - min) / span) * 18;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  return (
    <svg width="92" height="26" viewBox="0 0 92 26" aria-hidden="true">
      <polyline
        fill="none"
        stroke={warn ? "var(--danger)" : "var(--blue)"}
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
        points={coords.join(" ")}
      />
    </svg>
  );
}

function RepoIcon({ repo }: { repo: RepoRecord }) {
  const [failed, setFailed] = useState(false);
  const title = repo.brandTitle || repo.name;
  return (
    <div className="repo-card-icon">
      {repo.iconUrl && !failed ? (
        <img src={repo.iconUrl} alt={title} loading="lazy" onError={() => setFailed(true)} />
      ) : (
        <span>{title.slice(0, 1).toUpperCase()}</span>
      )}
    </div>
  );
}

function RepoCard({
  repo,
  scanning,
  onSelect,
  onRescan,
  onDelete,
}: {
  repo: RepoRecord;
  scanning: boolean;
  onSelect: () => void;
  onRescan: () => void;
  onDelete: () => void;
}) {
  const m = repo.latest;
  const warn = Boolean(m && (m.complexity >= 1.5 || m.hardFindings > 0));
  return (
    <div
      className="repo-card"
      onClick={onSelect}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onSelect();
        }
      }}
    >
      <div className="repo-card-head">
        <div className="repo-card-ident">
          <RepoIcon repo={repo} />
          <div style={{ minWidth: 0 }}>
            <div style={{ display: "flex", alignItems: "center", gap: 7, flexWrap: "wrap" }}>
              <span className="repo-card-title">{repo.brandTitle || repo.name}</span>
              {(repo.langs || []).map((l) => (
                <span key={l} className="badge" style={{ background: "var(--seg-bg)", color: langColor(l) }}>
                  {langDisplay(l)}
                </span>
              ))}
            </div>
            <div className="repo-card-path mono" title={repo.path}>
              {repo.path}
            </div>
          </div>
        </div>
        <MiniSparkline points={repo.sparkline} warn={warn} />
      </div>

      <div className="repo-card-metrics">
        <div>
          <div className="repo-stat-k">复杂度</div>
          <div className="repo-stat-v mono">{m ? `${(m.complexity ?? 0).toFixed(2)}x` : "—"}</div>
        </div>
        <div>
          <div className="repo-stat-k">AST 红线</div>
          <div className="repo-stat-v mono" style={{ color: m && m.hardFindings > 0 ? "var(--danger)" : "var(--green)" }}>
            {m ? m.hardFindings : "—"}
          </div>
        </div>
        <div>
          <div className="repo-stat-k">净耦合 / 环</div>
          <div className="repo-stat-v mono">{m ? `${m.couplingEdges} / ${m.cycleNodes}` : "—"}</div>
        </div>
        <div>
          <div className="repo-stat-k">返工 / 重复</div>
          <div className="repo-stat-v mono">{m ? `${(m.churnRate ?? 0).toFixed(0)}% / ${(m.dupRate ?? 0).toFixed(1)}%` : "—"}</div>
        </div>
      </div>

      <div className="repo-card-foot">
        <span className="mono">
          {repo.defaultBranch}@{(repo.headSha || "").slice(0, 7)} · {repo.commitCount} commits · {fmtDate(repo.updatedAt, true)}
        </span>
        {!IS_STATIC_MODE && (
          <div style={{ display: "inline-flex", gap: 4 }} onClick={(e) => e.stopPropagation()}>
            <button
              className="icon-btn"
              title="增量重扫"
              aria-label={`增量重扫 ${repo.name}`}
              disabled={scanning}
              onClick={onRescan}
            >
              <RefreshCw size={14} className={scanning ? "spin" : ""} />
            </button>
            <button
              className="icon-btn"
              title="从工作台移除（不删源码）"
              aria-label={`移除 ${repo.name}`}
              onClick={onDelete}
            >
              <Trash2 size={14} />
            </button>
          </div>
        )}
      </div>
    </div>
  );
}

export function RepoOverview({
  repos,
  scanningId,
  onSelectRepo,
  onRescanRepo,
  onDeleteRepo,
  onOpenAdd,
}: RepoOverviewProps) {
  const [langFilter, setLangFilter] = useState<string>("all");

  const filtered = repos.filter((r) => {
    if (langFilter === "all") return true;
    return (r.langs || []).includes(langFilter);
  });

  const totalBizLoc = repos.reduce((s, r) => s + (r.latest?.bizLoc || 0), 0);
  const totalHard = repos.reduce((s, r) => s + (r.latest?.hardFindings || 0), 0);
  const totalCycles = repos.reduce((s, r) => s + (r.latest?.cycleNodes || 0), 0);

  return (
    <div>
      <div className="overview-summary">
        <div className="kpi-tile">
          <div className="kpi-head">
            <span className="kpi-label">监控仓库</span>
            <FolderGit2 size={14} color="var(--blue)" />
          </div>
          <div className="kpi-val num">{repos.length}</div>
          <div className="kpi-sub">SQLite WAL + Blob AST 缓存</div>
        </div>
        <div className="kpi-tile">
          <div className="kpi-head">
            <span className="kpi-label">在管业务代码</span>
            <Code2 size={14} color="var(--purple)" />
          </div>
          <div className="kpi-val num">{fmtK(totalBizLoc)}</div>
          <div className="kpi-sub">跨 Go / TS·React / Java 业务行</div>
        </div>
        <div className="kpi-tile">
          <div className="kpi-head">
            <span className="kpi-label">AST 严重红线</span>
            <ShieldAlert size={14} color={totalHard > 0 ? "var(--danger)" : "var(--green)"} />
          </div>
          <div className="kpi-val num" style={{ color: totalHard > 0 ? "var(--danger)" : "var(--green)" }}>
            {fmtInt(totalHard)}
          </div>
          <div className="kpi-sub">N+1、监听/定时器泄漏、越层与事务陷阱</div>
        </div>
        <div className="kpi-tile">
          <div className="kpi-head">
            <span className="kpi-label">模块循环依赖节点</span>
            <GitBranch size={14} color={totalCycles > 0 ? "var(--amber)" : "var(--green)"} />
          </div>
          <div className="kpi-val num" style={{ color: totalCycles > 0 ? "var(--amber)" : "var(--green)" }}>
            {fmtInt(totalCycles)}
          </div>
          <div className="kpi-sub">Tarjan 强连通环实时守门</div>
        </div>
      </div>

      <div className="overview-toolbar">
        <div className="seg" role="tablist" aria-label="按语言筛选仓库">
          {[
            { id: "all", label: `全部 (${repos.length})` },
            { id: "go", label: "Go" },
            { id: "ts", label: "TS·React" },
            { id: "java", label: "Java" },
          ].map((opt) => (
            <button
              key={opt.id}
              className={`seg-btn ${langFilter === opt.id ? "is-active" : ""}`}
              onClick={() => setLangFilter(opt.id)}
              role="tab"
              aria-selected={langFilter === opt.id}
            >
              {opt.label}
            </button>
          ))}
        </div>
        {!IS_STATIC_MODE && (
          <button className="pill-btn is-primary" onClick={onOpenAdd}>
            <Plus size={14} />
            添加本地仓库
          </button>
        )}
      </div>

      {filtered.length === 0 ? (
        <div className="card empty-state">
          <p style={{ margin: "0 0 12px" }}>
            {repos.length === 0
              ? "工作台还没有监控任何仓库，添加一个本地 Git 仓库即可毫秒级生成 AST 防腐化看板。"
              : "当前语言筛选下没有匹配的仓库。"}
          </p>
          {repos.length === 0 && (
            <button className="pill-btn is-primary" onClick={onOpenAdd}>
              <Plus size={14} />
              添加第一个仓库
            </button>
          )}
        </div>
      ) : (
        <div className="repo-grid">
          {filtered.map((repo) => (
            <RepoCard
              key={repo.id}
              repo={repo}
              scanning={scanningId === repo.id}
              onSelect={() => onSelectRepo(repo.id)}
              onRescan={() => onRescanRepo(repo.id)}
              onDelete={() => onDeleteRepo(repo.id, repo.name)}
            />
          ))}
        </div>
      )}
    </div>
  );
}
