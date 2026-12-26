import { describe, expect, it } from "vitest";
import type { CheckedConnection, CheckedPath, DerivedConnection, DesignTestResponse, HopStatus, JourneyFlowResult } from "./api";
import { connectionReason, headline, journeyReason, journeyWords, networkWords, pathReason, pathReplay, portIsMissing, portText, withAccepted, worstFirst } from "./designTest";
import { plainWords } from "./simulationLabels";

const provenance = { kind: "derived", source: "core/design_check" } as CheckedConnection["provenance"];
const names = (id: string) => ({ "aws_db_instance.db": "Orders database", table: "Orders table", app: "App", lb: "Load balancer", site: "Site name" })[id] ?? id;
const connection = (status: HopStatus, over: Partial<CheckedConnection> = {}): CheckedConnection => ({
  edge_id: `${status}-1`, from: "app", to: "aws_db_instance.db", status, reason: "", provenance,
  check: { verdict: "possible", reason: "Code you run can reach a database.", provenance }, network: { answer: "open", reason: "the routes let it through" }, ...over,
});
const answer = (status: DesignTestResponse["status"], connections: CheckedConnection[], over: Partial<DesignTestResponse> = {}): DesignTestResponse => {
  const counts = { works: 0, makes_sense_network_not_checked: 0, blocked: 0, no_documented_way: 0, not_supported: 0, could_not_check: 0 };
  for (const c of connections) counts[c.status]++;
  return { session_id: "s", version_number: 1, reused_version: false, status, counts, connections, paths: [], not_checked_as_traffic: [], unconnected: [], journeys: [], provenance, ...over };
};
const many = (counts: Partial<Record<HopStatus, number>>) => Object.entries(counts).flatMap(([s, n]) => Array.from({ length: n }, () => connection(s as HopStatus)));
const journey = (over: Partial<JourneyFlowResult>): JourneyFlowResult => ({ JourneyID: "j", Flows: false, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "", ...over });

describe("the headline", () => {
  it("counts in words, problems first", () => {
    expect(headline(answer("problems_found", many({ no_documented_way: 1, works: 3, could_not_check: 1 }))))
      .toEqual({ text: "1 connection has no documented way. 3 work. 1 couldn't be checked.", tone: "warn" });
    expect(headline(answer("problems_found", many({ blocked: 2, not_supported: 1, makes_sense_network_not_checked: 2 }))))
      .toEqual({ text: "1 connection is not supported. 2 are blocked. 2 make sense, but their network was not checked.", tone: "bad" });
  });
  it("is green only when the server says that everything works", () => {
    expect(headline(answer("all_connections_work", many({ works: 3 })))).toEqual({ text: "All 3 connections work.", tone: "ok" });
    const everyWorks = many({ works: 3 });
    for (const [r, words] of [
      [answer("could_not_check_everything", everyWorks), "Not everything could be checked."],
      [answer("could_not_check_everything", everyWorks, { journeys: [journey({ NotAssessable: true })] }), "1 traffic path you described couldn't be checked."],
      [answer("could_not_check_everything", everyWorks, { paths: [{ nodes: ["site", "lb"], status: "makes_sense_network_not_checked", stopped_at: "lb" }] }), "1 path couldn't be checked from start to end."],
      [answer("could_not_check_everything", everyWorks, { not_checked_as_traffic: [{ edge_id: "e", from: "app", to: "table", type: "depends_on", reason: "" }] }), "1 arrow does not say that traffic flows."],
      [answer("problems_found", everyWorks, { journeys: [journey({})] }), "1 traffic path you described doesn't get through."],
      [answer("problems_found", everyWorks, { journeys: [journey({ Flows: true })], journey_fallbacks: [journey({})] }), "1 traffic path you described doesn't get through."],
    ] as const) {
      expect(headline(r).text).toBe(`3 connections work. ${words}`);
      expect(headline(r).tone).not.toBe("ok");
    }
  });
  it("an accepted warning is still counted as a warning", () => {
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25", reason: "ours", against_version: 1 };
    expect(headline(answer("problems_found", [connection("no_documented_way", { accepted })]))).toEqual({ text: "1 connection has no documented way (accepted).", tone: "warn" });
    expect(headline(answer("problems_found", [connection("no_documented_way", { accepted }), connection("no_documented_way")])).text).toBe("2 connections have no documented way (1 accepted).");
  });
  it("follows what is accepted after the test, both ways", () => {
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25", reason: "ours", against_version: 1 };
    const drawn = (over: Partial<DerivedConnection>) => new Map([["no_documented_way-1", { edge_id: "no_documented_way-1", finding_id: "f", ...over } as DerivedConnection]]);
    const before = answer("problems_found", [connection("no_documented_way"), connection("works")]), after = withAccepted(before, drawn({ accepted }));
    expect(headline(after)).toEqual({ text: "1 connection has no documented way (accepted). 1 works.", tone: "warn" });
    expect(after.connections.map((c) => c.status)).toEqual(before.connections.map((c) => c.status));
    expect(headline(withAccepted(after, drawn({}))).text).toBe("1 connection has no documented way. 1 works.");
  });
  it("counts an answer this page does not know as not checked", () => {
    const newer = answer("could_not_check_everything", [connection("works"), connection("new" as HopStatus)]);
    newer.counts = { ...answer("could_not_check_everything", [connection("works")]).counts, ["new" as HopStatus]: 1 };
    expect(headline(newer)).toEqual({ text: "1 connection works. 1 couldn't be checked.", tone: "unknown" });
  });
  it("a design with no arrows is not a pass", () => {
    expect(headline(answer("could_not_check_everything", []))).toEqual({ text: "No connection to test.", tone: "unknown" });
  });
});

describe("a described traffic path", () => {
  const hop = (reason: string, verdict: "possible" | "no_documented_path" | "not_supported") => ({ From: "app", To: "table", GroupIndex: 1, Allowed: false, Reason: reason, Connection: { verdict, reason: "", provenance } });
  it("has the words of what stops it, whichever way the server starts the reason", () => {
    for (const [reason, verdict, word, why] of [
      ["Blocked at table: no route leads there", "possible", "Blocked", "At Orders table: no route leads there."],
      ["No documented way to table: we found none", "no_documented_path", "No documented way", "At Orders table: we found none."],
      ["Not supported: a store cannot call app", "not_supported", "Not supported", "At Orders table: a store cannot call App."],
      ["Blocked at table: we found no documented way", "no_documented_path", "No documented way", "At Orders table: we found no documented way."],
    ] as const) {
      const f = journey({ BlockedAt: "table", BlockedReason: reason, Hops: [hop(reason, verdict)] });
      expect([journeyWords(f).text, journeyReason(f, names)]).toEqual([word, why]);
    }
    for (const reason of ["Couldn't check table: no port is stated", "Could not be checked at table: no port is stated"]) {
      const f = journey({ NotAssessable: true, BlockedAt: "table", BlockedReason: reason });
      expect([journeyWords(f).text, journeyReason(f, names)]).toEqual(["Couldn't check", "At Orders table: no port is stated."]);
    }
  });
  it("is red only when the network or AWS refuses it", () => {
    const reason = "No documented way to table: we found none";
    expect(headline(answer("problems_found", many({ works: 1 }), { journeys: [journey({ BlockedAt: "table", BlockedReason: reason, Hops: [hop(reason, "no_documented_path")] })] })).tone).toBe("warn");
  });
});

describe("one connection", () => {
  it("is listed worst first, and an answer this page does not know is never listed as working", () => {
    const all: HopStatus[] = ["works", "makes_sense_network_not_checked", "could_not_check", "blocked", "no_documented_way", "not_supported"];
    expect(worstFirst(all.map((s) => connection(s))).map((c) => c.status)).toEqual([...all].reverse());
    expect(worstFirst([connection("works"), connection("new" as HopStatus), connection("blocked")]).map((c) => c.status)).toEqual(["blocked", "new", "works"]);
  });
  it("gives the reason that matters: the two services first, then the network", () => {
    const check = (verdict: "no_documented_path" | "not_assessable") => ({ verdict, reason: "We found no documented way for Amazon RDS to send to Amazon DynamoDB (checked 2026-12-25)", provenance });
    expect(connectionReason(connection("no_documented_way", { check: check("no_documented_path"), network: { answer: "not_reached", reason: "not checked, because the connection itself is the problem" } }), names))
      .toBe("We found no documented way for Amazon RDS to send to Amazon DynamoDB (checked 25 Dec 2026).");
    expect(connectionReason(connection("blocked", { network: { answer: "blocked", reason: "no inbound rule of aws_db_instance.db allows port 5432" } }), names)).toBe("No inbound rule of Orders database allows port 5432.");
    expect(connectionReason(connection("could_not_check", { check: undefined, reason: "Could not be checked at gone: the design has no component gone" }), names)).toBe("The design has no component gone.");
  });
  it("asks for the port only when the port is what is missing", () => {
    const port = { source: "unknown" as const, provenance };
    const missing = connection("makes_sense_network_not_checked", { port, network: { answer: "could_not_check", step: "port", reason: "not checked, because no port is known: no declared journey uses this connection" } });
    expect(portIsMissing(missing)).toBe(true);
    const hub = { ...missing, check: { verdict: "not_traffic" as const, reason: "Transit Gateway is part of the network. Routing is checked separately.", provenance } };
    expect(portIsMissing(hub)).toBe(false);
    expect(connectionReason(hub, names)).toBe("Transit Gateway is part of the network. Routing is checked separately.");
    expect(connectionReason(missing, names)).toBe("Preflight does not know which port this uses, so the network was not checked.");
    const asks = (reason: string) => connectionReason({ ...missing, network: { ...missing.network, reason } }, names);
    expect(asks("Which port? AWS uses 6379 for Valkey and Redis OSS and 11211 for Memcached. Say which cache engine table runs.")).toBe("Which port? AWS uses 6379 for Valkey and Redis OSS and 11211 for Memcached. Say which cache engine Orders table runs.");
    expect(asks("Which port? No declared journey uses this connection, and no default port is documented for app.")).toBe("Which port? No traffic path uses this connection, and no default port is documented for App.");
    expect(portIsMissing(connection("no_documented_way", { port, network: { answer: "not_reached", reason: "" } }))).toBe(false);
    expect(portIsMissing(connection("works"))).toBe(false);
  });
  it("says where the port comes from", () => {
    expect(portText({ number: 5432, protocol: "tcp", source: "stated", provenance: { ...provenance, reason: 'the journey "App to database" uses it for this connection' } })).toBe("5432, from the traffic path App to database");
    const page = (url: string) => [{ quote: "", url, checked: "2026-12-25" }];
    expect(portText({ number: 3306, protocol: "tcp", source: "assumed", evidence: page("https://docs.aws.amazon.com/rds"), provenance })).toBe("3306, AWS default, assumed");
    expect(portText({ number: 53, protocol: "udp", source: "assumed", evidence: page("https://docs.aws.amazon.com/dns"), provenance })).toBe("53 (UDP), AWS default, assumed");
    expect(portText({ number: 1433, protocol: "tcp", source: "assumed", evidence: page("https://learn.microsoft.com/en-us/azure"), provenance })).toBe("1433, Azure default, assumed");
    expect(portText({ number: 1433, protocol: "tcp", source: "assumed", provenance })).toBe("1433, documented default, assumed");
    expect(portText({ source: "unknown", provenance })).toBe("Not known");
  });
  it("never reads a missing network answer as open", () => {
    for (const a of [undefined, "", "brand_new", "constructor"]) expect(networkWords(a).text).toBe("Couldn't check");
    expect(networkWords("not_reached").tone).not.toBe("ok");
  });
  it("has the server's text in the words of this page", () => {
    expect(plainWords('no declared journey uses it, but the journey "My journey" does; no peak rate (peak_rps) is declared (checked 2026)'))
      .toBe('no traffic path uses it, but the traffic path "My journey" does; no peak rate is declared (checked 2026)');
  });
});

describe("a path", () => {
  const drawn = [connection("works", { from: "site", to: "lb" }), connection("makes_sense_network_not_checked", { from: "lb", to: "app", network: { answer: "could_not_check", reason: "no port" } }),
    connection("blocked", { from: "app", to: "aws_db_instance.db", network: { answer: "blocked", reason: "no rule" } })];
  const nodes = ["site", "lb", "app", "aws_db_instance.db"];

  it("is played with the server's answer for each step, up to the known stop", () => {
    const path: CheckedPath = { nodes: [...nodes, "table"], status: "blocked", stopped_at: "aws_db_instance.db", reason: "Blocked at aws_db_instance.db: no rule" };
    const flow = pathReplay("flow-check", path, drawn);
    expect(flow).toMatchObject({ JourneyID: "flow-check", Flows: false, BlockedAt: "aws_db_instance.db" });
    expect(flow.NotAssessable).toBeUndefined();
    expect(flow.Hops!.map((h) => [h.To, h.Allowed, h.NotAssessable ?? false])).toEqual([["lb", true, false], ["app", false, true], ["aws_db_instance.db", false, false]]);
  });
  it("does not play a step as passed when the path stops there for another reason", () => {
    // The arrow works, but nobody knows whether whoever looks up the name gets in.
    const flow = pathReplay("flow-check", { nodes: ["site", "lb"], status: "makes_sense_network_not_checked", stopped_at: "lb", reason: "not known" }, drawn);
    expect(flow).toMatchObject({ Flows: false, NotAssessable: true });
    expect(flow.Hops).toMatchObject([{ Allowed: false, NotAssessable: true, Reason: "not known" }]);
  });
  it("works only when the server says so, and skips a name that is only looked up", () => {
    const flow = pathReplay("flow-check", { nodes: ["lb", "site", "lb2"], status: "works" }, [connection("works", { from: "site", to: "lb2" })]);
    expect(flow.Flows).toBe(true);
    expect(flow.Hops!.map((h) => [h.From, h.To])).toEqual([["site", "lb2"]]);
  });
  it("says where it stops, in the drawing's names", () => {
    const stops = { nodes, status: "blocked", stopped_at: "aws_db_instance.db", reason: "Blocked at aws_db_instance.db: no rule lets app in" } as const;
    expect(pathReason(stops, [], names)).toBe("Stops at Orders database. No rule lets App in.");
    expect(pathReason(stops, [connection("works")], names)).toBe("Stops at Orders database. No rule lets App in.");
    expect(pathReason({ ...stops, status: "could_not_check" }, [], names)).toBe("Checked as far as App. No rule lets App in.");
    // The connection's own row already says why.
    expect(pathReason(stops, [connection("blocked")], names)).toBe("Stops at Orders database.");
    expect(pathReason({ nodes, status: "works" }, [], names)).toBe("");
  });
});
