import { describe, expect, it } from "vitest";
import type { ComponentLoad, Journey, JourneyFlowResult } from "./api";
import { connectionLabel, flowLabel, groupDestinations, loadNote, namesIn, trafficLabel, uncheckedReason } from "./simulationLabels";

describe("trafficLabel", () => {
  it("has a label and tone for each answer the server gives", () => {
    expect(trafficLabel({ state: "assessed", value: "all_journeys_flow" })).toMatchObject({ text: "Traffic still flows on every journey.", tone: "ok" });
    expect(trafficLabel({ state: "assessed", value: "some_journeys_broken", reason: "Web now uses its fallback path" })).toEqual({ text: "The fault breaks or weakens some journeys.", tone: "warn", reason: "Web now uses its fallback path" });
    expect(trafficLabel({ state: "assessed", value: "all_journeys_broken" })).toMatchObject({ text: "The fault breaks every journey.", tone: "bad" });
    expect(trafficLabel({ state: "not_assessable", reason: "no journey is declared" })).toEqual({ text: "Could not check whether traffic survives the fault.", tone: "unknown", reason: "no journey is declared" });
  });
  it("does not call an undecided hop blocked inside a longer reason", () => {
    expect(trafficLabel({ state: "not_assessable", reason: "whether web still flows could not be decided (Blocked at fn (capability_check): not modelled)" }).reason)
      .toBe("whether web still flows could not be decided (stopped at fn (capability_check): not modelled)");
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
  const flow = (over: Partial<JourneyFlowResult>): JourneyFlowResult => ({ JourneyID: "f", Flows: false, Hops: [], ReachedByGroup: [], BlockedAt: "fn", BlockedReason: "Blocked at fn (capability_check): this service has no traffic model", ...over });
  const name = (id: string) => (id === "fn" ? "Orders function" : id);
  it("keeps 'could not check' apart from 'does not flow'", () => {
    expect(flowLabel(flow({ Flows: true, BlockedAt: "", BlockedReason: "" }), name)).toEqual({ text: "Flows end to end.", tone: "ok" });
    expect(flowLabel(flow({}), name)).toEqual({ text: "Does not flow: Blocked at fn (capability_check): this service has no traffic model", tone: "bad" });
    const unknown = flowLabel(flow({ NotAssessable: true }), name);
    expect(unknown).toEqual({ text: "Could not check: stopped at fn (capability_check): this service has no traffic model", tone: "unknown" });
    expect(unknown.text).not.toMatch(/blocked|does not flow/i);
  });
  it("names the component when the server sends no reason", () => {
    expect(flowLabel(flow({ BlockedReason: "" }), name).text).toBe("Does not flow: blocked at Orders function");
    expect(flowLabel(flow({ BlockedReason: "", NotAssessable: true }), name).text).toBe("Could not check: stopped at Orders function");
  });
  it("never says blocked for an undecided flow, wherever the reason names the hop", () => {
    expect(uncheckedReason("with app in subnet_a: Blocked at db (route_check): no route table")).toBe("with app in subnet_a: stopped at db (route_check): no route table");
    expect(uncheckedReason()).toBe("");
  });
});

describe("loadNote", () => {
  const load = (over: Partial<ComponentLoad>): ComponentLoad => ({ NodeID: "db", NodeType: "managed_database", OfferedRPS: 800, CapacityKey: "managed_database_rps", Capacity: null, Utilization: null, NotAssessableReason: "", LoadDivisionNote: "", ...over });
  it("marks every component without a utilisation, and says what is missing", () => {
    expect(loadNote(load({}))).toBe("Capacity unknown");
    expect(loadNote(load({ Capacity: 1000 }))).toBe("Load could not be checked");
    expect(loadNote(load({ Capacity: 1000, Utilization: 0 }))).toBeUndefined();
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
});
