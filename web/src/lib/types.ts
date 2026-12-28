export interface CommitMetrics {
  complexity: number;
  surface: number;
  routes: number;
  tables: number;
  branches: number;
  depEdges: number;
  bizLoc: number;
  testLoc: number;
  totalLoc: number;
  wFileLoc: number;
  bigFiles: number;
  longFuncs: number;
  couplingEdges: number;
  cycleNodes: number;
  cycleRate: number;
  hardFindings: number;
  warnFindings: number;
  debtMarkers: number;
  dupLines: number;
  dupRate: number;
  mass20: number;
  churnRate: number;
}

export interface RepoRecord {
  id: string;
  name: string;
  path: string;
  defaultBranch: string;
  langs: string[];
  headSha: string;
  commitCount: number;
  latest?: CommitMetrics;
  sparkline?: number[];
  updatedAt: number;
  scanStatus: string;
  scanError?: string;
}

export interface CommitRow {
  i: number;
  hash: string;
  h: string;
  ts: number;
  a: string;
  authorName: string;
  authorEmail?: string;
  s: string;
  add: number;
  del: number;
  bizNet: number;
  files: number;
  isFix: boolean;
  m: CommitMetrics;
}

export interface AuthorSummary {
  id: string;
  name: string;
  email?: string;
  color: string;
  initials: string;
  commits: number;
  add: number;
  del: number;
  bizNet: number;
  fixCommits: number;
  reworkFiles: number;
}

export interface OverviewResponse {
  repo: RepoRecord;
  summary: {
    headSha?: string;
    branch?: string;
    commitCount?: number;
    langLoc?: Record<string, number>;
    latest?: CommitMetrics;
    blobsCached?: number;
    blobsParsed?: number;
    scanMs?: number;
  };
  authors: AuthorSummary[];
  commits: CommitRow[];
}

export interface ModuleNode {
  id: string;
  label: string;
  lang: string;
  fanIn: number;
  fanOut: number;
  netIn: number;
  netOut: number;
  files: number;
  loc: number;
  innerWarn: number;
  allCycles: number;
  inCycle: boolean;
}

export interface ModuleEdge {
  src: number;
  dst: number;
  kind: number; // 0=healthy, 1=net, 2=cycle
}

export interface LayerViolation {
  srcMod: string;
  dstMod: string;
  fromFile: string;
  toFile: string;
}

export interface OuterTopology {
  modules: ModuleNode[];
  edges: ModuleEdge[];
  totalEdges: number;
  netEdges: number;
  cycleNodes: number;
  cycleRate: number;
  maxChainDepth: number;
  longestChain?: string[];
  cycles?: string[][];
  layerViolations?: LayerViolation[];
}

export interface InnerFileNode {
  label: string;
  path: string;
  loc: number;
}

export interface InnerFileEdge {
  src: number;
  dst: number;
  runtime: boolean;
  symbols?: string[];
}

export interface InnerTopology {
  module: string;
  lang: string;
  nodes: InnerFileNode[];
  edges: InnerFileEdge[];
  runtimeCycles?: number[][];
  allCycles?: number[][];
}

export interface FindingItem {
  rule: string;
  severity: "hard" | "warn" | "info";
  lang: string;
  file: string;
  line: number;
  symbol?: string;
  detail: string;
}

export interface HotspotItem {
  kind: string;
  lang: string;
  path: string;
  line: number;
  endLine?: number;
  symbol: string;
  metric: string;
  score: number;
  loc?: number;
  branches?: number;
}

export interface MonolithItem {
  path: string;
  lang: string;
  module: string;
  loc: number;
  bytes: number;
}

export interface DupPairItem {
  fileA: string;
  fileB: string;
  lang: string;
  dupLines: number;
  similarity: number;
  sampleLineA: number;
  sampleEndA: number;
  sampleLineB: number;
  sampleEndB: number;
}

export interface HotspotsResponse<T> {
  tab: string;
  total: number;
  items: T[];
}
