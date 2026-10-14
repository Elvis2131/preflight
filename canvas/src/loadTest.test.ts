import { describe, expect, it } from "vitest";
import type { LoadResult, LoadSample } from "./api";
import { linePoints, planHint, seriesOf, timingStatement } from "./loadTest";

const s = (over: Partial<LoadSample>): LoadSample => ({ t: 0, requests: 0, errors: 0, avgMs: 0, p95Ms: 0, vus: 0, appCpuPercent: 0, appMemMiB: 0, genCpuPercent: 0, appConnections: 0, ...over });

describe("linePoints", () => {
  it("draws from the left to the right, with 0 at the bottom and the maximum at the top", () => {
    const l = linePoints([0, 5, 10], 100, 50);
    expect(l.max).toBe(10);
    expect(l.points).toBe("0.0,50.0 50.0,25.0 100.0,0.0");
  });
  it("keeps a flat zero line flat and handles no data and one point", () => {
    expect(linePoints([0, 0, 0], 100, 50).points).toBe("0.0,50.0 50.0,50.0 100.0,50.0");
    expect(linePoints([], 100, 50).points).toBe("");
    expect(linePoints([7], 100, 50).points).toBe("0.0,0.0");
  });
});

describe("seriesOf and planHint", () => {
  it("picks one measure out of the samples", () => {
    const xs = [s({ requests: 3, appConnections: 9 }), s({ requests: 5, appConnections: 12 })];
    expect(seriesOf(xs, "rps")).toEqual([3, 5]);
    expect(seriesOf(xs, "conns")).toEqual([9, 12]);
  });
  it("catches slips", () => {
    expect(planHint({ concurrency: "40", seconds: "20" })).toBe("");
    expect(planHint({ concurrency: "0", seconds: "20" })).not.toBe("");
    expect(planHint({ concurrency: "500", seconds: "20" })).not.toBe("");
    expect(planHint({ concurrency: "40", seconds: "1" })).not.toBe("");
  });
});

describe("timingStatement", () => {
  const base = { generatorCheck: { claimTiming: true, reasons: [] as string[] } } as unknown as LoadResult;
  it("only lets timings be read when the generator was not a limit, and says nothing about AWS either way", () => {
    expect(timingStatement(base)).toContain("say nothing about AWS");
    const no = { generatorCheck: { claimTiming: false, reasons: ["the median is below 3 ms."] } } as unknown as LoadResult;
    expect(timingStatement(no)).toContain("No claim about timing");
    expect(timingStatement(no)).toContain("below 3 ms");
  });
});
