import { expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LiveJourneysSection } from "./LiveJourneysSection";
import type { LiveJourney } from "./api";
import type { TestOffer } from "./liveTraffic";
import type { TestTraffic } from "./useTestTraffic";

const nothing = () => undefined;
const names: Record<string, string> = { "load_balancer-23": "Front door", "compute-25": "Server A" };
const journeys = [{ journeyId: "j", name: "Checkout", mismatches: 0, requestSent: true, timingLabel: "measured here", evidenceTier: "functional", outcome: "stopped", says: "Server A failed: KeyError: 'lat'",
  culprit: { nodeId: "compute-25", kind: "error", says: "Server A failed: KeyError: 'lat'", log: ["Traceback", "KeyError: 'lat'"], at: "" },
  hops: [{ from: "load_balancer-23", to: "compute-25", verdict: "agree", live: { status: "passed", reason: "It answered." }, static: {} }] }] as unknown as LiveJourney[];
const offer = (id: string, over: Partial<TestOffer> = {}): TestOffer => ({ id, name: id, path: [], kind: "request", from: "sample", send: { method: "GET", path: `/${id}`, port: 0 }, ...over });
const traffic = (over: Partial<TestTraffic> = {}): TestTraffic => ({ offers: [offer("j")], loaded: true, drafts: {}, chosen: null, busy: false, before: undefined, error: null, report: { designKey: "", journeys }, choose: nothing, send: async () => undefined, edit: nothing, look: nothing, drop: nothing, ...over });
const section = (ready: boolean, over: Partial<TestTraffic> = {}, paths = ["j"]) => renderToStaticMarkup(<LiveJourneysSection journeys={paths.map((id) => ({ id, name: id }))} ready={ready} nameOf={(id) => names[id] ?? id} traffic={traffic(over)} onJumpToNode={nothing} />);

it("names the services of a step by their labels", () => {
  expect(section(true)).toContain("Front door → Server A");
  expect(section(true)).toContain('aria-label="Show Server A on the drawing"');
});
it("asks to wait only while a build is running", () => {
  expect(section(true)).not.toContain("Wait until the build is done.");
  expect(section(false)).toContain("Wait until the build is done.");
});
it("says the server's sentence and the cause above the steps", () => {
  const page = section(true);
  expect(page.indexOf("Server A failed")).toBeLessThan(page.indexOf("<table"));
  expect(page).toContain('aria-label="Show Server A, the cause"');
});
it("has the path of the bar picked, or the first that can be tested, and why another cannot be", () => {
  const offers = [offer("a", { kind: "none", why_not: "Nothing on this path runs here." }), offer("b")];
  const picked = (page: string) => [...page.matchAll(/data-testid="live-journey-pick-(\w+)"( checked)?/g)].filter((m) => m[2]).map((m) => m[1]);
  expect(picked(section(true, { offers }, ["a", "b"]))).toEqual(["b"]);
  expect(picked(section(true, { offers, chosen: "a" }, ["a", "b"]))).toEqual([]);
});
