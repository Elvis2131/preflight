import { describe, expect, it } from "vitest";
import type { CheckedConnection, ConnectionGap, DesignFix, DesignProblem, DesignTestResponse, HopStatus, JourneyFlowResult, MissingSetting, SuggestedPort, UncheckedArrow } from "./api";
import { notCheckable, outcome, shortWords, toFix } from "./toFix";

// The answers below are written down by hand in the shape of POST /sessions/{id}/test. What the page makes of them is
// what is tested here: which lines stand under "To fix", in which order, and what is said at the top.
const names = (id: string) => ({ lb: "Load balancer", app: "App", app2: "App 2", db: "Orders database", priv: "Private A", tgw: "Transit gateway" })[id] ?? id;
const provenance = { kind: "derived", source: "core/design_check" } as CheckedConnection["provenance"];
let last = 0;
const connection = (from: string, to: string, status: HopStatus, over: Partial<CheckedConnection> = {}): CheckedConnection => ({
  edge_id: `e${++last}`, from, to, status, reason: "", check: { verdict: "possible", reason: "It can.", provenance }, network: { answer: "open", reason: "The routes let it through" }, provenance, ...over });
const waiting = (from: string, to: string, gap: ConnectionGap, over: Partial<CheckedConnection> = {}) =>
  connection(from, to, "makes_sense_network_not_checked", { gap, network: { answer: "could_not_check", reason: gap.reason }, ...over });
const answer = (connections: CheckedConnection[], over: Partial<DesignTestResponse> = {}): DesignTestResponse => {
  const counts = { works: 0, makes_sense_network_not_checked: 0, blocked: 0, no_documented_way: 0, not_supported: 0, could_not_check: 0 };
  for (const c of connections) counts[c.status]++;
  const bad = counts.blocked + counts.no_documented_way + counts.not_supported > 0;
  return { session_id: "s", version_number: 1, reused_version: false, status: bad ? "problems_found" : counts.works === connections.length ? "all_connections_work" : "could_not_check_everything",
    counts, connections, paths: [], not_checked_as_traffic: [], unconnected: [], journeys: [], provenance, ...over };
};
const fix = (label: string): DesignFix => ({ label, says: `${label}.`, change: { replace_nodes: [], add_nodes: [], add_edges: [], remove_edges: [] } });
const problem = (title: string, over: Partial<DesignProblem> = {}): DesignProblem => ({
  id: title, code: "x", level: "must_fix", about: ["priv"], arrows: [], title, why: "Because.", source: null, fixes: [fix(`Fix ${title}`)], provenance, ...over });

describe("what there is to fix", () => {
  it("has the server's problems first, in its order, each with its own repair", () => {
    const ranges = problem("4 subnets are outside their network", { fixes: [fix("Give all 4 subnets their own range"), fix("Make the network larger")] });
    const rows = toFix(answer([connection("lb", "app", "works")], { problems: [ranges, problem("No way out")] }), names);
    expect(rows.map((r) => [r.title, r.button])).toEqual([["4 subnets are outside their network", "Give all 4 subnets their own range"], ["No way out", "Fix No way out"]]);
    expect(rows[0].repair).toEqual({ kind: "fix", fix: ranges.fixes[0] });
  });

  it("leaves advice out, because the design works without it", () => {
    expect(toFix(answer([connection("lb", "app", "works")], { problems: [problem("AWS writes this range another way", { level: "advice" })] }), names)).toEqual([]);
  });

  it("goes to the part when only a person can decide", () => {
    const [row] = toFix(answer([], { problems: [problem("No range is left", { about: ["priv", "db"], fixes: [] })] }), names);
    expect(row).toMatchObject({ title: "No range is left", why: "Because.", button: "Open Private A", repair: { kind: "part", id: "priv" } });
  });

  it("does not list an arrow a second time when a problem says what is wrong with it", () => {
    const blocked = connection("lb", "app", "blocked", { network: { answer: "blocked", reason: "no rule" } });
    const place = waiting("app", "db", { kind: "place", about: ["app"], reason: "app is in no subnet" });
    const rows = toFix(answer([blocked, place], { problems: [problem("The rules stop it", { arrows: [blocked.edge_id, place.edge_id] })] }), names);
    expect(rows.map((r) => r.title)).toEqual(["The rules stop it"]);
  });

  it("has one line for a call that is drawn as several arrows, in the names of its two services", () => {
    const call = { from: "app", to: "db", through: "ep" }, gap: ConnectionGap = { kind: "setting", about: ["db"], reason: "" };
    const refused = [connection("app", "ep", "no_documented_way", { call }), connection("ep", "db", "no_documented_way", { call }), connection("app", "db", "no_documented_way")];
    const [row, ...more] = toFix(answer(refused), names);
    expect(more).toEqual([]);
    expect([row.title, row.arrows]).toEqual(["App → Orders database is undocumented", refused.map((c) => c.edge_id)]);
    const setting: MissingSetting = { service_id: "aws_db_instance", key: "engine", label: "Engine", end: "target", values: [] };
    const asked = [connection("app", "ep", "could_not_check", { call, gap }), connection("ep", "db", "could_not_check", { call, gap })].map((c) => ({ ...c, check: { ...c.check!, missing_settings: [setting] } }));
    expect(toFix(answer(asked), names).map((r) => [r.title, r.arrows.length])).toEqual([["Which engine does Orders database use?", 2]]);
    const purpose = [connection("app", "ep", "could_not_check", { call, gap: { ...gap, kind: "purpose" } }), connection("ep", "db", "could_not_check", { call, gap: { ...gap, kind: "purpose" } })];
    expect(toFix(answer(purpose), names).map((r) => [r.title, r.arrows.length])).toEqual([["What is App → Orders database for?", 2]]);
    const port = [connection("app", "ep", "could_not_check", { call, gap: { ...gap, kind: "port" } }), connection("ep", "db", "could_not_check", { call, gap: { ...gap, kind: "port" } })];
    expect(toFix(answer(port), names).map((r) => r.repair)).toEqual([{ kind: "port", connections: [port[0]] }]); // it is stated once
    // Two arrows between the same two that nobody drew through an endpoint are two connections.
    expect(toFix(answer([connection("app", "db", "blocked"), connection("app", "db", "blocked", { purpose: "administration" })]), names)).toHaveLength(2);
  });

  it("then has the arrows with a no, the worst first, and says what stops each", () => {
    const rows = toFix(answer([
      connection("app", "db", "blocked", { network: { answer: "blocked", reason: "the security group of db lets nothing in" } }),
      connection("db", "app", "no_documented_way", { check: { verdict: "no_documented_path", reason: "We found no documented way for this", fix: "Put a function between them.", provenance } }),
      connection("lb", "db", "not_supported", { check: { verdict: "not_supported", reason: "AWS says a load balancer has no database targets", provenance } }),
    ]), names);
    expect(rows.map((r) => [r.title, r.why, r.button])).toEqual([
      ["Load balancer → Orders database is not supported", "AWS says a load balancer has no database targets.", "Change this arrow"],
      ["App → Orders database is blocked", "The security group of Orders database lets nothing in.", "Open Orders database"],
      ["Orders database → App is undocumented", "We found no documented way for this. Put a function between them.", "Change this arrow"],
    ]);
  });

  it("does not ask again for a warning somebody accepted", () => {
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Ours.", against_version: 1 };
    expect(toFix(answer([connection("db", "app", "no_documented_way", { accepted })]), names)).toEqual([]);
  });

  it("offers a subnet once for each part that stands in none", () => {
    const gap: ConnectionGap = { kind: "place", about: ["app", "db"], reason: "app and db are in no subnet" };
    const rows = toFix(answer([waiting("lb", "app", { ...gap, about: ["lb", "app"] }), waiting("app", "db", gap)]), names);
    expect(rows.map((r) => [r.title, r.button])).toEqual([["Load balancer is in no subnet", "Put Load balancer in a subnet"], ["App is in no subnet", "Put App in a subnet"], ["Orders database is in no subnet", "Put Orders database in a subnet"]]);
  });

  it("asks for a port once for each part, with the likely one ready and why", () => {
    const http: SuggestedPort = { number: 80, protocol: "tcp", evidence: [], provenance: { ...provenance, reason: "The provider's own example uses it" } as SuggestedPort["provenance"] };
    const gap: ConnectionGap = { kind: "port", about: ["app"], reason: "No default port is documented for app." };
    const port: CheckedConnection["port"] = { source: "unknown", suggestions: [http], provenance };
    const one = waiting("lb", "app", gap, { port }), two = waiting("app2", "app", gap, { port });
    const rows = toFix(answer([one, two]), names);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ title: "Which port does App use?", why: "The provider's own example uses it.", button: "Use this port", arrows: [one.edge_id, two.edge_id], repair: { kind: "port", connections: [one, two], suggested: 80 } });
  });

  it("asks a setting once, however many arrows it decides", () => {
    const engine: MissingSetting = { end: "target", service_id: "aws_db_instance", key: "engine", label: "engine", values: [{ value: "postgres", label: "PostgreSQL" }] };
    const gap: ConnectionGap = { kind: "setting", about: ["db"], reason: "AWS uses another port for each engine" };
    const asked = (from: string) => waiting(from, "db", gap, { port: { source: "unknown", missing_settings: [engine], provenance } });
    const rows = toFix(answer([asked("app"), asked("app2")]), names);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ title: "Which engine does Orders database use?", repair: { kind: "setting", node: "db", setting: engine } });
  });

  it("asks what an arrow is for, and leads to whatever else is open", () => {
    const rows = toFix(answer([
      waiting("app", "db", { kind: "purpose", about: ["app", "db"], reason: "the answer depends on what it is for" }),
      waiting("lb", "app", { kind: "design", about: ["priv"], reason: "part of priv could not be read" }),
      waiting("lb", "db", { kind: "design", about: ["priv"], reason: "part of priv could not be read" }),
    ]), names);
    expect(rows.map((r) => [r.title, r.why, r.button])).toEqual([
      ["Private A needs a look", "Part of Private A could not be read.", "Open Private A"],
      ["What is App → Orders database for?", "The answer depends on what it is for.", "Say what it is for"],
    ]);
  });

  it("has a described path that stops although its arrows do not", () => {
    const stopped = { JourneyID: "web", Flows: false, Hops: [], ReachedByGroup: [], BlockedAt: "db", BlockedReason: "Blocked at db: it does not listen on port 81" } as JourneyFlowResult;
    const works = connection("app", "db", "works");
    const rows = toFix(answer([works], { status: "problems_found", journeys: [stopped] }), names, [{ id: "web", name: "Checkout", path: ["app", "db"], protocol: "tcp", port: 81, criticality: "" }]);
    expect(rows.map((r) => [r.title, r.why, r.button])).toEqual([["Checkout stops at Orders database", "It does not listen on port 81.", "Change this path"]]);
    // When an arrow on the way already says it, that is enough.
    const blocked = connection("app", "db", "blocked", { network: { answer: "blocked", reason: "x" } });
    expect(toFix(answer([blocked], { journeys: [stopped] }), names, [{ id: "web", name: "Checkout", path: ["app", "db"], protocol: "tcp", port: 81, criticality: "" }])).toHaveLength(1);
    // The other way a path declares is one too.
    const other = [{ id: "web", name: "Checkout", path: ["app", "lb"], protocol: "tcp", port: 81, criticality: "", fallback: { description: "", path: ["app", "db"] } }];
    expect(toFix(answer([works], { status: "problems_found", journey_fallbacks: [stopped] }), names, other).map((r) => r.title)).toEqual(["Checkout, its fallback, stops at Orders database"]);
  });
});

describe("what Preflight can't check", () => {
  it("is said once for each reason, and never as something to fix", () => {
    const gap: ConnectionGap = { kind: "preflight", about: ["tgw"], reason: "Preflight can't follow traffic through gateways yet" };
    const connections = [waiting("app", "tgw", gap), waiting("tgw", "db", gap), waiting("app", "db", { kind: "preflight", about: ["db"], reason: "Preflight can't follow traffic to or from db yet" })];
    const r = answer(connections);
    expect(toFix(r, names)).toEqual([]);
    expect(notCheckable(r, names).map((g) => [g.reason, g.connections.length])).toEqual([["Preflight can't follow traffic through gateways yet.", 2], ["Preflight can't follow traffic to or from Orders database yet.", 1]]);
  });

  it("also has the answers of an older server, which does not say what is missing", () => {
    const old = connection("app", "db", "could_not_check", { network: { answer: "could_not_check", reason: "not modelled" } });
    expect(notCheckable(answer([old]), names)).toEqual([{ reason: "Not modelled.", connections: [old] }]);
  });
});

describe("the one sentence at the top", () => {
  const says = (r: DesignTestResponse) => { const o = outcome(r, toFix(r, names)); return [o.text, o.tone]; };
  it("counts what there is to fix", () => {
    expect(says(answer([connection("a", "b", "blocked"), connection("a", "c", "not_supported")]))).toEqual(["2 things to fix", "bad"]);
    expect(says(answer([connection("a", "b", "no_documented_way")]))).toEqual(["1 thing to fix", "warn"]);
    expect(says(answer([waiting("a", "b", { kind: "port", about: ["b"], reason: "" })]))).toEqual(["1 thing to fix", "warn"]);
  });
  it("says that everything works only when the server does", () => {
    expect(says(answer([connection("a", "b", "works")]))).toEqual(["Everything works", "ok"]);
    expect(says(answer([connection("a", "b", "works")], { status: "could_not_check_everything" }))).toEqual(["Works, as far as Preflight can check", "unknown"]);
    const gap: ConnectionGap = { kind: "preflight", about: ["c"], reason: "x" };
    expect(says(answer([connection("a", "b", "works"), waiting("b", "c", gap)]))).toEqual(["Works, as far as Preflight can check", "unknown"]);
    expect(says(answer([waiting("b", "c", gap)]))).toEqual(["Preflight can't check this design yet", "unknown"]);
  });
  it("is never a pass for an answer this page does not know, or a no it has no line for", () => {
    const newer = answer([connection("a", "b", "works"), connection("b", "c", "new" as HopStatus)], { status: "could_not_check_everything" });
    expect(says(newer)).toEqual(["Works, as far as Preflight can check", "unknown"]);
    expect(notCheckable(newer, names)).toHaveLength(1);
    expect(says(answer([connection("a", "b", "works")], { status: "problems_found" }))).toEqual(["Something in this design does not work", "bad"]);
  });
  it("keeps an accepted warning a warning", () => {
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Ours.", against_version: 1 };
    expect(says(answer([connection("a", "b", "works"), connection("b", "c", "no_documented_way", { accepted })]))).toEqual(["Works, with 1 warning you accepted", "warn"]);
  });
  it("is no pass when nothing is connected", () => {
    const arrow = { edge_id: "x", from: "a", to: "b", type: "depends_on", reason: "" } as UncheckedArrow;
    expect(says(answer([], { status: "could_not_check_everything" }))).toEqual(["Nothing is connected yet", "unknown"]);
    expect(says(answer([], { status: "could_not_check_everything", not_checked_as_traffic: [arrow] }))).toEqual(["No arrow carries traffic yet", "unknown"]);
  });
});

describe("the word on an arrow", () => {
  it("is one short word", () => {
    const word = (c: CheckedConnection) => { const w = shortWords(c); return [w.text, w.tone]; };
    expect(word(connection("a", "b", "works"))).toEqual(["Works", "ok"]);
    expect(word(connection("a", "b", "blocked"))).toEqual(["Blocked", "bad"]);
    expect(word(connection("a", "b", "not_supported"))).toEqual(["Not supported", "bad"]);
    expect(word(connection("a", "b", "no_documented_way"))).toEqual(["Undocumented", "warn"]);
    expect(word(waiting("a", "b", { kind: "place", about: ["a"], reason: "" }))).toEqual(["To fix", "warn"]);
    expect(word(waiting("a", "b", { kind: "preflight", about: ["a"], reason: "" }))).toEqual(["Not checked", "unknown"]);
    expect(word(connection("a", "b", "something new" as HopStatus))).toEqual(["Not checked", "unknown"]);
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "", reason: "", against_version: 1 };
    expect(word(connection("a", "b", "no_documented_way", { accepted }))).toEqual(["Accepted", "warn"]);
  });
});
