import { describe, expect, it, vi } from "vitest";
import { AT_ONCE, BETWEEN_MS, LiveTraffic, TRAVEL_MS } from "./liveStore";
import type { StepState, TrafficFrame, TrafficTest } from "./liveTraffic";
import { trafficHopKey as key } from "./trafficPlayback";

// A clock of its own, and a page that can be hidden or ask for no movement.
function place({ hidden = false, still = false } = {}) {
  let now = 0, next = 1;
  const timers = new Map<number, { at: number; act: () => void }>(), page = { hidden, still };
  const live = new LiveTraffic({ now: () => now, later: (act, ms) => { timers.set(next, { at: now + ms, act }); return next++; }, stop: (t: never) => { timers.delete(t); }, hidden: () => page.hidden, still: () => page.still });
  const pass = (ms: number) => {
    for (const end = now + ms; ;) {
      const due = [...timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
      if (!due) { now = end; return; }
      timers.delete(due[0]);
      now = due[1].at;
      due[1].act();
    }
  };
  let seq = 0;
  const frame = (over: Partial<TrafficFrame> = {}) => live.receive({ seq: ++seq, at: "", ready: true, ...over });
  const draw = (from: string, to: string) => { const changed = vi.fn(); live.watchArrow(key(from, to), changed); return { changed, view: () => live.arrow(key(from, to)) }; };
  return { live, page, pass, frame, draw, waiting: () => timers.size };
}
const test = (outcome: TrafficTest["outcome"], ...states: StepState[]): TrafficTest => ({ id: "t", journeyId: "j", startedAt: "2026-01-01T00:00:00Z", outcome, says: `It is ${outcome}.`, steps: states.map((state, i) => ({ from: `n${i}`, to: `n${i + 1}`, state })) });
const moves = (calls = 1) => [{ from: "a", to: "b", calls }];

it("does not take the end of the test before for that of one that came with the answer", () => {
  const { live, frame } = place();
  frame({ at: "2026-01-01T00:00:05Z", test: test("passed") });
  expect(live.now().state.testOver).toBe("2026-01-01T00:00:05Z");
  live.receiveTest({ ...test("passed"), id: "answer" });
  expect(live.now().state.testOver).toBeUndefined();
});

describe("the dots of an arrow", () => {
  it("are at most one every 600 ms and three at a time", () => {
    const { frame, draw, pass } = place(), arrow = draw("a", "b");
    let most = 0, started = 0, last = 0;
    for (let ms = 0; ms < 6000; ms += 100) {
      frame({ moves: moves() });
      const dots = arrow.view().dots;
      most = Math.max(most, dots.length);
      if (dots.length && dots.at(-1)!.id !== last) { last = dots.at(-1)!.id; started++; }
      pass(100);
    }
    expect(most).toBeLessThanOrEqual(AT_ONCE);
    expect(started).toBe(6000 / BETWEEN_MS);
    pass(TRAVEL_MS);
    expect(arrow.view().dots).toEqual([]);
  });
  it("are bigger for many calls, and nothing for no call or an arrow that is not drawn", () => {
    const { frame, draw, live } = place(), arrow = draw("a", "b");
    frame({ moves: [{ from: "a", to: "b", calls: 0 }, { from: "x", to: "y", calls: 3 }] });
    expect([arrow.view().dots.length, live.arrow(key("x", "y")).dots.length]).toEqual([0, 0]);
    frame({ moves: moves(40) });
    expect(arrow.view().dots.map((d) => d.big)).toEqual([true]);
  });
  it("leave the arrows alone that nothing went over", () => {
    const { frame, draw } = place(), one = draw("a", "b"), other = draw("b", "c"), before = other.view();
    frame({ moves: moves(), arrows: [{ from: "a", to: "b", calls: 1 }] });
    expect(one.view().look?.is).toBe("flowed");
    expect(other.view()).toBe(before);
  });
  it("of one test are gone when the next one starts, so that no arrow is lit it did not reach", () => {
    const { frame, draw } = place({ still: true }), second = draw("n1", "n2");
    frame({ test: test("passed", "passed", "passed") });
    expect(second.view().lit).toBe(true);
    frame({ test: { ...test("stopped", "failed", "not_reached"), id: "u" } });
    expect([second.view().lit, second.view().look?.is]).toEqual([undefined, "not_reached"]);
  });
  it("do not move when the person asked for no movement: the arrow lights up", () => {
    const { frame, draw, pass } = place({ still: true }), arrow = draw("a", "b");
    frame({ moves: moves() });
    expect([arrow.view().lit, arrow.view().dots.length]).toEqual([true, 0]);
    pass(1000);
    expect(arrow.view().lit).toBeUndefined();
  });
  it("need no timer while nobody looks", () => {
    const { frame, draw, live, page, waiting } = place(), arrow = draw("a", "b");
    frame({ moves: moves() });
    expect(waiting()).toBe(1);
    page.hidden = true;
    live.hide();
    frame({ moves: moves(), test: test("passed", "passed") });
    expect([waiting(), arrow.view().dots.length, live.now().test?.outcome]).toEqual([0, 0, "passed"]);
  });
});

describe("the steps of a test", () => {
  it("go one after the other when they passed in one frame, and the result comes with the last", () => {
    const { frame, draw, pass, live } = place(), arrows = [draw("n0", "n1"), draw("n1", "n2"), draw("n2", "n3")];
    const looks = () => arrows.map((a) => `${a.view().look?.is}${a.view().waits ? " waits" : ""}${a.view().dots.length || ""}`).join(", ");
    frame({ test: test("running", "running", "waiting", "waiting") });
    expect(looks()).toBe("running waits, undefined, undefined");
    frame({ test: { ...test("stopped", "passed", "passed", "failed"), culprit: { nodeId: "n3", kind: "error", says: "n3 failed.", at: "" } } });
    expect(looks()).toBe("running1, undefined, undefined");
    expect([live.now().test?.outcome, live.now().test?.says, live.part("n3").problem]).toEqual(["running", "It is running.", undefined]);
    pass(750);
    expect(looks()).toBe("passed, running1, undefined");
    pass(750);
    expect(looks()).toBe("passed, passed, failing");
    expect([live.now().test?.outcome, live.part("n3").problem?.says]).toEqual(["stopped", "n3 failed."]);
  });
  it("have one dot, also when the feed counts the same call", () => {
    const { frame, draw } = place(), arrow = draw("n0", "n1");
    frame({ test: test("running", "passed", "running"), moves: [{ from: "n0", to: "n1", calls: 1 }] });
    expect(arrow.view().dots.length).toBe(1);
  });
  it("wait for no arrow that is not on the drawing", () => {
    const { frame, live } = place();
    frame({ test: test("passed", "passed", "passed") });
    expect(live.now().test?.outcome).toBe("passed");
  });
  it("are not played again for somebody who comes later or whose stream broke", () => {
    const { frame, draw, live } = place(), arrow = draw("n0", "n1");
    frame({ reset: true, test: test("passed", "passed") });
    expect([live.now().test?.outcome, arrow.view().look?.is, arrow.view().dots.length]).toEqual(["passed", "passed", 0]);
  });
  it("are gone from the drawing when somebody chose another path, and back with that path", () => {
    const { frame, draw, live } = place(), arrow = draw("n0", "n1"), culprit = { nodeId: "n1", kind: "error" as const, says: "n1 failed.", at: "" };
    frame({ reset: true, test: { ...test("stopped", "failed"), culprit } });
    const shows = () => [live.now().test?.outcome, arrow.view().look?.is, live.part("n1").problem?.says];
    expect(shows()).toEqual(["stopped", "failing", "n1 failed."]);
    live.about("another");
    expect(shows()).toEqual([undefined, undefined, undefined]);
    live.about("j");
    expect(shows()).toEqual(["stopped", "failing", "n1 failed."]);
    live.about("another");
    frame({ test: { ...test("running", "running"), id: "t2" } });
    expect(live.now().test?.outcome).toBe("running");
  });
  it("start over with another test, and a dot of the one before counts no more", () => {
    const { frame, draw, live, pass } = place();
    draw("n0", "n1");
    frame({ test: test("passed", "passed") });
    frame({ test: { ...test("running", "running", "waiting"), id: "t2" } });
    pass(5000);
    expect(live.now().test?.steps.map((s) => s.state)).toEqual(["running", "waiting"]);
  });
});
