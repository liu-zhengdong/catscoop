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
  testCases: number;
  testRatio: number;
  wFileLoc: number;
  bigFiles: number;
  longFuncs: number;
  couplingEdges: number;
  cycleNodes: number;
  cycleRate: number;
  hardFindings: number;
  warnFindings: number;
  debtMarkers: number;
  testSkips: number;
  dupLines: number;
  dupRate: number;
  sharedStateSpread?: number;
  maxStateFileSpread?: number;
  maxHostFileSpread?: number;
  bootKB: number;
  wsKB: number;
  cogTokK: number;
  mass20: number;
  churnRate: number;
  reworkRate: number;
  adrChanged?: boolean;
  adrChanges20: number;
  innerFixes?: number;
  ciSec?: number | null;
  ciConclusion?: string;
  ciRunId?: number;
  langTests?: Record<string, number>;
  custom?: Record<string, number>;
}

export interface CustomMetricSpec {
  key: string;
  name: string;
  short?: string;
  desc?: string;
  unit?: string;
  color?: string;
  direction?: "lower" | "higher" | "neutral";
  threshold?: number;
  thresholdLabel?: string;
  decimals?: number;
  expr?: string;
  ratchet?: boolean;
  ratchetBufferPct?: number;
  dense?: boolean;
}

export interface ViewBlockSpec {
  type: "kpi_strip" | "trend_chart" | "findings" | "hotspots";
  title?: string;
  subtitle?: string;
  metrics?: string[];
  compare?: string;
  tab?: "hotspots" | "monoliths" | "subsystems" | "duplicates";
  rulePrefix?: string;
  pathPrefix?: string;
  lang?: string;
  severity?: string;
  limit?: number;
}

export interface ViewSpec {
  id: string;
  title: string;
  subtitle?: string;
  blocks: ViewBlockSpec[];
}

export interface BrandSpec {
  title?: string;
  icon?: string;
  repoUrl?: string;
}

export interface RepoSpecSummary {
  hasFile: boolean;
  exclude?: string[];
  brand?: BrandSpec;
  metrics?: CustomMetricSpec[];
  views?: ViewSpec[];
  probesCount: number;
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
  brandTitle?: string;
  iconUrl?: string;
  repoUrl?: string;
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
  handle?: string;
  avatar?: string;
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
    langTests?: Record<string, number>;
    latest?: CommitMetrics;
    blobsCached?: number;
    blobsParsed?: number;
    scanMs?: number;
  };
  authors: AuthorSummary[];
  commits: CommitRow[];
  ciMeasured?: number;
  benchCount?: number;
  spec?: RepoSpecSummary;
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
  kind: number;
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

export interface SubsystemGrowthItem {
  module: string;
  lang: string;
  files: number;
  loc: number;
  deltaLoc: number;
  deltaPct: number;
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
  similarity: number; // Legacy JSON key for the percentage of the shorter normalized file.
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

export interface EvoReport {
  ratchet: {
    hasFile: boolean;
    fileBuffer: number;
    exemptFiles: number;
    monoliths: number;
    headroomZero: number;
    files: { path: string; lang: string; loc: number; limit: number; headroom: number }[];
  };
  targets: {
    kind: string;
    severity: string;
    path: string;
    line?: number;
    reason: string;
    evidence?: string[];
  }[];
  fixHotspots: {
    path: string;
    lang: string;
    fixCount: number;
    reworkCount: number;
    totalCount: number;
    loc: number;
  }[];
  ruleBreakdown: {
    rule: string;
    severity: string;
    lang: string;
    count: number;
  }[];
  meta: {
    activeRules: number;
    hardFindings: number;
    warnFindings: number;
    cycleNodes: number;
    fixHotspotCount: number;
    benchCount: number;
    ciCount: number;
  };
}

export interface BenchMetric {
  ns?: number;
  bytes?: number;
  allocs?: number;
  val?: number;
  unit?: string;
}

export interface NormalizedBenchRow {
  hash: string;
  fullHash: string;
  tag?: string;
  ts: number;
  msg?: string;
  env?: string;
  perfIdx: number | null;
  memIdx: number | null;
  memWorstRatio: number | null;
  memWorstKey?: string;
  go?: Record<string, BenchMetric>;
  web?: Record<string, number>;
}

export interface PerfReport {
  records: NormalizedBenchRow[];
  goKeys?: string[];
  webKeys?: string[];
  goCount: number;
  webCount: number;
}
