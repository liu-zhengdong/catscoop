import { fmtSignedK } from "../lib/metrics";
import type { AuthorSummary } from "../lib/types";

interface AuthorLedgerProps {
  authors: AuthorSummary[];
  activeAuthor: string | null;
  onToggleAuthor: (id: string) => void;
}

export function AuthorLedger({ authors, activeAuthor, onToggleAuthor }: AuthorLedgerProps) {
  return (
    <div className="card card-pad">
      <div className="section-head">
        <span className="section-title">提交人健康账本</span>
        <span style={{ fontSize: 12, color: "var(--ink-3)" }}>点击行在趋势图高亮</span>
      </div>
      <div className="clean-list" style={{ maxHeight: 460, overflowY: "auto" }}>
        {authors.length === 0 ? (
          <div className="empty-state">暂无提交记录</div>
        ) : (
          authors.map((a) => {
            const selected = activeAuthor === a.id;
            return (
              <button
                key={a.id}
                className={`clean-row ${selected ? "is-selected" : ""}`}
                style={{ width: "100%", textAlign: "left" }}
                onClick={() => onToggleAuthor(a.id)}
              >
                <span className="av" style={{ background: a.color }}>
                  {a.initials}
                </span>
                <div className="row-main">
                  <div className="row-title">{a.name}</div>
                  <div className="row-sub mono">
                    {a.commits} 次提交 · fix {a.fixCommits} · 返工 {a.reworkFiles}
                  </div>
                </div>
                <span className={`badge ${a.bizNet < 0 ? "badge-green" : "badge-blue"} mono`}>
                  {fmtSignedK(a.bizNet)}
                </span>
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}
