// What is known of the traffic of the local environment, put together from the frames of the feed, and what the drawing and the
// bar show of it. Pure functions. Which arrow fails, which part is the cause and every sentence about it come from the server.
import type { TestOffer, TrafficArrow, TrafficFrame, TrafficPart, TrafficProblem, TrafficStep, TrafficTest } from "./liveTraffic";
import type { LiveJourney } from "./api";
import { trafficHopKey } from "./trafficPlayback";

export interface LiveState {
  seq: number;
  ready?: boolean; // an environment answers. Not known before the first frame
  arrows: ReadonlyMap<string, TrafficArrow>; // by trafficHopKey
  parts: ReadonlyMap<string, TrafficPart>;
  failing: readonly string[]; // the parts with a problem, the one that has it longest first. One that fails again keeps its place
  unseen: ReadonlyMap<string, string>; // the parts whose calls cannot be seen here, with the reason
  test?: TrafficTest;
  testOver?: string; // when the test ended. Not known when it had ended before this page looked
}
export const NOTHING: LiveState = { seq: 0, arrows: new Map(), parts: new Map(), failing: [], unseen: new Map() };

const merged = <T>(was: ReadonlyMap<string, T>, news: T[] | undefined, keyOf: (t: T) => string) =>
  news?.length ? new Map([...was, ...news.map((t) => [keyOf(t), t] as const)]) : was;

// A frame with reset stands alone. Any other one has the new state of the arrows and parts that changed.
export function readFrame(was: LiveState, frame: TrafficFrame): LiveState {
  if (!frame.reset && frame.seq <= was.seq) return was;
  const from = frame.reset ? NOTHING : was;
  const parts = merged(from.parts, frame.parts, (p) => p.nodeId), failing = [...parts.values()].filter((p) => p.problem).map((p) => p.nodeId);
  return {
    seq: frame.seq, ready: frame.ready, parts,
    arrows: merged(from.arrows, frame.arrows, (a) => trafficHopKey(a.from, a.to)),
    failing: [...was.failing.filter((id) => failing.includes(id)), ...failing.filter((id) => !was.failing.includes(id))],
    unseen: frame.unseen ? new Map(frame.unseen.map((u) => [u.nodeId, u.reason])) : from.unseen,
    test: frame.test ?? from.test,
    testOver: frame.test ? overAt(was, frame.test, frame) : from.testOver,
  };
}
const overAt = (was: LiveState, test: TrafficTest, frame: TrafficFrame) =>
  !ended(test) ? undefined : was.test?.id === test.id && was.testOver || (frame.reset ? undefined : frame.at);

// The answer to a test in the shape of the feed, for when the feed did not carry it.
export const testOfAnswer = (j: LiveJourney): TrafficTest | undefined => j.outcome && {
  id: `answer:${j.journeyId}:${j.startedAt}`, journeyId: j.journeyId, startedAt: j.startedAt, outcome: j.outcome, says: j.says ?? "", culprit: j.culprit,
  steps: j.hops.map(({ from, to, live }) => ({ from, to, state: live.notReached ? "not_reached" : live.status, reason: live.reason, ms: live.measuredMs })),
};

// ---- a test as the drawing plays it -------------------------------------------------------------------------------
// Several steps can pass in one frame. The drawing shows them one after the other, so it can be a moment behind the server.
// played is how many steps it has shown.

const ended = (test: TrafficTest) => test.outcome !== "running";
const isOn = (test: TrafficTest, id: string) => test.steps.some((s) => s.from === id || s.to === id);
export const settled = (test: TrafficTest, step: TrafficStep) => ended(test) || step.state !== "waiting" && step.state !== "running";
export const settledSteps = (test: TrafficTest) => { const open = test.steps.findIndex((s) => !settled(test, s)); return open < 0 ? test.steps.length : open; };

// The test as far as it was shown, with what the server says about the step that is shown. said is what it said last while the test was running.
export function shownTest(test: TrafficTest, played: number, said: string): TrafficTest {
  if (played >= test.steps.length) return test;
  const steps = test.steps.map((s, i): TrafficStep => i < played ? s : { ...s, state: i === played && s.state !== "waiting" ? "running" : "waiting", reason: undefined });
  const at = steps[played], says = at.state === "running" && at.says || said;
  return ended(test) ? { ...test, outcome: "running", says, culprit: undefined, steps } : { ...test, says, steps };
}

// ---- what an arrow and a part look like ---------------------------------------------------------------------------

export type ArrowIs = "flowed" | "passed" | "failing" | "unseen" | "not_reached" | "running" | "aside";
export interface ArrowLook { is: ArrowIs; why?: string }
export interface PartLook { problem?: TrafficProblem; elsewhere?: string[]; unseen?: string; aside?: boolean }

const STEP_LOOK: Record<TrafficStep["state"], ArrowIs | undefined> = { waiting: undefined, running: "running", passed: "passed", failed: "failing", cant_test_locally: "unseen", not_reached: "not_reached" };

// The arrows that look different from how they are drawn. test is the test as far as it was shown. keys are the arrows of the drawing.
export function arrowLooks(state: LiveState, test: TrafficTest | undefined, keys: Iterable<string>): Map<string, ArrowLook> {
  const steps = new Map(test?.steps.map((s) => [trafficHopKey(s.from, s.to), s]));
  const looks = new Map<string, ArrowLook>();
  for (const key of keys) {
    const step = steps.get(key), arrow = state.arrows.get(key), running = !!test && !ended(test);
    const own: ArrowLook | undefined = arrow?.failing ? { is: "failing", why: arrow.last } : arrow?.calls ? { is: "flowed", why: arrow.last } : undefined;
    const is = step && STEP_LOOK[step.state];
    // After the test, a call that fails is newer than what the test found.
    if (step && !(own?.is === "failing" && !running)) { if (is) looks.set(key, { is, why: step.reason }); }
    else if (running) looks.set(key, { is: "aside" });
    else if (own) looks.set(key, own);
  }
  return looks;
}

export function partLook(state: LiveState, test: TrafficTest | undefined, id: string): PartLook {
  const part = state.parts.get(id), running = !!test && !ended(test);
  const onPath = !!test && isOn(test, id);
  return {
    problem: running && onPath ? undefined : test?.culprit?.nodeId === id ? test.culprit : part?.problem,
    elsewhere: part?.elsewhere?.length ? part.elsewhere : undefined,
    unseen: state.unseen.get(id),
    aside: running && !onPath || undefined,
  };
}

// A problem in a few words, for the card on the drawing.
export const problemWords = (p: TrafficProblem) => `Failed: ${p.detail || p.says}`;

// ---- the bar -------------------------------------------------------------------------------------------------------

export type BarIs = "building" | "error" | "idle" | "none" | "running" | "passed" | "stopped" | "unclear" | "live" | "problem" | "away";
// problems: what is wrong, or beside how a test ended what else is wrong.
export interface Bar { is: BarIs; says: string; steps?: TrafficStep[]; problems: TrafficProblem[] }

// isNews reports whether something is known by now that counts more than that a test could not be sent: how another one ended, or
// a problem that was not there then. A service that goes on failing as before is no news.
export function isNews(then: LiveState, { state, test }: { state: LiveState; test?: TrafficTest }): boolean {
  return !!test && (state.test?.id !== then.test?.id || state.test?.outcome !== then.test?.outcome)
    || [...state.parts.values()].some((p) => p.problem && p.problem.says !== then.parts.get(p.nodeId)?.problem?.says);
}

// building: what the timeline says while there is a build. error: a test could not be sent. offer: the path that is chosen.
export function barOf({ state, test, sending, building, error, offer }: { state: LiveState; test?: TrafficTest; sending?: boolean; building?: string; error?: string | null; offer?: TestOffer }): Bar {
  if (building) return { is: "building", says: building, problems: [] };
  if (test?.outcome === "running") return { is: "running", says: test.says || "Sending a test.", steps: test.steps, problems: [] };
  if (sending) return { is: "running", says: "Sending a test.", problems: [] };
  if (error) return { is: "error", says: error, problems: [] };
  if (test?.outcome === "stopped") return { is: "stopped", says: test.says, steps: test.steps, problems: test.culprit ? [test.culprit] : [] };
  let problems = state.failing.map((id) => state.parts.get(id)!.problem!);
  if (test) {
    // How the test ended stays, until a part of its path fails after that. What is wrong elsewhere is told beside it.
    const over = Date.parse(state.testOver ?? test.startedAt), since = problems.filter((p) => isOn(test, p.nodeId) && Date.parse(p.at) > over);
    if (since.length === 0) return { is: test.outcome, says: test.says, steps: test.steps, problems };
    problems = [...since, ...problems.filter((p) => !since.includes(p))];
  }
  if (problems.length > 0) return { is: "problem", says: problems.length > 1 ? `${problems.length} services have a problem` : problems[0].says, problems };
  if (state.ready === false) return { is: "away", says: "The local environment does not answer. Its traffic shows here again when it does.", problems: [] };
  const calls = [...state.arrows.values()].reduce((sum, a) => sum + a.calls, 0);
  if (calls > 0) return { is: "live", says: `Live: ${calls.toLocaleString("en")} ${calls === 1 ? "call" : "calls"}`, problems: [] };
  if (offer?.kind === "none") return { is: "none", says: offer.why_not || "This path cannot be tested on this computer.", problems: [] };
  return { is: "idle", says: "Running on this computer. Send a test to see it move.", problems: [] };
}
