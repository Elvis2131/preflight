import { describe, expect, it } from "vitest";
import type { ComponentLoad, Journey, JourneyFlowResult } from "./api";
import { connectionLabel, drawingNames, flowLabel, groupDestinations, loadNote, namesIn, stopText, trafficLabel } from "./simulationLabels";

describe("trafficLabel", () => {
  it("has a label and tone for each answer the server gives", () => {
    expect(trafficLabel({ state: "assessed", value: "all_journeys_flow" })).toMatchObject({ text: "Traffic still flows on every traffic path.", tone: "ok" });
    expect(trafficLabel({ state: "assessed", value: "some_journeys_broken", reason: "Web now uses its fallback path" })).toEqual({ text: "The fault breaks or weakens some traffic paths.", tone: "warn", reason: "Web now uses its fallback path" });
    expect(trafficLabel({ state: "assessed", value: "all_journeys_broken" })).toMatchObject({ text: "The fault breaks every traffic path.", tone: "bad" });
    expect(trafficLabel({ state: "not_assessable", reason: "no journey is declared" })).toEqual({ text: "Could not check whether traffic survives the fault.", tone: "unknown", reason: "no journey is declared" });
  });
  it("never reads a missing or unrecognised answer as a success", () => {
    for (const answer of [undefined, null, { state: "assessed" as const }, { state: "assessed" as const, value: "brand_new_value" }, { state: "assessed" as const, value: "constructor" }]) {
      const label = trafficLabel(answer);
      expect(label.tone).toBe("unknown");
      expect(label.text).not.toMatch(/flows/i);
    }
  });
});

describe("connectionLabel", () => {
  it("has words for every structural answer and never gives one a success tone", () => {
    for (const value of ["unaffected", "degraded", "total_outage", "something_new"]) {
      const label = connectionLabel({ state: "assessed", value });
      expect(label.text).not.toBe("");
      expect(label.tone).not.toBe("ok");
    }
    expect(connectionLabel({ state: "not_assessable", reason: "no traffic connection is declared" })).toEqual({ text: "Could not be checked.", tone: "unknown", reason: "no traffic connection is declared" });
  });
});

describe("groupDestinations", () => {
  const pair = (target: string, status?: Journey["status"], entry_point = "lb", survives = status === "survives"): Journey => ({ entry_point, target, survives, ...(status ? { status } : {}) });
  it("lists each destination under the state the server gave it", () => {
    expect(groupDestinations([pair("db", "survives"), pair("cache", "lost"), pair("table", "never_connected"), pair("queue", "not_assessable")]))
      .toEqual({ connected: ["db"], lost: ["cache"], neverConnected: ["table"], notChecked: ["queue"], notReported: [] });
  });
  it("lists a destination once, however many entry points it has", () => {
    expect(groupDestinations([pair("db", "survives", "a"), pair("db", "survives", "b")]).connected).toEqual(["db"]);
  });
  it("calls a destination never connected only when no entry point ever reached it", () => {
    expect(groupDestinations([pair("db", "survives", "a"), pair("db", "never_connected", "b")])).toMatchObject({ connected: ["db"], neverConnected: [] });
    expect(groupDestinations([pair("db", "lost", "a"), pair("db", "never_connected", "b")])).toMatchObject({ connected: [], lost: ["db"], neverConnected: [] });
  });
  it("does not call a destination lost while another entry point may still reach it", () => {
    expect(groupDestinations([pair("db", "lost", "a"), pair("db", "not_assessable", "b")])).toMatchObject({ lost: [], notChecked: ["db"] });
  });
  it("does not trust survives from a server that sends no status", () => {
    expect(groupDestinations([pair("db", undefined, "lb", true), pair("cache", undefined, "lb", false)]))
      .toEqual({ connected: [], lost: [], neverConnected: [], notChecked: [], notReported: ["db", "cache"] });
    expect(groupDestinations(null)).toEqual({ connected: [], lost: [], neverConnected: [], notChecked: [], notReported: [] });
  });
});

describe("flowLabel", () => {
  const flow = (over: Partial<JourneyFlowResult>): JourneyFlowResult => ({ JourneyID: "f", Flows: false, Hops: [], ReachedByGroup: [], BlockedAt: "fn", BlockedReason: "Blocked at sg_app: no inbound security group rule allows it", ...over });
  const name = (id: string) => ({ fn: "Orders function", sg_app: "App firewall" })[id] ?? id;
  it("keeps 'could not check' apart from 'does not flow'", () => {
    expect(flowLabel(flow({ Flows: true, BlockedAt: "", BlockedReason: "" }), name)).toEqual({ text: "Works from end to end.", tone: "ok" });
    expect(flowLabel(flow({}), name)).toEqual({ text: "Blocked at App firewall: no inbound security group rule allows it", tone: "bad" });
    const unknown = flowLabel(flow({ NotAssessable: true, BlockedReason: "Couldn't check fn: the network traffic of fn is not modelled" }), name);
    expect(unknown).toEqual({ text: "Couldn't check: the check stopped at Orders function: the network traffic of Orders function is not modelled", tone: "unknown" });
    expect(unknown.text).not.toMatch(/blocked|does not flow/i);
  });
  it("names the component when the server sends no reason", () => {
    expect(flowLabel(flow({ BlockedReason: "" }), name).text).toBe("Blocked at Orders function");
    expect(flowLabel(flow({ BlockedReason: "", NotAssessable: true }), name).text).toBe("Couldn't check: the check stopped at Orders function");
  });
  it("gives a reason that names no place as it is, and says where when the answer is a block", () => {
    expect(stopText("it depends on fn, which may be in the lost zone", "fn", true, name)).toBe("it depends on Orders function, which may be in the lost zone");
    expect(stopText("fn is lost in this fault", "fn", false, name)).toBe("blocked at Orders function: Orders function is lost in this fault");
  });
  it("keeps the answer the server starts its reason with", () => {
    expect(flowLabel(flow({ BlockedReason: "No documented way to fn: we found none" }), name)).toEqual({ text: "No documented way to Orders function: we found none", tone: "warn" });
    expect(flowLabel(flow({ BlockedReason: "Not supported: fn cannot be called this way" }), name)).toEqual({ text: "Not supported: Orders function cannot be called this way", tone: "bad" });
    expect(flowLabel(flow({ NotAssessable: true, BlockedReason: "Couldn't check fn: no port is stated" }), name)).toEqual({ text: "Couldn't check: the check stopped at Orders function: no port is stated", tone: "unknown" });
  });
  it("reads a place whose id has spaces", () => {
    expect(stopText("Blocked at my db: network ACL rule 100: denies it", "my db", false, (id) => id)).toBe("blocked at my db: network ACL rule 100: denies it");
  });
});

describe("loadNote", () => {
  const load = (over: Partial<ComponentLoad>): ComponentLoad => ({ NodeID: "db", NodeType: "managed_database", OfferedRPS: 800, CapacityKey: "managed_database_rps", Capacity: null, Utilization: null, NotAssessableReason: "", LoadDivisionNote: "", ...over });
  it("marks every component without a utilisation, and says what is missing", () => {
    expect(loadNote(load({}))).toBe("Capacity unknown");
    expect(loadNote(load({ Capacity: 1000 }))).toBe("Load could not be checked");
    expect(loadNote(load({ Capacity: 1000, Utilization: 0 }))).toBeUndefined();
    // Nothing certain arrives and no capacity is declared: the capacity is not the only thing missing.
    expect(loadNote(load({ OfferedRPS: 0 }))).toBe("Utilization could not be checked");
    expect(loadNote(undefined)).toBeUndefined();
  });
});

describe("namesIn", () => {
  const name = (id: string) => ({ app: "Orders app", "aws_db_instance.main": "Database", internet: "Internet clients" })[id] ?? id;
  it("names each component the server's text gives by id", () => {
    expect(namesIn("no usable capacity is declared for app, aws_db_instance.main.", name)).toBe("no usable capacity is declared for Orders app, Database.");
  });
  it("leaves longer words, field names and ordinary text alone", () => {
    for (const text of ['"app_node_rps" or "my-app"', "app.web is unknown", "it reaches the internet"]) expect(namesIn(text, name)).toBe(text);
  });
  // The three-tier template has journeys "web", "api" and "data", which are also ordinary words.
  it("takes a word for a journey only when the server puts it in quotes", () => {
    const names = drawingNames([{ id: "aws_lb.web", data: { label: "Web balancer" } }], [{ id: "web", name: "Full request" }, { id: "data", name: "App to database" }, { id: "unnamed", name: "" }]);
    expect(namesIn('whether the traffic of "web", "data" reaches this component could not be checked', names)).toBe('whether the traffic of "Full request", "App to database" reaches this component could not be checked');
    expect(namesIn("some of its data may be kept in one zone, so the web tier is not decided", names)).toBe("some of its data may be kept in one zone, so the web tier is not decided");
    expect(namesIn('journey "unnamed" starts at "aws_lb.web" (tcp "443")', names)).toBe('journey "unnamed" starts at "Web balancer" (tcp "443")');
    expect(names("web")).toBe("web");
    expect(names("internet")).toBe("Internet clients");
  });
});
