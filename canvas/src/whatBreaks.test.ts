import { describe, expect, it } from "vitest";
import type { ConnectionUnderFault, SimulateResponse } from "./api";
import { faultAnswer } from "./whatBreaks";

const NAMES: Record<string, string> = { lb: "Load balancer", app: "App cluster", db: "Orders database", cache: "Sessions", tgw: "Hub", vpn: "Office line" };
const names = (id: string) => NAMES[id] ?? id;
const c = (from: string, to: string, status: ConnectionUnderFault["status"] = "flows_before_and_after", reason?: string): ConnectionUnderFault => ({ edge_id: `${from}-${to}`, from, to, status, reason, provenance: { kind: "derived", source: "core/fault_connections" } });
const lost = (id: string) => `Blocked at ${id}: it is lost in this fault`;
const sim = (value: string | null, connections: ConnectionUnderFault[] | undefined, more: Partial<SimulateResponse> = {}): SimulateResponse => ({
  journeys: [], flow_detail: [], load: [], severed_paths: [], cascade: [], connections,
  verdict: value ? { state: "assessed", value } : { state: "not_assessable", reason: "it depends on tgw" },
  capacity: { state: "assessed", value: 500 }, ...more,
});
const answer = (r: SimulateResponse, faults = [{ type: "node_loss", target: "db" }]) => faultAnswer(r, faults, names, (id) => ({ web: "Open the shop" })[id] ?? id);

describe("what a failure does, in one sentence and what still works", () => {
  it("says so when nothing stops", () => {
    const a = answer(sim("unaffected", [c("lb", "app"), c("app", "db"), c("app", "cache")]));
    expect(a.head).toEqual({ text: "Everything still works", tone: "ok" });
    expect(a.line).toBe("All 3 connections still work.");
    expect(a.stops).toEqual([]);
  });

  // What is left may be too small. That nobody stated how much it can carry is not a pass.
  it("adds that the load is not known, when it is not", () => {
    const a = answer(sim("unaffected", [c("lb", "app")], { capacity: { state: "not_assessable", reason: "x" } }));
    expect(a.head.tone).toBe("ok");
    expect(a.line).toBe("Load balancer → App cluster still works. Whether what is left can carry the load is not known.");
  });

  it("says what stops, each reason once, and what still works", () => {
    const a = answer(sim("degraded", [c("lb", "app"), c("app", "db", "broken_by_fault", lost("db")), c("cache", "db", "broken_by_fault", lost("db"))], { severed_paths: ["db"] }));
    expect(a.head).toEqual({ text: "Part of the design stops", tone: "warn" });
    expect(a.line).toBe("Load balancer → App cluster still works.");
    expect(a.stops).toEqual([{ why: "Orders database is lost in this failure.", arrows: ["App cluster → Orders database", "Sessions → Orders database"], about: ["db"] }]);
    expect(a.keeps).toEqual(["Load balancer → App cluster"]);
  });

  // Two arrows inside still work, and all the same nobody outside gets an answer.
  it("starts from the server's answer for the whole design, not from a count of arrows", () => {
    const a = answer(sim("total_outage", [c("lb", "app", "broken_by_fault", lost("lb")), c("app", "db"), c("app", "cache")], { severed_paths: ["db", "cache"] }), [{ type: "node_loss", target: "lb" }]);
    expect(a.head).toEqual({ text: "The design stops working", tone: "bad" });
    expect(a.line).toBe("Nothing from outside reaches Orders database or Sessions any more. Only App cluster → Orders database and App cluster → Sessions still work.");
  });

  it("does not say of the service that was stopped that nothing reaches it", () => {
    expect(answer(sim("total_outage", [c("lb", "app"), c("app", "db", "broken_by_fault", lost("db"))], { severed_paths: ["db"] })).line).toBe("Only Load balancer → App cluster still works.");
  });

  it("says when nothing is left", () => {
    const a = answer(sim("total_outage", [c("lb", "app", "broken_by_fault", lost("app")), c("app", "db", "broken_by_fault", lost("app"))], { severed_paths: ["db"] }), [{ type: "region_loss", target: "eu-west-1" }]);
    expect(a.head).toEqual({ text: "Everything stops", tone: "bad" });
    expect(a.line).toBe("No connection is left.");
  });

  it("a described traffic path that stops counts, also when every arrow goes on", () => {
    const baseline = { summary: { state: "assessed" as const, value: "all_declared_journeys_flow" }, journeys: [{ journey_id: "web", status: "broken_by_fault" as const, after_fault_blocked_at: "app", after_fault_reason: "Blocked at app: port 443 is closed" }] };
    const a = answer(sim("unaffected", [c("lb", "app")], { baseline, traffic: { state: "assessed", value: "all_journeys_broken" } }));
    expect(a.head).toEqual({ text: "Part of the design stops", tone: "warn" });
    expect(a.stops).toEqual([{ why: "App cluster: port 443 is closed.", arrows: ["Open the shop"], about: ["app"] }]);
  });

  it("a path that needs its fallback still works, and is not a plain pass", () => {
    const baseline = { summary: { state: "assessed" as const, value: "all_declared_journeys_flow" }, journeys: [{ journey_id: "web", status: "degraded_by_fault" as const, degraded_via: "app" }] };
    const a = answer(sim("unaffected", [c("lb", "app")], { baseline, traffic: { state: "assessed", value: "some_journeys_broken" } }));
    expect(a.head).toEqual({ text: "It still works, on a fallback path", tone: "warn" });
    expect(a.line).toBe("Load balancer → App cluster still works. Open the shop gets through on its fallback path.");
  });
});

describe("what could not be checked is never a pass", () => {
  it("nothing stops, as far as anybody can tell", () => {
    const a = answer(sim("unaffected", [c("lb", "app"), c("tgw", "vpn", "not_assessable", "Couldn't check vpn: the network traffic of vpn is not modelled")]));
    expect(a.head).toEqual({ text: "Nothing stops, as far as Preflight can check", tone: "unknown" });
    expect(a.unknown).toEqual([{ why: "The network traffic of Office line is not modelled.", arrows: ["Hub → Office line"], about: ["vpn"] }]);
  });

  it("a described path that could not be checked is no pass either", () => {
    const baseline = { summary: { state: "not_assessable" as const, reason: "x" }, journeys: [{ journey_id: "web", status: "not_assessable" as const, baseline_reason: "it depends on tgw" }] };
    const a = answer(sim("unaffected", [c("lb", "app")], { baseline }));
    expect(a.head).toEqual({ text: "Nothing stops, as far as Preflight can check", tone: "unknown" });
    expect(a.unknown).toEqual([{ why: "It depends on Hub.", arrows: ["Open the shop"], about: ["tgw"] }]);
  });

  // The arrows could not be judged, and it is certain all the same that the data is out of reach.
  it("says what is cut off also when no arrow could be checked", () => {
    const a = answer(sim("total_outage", [c("lb", "app", "not_assessable", "it depends on tgw")], { severed_paths: ["db"] }), [{ type: "node_loss", target: "lb" }]);
    expect(a.head).toEqual({ text: "The design stops working", tone: "bad" });
    expect(a.line).toBe("Nothing from outside reaches Orders database any more.");
  });

  it("does not answer when it could check nothing", () => {
    const a = answer(sim("unaffected", [c("tgw", "vpn", "not_assessable", "it depends on tgw")]));
    expect(a.head).toEqual({ text: "Preflight can't say what this failure does yet", tone: "unknown" });
    expect(a.line).toBe("");
    expect(a.unknown[0].why).toBe("It depends on Hub.");
  });

  it("gives the server's reason when the failure itself could not be tried", () => {
    const a = answer(sim(null, []));
    expect(a.head.tone).toBe("unknown");
    expect(a.unknown).toEqual([{ why: "It depends on Hub.", arrows: [], about: ["tgw"] }]);
  });

  it("keeps what did not work before apart from what the failure stops", () => {
    const a = answer(sim("unaffected", [c("lb", "app"), c("app", "db", "already_blocked", "Blocked at db: x")]));
    expect(a.head).toEqual({ text: "What worked before still works", tone: "unknown" });
    expect(a.before).toEqual(["App cluster → Orders database"]);
    expect(answer(sim("unaffected", [c("app", "db", "already_blocked", "Blocked at db: x")])).head).toEqual({ text: "Nothing worked before this failure either", tone: "warn" });
  });

  it("a design without an arrow has nothing that can stop", () => {
    expect(answer(sim(null, [], { verdict: { state: "not_assessable", reason: "no traffic connection is declared" } })).head.tone).toBe("unknown");
  });

  it("an older server that says nothing about connections is not taken for a pass", () => {
    const a = answer(sim("unaffected", undefined, { traffic: { state: "assessed", value: "all_journeys_flow" } }));
    expect(a.head.tone).not.toBe("ok");
  });
});
