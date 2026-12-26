import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ComponentLoad, JourneyFlowResult } from "./api";
import { JourneyPanel, type JourneyPanelProps } from "./JourneyPanel";

const journeys = [{ id: "web", name: "Web", path: ["internet", "fn", "db"], protocol: "tcp", port: 443, criticality: "tier1" }];
const names: Record<string, string> = { internet: "Internet clients", fn: "Orders function", db: "Database", "aws_db_instance.main": "Database", lb: "Load balancer" };
const flow = (over: Partial<JourneyFlowResult> = {}): JourneyFlowResult => ({ JourneyID: "web", Flows: true, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "", ...over });
const load = (over: Partial<ComponentLoad>): ComponentLoad => ({ NodeID: "db", NodeType: "managed_database", OfferedRPS: 800, CapacityKey: "managed_database_rps", Capacity: null, Utilization: null, NotAssessableReason: "", LoadDivisionNote: "", ...over });
const unset = 'no capacity is declared for aws_db_instance.main: declare one for this component, or "managed_database_rps" for every component of its kind';
const text = (over: Partial<JourneyPanelProps> = {}) => renderToStaticMarkup(<JourneyPanel journeys={journeys} flowDetail={[flow()]} load={[]} selectedJourneyID="web" onSelectJourney={() => {}} labelForNode={(id) => names[id] ?? id} {...over} />)
  .replace(/<option[\s\S]*?<\/option>/g, "").replace(/title="[^"]*"/g, "").replace(/<[^>]+>/g, "|").replace(/&#x27;/g, "'").replace(/&quot;/g, '"');

describe("component load (M12)", () => {
  it("lists a component whose capacity is unknown, with the load that reaches it", () => {
    const t = text({ load: [load({ NodeID: "lb", Capacity: 1000, Utilization: 0.8 }), load({ NodeID: "aws_db_instance.main", NotAssessableReason: unset })] });
    expect(t).toContain("Load balancer");
    expect(t).toContain("80%");
    expect(t).toContain("Database: 800 req/s arriving, capacity unknown.");
    expect(t).toContain('Reason: no capacity is declared for Database: declare one for this component, or "managed_database_rps" for every component of its kind');
    expect(t).not.toMatch(/not_assessable|aws_db_instance/);
  });
  it("keeps the server's order", () => {
    const t = text({ load: [load({ NodeID: "lb", Capacity: 1000, Utilization: 0.8 }), load({}), load({ NodeID: "fn" })] });
    expect(t.indexOf("Load balancer")).toBeLessThan(t.indexOf("Database"));
    expect(t.indexOf("Database")).toBeLessThan(t.indexOf("Orders function"));
  });
  it("names the component in the reason without touching a field that contains its id", () => {
    const reason = 'no capacity is declared for fn: declare one for this component, or "fn_rps" or "app-fn"';
    expect(text({ load: [load({ NodeID: "fn", NotAssessableReason: reason })] })).toContain('Reason: no capacity is declared for Orders function: declare one for this component, or "fn_rps" or "app-fn"');
  });
  it("gives no rate when none of the traffic is certain to arrive", () => {
    const reason = 'whether journey "web" still reaches this component under the fault could not be decided, so its load is unknown';
    const t = text({ load: [load({ OfferedRPS: 0, Capacity: 1000, NotAssessableReason: reason })] });
    expect(t).toContain("Database: load could not be checked.");
    expect(t).not.toContain("0 req/s");
  });

  it("does not call the capacity unknown when it is something else that could not be checked", () => {
    const reason = "at least 800.0 requests per second arrive, but whether all the traffic of web reaches this component could not be checked";
    expect(text({ load: [load({ Capacity: 1000, NotAssessableReason: reason })] })).toContain(`Database: at least 800 req/s arriving, load could not be checked. |Reason: ${reason}`);
  });
  it("never rounds a small load down to nothing, or an overload down to 100%", () => {
    const t = text({ load: [load({ NodeID: "lb", Capacity: 1000, Utilization: 1.004, OfferedRPS: 1004 }), load({ NodeID: "fn", Capacity: 1000, Utilization: 0.000001, OfferedRPS: 0.001 }), load({ OfferedRPS: 1000 / 3 })] });
    expect(t).toContain("100.4%");
    expect(t).toContain("less than 0.01 req/s");
    expect(t).toContain("less than 0.01%");
    expect(t).toContain("333.33 req/s arriving, capacity unknown");
    expect(text({ load: [load({ Capacity: 1000, Utilization: 0, OfferedRPS: 0 })] })).toContain("|0 req/s||0%|");
  });
  it("never says that nothing carries load just because the server listed none", () => {
    for (const listed of [[], null]) {
      const t = text({ load: listed });
      expect(t).not.toContain("No component currently carries");
      expect(t).toContain("No load could be worked out.");
    }
  });
  it("says to run a simulation when none has been run, and to test again when the design changed", () => {
    expect(text({ flowDetail: null, load: null })).toContain("Run a simulation (baseline or a fault) to see this journey's flow and the load on each component.");
    expect(text({ flowDetail: null, load: null, stale: true })).toContain("Design changed. Test again.");
    expect(text({ flowDetail: null, load: null })).not.toContain("No load could be worked out");
  });
  it("says for each journey why there is no load to show", () => {
    const [web] = journeys;
    const all = [{ ...web, name: "No rate" }, { ...web, id: "denied", name: "Denied", peak_rps: 10 }, { ...web, id: "unsure", name: "Unsure", peak_rps: 10 }, { ...web, id: "fine", name: "Fine", peak_rps: 0 }, { ...web, id: "gone", name: "Gone", peak_rps: 5 }];
    const t = text({ journeys: all, load: [], flowDetail: [flow(), flow({ JourneyID: "denied", Flows: false }), flow({ JourneyID: "unsure", Flows: false, NotAssessable: true }), flow({ JourneyID: "fine" })] });
    expect(t).toContain("No rate declares no peak rate, so how much traffic it sends is not known.");
    expect(t).toContain("Denied: its traffic does not get through.");
    expect(t).toContain("Unsure: whether its traffic gets through could not be checked.");
    for (const name of ["Fine", "Gone"]) expect(t).toContain(`${name}: the server returned no load for it.`);
  });
  it("explains that rates add up, and what 0 means, next to the figures", () => {
    const t = text({ load: [load({ NodeID: "lb", Capacity: 1000, Utilization: 0.8 })] });
    expect(t).toContain("Where journeys share a component, their peak rates add up.");
    expect(t).toContain("0 means the journey's traffic is already counted in another journey");
  });
});

describe("what the main text leaves out (T4)", () => {
  const denied = { From: "aws_lb.web", To: "aws_db_instance.main", Allowed: false, Reason: "Blocked at aws_db_instance.main: no inbound security group rule allows it", GroupIndex: 1, Step: "sg_dest_ingress" };
  const markup = (over: Partial<JourneyPanelProps>) => renderToStaticMarkup(<JourneyPanel journeys={journeys} flowDetail={[flow({ Flows: false, BlockedAt: denied.To, BlockedReason: denied.Reason, Hops: [{ ...denied, From: "internet", To: "aws_lb.web", Allowed: true, Reason: "Allowed: internet -> aws_lb.web:443/tcp reaches its destination.", Step: undefined }, denied] })]}
    load={[]} selectedJourneyID="web" onSelectJourney={() => {}} labelForNode={(id) => ({ ...names, "aws_lb.web": "Web balancer" })[id] ?? id} {...over} />);
  it("names components as the drawing does, and keeps ids and the name of the check under Details", () => {
    const [main, details] = [markup({}).replace(/<details[\s\S]*?<\/details>/g, ""), markup({}).match(/<details[\s\S]*?<\/details>/g)?.join("") ?? ""];
    expect(main).toContain("Blocked at Database: no inbound security group rule allows it");
    expect(main).toContain("Allowed: internet -&gt; Web balancer:443/tcp reaches its destination.");
    expect(main).not.toMatch(/aws_|sg_dest_ingress/);
    expect(details).toContain("Details");
    expect(details).toContain("sg_dest_ingress");
    expect(details).toContain("aws_db_instance.main");
  });
  it("gives the latency answer in words and its inputs under Details", () => {
    const value = { model: "mm1", statement: 'Under the declared inputs, journey "web" is saturated at aws_db_instance.main.', assumptions: ["stations are independent"], inputs: [{ name: "Workload.Capacity[managed_database_rps]", value: 100, source: "stated" }], components: [], seed: "none" };
    const m = markup({ latency: [{ journey_id: "web", result: { state: "assessed", value } }] });
    const main = m.replace(/<details[\s\S]*?<\/details>/g, "");
    expect(main).toContain("is saturated at Database.");
    expect(main).not.toMatch(/Layer 3|Workload\.Capacity|aws_/);
    expect(m).toContain("Workload.Capacity[managed_database_rps] = 100 (stated)");
    expect(m).toContain("stations are independent");
    const na = markup({ latency: [{ journey_id: "web", result: { state: "not_assessable", reason: "no capacity is declared for aws_db_instance.main, and latency is not estimated from a guess" } }] });
    expect(na).toContain("Could not be worked out: no capacity is declared for Database, and latency is not estimated from a guess");
  });
});

describe("flow result (M3)", () => {
  const hop = (over: object) => ({ From: "internet", To: "fn", Allowed: false, Reason: "Could not be checked at fn: the network traffic of fn is not modelled", GroupIndex: 1, ...over });
  it("shows a hop the server could not decide as 'could not check', never as blocked", () => {
    const t = text({ flowDetail: [flow({ Flows: false, NotAssessable: true, BlockedAt: "fn", BlockedReason: hop({}).Reason, Hops: [hop({ NotAssessable: true })] })] });
    expect(t).toContain("Could not check: stopped at Orders function: the network traffic of Orders function is not modelled");
    expect(t).toContain("could not check|");
    expect(t).not.toMatch(/Blocked at|\|no\|/);
  });
  it("shows a journey that stopped before its first hop (the server sends null hops)", () => {
    const t = text({ flowDetail: [flow({ Flows: false, BlockedAt: "lb", BlockedReason: "Blocked at lb: it is lost in this fault", Hops: null })] });
    expect(t).toContain("Blocked at Load balancer: it is lost in this fault");
  });
  it("still shows a real deny as blocked, including from a server that never sends NotAssessable", () => {
    const t = text({ flowDetail: [flow({ Flows: false, BlockedAt: "fn", BlockedReason: "no rule matched", Hops: [hop({ Reason: "no rule matched" })] })] });
    expect(t).toContain("Blocked at Orders function: no rule matched");
    expect(t).toContain("|no|");
    expect(t).not.toMatch(/could not check/i);
  });
  it("does not claim the main path failed when only the fallback could be checked", () => {
    const t = text({ flowDetail: [flow({ Flows: false, NotAssessable: true, Degraded: true, DegradedVia: "read replica", BlockedAt: "fn", BlockedReason: "unknown" })] });
    expect(t).toContain("The declared fallback flows: read replica");
    expect(t).not.toContain("Degraded, not failed");
  });
});
