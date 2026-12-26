import { describe, expect, it } from "vitest";
import type { ComponentLoad, Journey, JourneyFlowResult } from "./api";
import { connectionLabel, drawingNames, namesKept, flowLabel, groupDestinations, loadNote, namesIn, plainNames, stopText, trafficLabel } from "./simulationLabels";

describe("trafficLabel", () => {
  it("has a label and tone for each answer the server gives", () => {
    expect(trafficLabel({ state: "assessed", value: "all_journeys_flow" })).toMatchObject({ text: "Every traffic path still gets through.", tone: "ok" });
    expect(trafficLabel({ state: "assessed", value: "some_journeys_broken", reason: "Web now uses its fallback path" })).toEqual({ text: "The fault breaks or weakens some traffic paths.", tone: "warn", reason: "Web now uses its fallback path" });
    expect(trafficLabel({ state: "assessed", value: "all_journeys_broken" })).toMatchObject({ text: "The fault breaks every traffic path.", tone: "bad" });
    expect(trafficLabel({ state: "not_assessable", reason: "no journey is declared" })).toEqual({ text: "Couldn't check whether traffic still gets through.", tone: "unknown", reason: "no journey is declared" });
  });
  it("never reads a missing or unrecognised answer as a success", () => {
    for (const answer of [undefined, null, { state: "assessed" as const }, { state: "assessed" as const, value: "brand_new_value" }, { state: "assessed" as const, value: "constructor" }]) {
      const label = trafficLabel(answer);
      expect(label.tone).toBe("unknown");
      expect(label.text).not.toMatch(/flows|every traffic path/i);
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
    expect(connectionLabel({ state: "not_assessable", reason: "no traffic connection is declared" })).toEqual({ text: "Couldn't check.", tone: "unknown", reason: "no traffic connection is declared" });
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
    expect(stopText("fn is lost in this fault", "fn", false, name)).toBe("blocked at Orders function: Orders function is lost in this failure");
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
    expect(loadNote(load({}))).toBe("Capacity not known");
    expect(loadNote(load({ Capacity: 1000 }))).toBe("Load not known");
    expect(loadNote(load({ Capacity: 1000, Utilization: 0 }))).toBeUndefined();
    // Nothing certain arrives and no capacity is declared: the capacity is not the only thing missing.
    expect(loadNote(load({ OfferedRPS: 0 }))).toBe("Load not known");
    expect(loadNote(undefined)).toBeUndefined();
  });
});

describe("namesKept", () => {
  const names = namesKept((id) => ({ app: "Orders app" })[id] ?? id, { app: "Old name", db: "Orders database", '"cache"': "App to cache", '"db"': "App to database" });
  it("gives a service that is gone the name it had, and the drawing's own name before it", () => {
    expect(names("app")).toBe("Orders app");
    expect(names("db")).toBe("Orders database");
    expect(names("unknown")).toBe("unknown");
  });
  it("does not take a word for a traffic path that has the word as its id", () => {
    expect(names("cache")).toBe("cache");
    expect(names('"cache"')).toBe('"App to cache"');
    expect(names('"db"')).toBe('"App to database"');
    expect(namesIn('Journey "App to cache": rules it depends on', names)).toBe('Journey "App to cache": rules it depends on');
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
  it("leaves an id that is also an ordinary word alone where the sentence uses the word", () => {
    const words = (id: string) => ({ subnet: "Private A", app: "Orders app", "queue-1": "Orders queue" })[id] ?? id;
    expect(namesIn("app is not placed in a subnet, so the caller's subnet is not known", words)).toBe("Orders app is not placed in a subnet, so the caller's subnet is not known");
    expect(namesIn("app is in subnet, and the queue-1 waits", words)).toBe("Orders app is in Private A, and the Orders queue waits");
  });
  // The three-tier template has journeys "web", "api" and "data", which are also ordinary words.
  it("takes a word for a journey only when the server puts it in quotes", () => {
    const names = drawingNames([{ id: "aws_lb.web", data: { label: "Web balancer" } }], [{ id: "web", name: "Full request" }, { id: "data", name: "App to database" }, { id: "unnamed", name: "" }]);
    expect(namesIn('whether the traffic of "web", "data" reaches this component could not be checked', names)).toBe('whether the traffic of "Full request", "App to database" reaches this component could not be checked');
    expect(namesIn("some of its data may be kept in one zone, so the web tier is not decided", names)).toBe("some of its data may be kept in one zone, so the web tier is not decided");
    expect(namesIn('journey "unnamed" starts at "aws_lb.web" (tcp "443")', names)).toBe('journey "unnamed" starts at "Web balancer" (tcp "443")');
    expect(names("web")).toBe("web");
    // A name in quotes is somebody's own words, even when one of them is also an id.
    expect(namesIn('Journey "Front to data"', (id) => id === "data" ? "Orders database" : id)).toBe('Journey "Front to data"');
    expect(names("internet")).toBe("Internet clients");
  });
});

describe("plainNames", () => {
  const names = (id: string) => ({ "compute-1": "Journey component", "aws_instance.component": "Web server" })[id] ?? id;
  it("calls a component a service, and leaves names and ids as they are", () => {
    expect(plainNames("Component compute-1 is one of 2 component(s): this component's journey", names)).toBe("Service Journey component is one of 2 services: this service's traffic path");
    expect(plainNames('aws_instance.component and module.journey-api.component reach "no component"', names)).toBe('Web server and module.journey-api.component reach "no component"');
    expect(plainNames("the design has no component.", names)).toBe("the design has no service.");
  });
  it("does not change the words of a standard", () => {
    expect(plainNames("Secure configurations applied to all system components", names)).toBe("Secure configurations applied to all system components");
  });
});
