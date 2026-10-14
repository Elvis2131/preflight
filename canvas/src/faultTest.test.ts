import { describe, expect, it } from "vitest";
import { faultHint, obsText, OUTCOME_COPY, toFault } from "./faultTest";

describe("toFault", () => {
  it("sends numbers for the parameters the fault uses and nothing else", () => {
    expect(toFault("latency", { latencyMs: "8000" })).toEqual({ kind: "latency", latencyMs: 8000 });
    expect(toFault("jitter", { latencyMs: "2000", jitterMs: "1000", junk: "x" })).toEqual({ kind: "jitter", latencyMs: 2000, jitterMs: 1000 });
    expect(toFault("cut", {})).toEqual({ kind: "cut" });
  });
});

describe("faultHint", () => {
  it("catches slips and accepts the defaults", () => {
    expect(faultHint("latency", { latencyMs: "8000" })).toBe("");
    expect(faultHint("latency", { latencyMs: "0" })).not.toBe("");
    expect(faultHint("latency", { latencyMs: "1.5" })).not.toBe("");
    expect(faultHint("drop", { dropPercent: "150" })).not.toBe("");
    expect(faultHint("jitter", { latencyMs: "100", jitterMs: "500" })).not.toBe("");
    expect(faultHint("cut", {})).toBe("");
  });
});

describe("wording", () => {
  it("never calls an inconclusive run a pass or a fail", () => {
    expect(OUTCOME_COPY.inconclusive).toContain("Inconclusive");
    expect(OUTCOME_COPY.confirmed).toContain("Confirmed");
    expect(obsText({ status: 201, ms: 40 })).toBe("answered 201 in 40 ms");
    expect(obsText({ status: 0, ms: 47000, timedOut: true })).toContain("no answer");
  });
});
