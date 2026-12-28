import type { AuthorSummary, ViewSpec } from "../lib/types";
import { AuthorAvatarGroup } from "./Avatar";
import type { CabinKey } from "./HeroBanner";

interface CommandDockProps {
  cabin: CabinKey;
  customViews?: ViewSpec[];
  axisMode: "commit" | "time";
  range: "60" | "180" | "all";
  authors: AuthorSummary[];
  authorFilter: string | null;
  onCabinChange: (c: CabinKey) => void;
  onAxisChange: (m: "commit" | "time") => void;
  onRangeChange: (r: "60" | "180" | "all") => void;
  onToggleAuthor: (id: string) => void;
}

export function CommandDock({
  cabin,
  customViews,
  axisMode,
  range,
  authors,
  authorFilter,
  onCabinChange,
  onAxisChange,
  onRangeChange,
  onToggleAuthor,
}: CommandDockProps) {
  const tabs: readonly (readonly [string, string])[] = [
    ["struct", "工程结构"],
    ["perf", "性能基准"],
    ["evo", "进化闭环"],
    ...(customViews || []).map((v) => [v.id, v.title] as const),
  ];

  const showRange = cabin !== "perf" && cabin !== "evo";
  const showAuthors = cabin === "struct" && authors.length > 0;

  return (
    <div className="command-dock" aria-label="工作区控制条">
      <div className="command-dock-left">
        <div className="seg" role="tablist" aria-label="监控视角">
          {tabs.map(([k, lbl]) => (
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
      </div>

      <div className="command-dock-right">
        {cabin !== "evo" && (
          <div className="seg seg-sm" role="group" aria-label="横轴模式">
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
        )}

        {showRange && (
          <div className="seg seg-sm" role="group" aria-label="显示范围">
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

        {showAuthors && (
          <AuthorAvatarGroup
            authors={authors}
            activeAuthor={authorFilter}
            onToggleAuthor={onToggleAuthor}
          />
        )}
      </div>
    </div>
  );
}
