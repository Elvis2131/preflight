import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { Journey, SimulateResponse } from "./api";
import { CapacityNote, SimulationStatus } from "./SimulationStatus";

// The shape an older server sends: no traffic, no baseline and no status on journeys.
const result: SimulateResponse = {
  journeys: [], flow_detail: [], load: [], severed_paths: [], cascade: [],
  verdict: { state: "assessed", value: "unaffected" },
  capacity: { state: "not_assessable", reason: 'capacity_unknown: "app_node_rps" was not declared in workload.yaml — CLAUDE.md §9' },
};
const names = (id: string) => ({ db: "Private database", app: "Application" })[id] ?? id;
const render = (r = result) => renderToStaticMarkup(<SimulationStatus result={r} labelForNode={names} animationStep={null} />);
const capacityNote = (capacity: SimulateResponse["capacity"], noFault = false) => renderToStaticMarkup(<CapacityNote capacity={capacity} noFault={noFault} labelForNode={names} onSetCapacity={() => {}} />);
const visibleText = (markup: string) => markup.replace(/<details[\s\S]*?<\/details>/g, "");

// PC-161: baseline validity comes first; every word is the server's answer, never a client verdict.
const flow = { state: "assessed" as const, value: "all_declared_journeys_flow" };
const blocked = { state: "assessed" as const, value: "some_declared_journeys_blocked" };
describe("baseline validity (PC-161)", () => {
  const text = (r: SimulateResponse) => visibleText(render(r));
  it("says traffic flows before the fault and labels a journey the fault breaks", () => {
    const t = text({ ...result, baseline: { summary: flow, journeys: [
      { journey_id: "web", status: "flows_before_and_after" },
      { journey_id: "data", status: "broken_by_fault", after_fault_blocked_at: "db" },
    ] } });
    expect(t).toContain("Did traffic get through before the fault?");
    expect(t).toContain("Yes, on every traffic path.");
    expect(t).toContain("web: still gets through.");
    expect(t).toContain("data: broken by the fault, at Private database.");
  });
  it("names a journey that never worked and withholds the survival verdict", () => {
    const t = text({ ...result, verdict: { state: "not_assessable", reason: "journey was already blocked" },
      baseline: { summary: blocked, journeys: [{ journey_id: "api", status: "already_blocked", baseline_blocked_at: "app", baseline_reason: "no rule matched" }] } });
    expect(t).toContain("Some traffic paths did not get through even before the fault");
    expect(t).toContain("api: did not get through even before the fault. Blocked at Application: no rule matched");
    expect(t).toContain("No answer for this fault: some traffic did not get through even before it.");
    expect(t).not.toMatch(/still gets through|No data store loses/);
  });
  it("says plainly when nothing was checked, and when a journey could not be checked", () => {
    const none = text({ ...result, baseline: { summary: { state: "not_assessable", reason: "no journey is declared, so whether traffic flows through this design was not checked" }, journeys: [] } });
    expect(none).toContain("Traffic before the fault was not fully checked: no traffic path is declared");
    const unsure = text({ ...result, baseline: { summary: { state: "not_assessable", reason: "undecided" }, journeys: [{ journey_id: "settle", status: "not_assessable", baseline_reason: "no resolvable route table" }] } });
    expect(unsure).toContain("settle: could not be checked before the fault. no resolvable route table");
  });
  it("gives each unchecked journey's reason once, on that journey's own line", () => {
    const why = "Couldn't check app: the network traffic of app is not modelled";
    const unsure: SimulateResponse = { ...result,
      traffic: { state: "not_assessable", reason: `the declared journeys cannot be judged as a whole: whether web flowed before the fault could not be decided (${why})` },
      baseline: { summary: { state: "not_assessable", reason: `whether every declared journey flows without a fault is not known: web (${why})` }, journeys: [{ journey_id: "web", status: "not_assessable", baseline_reason: why }] } };
    const t = text(unsure);
    expect(t).toContain("Traffic before the fault was not fully checked. Each traffic path is listed below.");
    expect(t.split("not modelled")).toHaveLength(2);
    expect(t).not.toContain("Blocked at");
    expect(t).not.toContain('data-tone="ok"');
    expect(text(unsure)).toContain("Couldn&#x27;t check whether traffic still gets through.");
    expect(text(unsure)).toContain("The traffic paths that couldn&#x27;t be checked are listed below.");
  });
  it("keeps the server's traffic reason when no listed journey explains it", () => {
    const t = text({ ...result, traffic: { state: "not_assessable", reason: "the fault could not be applied" }, baseline: { summary: flow, journeys: [{ journey_id: "web", status: "flows_before_and_after" }] } });
    expect(t).toContain("The fault could not be applied.");
    expect(t).not.toMatch(/listed (above|below)/);
  });
  it("does not say a journey was unchecked before the fault when only the result after it is unknown", () => {
    const t = text({ ...result, baseline: { summary: flow, journeys: [{ journey_id: "web", status: "not_assessable", after_fault_reason: "Couldn't check app: the network traffic of app is not modelled" }] } });
    expect(t).toContain("web: got through before the fault. Whether it still does could not be checked: the check stopped at Application: the network traffic of Application is not modelled");
    expect(t).not.toMatch(/could not be checked before the fault|Blocked at/);
  });
  it("shows nothing extra against an older server that sends no baseline", () => {
    expect(text(result)).not.toContain("Did traffic get through before the fault?");
  });
});

// M1/M2: what happened to traffic is the headline; the structural answer is about connections only.
describe("the result of a fault", () => {
  const journey = (target: string, status?: Journey["status"], survives = status === "survives"): Journey => ({ entry_point: "lb", target, survives, ...(status ? { status } : {}) });
  const text = (r: SimulateResponse) => visibleText(render(r));
  const flowed: SimulateResponse = { ...result, baseline: { summary: flow, journeys: [{ journey_id: "web", status: "broken_by_fault", after_fault_blocked_at: "db" }] } };

  it("leads with the traffic answer even when no connection is lost", () => {
    const t = text({ ...flowed, traffic: { state: "assessed", value: "all_journeys_broken" } });
    expect(t).toContain("The fault breaks every traffic path.");
    expect(t).toContain("Connections only: No data store loses its connection.");
    expect(t.indexOf("The fault breaks every traffic path.")).toBeLessThan(t.indexOf("Connections only"));
    // What the fault does to each path stands under the fault, not under "before the fault".
    expect(t.indexOf("With the fault")).toBeLessThan(t.indexOf("web: broken by the fault"));
    expect(t).toContain("says nothing about ports, security groups, network ACLs or routes");
    expect(t).not.toContain("No structural impact detected");
  });
  it("shows an unchecked traffic result as unknown, with its reason, however good the structure looks", () => {
    const t = text({ ...result, traffic: { state: "not_assessable", reason: "no journey is declared" } });
    expect(t).toContain("Couldn&#x27;t check whether traffic still gets through.");
    expect(t).toContain("No traffic path is declared");
    expect(t).not.toContain('data-tone="ok"');
  });
  it("against an older server with no traffic answer, says so and never implies success", () => {
    const t = text({ ...result, journeys: [journey("db", undefined, true)] });
    expect(t).toContain("No answer: the server did not say whether traffic still gets through.");
    expect(t).toContain("No answer from the server: Private database");
    expect(t).not.toMatch(/Still connected|[Ee]very traffic path|: still gets through|data-tone="ok"/);
  });
  it("shows never connected and unchecked data stores as such, not as survivors or as lost", () => {
    const t = text({ ...flowed, severed_paths: ["app"], journeys: [journey("db", "never_connected"), journey("app", "lost"), journey("queue", "not_assessable"), journey("table", "survives")] });
    expect(t).toContain("No entry point leads to: Private database");
    expect(t).toContain("Couldn&#x27;t check: queue");
    expect(t).toContain("Still connected: table<");
    expect(t).toContain("Cut off: Application<");
  });
  it("still says which journeys the fault breaks when another one could not be checked or never worked", () => {
    const broken = { journey_id: "web", status: "broken_by_fault" as const, after_fault_blocked_at: "db" };
    const unsure = text({ ...result, traffic: { state: "not_assessable", reason: "whether data flowed before the fault could not be decided. The fault does stop web" },
      baseline: { summary: { state: "not_assessable", reason: "undecided" }, journeys: [broken, { journey_id: "data", status: "not_assessable", baseline_reason: "no route table" }] } });
    expect(unsure).toContain("Couldn&#x27;t check whether traffic still gets through.");
    expect(unsure).toContain("The fault does break web. The traffic paths that couldn&#x27;t be checked are listed below.");
    const already = text({ ...result, traffic: { state: "not_assessable", reason: "api was already blocked before the fault" },
      baseline: { summary: blocked, journeys: [broken, { journey_id: "api", status: "already_blocked", baseline_blocked_at: "app", baseline_reason: "no rule matched" }] } });
    expect(already).toContain("No answer for this fault: some traffic did not get through even before it.");
    expect(already).toContain("The fault does break web.");
  });
  it("does not say that nothing is cut off when that is not known", () => {
    const na = { state: "not_assessable" as const, reason: "nothing says what is connected" };
    // Terraform: the stores are listed but could not be checked. A fault that could not be applied: nothing is listed.
    const terraform = text({ ...flowed, verdict: na, cascade: ["app"], journeys: [journey("db", "not_assessable")] });
    expect(terraform).toContain("Cut off: Not known");
    expect(terraform).toContain("Affected: Application<");
    const refused = text({ ...result, verdict: na, traffic: na, baseline: { summary: na, journeys: [] } });
    expect(refused).toContain("Cut off: Not known");
    expect(refused).toContain("Affected: Not known");
    // One store known to be cut off, another unknown: name the first and leave the second to its own line.
    expect(text({ ...flowed, verdict: na, severed_paths: ["db"], journeys: [journey("db", "lost"), journey("queue", "not_assessable")] })).toContain("Cut off: Private database<");
  });
  it("keeps 'None' when the server did check every destination, even if it withholds the verdict", () => {
    expect(text({ ...flowed, journeys: [journey("db", "survives")] })).toContain("Cut off: None");
    const withheld = text({ ...result, verdict: { state: "not_assessable", reason: "already blocked" }, journeys: [journey("db", "survives")],
      baseline: { summary: blocked, journeys: [{ journey_id: "api", status: "already_blocked" }] } });
    expect(withheld).toContain("Cut off: None");
  });
  it("says the structure could not be checked, with the reason, when the design declares no traffic connections", () => {
    const t = text({ ...result, verdict: { state: "not_assessable", reason: "this design declares no traffic connections" } });
    expect(t).toContain("Connections only: Couldn&#x27;t check. This design declares no traffic connections");
  });
  it("does not repeat one reason for every part of the answer", () => {
    const na = { state: "not_assessable" as const, reason: "that service is not in this design" };
    const t = text({ ...result, verdict: na, traffic: na, baseline: { summary: na, journeys: [] } });
    expect(t.split("that service is not in this design")).toHaveLength(2);
  });
});

describe("simulation result presentation", () => {
  it("retains unknown states rather than presenting a successful verdict", () => {
    expect(visibleText(render({ ...result, verdict: { state: "not_assessable", reason: "Unmapped service" } }))).toContain("Connections only: Couldn&#x27;t check. Unmapped service");
    const note = capacityNote({ state: "not_assessable", reason: "Unsupported assessment" });
    expect(note).toContain("Capacity couldn&#x27;t be checked");
    expect(note).not.toContain("Set capacity");
  });
  it("explains missing capacity without exposing internal text", () => {
    for (const noFault of [true, false]) {
      expect(capacityNote(result.capacity, noFault)).toContain("Application capacity is not set");
      expect(capacityNote(result.capacity, noFault)).not.toMatch(/CLAUDE\.md|workload\.yaml|capacity_unknown|severed_paths/);
    }
    expect(visibleText(render())).not.toMatch(/CLAUDE\.md|workload\.yaml|capacity_unknown|severed_paths/);
    expect(render()).toContain("CLAUDE.md §9"); // Original evidence remains available.
  });
  it("says which component's capacity is missing when some are declared", () => {
    const note = capacityNote({ state: "not_assessable", reason: 'capacity_unknown: no capacity is declared for app' });
    expect(note).toContain("Application capacity is not known: no capacity is declared for Application.");
    expect(note).toContain("Set capacity");
  });
  it("labels affected resources by name and preserves explicit zero capacity", () => {
    const markup = visibleText(render({ ...result, verdict: { state: "assessed", value: "degraded" }, severed_paths: ["db"], cascade: ["app", "db"] }));
    expect(markup).toContain("Connections only: Some data stores lose their connection.");
    expect(markup).toContain("With the fault");
    expect(markup).toContain("Cut off: Private database");
    expect(markup).toContain("Affected: Application, Private database");
    const zero = capacityNote({ state: "assessed", value: 0 });
    expect(zero).toContain("Surviving application capacity: 0 requests/second");
    expect(zero).not.toContain("Application capacity is not set");
  });
});
