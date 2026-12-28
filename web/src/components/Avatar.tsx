import { useEffect, useState } from "react";
import type { AuthorSummary } from "../lib/types";

interface AvatarProps {
  author?: Pick<AuthorSummary, "name" | "color" | "initials" | "avatar" | "handle">;
  fallbackName?: string;
  size?: "sm" | "md" | "lg";
}

export function Avatar({ author, fallbackName, size = "md" }: AvatarProps) {
  const [imgFailed, setImgFailed] = useState(false);
  const src = author?.avatar || "";

  useEffect(() => {
    setImgFailed(false);
  }, [src]);

  const name = author?.name || fallbackName || "?";
  const initials = author?.initials || name.slice(0, 1).toUpperCase();
  const color = author?.color || "var(--blue)";
  const sizeCls = size === "sm" ? "av-sm" : size === "lg" ? "av-lg" : "";
  const title = author?.handle ? `${name} (${author.handle})` : name;

  return (
    <span className={`av ${sizeCls}`} style={{ background: color }} title={title}>
      {initials}
      {src && !imgFailed && (
        <img
          src={src}
          alt={name}
          loading="lazy"
          referrerPolicy="no-referrer"
          onError={() => setImgFailed(true)}
        />
      )}
    </span>
  );
}

interface AuthorAvatarGroupProps {
  authors: AuthorSummary[];
  activeAuthor: string | null;
  onToggleAuthor: (id: string) => void;
}

export function AuthorAvatarGroup({ authors, activeAuthor, onToggleAuthor }: AuthorAvatarGroupProps) {
  if (authors.length === 0) return null;
  const visible = authors.slice(0, 8);
  return (
    <div className="avatar-group" role="group" aria-label="按提交人筛选">
      {visible.map((a) => {
        const active = activeAuthor === null || activeAuthor === a.id;
        return (
          <button
            key={a.id}
            className={`avatar-btn ${active ? "is-active" : ""}`}
            onClick={() => onToggleAuthor(a.id)}
            title={`${a.name}${a.handle ? ` (${a.handle})` : ""} · ${a.commits} 次提交 · 点击筛选`}
            aria-label={`筛选提交人 ${a.name}`}
            aria-pressed={activeAuthor === a.id}
          >
            <Avatar author={a} size="md" />
            <span className="av-dot" style={{ background: a.color }} />
          </button>
        );
      })}
    </div>
  );
}
