import type {
  EvoReport,
  HotspotsResponse,
  InnerTopology,
  OuterTopology,
  OverviewResponse,
  PerfReport,
  RepoRecord,
} from "./types";

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(url, init);
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error((data as { error?: string }).error || `HTTP ${resp.status}`);
  }
  return data as T;
}

export async function fetchRepos(): Promise<RepoRecord[]> {
  const res = await reqJSON<{ repos: RepoRecord[] }>("/api/repos");
  return res.repos || [];
}

export async function addRepo(payload: { path: string; name?: string; limit?: number }): Promise<{ repo: RepoRecord }> {
  return reqJSON("/api/repos", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
}

export async function deleteRepo(id: string): Promise<void> {
  await reqJSON(`/api/repos/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function triggerScan(id: string, force = false): Promise<{ repo: RepoRecord }> {
  const qs = force ? "?force=1" : "";
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/scan${qs}`, { method: "POST" });
}

export async function fetchOverview(id: string, range: string): Promise<OverviewResponse> {
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/overview?range=${encodeURIComponent(range)}`);
}

export async function fetchOuterTopology(id: string): Promise<OuterTopology> {
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/topology`);
}

export async function fetchInnerTopology(id: string, mod: string): Promise<InnerTopology> {
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/topology/inner?module=${encodeURIComponent(mod)}`);
}

export async function fetchEvo(id: string): Promise<EvoReport> {
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/evo`);
}

export async function fetchPerf(id: string): Promise<PerfReport> {
  return reqJSON(`/api/repos/${encodeURIComponent(id)}/perf`);
}

export async function fetchHotspots<T>(
  id: string,
  params: {
    tab: string;
    lang?: string;
    severity?: string;
    rulePrefix?: string;
    pathPrefix?: string;
    q?: string;
    limit?: number;
    offset?: number;
  },
): Promise<HotspotsResponse<T>> {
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
