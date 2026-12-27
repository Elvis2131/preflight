import { describe, expect, it } from "vitest";
import { arrowLooks, barOf, isNews, NOTHING, partLook, problemWords, readFrame, settledSteps, shownTest, testOfAnswer, type LiveState } from "./liveFeed";
import type { LiveJourney } from "./api";
import type { StepState, TestOffer, TrafficFrame, TrafficProblem, TrafficTest } from "./liveTraffic";
import { trafficHopKey as key } from "./trafficPlayback";

const at = (s: number) => new Date(Date.UTC(2026, 0, 1, 0, 0, s)).toISOString();
const frame = (seq: number, over: Partial<TrafficFrame> = {}): TrafficFrame => ({ seq, at: at(seq), ready: true, ...over });
const problem = (nodeId: string, s = 1, over: Partial<TrafficProblem> = {}): TrafficProblem => ({ nodeId, kind: "error", says: `${nodeId} failed: KeyError: 'lat'`, detail: "KeyError: 'lat'", at: at(s), ...over });
const test = (outcome: TrafficTest["outcome"], states: StepState[], over: Partial<TrafficTest> = {}): TrafficTest => ({ id: "t1", journeyId: "j", startedAt: at(1), outcome, says: `The server says ${outcome}.`,
  steps: states.map((state, i) => ({ from: `n${i}`, to: `n${i + 1}`, state, reason: `why ${i}` })), ...over });
const read = (...frames: TrafficFrame[]) => frames.reduce(readFrame, NOTHING);

describe("the frames of the feed", () => {
  it("keeps the newest state of each arrow and part", () => {
    const state = read(frame(1, { reset: true, arrows: [{ from: "a", to: "b", calls: 1 }, { from: "b", to: "c", calls: 4 }], parts: [{ nodeId: "b", problem: problem("b") }] }),
      frame(2, { arrows: [{ from: "a", to: "b", calls: 3 }] }));
    expect([...state.arrows.values()].map((a) => a.calls)).toEqual([3, 4]);
    expect(state.parts.get("b")?.problem?.detail).toBe("KeyError: 'lat'");
  });
  it("forgets a problem when the part comes without one", () => {
    expect(read(frame(1, { parts: [{ nodeId: "b", problem: problem("b") }] }), frame(2, { parts: [{ nodeId: "b", requests: 3 }] })).parts.get("b")?.problem).toBeUndefined();
  });
  it("starts again with a frame that stands alone, also when its number is lower", () => {
    const state = read(frame(9, { arrows: [{ from: "a", to: "b", calls: 1 }], test: test("passed", ["passed"]), unseen: [{ nodeId: "x", reason: "No." }] }), frame(1, { reset: true }));
    expect(state).toEqual({ ...NOTHING, seq: 1, ready: true });
  });
  it("leaves out a frame that it has read", () => {
    const state = read(frame(5, { arrows: [{ from: "a", to: "b", calls: 5 }] }));
    expect(readFrame(state, frame(5, { arrows: [{ from: "a", to: "b", calls: 1 }] }))).toBe(state);
  });
  it("has the newest test, and keeps it while the frames are about other things", () => {
    expect(read(frame(1, { test: test("running", ["running"]) }), frame(2, { test: test("passed", ["passed"]) }), frame(3)).test?.outcome).toBe("passed");
  });
});

describe("a test that the drawing plays step by step", () => {
  it("is not over before its last step was shown", () => {
    const over = test("stopped", ["passed", "failed", "not_reached"], { culprit: problem("n2") });
    const now = shownTest(over, 1, "On its way.");
    expect([now.outcome, now.says, now.culprit, now.steps.map((s) => s.state).join()]).toEqual(["running", "On its way.", undefined, "passed,running,waiting"]);
    expect(shownTest(over, 3, "On its way.")).toBe(over);
  });
  it("says what belongs to the step that is shown, also when the server is further", () => {
    const further = test("running", ["passed", "passed", "running"], { says: "Step 3 of 3" });
    further.steps.forEach((s, i) => { s.says = `Step ${i + 1} of 3`; });
    expect([0, 1, 2].map((played) => shownTest(further, played, further.says).says)).toEqual(["Step 1 of 3", "Step 2 of 3", "Step 3 of 3"]);
    expect(shownTest({ ...further, outcome: "passed", says: "It works." }, 1, "Step 3 of 3").says).toBe("Step 2 of 3");
    expect(shownTest({ ...further, says: "Sending", steps: further.steps.map((s) => ({ ...s, state: "waiting" })) }, 0, "Sending").says).toBe("Sending");
  });
  it("knows how far the server is", () => {
    expect(settledSteps(test("running", ["passed", "cant_test_locally", "running", "waiting"]))).toBe(2);
    expect(settledSteps(test("unclear", ["passed", "waiting"]))).toBe(2);
  });
  it("can come from the answer when the feed did not carry it", () => {
    const answer = { journeyId: "j", startedAt: at(1), outcome: "stopped", says: "B failed.", hops: [{ from: "a", to: "b", live: { status: "failed", reason: "no" } }, { from: "b", to: "c", live: { status: "failed", reason: "", notReached: true } }] } as unknown as LiveJourney;
    expect(testOfAnswer(answer)?.steps.map((s) => s.state)).toEqual(["failed", "not_reached"]);
    expect(testOfAnswer({ ...answer, outcome: undefined })).toBeUndefined();
  });
});

describe("the look of the arrows and parts", () => {
  const keys = [key("n0", "n1"), key("n1", "n2"), key("n2", "n3"), key("n3", "n4"), key("other", "one")];
  const looks = (...args: Parameters<typeof arrowLooks>) => keys.map((k) => arrowLooks(...args).get(k)?.is);
  it("is as it was drawn when nothing happened", () => expect(looks(NOTHING, undefined, keys)).toEqual([undefined, undefined, undefined, undefined, undefined]));
  it("shows where a test is, and puts the rest back", () => {
    const now = test("running", ["passed", "cant_test_locally", "running", "waiting"]);
    expect(looks(NOTHING, now, keys)).toEqual(["passed", "unseen", "running", undefined, "aside"]);
    expect(arrowLooks(NOTHING, now, keys).get(keys[1])?.why).toBe("why 1");
    expect([partLook(NOTHING, now, "n1").aside, partLook(NOTHING, now, "other").aside]).toEqual([undefined, true]);
  });
  it("shows where it stopped and what was not reached", () => {
    const over = test("stopped", ["passed", "failed", "not_reached", "not_reached"], { culprit: problem("n2") });
    expect(looks(NOTHING, over, keys)).toEqual(["passed", "failing", "not_reached", "not_reached", undefined]);
    expect([partLook(NOTHING, over, "n2").problem?.says, partLook(NOTHING, over, "n1").problem, partLook(NOTHING, over, "other").aside]).toEqual(["n2 failed: KeyError: 'lat'", undefined, undefined]);
  });
  it("shows traffic of its own, and a call that fails after the test", () => {
    const state = read(frame(1, { arrows: [{ from: "n0", to: "n1", calls: 2, failing: true, last: "PutItem: ValidationException" }, { from: "other", to: "one", calls: 5 }, { from: "n1", to: "n2", calls: 0 }] }));
    expect(looks(state, undefined, keys)).toEqual(["failing", undefined, undefined, undefined, "flowed"]);
    expect(looks(state, test("passed", ["passed"]), keys)[0]).toBe("failing");
    expect(looks(state, test("running", ["passed"]), keys)[0]).toBe("passed");
  });
  it("names the problem of a part in a few words", () => expect([problemWords(problem("a")), problemWords(problem("a", 1, { detail: undefined, says: "A stopped." }))]).toEqual(["Failed: KeyError: 'lat'", "Failed: A stopped."]));
});

describe("the bar", () => {
  const offer = (over: Partial<TestOffer> = {}): TestOffer => ({ id: "j", name: "J", path: [], kind: "message", from: "sample", send: { method: "", path: "", port: 0 }, ...over });
  const calls = read(frame(1, { arrows: [{ from: "a", to: "b", calls: 120 }, { from: "b", to: "c", calls: 4 }] }));
  const bar = (over: Partial<Parameters<typeof barOf>[0]>) => { const b = barOf({ state: NOTHING, offer: offer(), ...over }); return `${b.is}: ${b.says}`; };
  it("invites to send a test when nothing happened", () => {
    expect(bar({})).toBe("idle: Running on this computer. Send a test to see it move.");
    expect(bar({ offer: offer({ kind: "none", why_not: "Nothing here can take it." }) })).toBe("none: Nothing here can take it.");
  });
  it("counts the traffic of its own", () => expect(bar({ state: calls })).toBe("live: Live: 124 calls"));
  it("says what the server says about a test", () => {
    for (const outcome of ["running", "passed", "stopped", "unclear"] as const) expect(bar({ state: calls, test: test(outcome, ["passed"]) })).toBe(`${outcome}: The server says ${outcome}.`);
  });
  it("says that a test is on its way, that it could not be sent, and that a build is running", () => {
    expect(bar({ sending: true, test: test("stopped", ["failed"]) })).toBe("running: Sending a test.");
    expect(bar({ error: "The server did not answer.", test: test("passed", ["passed"]) })).toBe("error: The server did not answer.");
    expect(bar({ building: "Step 2 of 5: Create", test: test("running", ["running"]) })).toBe("building: Step 2 of 5: Create");
  });
  it("names one problem, and counts several in an order that a repeated failure does not change", () => {
    const fails = (id: string, s: number) => ({ parts: [{ nodeId: id, problem: problem(id, s) }] }), order = (state: LiveState) => barOf({ state }).problems.map((p) => p.nodeId).join();
    const one = read(frame(1, fails("b", 3))), two = readFrame(one, frame(2, fails("a", 9)));
    expect(bar({ state: one })).toBe("problem: b failed: KeyError: 'lat'");
    expect(bar({ state: two })).toBe("problem: 2 services have a problem");
    const again = [frame(3, fails("b", 10)), frame(4, fails("a", 11)), frame(5, fails("b", 12))].reduce(readFrame, two);
    expect([order(two), order(again), barOf({ state: again }).problems[0].at]).toEqual(["b,a", "b,a", at(12)]);
    expect(order(readFrame(again, frame(6, { reset: true, parts: [...fails("a", 11).parts, ...fails("b", 12).parts] })))).toBe("b,a"); // the page asked anew
    expect(order(readFrame(again, frame(6, { reset: true, parts: fails("a", 11).parts })))).toBe("a");
    expect(order(readFrame(readFrame(again, frame(6, { parts: [{ nodeId: "b" }] })), frame(7, fails("b", 14))))).toBe("a,b"); // it worked in between
  });
  it("says that the environment does not answer, and not that all is quiet", () => {
    const gone = read(frame(3, { arrows: [{ from: "a", to: "b", calls: 1 }] }), { ...frame(0), reset: true, ready: false });
    expect(bar({ state: gone })).toBe("away: The local environment does not answer. Its traffic shows here again when it does.");
    expect(bar({ state: gone, offer: offer({ kind: "none", why_not: "Nothing here can take it." }) })).toMatch(/^away/);
    expect(bar({ state: gone, building: "Step 2 of 5: Create" })).toMatch(/^building/);
    expect(bar({ state: gone, error: "The test could not be sent." })).toMatch(/^error/);
    expect(bar({ state: readFrame(gone, frame(1, { reset: true })) })).toMatch(/^idle/);
    expect(bar({ state: NOTHING })).toMatch(/^idle/); // no frame has come yet
  });
  it("knows what is newer than an error of sending: how another test ended, and a problem that was not there", () => {
    const then = read(frame(1, { test: test("running", ["running"]), parts: [{ nodeId: "a", problem: problem("a", 3) }] }));
    const news = (over: Partial<TrafficFrame>, shown = true) => { const state = readFrame(then, frame(2, over)); return isNews(then, { state, test: shown ? state.test : undefined }); };
    expect(news({})).toBe(false);
    expect(news({ test: test("stopped", ["failed"]) })).toBe(true);
    expect(news({ test: test("stopped", ["failed"], { id: "t2" }) })).toBe(true);
    expect(news({ test: test("stopped", ["failed"], { id: "t2" }) }, false)).toBe(false); // it is for a path that nobody looks at
    expect(news({ parts: [{ nodeId: "b", problem: problem("b", 9) }] })).toBe(true);
    expect(news({ parts: [{ nodeId: "a", requests: 9, problem: problem("a", 9) }] })).toBe(false); // the same as before, once more
    expect(news({ parts: [{ nodeId: "a" }] })).toBe(false);
  });
  it("keeps how a test ended, and tells the problem of a service beside its path next to it", () => {
    for (const outcome of ["passed", "unclear"] as const) {
      const over = test(outcome, ["passed", "cant_test_locally"]), state = read(frame(4, { test: over }), frame(9, { parts: [{ nodeId: "other", problem: problem("other", 9) }] }));
      const now = barOf({ state, test: over });
      expect([now.is, now.says, now.steps, now.problems.map((p) => p.nodeId)]).toEqual([outcome, `The server says ${outcome}.`, over.steps, ["other"]]);
    }
  });
  it("lets a part of the tested path that fails after the end of the test take its place, before the others", () => {
    const over = test("passed", ["passed"]), beside = { nodeId: "other", problem: problem("other", 9) };
    const after = (s: number, ...frames: TrafficFrame[]) => { const now = barOf({ state: read(...frames, frame(9, { parts: [beside, { nodeId: "n1", problem: problem("n1", s) }] })), test: over }); return `${now.is}: ${now.problems.map((p) => p.nodeId)}`; };
    const running = frame(2, { test: test("running", ["running"]) }), end = frame(5, { test: over });
    expect(after(6, running, end)).toBe("problem: n1,other");
    expect(after(4, running, end)).toBe("passed: other,n1"); // it was so during the test, and the server says that it worked
    expect(after(4, running, end, frame(7, { reset: true, test: over }))).toBe("passed: other,n1");
    expect(after(4, frame(7, { reset: true, test: over }))).toBe("problem: n1,other"); // when it ended is not known: the page opened later
  });
});
