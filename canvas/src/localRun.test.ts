import { describe, expect, it } from "vitest";
import type { LocalNeed, StepFailure, Timeline, TimelineStep } from "./api";
import { finishedTransition, formatDuration, mainAction, namesWithKind, nodeStateLabel, onThisComputer, statusLine, stepTiming } from "./localRun";

const step = (over: Partial<TimelineStep>): TimelineStep => ({ id: "x", label: "X", status: "waiting", detail: [], ...over });
const run = (over: Partial<Timeline>): Timeline => ({ generation: 1, status: "idle", pendingChanges: false, steps: [], nodes: {}, notices: [], hasEnvironment: false, ...over });

describe("onThisComputer", () => {
  it("lets only a web address on this computer become a link", () => {
    for (const url of ["http://127.0.0.1:55001", "https://localhost:8443/x"]) expect(onThisComputer(url)).toBe(true);
    for (const url of ["http://example.com", "http://127.0.0.1.example.com", "http://127.0.0.1@example.com", "http://user@127.0.0.1", "javascript:alert(1)", "file:///etc/hosts", "http://0.0.0.0:80", ""]) expect(onThisComputer(url)).toBe(false);
  });
});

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

describe("statusLine", () => {
  const steps = [step({ id: "check_design", label: "Checking your design", status: "done" }), step({ id: "create_resources", label: "Creating resources", status: "running", progress: { done: 3, total: 12 } }), step({})];
  it("says where a build is", () => {
    expect(statusLine(run({ status: "running", steps }))).toBe("Step 2 of 3: Creating resources, 3 of 12");
    expect(statusLine(run({ status: "running", steps: [steps[0]] }))).toBe("Getting ready to build.");
  });
  it("says where a build stopped, and that a design was the reason before anything started", () => {
    expect(statusLine(run({ status: "failed", steps: [steps[0], { ...steps[1], status: "failed" }, steps[2]] }))).toBe("Stopped at step 2 of 3: Creating resources");
    expect(statusLine(run({ status: "failed", steps: [{ ...steps[0], status: "failed" }] }))).toBe("This design cannot be built yet.");
  });
  it("says that changes wait while the environment runs", () => {
    expect(statusLine(run({ status: "ready" }))).toBe("Your environment is running.");
    expect(statusLine(run({ status: "ready", pendingChanges: true }))).toContain("when you pause");
  });
});

describe("mainAction: the one button that helps next", () => {
  const failed = (...failures: Partial<StepFailure>[]) => run({ status: "failed", steps: [step({ status: "failed", failures: failures.map((f) => ({ code: "x", raw: "", ...f })) })] });
  const need = (next: LocalNeed["next"]): LocalNeed => ({ code: "x", what: "", todo: "", next });
  const all = () => true;
  it("is to build, when nothing is there and also when this computer lacks something: it is the way to try again", () => {
    expect(mainAction(run({}), [], false, all)).toEqual({ is: "build" });
    expect(mainAction(run({}), [need("retry")], false, all)).toEqual({ is: "build" });
    expect(mainAction(run({ status: "stopped" }), [], false, all)).toEqual({ is: "build" });
  });
  it("is Settings, when the address of the person's own server is the reason", () => {
    expect(mainAction(run({}), [need("settings")], false, all)).toEqual({ is: "settings" });
    expect(mainAction(run({}), [need("retry"), need("settings")], false, all)).toEqual({ is: "build" });
    expect(mainAction(failed({ next: "settings" }), [], false, all)).toEqual({ is: "settings" });
  });
  it("is the first service to correct, until the design has changed", () => {
    const t = failed({ next: "design" }, { next: "design", nodeId: "gone" }, { next: "design", nodeId: "sg" });
    expect(mainAction(t, [], false, (id) => id !== "gone")).toEqual({ is: "show", nodeId: "sg" });
    expect(mainAction(t, [], true, all)).toEqual({ is: "build" });
    expect(mainAction(failed({ next: "retry", nodeId: "app" }), [], false, all)).toEqual({ is: "build" });
  });
  it("is nothing while it builds and once it runs", () => {
    for (const status of ["running", "cancelling", "ready"] as const) expect(mainAction(run({ status }), [], false, all)).toEqual({ is: "none" });
  });
});

describe("namesWithKind", () => {
  it("adds the kind only where two services have one name", () => {
    const name = namesWithKind([{ id: "a", name: "Private", kind: "Network ACL" }, { id: "b", name: "Private", kind: "Route table" }, { id: "c", name: "Web", kind: "Security group" }]);
    expect([name("a"), name("b"), name("c"), name("gone")]).toEqual(["Private (Network ACL)", "Private (Route table)", "Web", undefined]);
  });
});

describe("nodeStateLabel", () => {
  it("tells code that runs as a function from an app that runs", () => {
    expect(nodeStateLabel({ state: "ready", function: true })).toBe("Running as a function");
    expect(nodeStateLabel({ state: "ready" })).toBe("Running locally");
    expect(nodeStateLabel({ state: "failed", function: true })).toBe("Not built");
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
