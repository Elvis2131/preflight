import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LiveBar } from "./LiveBar";
import { LivePartNote } from "./LivePartNote";
import { LiveTraffic } from "./liveStore";
import type { TestOffer, TrafficFrame, TrafficTest } from "./liveTraffic";
import { SendFields } from "./SendFields";
import { LiveTrafficContext } from "./useLiveTraffic";
import type { TestTraffic } from "./useTestTraffic";

const nothing = () => undefined;
const offer = (id: string, over: Partial<TestOffer> = {}): TestOffer => ({ id, name: `Path ${id}`, path: [], kind: "message", node_id: "gw", node_name: "Vehicle gateway (IoT Core)", from: "sample", send: { method: "", path: "", port: 0, messages: ['{"lat": 1}'] }, ...over });
const culprit = { nodeId: "fn", kind: "error" as const, says: "Position writer failed: KeyError: 'lat'", detail: "KeyError: 'lat'", log: ["Traceback", "KeyError: 'lat'"], at: "2026-01-01T00:00:02Z" };
const test = (outcome: TrafficTest["outcome"], over: Partial<TrafficTest> = {}): TrafficTest => ({ id: "t", journeyId: "a", startedAt: "2026-01-01T00:00:01Z", outcome, says: `Server: ${outcome}.`, steps: [{ from: "gw", to: "fn", state: outcome === "stopped" ? "failed" : outcome === "running" ? "running" : "passed" }], ...over });
const bar = (frame: Partial<TrafficFrame>, over: Partial<TestTraffic> = {}, more: { folded?: boolean; building?: string } = {}) => {
  const live = new LiveTraffic();
  live.receive({ seq: 1, at: "", ready: true, reset: true, ...frame });
  const traffic: TestTraffic = { offers: [offer("a"), offer("b")], loaded: true, drafts: {}, chosen: null, busy: false, before: undefined, error: null, report: null, choose: nothing, send: async () => undefined, edit: nothing, look: nothing, drop: nothing, ...over };
  return renderToStaticMarkup(<LiveBar live={live} traffic={traffic} folded={false} onFold={nothing} nameOf={(id) => ({ fn: "Position writer", gw: "Vehicle gateway" })[id] ?? id} onShow={nothing} onStart={nothing} onDescribe={nothing} {...more} />);
};
const buttons = (page: string) => [...page.matchAll(/<button([^>]*)>(.*?)<\/button>/g)].map((m) => `${m[2].replace(/<.*?>/g, "")}${m[1].includes("disabled") ? " (off)" : ""}`).filter(Boolean);

describe("the bar on the drawing", () => {
  it("has the paths, one main button and the message before anything happened", () => {
    expect(buttons(bar({}))).toEqual(["Send test traffic", "Edit message"]);
    expect(bar({})).toContain('data-testid="live-path"');
    expect(bar({}, { offers: [offer("a")] })).not.toContain('data-testid="live-path"');
  });
  it("is busy while a test runs", () => {
    expect(buttons(bar({ test: test("running") }))).toEqual(["Sending… (off)"]);
    expect(bar({ test: test("running") })).toContain('data-state="running"');
  });
  it("offers to send again when it worked or stayed unclear", () => {
    for (const outcome of ["passed", "unclear"] as const) {
      const page = bar({ test: test(outcome) });
      expect(buttons(page)).toEqual(["Send again", "Edit message"]);
      expect(page).toContain(`Server: ${outcome}.`);
    }
  });
  it("leads to the cause and its log when it stopped", () => {
    expect(buttons(bar({ test: test("stopped", { culprit }) }))).toEqual(["Show", "Its log", "Send again", "Edit message"]);
    expect(buttons(bar({ test: test("stopped", { culprit: { ...culprit, log: [] } }) }))).toEqual(["Show", "Send again", "Edit message"]);
    expect(buttons(bar({ test: test("stopped") }))).toEqual(["Send again", "Edit message"]);
  });
  it("goes through several problems", () => {
    const page = bar({ parts: [{ nodeId: "fn", problem: culprit }, { nodeId: "gw", problem: { ...culprit, nodeId: "gw", says: "Vehicle gateway stopped.", at: "2026-01-01T00:00:09Z" } }] });
    expect(page).toContain("2 services have a problem");
    expect(page).toContain("1 of 2");
    expect(page).toContain('aria-label="Next problem"');
    expect(page).toContain("Position writer failed");
  });
  it("tells the problem of a service beside the tested path in a second line, with its own quiet buttons", () => {
    const elsewhere = { ...culprit, nodeId: "alerts", says: "Alert handler failed: TimeoutError", at: "2026-01-01T00:00:09Z" };
    const page = bar({ test: test("passed"), parts: [{ nodeId: "alerts", problem: elsewhere }] });
    expect(page).toMatch(/data-testid="live-says"[^>]*>Server: passed\.</);
    expect(page).toContain('data-testid="live-steps"');
    expect(page).toMatch(/class="live-beside".*Alert handler failed: TimeoutError/);
    expect(buttons(page)).toEqual(["Show", "Its log", "Send again", "Edit message"]);
    expect(page).not.toContain("primary-action");
  });
  it("says why a path cannot be tested, and does not send it", () => {
    const page = bar({}, { offers: [offer("a", { kind: "none", why_not: "Nothing on it runs here." })] });
    expect(page).toContain("Nothing on it runs here.");
    expect(buttons(page)).toEqual(["Send test traffic (off)"]);
  });
  it("says what has to be done before a path can work, until it worked", () => {
    const offers = [offer("a", { note: "Test the path before it first." })];
    expect(bar({}, { offers })).toContain("Test the path before it first.");
    expect(bar({ test: test("stopped", { culprit }) }, { offers })).toContain("Test the path before it first.");
    expect(bar({ test: test("passed") }, { offers })).not.toContain("Test the path before it first.");
  });
  it("asks for a path when none is described, and tries again when the server did not answer", () => {
    expect(buttons(bar({}, { offers: [] }))).toEqual(["Add a traffic path"]);
    expect(buttons(bar({}, { offers: [], loaded: false, error: "The server did not answer." }))).toEqual(["Try again"]);
  });
  it("does not invite to send a test while the environment does not answer", () => {
    const page = bar({ ready: false });
    expect(page).toContain("The local environment does not answer.");
    expect(buttons(page)).toEqual(["Send test traffic (off)", "Edit message"]);
  });
  it("tells a screen reader how a test stands, and not every new count of calls", () => {
    const said = (page: string) => /<p role="status"([^>]*)data-testid="live-says"/.exec(page)?.[1].trim();
    expect(said(bar({ arrows: [{ from: "gw", to: "fn", calls: 124 }] }))).toBe('aria-live="off"');
    expect(said(bar({ test: test("passed") }))).toBe("");
  });
  it("waits while something is built, and folds to a pill that still says it", () => {
    expect(buttons(bar({}, {}, { building: "Step 2 of 5: Create" }))).toEqual([]);
    const pill = bar({ test: test("stopped", { culprit }) }, {}, { folded: true });
    expect(buttons(pill)).toEqual(["Live traffic"]);
    expect(pill).toContain("Show live traffic. Server: stopped.");
  });
});

describe("the message of a test", () => {
  const fields = (o: TestOffer, over = {}, edited = false) => renderToStaticMarkup(<SendFields offer={o} send={{ ...o.send, ...over }} edited={edited} nameOf={(id) => id} onChange={nothing} />);
  it("says where it goes in and has a field for each message", () => {
    const page = fields(offer("a", { topic_label: "MQTT topic" }), { messages: ["{}", "[]"], topic: "fleet/v1" });
    expect(page).toContain("Goes into Vehicle gateway (IoT Core).");
    expect(page).toContain("MQTT topic");
    expect(page.match(/data-testid="live-send-message"/g)).toHaveLength(2);
    expect(page).toContain('aria-label="Remove message 2"');
    expect(fields(offer("a"))).not.toContain("live-send-topic");
    expect(fields(offer("a"))).not.toContain("Remove");
  });
  it("offers what the sample code comes with when something else stands there", () => {
    const back = "Use the sample again", mine = { messages: ["{}"] };
    expect(fields(offer("a"))).not.toContain(back);
    expect(fields(offer("a"), mine, true)).toContain(back);
    expect(fields(offer("a", { from: "last", sample: offer("a").send }))).not.toContain(back);
    expect(fields(offer("a", { from: "last", sample: offer("a").send }), mine)).toContain(back);
    expect(fields(offer("a", { from: "last" }), mine)).not.toContain(back);
  });
  it("points out what is not JSON at the field", () => {
    expect(fields(offer("a"), { messages: ["{lat}"] })).toContain("This cannot be read as JSON");
    expect(fields(offer("a"))).not.toContain("This cannot be read as JSON");
  });
  it("says that a guess is one, until it was looked at and changed", () => {
    expect(fields(offer("a", { from: "default" }))).toContain("only a guess");
    expect(fields(offer("a", { from: "default" }), {}, true)).not.toContain("only a guess");
  });
  it("has the fields of a request, with an empty port to be found", () => {
    const page = fields(offer("a", { kind: "request", send: { method: "POST", path: "/orders", port: 0, body: "{}" } }));
    for (const id of ["live-request-method", "live-request-path", "live-request-port", "live-request-body"]) expect(page).toContain(`data-testid="${id}"`);
    expect(page).toContain('placeholder="Find it"');
  });
});

it("says in the settings of a part what was seen of it", () => {
  const live = new LiveTraffic();
  live.receive({ seq: 1, at: "", ready: true, reset: true, parts: [{ nodeId: "fn", problem: culprit, elsewhere: ["audit-log", "gw"] }], unseen: [{ nodeId: "gw", reason: "It has no code here." }] });
  const note = (id: string) => renderToStaticMarkup(<LiveTrafficContext value={live}><LivePartNote id={id} nameOf={(n) => n === "gw" ? "Vehicle gateway" : n} /></LiveTrafficContext>);
  expect(note("fn")).toContain("Position writer failed");
  expect(note("fn")).toContain("Also calls: audit-log, Vehicle gateway. There is no arrow for that on the drawing.");
  expect(note("fn")).toContain("Traceback");
  expect(note("gw")).toContain("It has no code here.");
  expect(note("other")).toBe("");
});
