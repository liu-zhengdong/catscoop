import { getMetricValue, type MetricDef, type NumericMetricKey } from "../lib/metrics";
import type { AuthorSummary, CommitRow } from "../lib/types";

export const CHART_W = 1240;
export const CHART_H = 316;
export const CHART_PAD = { top: 44, right: 62, bottom: 32, left: 68 };

export interface AuthorPin {
  authorId: string;
  localStart: number;
  localEnd: number;
  anchorIdx: number;
  count: number;
  x: number;
  y: number;
  valLabel: string;
  isGood: boolean;
  pillW: number;
  pillX: number;
  mode: "pill" | "dot";
  color: string;
  initials: string;
  avatar?: string;
  summary: string;
}

export interface ChartGeometry {
  xs: number[];
  ys1: (number | null)[];
  line1: string;
  area1: string;
  line2: string;
  y1Ticks: number[];
  y2Ticks: number[];
  zeroY: number | null;
  threshY: number | null;
  pins: AuthorPin[];
  validCount: number;
}

export function readCommitMetric(c: CommitRow, key: NumericMetricKey): number | null {
  return getMetricValue(c.m, key);
}

function measurePillWidth(text: string): number {
  let w = 0;
  for (const ch of text) w += ch.charCodeAt(0) > 127 ? 10.8 : 6.4;
  return Math.max(76, Math.ceil(w) + 34);
}

function shortAuthorName(name: string): string {
  const s = name.trim();
  if (s.length <= 12) return s;
  return s.slice(0, 11) + "…";
}

function calcAxisScale(commits: CommitRow[], key: NumericMetricKey, allowNeg?: boolean, threshold?: number) {
  const vals: number[] = [];
  for (const c of commits) {
    const v = readCommitMetric(c, key);
    if (v !== null) vals.push(v);
  }
  if (vals.length === 0) return { lo: 0, hi: 1, ticks: [0, 0.25, 0.5, 0.75, 1], validCount: 0 };
  let lo = Math.min(...vals);
  let hi = Math.max(...vals);
  if (allowNeg) {
    lo = Math.min(lo, 0);
    hi = Math.max(hi, 0);
  }
  if (threshold && hi >= threshold * 0.85) hi = Math.max(hi, threshold * 1.05);
  if (lo === hi) {
    const eps = key === "complexity" ? 0.02 : 1;
    lo -= eps;
    hi += eps;
  }
  const pad = (hi - lo) * 0.13;
  lo = allowNeg ? lo - pad : Math.max(0, lo - pad);
  hi = hi + pad;
  return { lo, hi, ticks: [0, 0.25, 0.5, 0.75, 1].map((r) => lo + (hi - lo) * r), validCount: vals.length };
}

function layoutAuthorPins(
  commits: CommitRow[],
  xs: number[],
  ys1: (number | null)[],
  m1: MetricDef,
  span: number,
  authorFilter: string | null,
  authorMap: Record<string, AuthorSummary>,
): AuthorPin[] {
  const n = commits.length;
  const runs: { authorId: string; start: number; end: number; count: number }[] = [];
  for (let i = 0; i < n; i++) {
    const a = commits[i].a;
    if (!runs.length || runs[runs.length - 1].authorId !== a) {
      runs.push({ authorId: a, start: i, end: i, count: 1 });
    } else {
      runs[runs.length - 1].end = i;
      runs[runs.length - 1].count++;
    }
  }
  const raw: (AuthorPin & { score: number })[] = [];
  for (const run of runs) {
    if (authorFilter && run.authorId !== authorFilter) continue;
    let anchor = -1;
    for (let j = run.end; j >= run.start; j--) {
      if (ys1[j] !== null) {
        anchor = j;
        break;
      }
    }
    if (anchor < 0) continue;
    const endV = readCommitMetric(commits[anchor], m1.key);
    let baseV: number | null = null;
    for (let j = run.start - 1; j >= 0; j--) {
      const bv = readCommitMetric(commits[j], m1.key);
      if (bv !== null) {
        baseV = bv;
        break;
      }
    }
    const delta = endV !== null && baseV !== null ? Number((endV - baseV).toFixed(3)) : null;
    const a = authorMap[run.authorId] || {
      name: commits[anchor].authorName,
      color: "#2383e2",
      initials: commits[anchor].authorName.slice(0, 1).toUpperCase(),
      avatar: "",
    };
    const deltaTxt = delta === null ? m1.fmt(endV) : Math.abs(delta) < 1e-6 ? "0" : m1.fmtDelta(delta);
    const valLabel = `${shortAuthorName(a.name)} ${deltaTxt}`;
    const isGood = delta !== null && Math.abs(delta) > 1e-6 ? Boolean(m1.higherIsGood ? delta > 0 : delta < 0) : false;
    const pillW = measurePillWidth(valLabel);
    const px = xs[anchor];
    const pillX = Math.max(CHART_PAD.left + 2, Math.min(CHART_W - CHART_PAD.right - 2 - pillW, px - pillW / 2));
    const score =
      (delta !== null ? Math.abs(delta) / span : 0.3) +
      (run.count / Math.max(1, n)) * 0.45 +
      (run.end === n - 1 ? 0.12 : 0);
    raw.push({
      authorId: run.authorId,
      localStart: run.start,
      localEnd: run.end,
      anchorIdx: anchor,
      count: run.count,
      x: px,
      y: ys1[anchor]!,
      valLabel,
      isGood,
      pillW,
      pillX,
      mode: "dot",
      color: a.color,
      initials: a.initials,
      avatar: a.avatar,
      summary: `${a.name} · ${run.count > 1 ? `#${commits[run.start].i}–#${commits[anchor].i} (${run.count}笔)` : `#${commits[anchor].i}`} · ${m1.name} ${deltaTxt}`,
      score,
    });
  }
  const placed: [number, number][] = [];
  for (const item of [...raw].sort((u, v) => v.score - u.score || v.anchorIdx - u.anchorIdx)) {
    const x0 = item.pillX - 5;
    const x1 = item.pillX + item.pillW + 5;
    if (!placed.some(([b0, b1]) => !(x1 < b0 || x0 > b1))) {
      item.mode = "pill";
      placed.push([x0, x1]);
    }
  }
  return raw.sort((u, v) => u.anchorIdx - v.anchorIdx);
}

export function computeChartGeometry(
  commits: CommitRow[],
  axisMode: "commit" | "time",
  m1: MetricDef,
  m2: MetricDef | null,
  showAvatars: boolean,
  authorFilter: string | null,
  authorMap: Record<string, AuthorSummary>,
): ChartGeometry {
  const n = commits.length;
  const plotW = CHART_W - CHART_PAD.left - CHART_PAD.right;
  const plotH = CHART_H - CHART_PAD.top - CHART_PAD.bottom;
  if (n === 0) {
    return { xs: [], ys1: [], line1: "", area1: "", line2: "", y1Ticks: [], y2Ticks: [], zeroY: null, threshY: null, pins: [], validCount: 0 };
  }
  const minTs = commits[0].ts;
  const maxTs = Math.max(minTs + 1, commits[n - 1].ts);
  const xs = commits.map((c, idx) => {
    if (n === 1) return CHART_PAD.left + plotW / 2;
    const t = axisMode === "time" ? (c.ts - minTs) / (maxTs - minTs) : idx / (n - 1);
    return CHART_PAD.left + t * plotW;
  });

  const s1 = calcAxisScale(commits, m1.key, m1.allowNegative, m1.threshold);
  const y1At = (v: number) => CHART_PAD.top + plotH - ((v - s1.lo) / Math.max(1e-6, s1.hi - s1.lo)) * plotH;
  const ys1 = commits.map((c) => {
    const v = readCommitMetric(c, m1.key);
    return v !== null ? y1At(v) : null;
  });

  const pts1: { x: number; y: number }[] = [];
  for (let i = 0; i < n; i++) {
    if (ys1[i] !== null) pts1.push({ x: xs[i], y: ys1[i]! });
  }
  const zeroY = m1.allowNegative && s1.lo < 0 && s1.hi > 0 ? y1At(0) : null;
  const baseLineY = zeroY ?? CHART_PAD.top + plotH;
  const line1 = pts1.map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(" ");
  const area1 =
    pts1.length > 1
      ? `${line1} L${pts1[pts1.length - 1].x.toFixed(1)},${baseLineY.toFixed(1)} L${pts1[0].x.toFixed(1)},${baseLineY.toFixed(1)} Z`
      : "";
  const threshY = m1.threshold && m1.threshold >= s1.lo && m1.threshold <= s1.hi ? y1At(m1.threshold) : null;

  let line2 = "";
  let y2Ticks: number[] = [];
  if (m2) {
    const s2 = calcAxisScale(commits, m2.key, m2.allowNegative);
    y2Ticks = s2.ticks;
    const y2At = (v: number) => CHART_PAD.top + plotH - ((v - s2.lo) / Math.max(1e-6, s2.hi - s2.lo)) * plotH;
    const pts2: string[] = [];
    for (let i = 0; i < n; i++) {
      const v = readCommitMetric(commits[i], m2.key);
      if (v !== null) pts2.push(`${pts2.length === 0 ? "M" : "L"}${xs[i].toFixed(1)},${y2At(v).toFixed(1)}`);
    }
    line2 = pts2.join(" ");
  }

  const pins =
    showAvatars && s1.validCount >= 2
      ? layoutAuthorPins(commits, xs, ys1, m1, Math.max(1e-6, s1.hi - s1.lo), authorFilter, authorMap)
      : [];

  return { xs, ys1, line1, area1, line2, y1Ticks: s1.ticks, y2Ticks, zeroY, threshY, pins, validCount: s1.validCount };
}
