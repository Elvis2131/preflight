// Presentation helpers for local load tests (PC-175). The server and runner decide every figure and
// every verdict; this draws them and phrases them, and keeps the one rule the chart must follow:
// every figure is labelled as measured on this machine.
import type { LoadPlan, LoadResult, LoadSample } from "./api";

export const SHAPE_HELP: Record<LoadPlan["shape"], string> = {
  ramp: "Concurrency climbs steadily to the peak. Finds where something starts to break.",
  spike: "A low base, a sudden jump to the peak, then back. Finds what a burst does.",
  soak: "The peak held for a long time. Finds slow problems like memory that keeps growing.",
};

export const LOAD_LABEL = "measured on your machine";

export interface ChartLine { points: string; max: number }

// linePoints turns a series into SVG polyline points inside a w×h box. The y axis starts at 0 and
// ends at the series maximum (or minMax if that is larger), so a flat line stays flat.
export function linePoints(values: number[], w: number, h: number, minMax = 1): ChartLine {
  const max = Math.max(minMax, ...values, 0);
  if (values.length === 0) return { points: "", max };
  const step = values.length > 1 ? w / (values.length - 1) : 0;
  return { max, points: values.map((v, i) => `${(i * step).toFixed(1)},${(h - (v / max) * h).toFixed(1)}`).join(" ") };
}

export type Series = "rps" | "errors" | "avgMs" | "cpu" | "mem" | "conns" | "vus";

export function seriesOf(samples: LoadSample[], s: Series): number[] {
  return samples.map((x) => ({ rps: x.requests, errors: x.errors, avgMs: x.avgMs, cpu: x.appCpuPercent, mem: x.appMemMiB, conns: x.appConnections, vus: x.vus }[s]));
}

export function planHint(p: { concurrency: string; seconds: string }): string {
  const c = Number(p.concurrency), s = Number(p.seconds);
  if (!Number.isInteger(c) || c < 1 || c > 200) return "Simultaneous users: a whole number from 1 to 200.";
  if (!Number.isInteger(s) || s < 5 || s > 1800) return "Duration: 5 to 1800 seconds.";
  return "";
}

// timingStatement says whether a run's latency and throughput may be quoted.
export function timingStatement(r: LoadResult): string {
  if (r.generatorCheck.claimTiming) return "The load generator was not a limit on this run, so its timings can be read as what this app did on this machine. They say nothing about AWS.";
  return `No claim about timing from this run: ${r.generatorCheck.reasons.join(" ")}`;
}

export const OUTCOME_COPY = {
  confirmed: "Confirmed by this load test",
  not_confirmed: "Not confirmed: the app stayed within the limit you gave",
  inconclusive: "Inconclusive: no verdict can be drawn from this run",
} as const;
