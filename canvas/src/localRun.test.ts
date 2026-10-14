import { describe, expect, it } from "vitest";
import type { Timeline, TimelineStep } from "./api";
import { finishedTransition, formatDuration, stepTiming, stepToOpen } from "./localRun";

const step = (over: Partial<TimelineStep>): TimelineStep => ({ id: "x", label: "X", status: "waiting", detail: [], ...over });

describe("formatDuration", () => {
  it("says seconds, then minutes", () => {
    expect(formatDuration(400)).toBe("under a second");
    expect(formatDuration(8000)).toBe("8s");
    expect(formatDuration(75000)).toBe("1m 15s");
  });
});

describe("stepTiming", () => {
  it("shows the real duration of a finished step", () => {
    expect(stepTiming(step({ status: "done", durationMs: 8000, estimateMs: 1000 }))).toBe("8s");
  });
  it("shows an estimate only when the server gave one, and never for a step that did not run", () => {
    expect(stepTiming(step({ status: "running" }))).toBe("");
    expect(stepTiming(step({ status: "running", estimateMs: 8000 }))).toBe("usually about 8s");
    expect(stepTiming(step({ status: "skipped", estimateMs: 8000 }))).toBe("");
  });
});

describe("stepToOpen", () => {
  const tl = (steps: TimelineStep[]) => ({ steps } as Timeline);
  it("opens the first failed step and nothing otherwise", () => {
    expect(stepToOpen(tl([step({ id: "a", status: "done" }), step({ id: "b", status: "failed" }), step({ id: "c", status: "failed" })]))).toBe("b");
    expect(stepToOpen(tl([step({ id: "a", status: "done" })]))).toBeUndefined();
  });
});

describe("finishedTransition", () => {
  it("notifies only when a running build ends", () => {
    expect(finishedTransition("running", "ready")).toBe("ready");
    expect(finishedTransition("running", "failed")).toBe("failed");
    expect(finishedTransition(undefined, "ready")).toBeUndefined();
    expect(finishedTransition("ready", "ready")).toBeUndefined();
    expect(finishedTransition("running", "cancelled")).toBeUndefined();
  });
});
