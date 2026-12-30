import type {
  DupPairItem,
  EvoReport,
  FindingItem,
  HotspotItem,
  HotspotsResponse,
  InnerTopology,
  MonolithItem,
  OuterTopology,
  OverviewResponse,
  PerfReport,
  RepoRecord,
  SubsystemGrowthItem,
} from "./types";

const win = (typeof window !== "undefined" ? window : {}) as {
  __CATSCOOP_STATIC__?: boolean;
  __CATSCOOP_ICON__?: string;
  __CATSCOOP_BUNDLE_GZ__?: string;
};

export const IS_STATIC_MODE = Boolean(win.__CATSCOOP_STATIC__);
export const DEFAULT_ICON = win.__CATSCOOP_ICON__ || "./icon-192.png";
const BUNDLE_GZ = win.__CATSCOOP_BUNDLE_GZ__;

const WINDOW_LIMITS: Record<string, number> = { "60": 60, "180": 180 };

let bundlePromise: Promise<Record<string, unknown>> | null = null;
function loadStaticBundle(): Promise<Record<string, unknown>> {
  if (!bundlePromise) {
    const bytes = Uint8Array.from(atob(BUNDLE_GZ || ""), (c) => c.charCodeAt(0));
    const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
    bundlePromise = new Response(stream).json();
  }
  return bundlePromise;
}

const staticHotspotsCache = new Map<string, HotspotsResponse<unknown>>();

function moduleFileSlug(mod: string): string {
  return mod.replace(/[^a-zA-Z0-9._-]/g, "__");
}

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  if (BUNDLE_GZ) {
    const bundle = await loadStaticBundle();
    const hit = bundle[url] ?? bundle[decodeURIComponent(url)];
    if (hit !== undefined) return hit as T;
    throw new Error(`离线报告未包含数据分片：${url}`);
  }
  const resp = await fetch(url, init);
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error((data as { error?: string }).error || `HTTP ${resp.status}`);
  }
  return data as T;
}

export async function fetchRepos(): Promise<RepoRecord[]> {
  const url = IS_STATIC_MODE ? "./data/repos.json" : "/api/repos";
  const res = await reqJSON<{ repos: RepoRecord[] }>(url);
  return res.repos || [];
}

export async function fetchOverview(id: string, range: string): Promise<OverviewResponse> {
  if (!IS_STATIC_MODE) {
    return reqJSON(`/api/repos/${encodeURIComponent(id)}/overview?range=${encodeURIComponent(range)}`);
  }
  const r = range === "60" || range === "all" ? range : "180";
  if (!BUNDLE_GZ) {
    return reqJSON(`./data/${encodeURIComponent(id)}/overview-${r}.json`);
  }
  const ov = await reqJSON<OverviewResponse>(`./data/${encodeURIComponent(id)}/overview-all.json`);
  const limit = WINDOW_LIMITS[r];
  return limit ? { ...ov, commits: ov.commits.slice(-limit) } : ov;
}

export async function fetchOuterTopology(id: string): Promise<OuterTopology> {
  if (IS_STATIC_MODE) {
    return reqJSON(`./data/${encodeURIComponent(id)}/topology.json`);
  }
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/topology`);
}

export async function fetchInnerTopology(id: string, mod: string): Promise<InnerTopology> {
  if (IS_STATIC_MODE) {
    return reqJSON(`./data/${encodeURIComponent(id)}/inner/${encodeURIComponent(moduleFileSlug(mod))}.json`);
  }
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/topology/inner?module=${encodeURIComponent(mod)}`);
}

export async function fetchEvo(id: string): Promise<EvoReport> {
  if (IS_STATIC_MODE) {
    return reqJSON(`./data/${encodeURIComponent(id)}/evo.json`);
  }
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/evo`);
}

export async function fetchPerf(id: string): Promise<PerfReport> {
  if (IS_STATIC_MODE) {
    return reqJSON(`./data/${encodeURIComponent(id)}/perf.json`);
  }
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/perf`);
}

export interface HotspotParams {
  tab: string;
  lang?: string;
  severity?: string;
  rulePrefix?: string;
  pathPrefix?: string;
  q?: string;
  limit?: number;
  offset?: number;
}

function filterStaticHotspots<T>(
  all: unknown[],
  params: HotspotParams,
): HotspotsResponse<T> {
  const lf = (params.lang || "").toLowerCase();
  const sf = (params.severity || "").toLowerCase();
  const rp = (params.rulePrefix || "").toLowerCase();
  const pp = (params.pathPrefix || "").toLowerCase();
  const q = (params.q || "").toLowerCase();
  const canonLang = (l: string) => {
    const low = l.toLowerCase();
    return low === "tsx" || low === "vue" || low === "ets" || low === "js" || low === "jsx" ? "ts" : low;
  };
  const matchLang = (l: string) => !lf || lf === "all" || canonLang(l) === lf;

  let filtered: unknown[] = [];
  if (params.tab === "findings") {
    filtered = (all as FindingItem[]).filter(
      (f) =>
        matchLang(f.lang) &&
        (!sf || sf === "all" || f.severity === sf) &&
        (!rp || f.rule.toLowerCase().startsWith(rp)) &&
        (!pp || f.file.toLowerCase().startsWith(pp)) &&
        (!q || `${f.file} ${f.rule} ${f.detail} ${f.symbol || ""}`.toLowerCase().includes(q)),
    );
  } else if (params.tab === "hotspots") {
    filtered = (all as HotspotItem[]).filter(
      (h) =>
        matchLang(h.lang) &&
        (!pp || h.path.toLowerCase().startsWith(pp)) &&
        (!q || `${h.path} ${h.symbol} ${h.metric}`.toLowerCase().includes(q)),
    );
  } else if (params.tab === "monoliths") {
    filtered = (all as MonolithItem[]).filter(
      (m) =>
        matchLang(m.lang) &&
        (!pp || m.path.toLowerCase().startsWith(pp)) &&
        (!q || `${m.path} ${m.module}`.toLowerCase().includes(q)),
    );
  } else if (params.tab === "subsystems") {
    filtered = (all as SubsystemGrowthItem[]).filter(
      (s) =>
        matchLang(s.lang) &&
        (!pp || s.module.toLowerCase().startsWith(pp)) &&
        (!q || s.module.toLowerCase().includes(q)),
    );
  } else if (params.tab === "duplicates") {
    filtered = (all as DupPairItem[]).filter(
      (d) =>
        matchLang(d.lang) &&
        (!pp || d.fileA.toLowerCase().startsWith(pp) || d.fileB.toLowerCase().startsWith(pp)) &&
        (!q || `${d.fileA} ${d.fileB}`.toLowerCase().includes(q)),
    );
  }
  const offset = params.offset || 0;
  const limit = params.limit || 40;
  return {
    tab: params.tab,
    total: filtered.length,
    items: filtered.slice(offset, offset + limit) as T[],
  };
}

export async function fetchHotspots<T>(
  id: string,
  params: HotspotParams,
): Promise<HotspotsResponse<T>> {
  if (IS_STATIC_MODE) {
    const key = `${id}:${params.tab}`;
    let cached = staticHotspotsCache.get(key);
    if (!cached) {
      cached = await reqJSON<HotspotsResponse<unknown>>(
        `./data/${encodeURIComponent(id)}/hotspots/${encodeURIComponent(params.tab)}.json`,
      );
      staticHotspotsCache.set(key, cached);
    }
    return filterStaticHotspots<T>(cached.items || [], params);
  }
  const qs = new URLSearchParams();
  qs.set("tab", params.tab);
  if (params.lang && params.lang !== "all") qs.set("lang", params.lang);
  if (params.severity && params.severity !== "all") qs.set("severity", params.severity);
  if (params.rulePrefix) qs.set("rulePrefix", params.rulePrefix);
  if (params.pathPrefix) qs.set("pathPrefix", params.pathPrefix);
  if (params.q) qs.set("q", params.q);
  if (params.limit) qs.set("limit", String(params.limit));
  if (params.offset) qs.set("offset", String(params.offset));
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/hotspots?${qs.toString()}`);
}
