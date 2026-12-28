import { useMemo } from "react";
import { fmtSignedK } from "../lib/metrics";
import type { AuthorSummary, CommitRow } from "../lib/types";
import { Avatar } from "./Avatar";

interface AuthorLedgerProps {
  authors: AuthorSummary[];
  commits: CommitRow[];
  activeAuthor: string | null;
  onToggleAuthor: (id: string) => void;
}

interface WindowAuthorStat {
  author: AuthorSummary;
  commits: number;
  slimCommits: number;
  bizNet: number;
  fixCommits: number;
  dComp: number;
}

export function AuthorLedger({ authors, commits, activeAuthor, onToggleAuthor }: AuthorLedgerProps) {
  const rows = useMemo<WindowAuthorStat[]>(() => {
    if (commits.length === 0) {
      return authors.map((author) => ({
        author,
        commits: author.commits,
        slimCommits: 0,
        bizNet: author.bizNet,
        fixCommits: author.fixCommits,
        dComp: 0,
      }));
    }
    const map = new Map<string, WindowAuthorStat>();
    for (const a of authors) {
      map.set(a.id, { author: a, commits: 0, slimCommits: 0, bizNet: 0, fixCommits: 0, dComp: 0 });
    }
    for (let i = 0; i < commits.length; i++) {
      const c = commits[i];
      let st = map.get(c.a);
      if (!st) {
        st = {
          author: {
            id: c.a,
            name: c.authorName,
            color: "var(--blue)",
            initials: c.authorName.slice(0, 1).toUpperCase(),
            commits: 0,
            add: 0,
            del: 0,
            bizNet: 0,
            fixCommits: 0,
            reworkFiles: 0,
          },
          commits: 0,
          slimCommits: 0,
          bizNet: 0,
          fixCommits: 0,
          dComp: 0,
        };
        map.set(c.a, st);
      }
      st.commits++;
      st.bizNet += c.bizNet;
      if (c.bizNet < -80) st.slimCommits++;
      if (c.isFix) st.fixCommits++;
      if (i > 0) st.dComp += c.m.complexity - commits[i - 1].m.complexity;
    }
    return [...map.values()]
      .filter((s) => s.commits > 0)
      .sort((a, b) => b.commits - a.commits || a.author.name.localeCompare(b.author.name));
  }, [authors, commits]);

  return (
    <div className="card card-pad">
      <div className="section-head">
        <span className="section-title">提交人健康账本（当前窗口）</span>
        <span className="section-sub">点击行高亮该提交人</span>
      </div>
      <div className="clean-list" style={{ maxHeight: 460, overflowY: "auto" }}>
        {rows.length === 0 ? (
          <div className="empty-state">暂无提交记录</div>
        ) : (
          rows.map((s) => {
            const selected = activeAuthor === s.author.id;
            const dc = Number(s.dComp.toFixed(3));
            const fixPct = s.commits > 0 ? Math.round((s.fixCommits / s.commits) * 100) : 0;
            return (
              <button
                key={s.author.id}
                className={`author-row ${selected ? "is-selected" : ""}`}
                onClick={() => onToggleAuthor(s.author.id)}
              >
                <Avatar author={s.author} size="lg" />
                <div style={{ minWidth: 0 }}>
                  <div className="author-name">
                    <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                      {s.author.name}
                    </span>
                    {s.author.handle && <span className="author-handle mono">{s.author.handle}</span>}
                  </div>
                  <div className="author-sub mono">
                    {s.commits} 次提交 · 减法瘦身 {s.slimCommits} 次
                  </div>
                </div>
                <div className="author-stats">
                  <div className="stat-col">
                    <span
                      className="sv mono"
                      style={{ color: dc > 0.001 ? "var(--danger-ink)" : dc < -0.001 ? "var(--green-ink)" : "var(--ink-strong)" }}
                    >
                      {dc > 0 ? "+" : ""}
                      {dc.toFixed(3)}x
                    </span>
                    <span className="sk">复杂度影响</span>
                  </div>
                  <div className="stat-col">
                    <span className="sv mono" style={{ color: s.bizNet < 0 ? "var(--green-ink)" : "var(--blue-ink)" }}>
                      {fmtSignedK(s.bizNet)}
                    </span>
                    <span className="sk">净增代码</span>
                  </div>
                  <div className="stat-col">
                    <span className="sv mono">{fixPct}%</span>
                    <span className="sk">fix 占比</span>
                  </div>
                </div>
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}
