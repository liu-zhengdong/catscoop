import { useState } from "react";
import { Loader2, X } from "lucide-react";
import { addRepo } from "../lib/api";
import type { RepoRecord } from "../lib/types";

interface AddRepoModalProps {
  onClose: () => void;
  onAdded: (repo: RepoRecord) => void;
}

export function AddRepoModal({ onClose, onAdded }: AddRepoModalProps) {
  const [repoPath, setRepoPath] = useState("");
  const [name, setName] = useState("");
  const [limit, setLimit] = useState(200);
  const [submitting, setSubmitting] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!repoPath.trim()) {
      setErrMsg("请输入本地 Git 仓库路径");
      return;
    }
    setSubmitting(true);
    setErrMsg("");
    try {
      const res = await addRepo({ path: repoPath.trim(), name: name.trim() || undefined, limit });
      onAdded(res.repo);
    } catch (err) {
      setErrMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal-card" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="添加本地仓库">
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <span className="section-title">添加本地 Git 仓库</span>
          <button className="icon-btn" onClick={onClose} aria-label="关闭">
            <X size={16} />
          </button>
        </div>

        <form onSubmit={handleSubmit} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
          <div>
            <label className="field-label" htmlFor="repo-path">
              仓库目录绝对路径
            </label>
            <input
              id="repo-path"
              className="field-input mono"
              value={repoPath}
              onChange={(e) => setRepoPath(e.target.value)}
              placeholder="/Users/you/repos/my-service"
              autoFocus
            />
          </div>

          <div style={{ display: "grid", gridTemplateColumns: "1fr 120px", gap: 10 }}>
            <div>
              <label className="field-label" htmlFor="repo-name">
                显示名称（可选）
              </label>
              <input
                id="repo-name"
                className="field-input"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="默认取目录名"
              />
            </div>
            <div>
              <label className="field-label" htmlFor="repo-limit">
                回放 Commit 数
              </label>
              <input
                id="repo-limit"
                type="number"
                min={1}
                max={1000}
                className="field-input mono"
                value={limit}
                onChange={(e) => setLimit(Number(e.target.value) || 200)}
              />
            </div>
          </div>

          {errMsg && (
            <div style={{ fontSize: 12.5, color: "var(--danger-ink)" }}>{errMsg}</div>
          )}

          <div style={{ display: "flex", justifyContent: "flex-end", gap: 8, marginTop: 4 }}>
            <button type="button" className="pill-btn" onClick={onClose} disabled={submitting}>
              取消
            </button>
            <button type="submit" className="pill-btn is-primary" disabled={submitting}>
              {submitting && <Loader2 size={13} className="spin" />}
              {submitting ? "正在 AST 扫描入库…" : "添加并扫描"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
