import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { CheckedConnection, ConnectionGap, ConnectionVerdict, DerivedConnection, DesignFix, DesignProblem, DesignTestResponse, HopStatus } from "./api";
import { TestResults, type TestResultsProps } from "./TestResults";
import type { DesignTest } from "./useDesignTest";

const names = (id: string) => ({ "aws_db_instance.db": "Orders database", table: "Orders table", app: "App", internet: "Internet clients" })[id] ?? id;
const nothing = () => {};
const provenance = { kind: "derived", source: "core/design_check" } as CheckedConnection["provenance"];
const connection = (status: HopStatus, over: Partial<CheckedConnection> = {}): CheckedConnection => ({
  edge_id: `${status}-1`, from: "app", to: "aws_db_instance.db", status, reason: "", provenance,
  check: { verdict: "possible", reason: "Code you run can reach a database.", provenance }, network: { answer: "open", reason: "the routes let it through" }, ...over,
});
const waiting = (gap: ConnectionGap, over: Partial<CheckedConnection> = {}) => connection("makes_sense_network_not_checked", { gap, network: { answer: "could_not_check", reason: "a longer reason" }, ...over });
const answer = (status: DesignTestResponse["status"], connections: CheckedConnection[], over: Partial<DesignTestResponse> = {}): DesignTestResponse => {
  const counts = { works: 0, makes_sense_network_not_checked: 0, blocked: 0, no_documented_way: 0, not_supported: 0, could_not_check: 0 };
  for (const c of connections) counts[c.status]++;
  return { session_id: "s", version_number: 1, reused_version: false, status, counts, connections, paths: [], not_checked_as_traffic: [], unconnected: [], journeys: [], provenance, ...over };
};
const fix = (label: string): DesignFix => ({ label, says: `${label}, in the design.`, change: { replace_nodes: [], add_nodes: [], add_edges: [], remove_edges: [] } });
const problem = (title: string, over: Partial<DesignProblem> = {}): DesignProblem => ({ id: title, code: "x", level: "must_fix", about: ["app"], arrows: [], title, why: `Why ${title}.`, source: null, fixes: [fix(`Fix ${title}`)], provenance, ...over });
const tested = (result: DesignTestResponse, over: Partial<DesignTest> = {}): DesignTest => ({ inputKey: "key", result, simulation: null, ...over });
const markup = (over: Partial<TestResultsProps>) => renderToStaticMarkup(<TestResults test={null} failed={null} stale={false} busy={false} empty={false} journeys={[]} names={names}
  typeName={() => "Reads / writes data"} shownEdges={new Set(["works-1", "no_documented_way-1", "makes_sense_network_not_checked-1"])} selectedEdge={null} picked={false}
  onSelectEdge={nothing} onTest={nothing} onOpenConnection={nothing} drawnAnswer={() => undefined} onAccept={async () => {}} onWithdraw={async () => {}} onFix={nothing} onStatePort={nothing}
  onStateSetting={nothing} onOpenWorkload={nothing} onOpenTraffic={nothing} onCheckPath={nothing} onDraw={nothing} onOpenSettings={nothing} onBreak={nothing} onFollow={nothing} {...over} />);
const plain = (html: string) => html.replace(/<[^>]+>/g, "|").replace(/\|+/g, "|").replace(/&#x27;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, "&");
// Everything in the panel, also what is under a fold, without the raw data.
const all = (over: Partial<TestResultsProps>) => plain(markup(over).replace(/<details class="simulation-diagnostics">[\s\S]*?<\/details>/g, ""));
// What is read without opening anything: of a closed fold only the line to press.
const seen = (over: Partial<TestResultsProps>) => {
  let html = markup(over);
  for (let before = ""; before !== html;) { before = html; html = html.replace(/<details(?![^>]* open)[^>]*><summary>((?:(?!<\/summary>).)*)<\/summary>(?:(?!<details|<\/details>)[\s\S])*<\/details>/g, "|[+$1]|").replace(/<details[^>]* open[^>]*>((?:(?!<details|<\/details>)[\s\S])*)<\/details>/g, "$1"); }
  return plain(html);
};
const mains = (over: Partial<TestResultsProps>) => [...markup(over).matchAll(/<button[^>]*primary-action[^>]*>(.*?)<\/button>/g)].map((m) => plain(m[1]).replaceAll("|", ""));

const noWay = connection("no_documented_way", { from: "aws_db_instance.db", to: "table", network: { answer: "not_reached", reason: "not checked, because the connection itself is the problem" },
  check: { verdict: "no_documented_path", reason: "We found no documented way for this", fix: "Put a function between them.", provenance, evidence: [{ url: "https://docs.aws.amazon.com/rds.html", quote: "Amazon RDS sends events to SNS.", checked: "2026-12-25" }] } });

describe("test results", () => {
  it("say what to do before anything was tested, with one button when nothing is drawn", () => {
    expect(seen({ empty: true })).toBe("|There is nothing to test yet. Draw two services and an arrow between them.|Go to the drawing|");
    expect(seen({})).toBe("|Not tested yet. Press Test design.|");
    expect(seen({ busy: true })).toBe("|Testing…|");
  });

  it("are three short answers when everything works: that it does, the next step, and each connection", () => {
    const over = { test: tested(answer("all_connections_work", [connection("works")])) };
    expect(seen(over)).toBe("|Everything works|Next, see what still works when something fails.|See what breaks|Connections|App → Orders database|Works|[+Traffic and load]|");
    expect(mains(over)).toEqual(["See what breaks"]);
  });

  it("show every button when only a person can choose, none of them in front, and say what each does", () => {
    const choice = problem("Entry stands in Shop network and Data network", { choose: true, fixes: [fix("Keep it in Shop network only"), fix("Keep it in Data network only")] });
    const over = { test: tested(answer("problems_found", [connection("works")], { problems: [choice] })) };
    expect(seen(over)).toContain("|Entry stands in Shop network and Data network|Keep it in Shop network only|Keep it in Data network only|[+Why]|");
    expect(mains(over)).toEqual([]);
    expect(all(over)).toContain("|Keep it in Shop network only: Keep it in Shop network only, in the design.|Keep it in Data network only: Keep it in Data network only, in the design.|");
  });

  it("list what there is to fix, each with one button, and one for all of it", () => {
    const blocked = connection("blocked");
    const over = { test: tested(answer("problems_found", [blocked], { problems: [problem("4 subnets are outside their network"), problem("The rules stop it", { arrows: [blocked.edge_id] })], fix_all: fix("All of it") })) };
    expect(seen(over)).toBe("|2 things to fix|Fix them all at once, or one by one. The design is tested again each time.|Fix all 2|To fix"
      + "|4 subnets are outside their network|Fix 4 subnets are outside their network|[+Why]|The rules stop it|Fix The rules stop it|[+Why]"
      + "|Connections|App → Orders database|Blocked|[+Traffic and load]|");
    expect(mains(over)).toEqual(["Fix all 2"]);
    expect(all(over)).toContain("Fix The rules stop it: Fix The rules stop it, in the design."); // under Why: what the button does
  });

  it("offer the way through the endpoint with a call that is drawn through it and goes past it", () => {
    const call = { from: "app", to: "table", through: "ep" }, past = connection("works", { edge_id: "past", to: "ep", call }), other = connection("works", { edge_id: "other", call: { ...call, through: "ep2" } });
    const advice = problem("1 call goes past ep", { level: "advice", about: ["ep"], arrows: ["past", "other"], fixes: [fix("Put it right")] });
    const over = (selectedEdge: string) => ({ selectedEdge, test: tested(answer("all_connections_work", [past, other], { problems: [advice] })) });
    expect(seen(over("past")).split("|Connections|")[1]).toContain("|Put it right|[+More about this]|");
    expect(seen(over("other")).split("|Connections|")[1]).not.toContain("|Put it right|[+More about this]|");
    expect(mains(over("past"))).toEqual(["See what breaks"]); // the design works without it
  });

  it("count a call that is drawn as two arrows once, and still say that everything works", () => {
    const call = { from: "app", to: "table", through: "ep" }, r = answer("could_not_check_everything", [connection("works", { edge_id: "a", to: "ep", call }), connection("works", { edge_id: "b", from: "ep", to: "table", call })]);
    expect(seen({ test: tested({ ...r, counts: { ...r.counts, works: 1 } }) })).toContain("|Every arrow works. What stays open is under Traffic and load.|");
  });

  it("offer every way to put it right with the connection itself, the usual one first", () => {
    const blocked = connection("blocked");
    const over = { selectedEdge: blocked.edge_id, test: tested(answer("problems_found", [blocked], { problems: [problem("No way out", { arrows: [blocked.edge_id], fixes: [fix("Add a NAT gateway"), fix("Reach S3 privately")] })] })) };
    expect(seen(over).split("|Connections|")[1]).toContain("|Add a NAT gateway|Reach S3 privately|[+More about this]|");
    expect(mains(over)).toEqual(["Add a NAT gateway"]);
  });

  it("have the first thing to fix as the main button when there is no repair for all", () => {
    const over = { test: tested(answer("problems_found", [], { problems: [problem("One"), problem("Two")] })) };
    expect(mains(over)).toEqual(["Fix One"]);
    expect(seen(over)).toContain("|Start with the first one. The design is tested again each time.|");
    // The same button twice would only make somebody wonder what the difference is.
    expect(mains({ test: tested(answer("problems_found", [], { problems: [problem("One")], fix_all: fix("All") })) })).toEqual(["Fix One"]);
  });

  it("say how many a repair for all puts right when questions are left", () => {
    const place = waiting({ kind: "place", about: ["app"], reason: "app is in no subnet" });
    const over = { test: tested(answer("problems_found", [place], { problems: [problem("One"), problem("Two")], fix_all: fix("All") })) };
    expect(mains(over)).toEqual(["Fix 2 of these 3"]);
    expect(seen(over)).toContain("|One press fixes 2 of them. The design is tested again each time.|");
  });

  it("ask for a port with the likely one filled in", () => {
    const suggested = { number: 5432, protocol: "tcp" as const, evidence: [], provenance: { ...provenance, reason: "AWS uses it for PostgreSQL" } as CheckedConnection["provenance"] };
    const over = { test: tested(answer("could_not_check_everything", [waiting({ kind: "port", about: ["aws_db_instance.db"], reason: "More than one." }, { port: { source: "unknown", suggestions: [suggested], provenance } })])) };
    expect(seen(over)).toContain("|To fix|Which port does Orders database use?|AWS uses it for PostgreSQL.|Port|Use this port|");
    expect(markup(over)).toMatch(/<input[^>]*value="5432"/);
    expect(markup(over)).toContain('data-status="makes_sense_network_not_checked"');
    expect(seen(over)).toContain("|App → Orders database|To fix|");
  });

  it("say what Preflight can't check once, at the end, and as no fault", () => {
    const gap = { kind: "preflight", about: ["table"], reason: "Preflight can't follow traffic to or from table yet" } as const;
    const two = [waiting({ ...gap, about: ["table"] }), { ...waiting({ ...gap, about: ["table"] }), edge_id: "second" }];
    const t = seen({ test: tested(answer("could_not_check_everything", [connection("works"), ...two])) });
    expect(t).toBe("|Works, as far as Preflight can check|Next, see what still works when something fails.|See what breaks|Connections|App → Orders database|Works|[+Traffic and load]"
      + "|Preflight can't check these 2 yet. That is no fault in your design.|Preflight can't follow traffic to or from Orders table yet.|[+Which 2]|");
    // The one somebody picked on the canvas is unfolded.
    expect(seen({ test: tested(answer("could_not_check_everything", [connection("works"), ...two])), selectedEdge: "second" })).toContain("|Which 2|App → Orders database|Not checked|");
  });

  it("open one connection to a sentence, with the rest under one fold and no ids", () => {
    const over = { test: tested(answer("problems_found", [connection("works"), noWay])), selectedEdge: "no_documented_way-1" };
    expect(seen(over)).toContain("|Orders database → Orders table|Undocumented|We found no documented way for this.|Change this arrow|[+More about this]|App → Orders database|Works|");
    const t = all(over);
    for (const words of ["Does it make sense?|No documented way", "Is the network open?|Not checked", "Amazon RDS sends events to SNS.", "Checked 25 Dec 2026", "Drawn as “Reads / writes data”."]) expect(t).toContain(words);
    expect(t).not.toMatch(/aws_db_instance|no_documented|not_reached|works-1/);
  });

  it("keep an accepted warning a warning", () => {
    const accepted = { ...noWay, accepted: { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Our own bridge does this.", against_version: 1 } };
    const over = { test: tested(answer("problems_found", [accepted])), selectedEdge: "no_documented_way-1" };
    expect(markup(over)).toContain('data-tone="warn"');
    expect(markup(over)).not.toContain('data-tone="ok"');
    expect(seen(over)).toContain("Works, with 1 warning you accepted");
    expect(seen(over)).toContain("|Accepted|We found no documented way for this.|Ada accepted this warning on 25 Dec 2026: Our own bridge does this. It is still a warning.|");
    const path = { nodes: ["aws_db_instance.db", "table"], status: "no_documented_way" as const, stopped_at: "table", provenance };
    const paths = (c: CheckedConnection) => all({ test: tested(answer("problems_found", [c], { paths: [path] })) }).split("|Ways through the drawing|")[1];
    expect(paths(accepted)).toContain("No documented way (accepted by Ada)");
    expect(paths(noWay)).not.toContain("accepted");
  });

  it("offer to accept a warning, and only a warning", () => {
    const drawn = (verdict: ConnectionVerdict, over: Partial<DerivedConnection> = {}): DerivedConnection => ({ edge_id: "e", from: "a", to: "b", finding_id: "f", check: { verdict, reason: "", provenance }, ...over });
    const row = (c: CheckedConnection, d?: DerivedConnection) => all({ test: tested(answer("problems_found", [c])), selectedEdge: c.edge_id, drawnAnswer: () => d });
    expect(row(noWay, drawn("no_documented_path"))).toContain("Accept this warning…|AWS pages (1)");
    expect(row(noWay)).not.toContain("Accept this warning");
    expect(row(connection("not_supported"), drawn("not_supported"))).not.toContain("Accept this warning");
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Ours.", against_version: 1 };
    expect(row({ ...noWay, accepted }, drawn("no_documented_path", { accepted }))).not.toContain("Accept this warning");
  });

  it("ask for the setting that decides, and let somebody who knows the port say that instead", () => {
    const engine = { end: "target" as const, service_id: "aws_db_instance", key: "engine", label: "engine", values: [{ value: "postgres", label: "PostgreSQL" }] };
    const c = waiting({ kind: "setting", about: ["aws_db_instance.db"], reason: "AWS uses another port for each engine." }, { port: { source: "unknown", provenance, missing_settings: [engine] } });
    const over = { test: tested(answer("could_not_check_everything", [c])) };
    expect(seen(over)).toContain("|Which engine does Orders database use?|AWS uses another port for each engine.|Engine|Choose…|PostgreSQL|Use this|");
    expect(all({ ...over, selectedEdge: c.edge_id })).toContain("|Or say which port it uses|Port|Use this port|");
  });

  it("have traffic, load, advice and arrows without traffic under folds", () => {
    const over = { test: tested(answer("could_not_check_everything", [connection("works")], {
      problems: [problem("AWS writes this range another way", { level: "advice" })],
      paths: [{ nodes: ["app", "aws_db_instance.db"], status: "works" }], paths_truncated: { shown: 1, reason: "the design draws more paths than are listed" } as DesignTestResponse["paths_truncated"],
      not_checked_as_traffic: [{ edge_id: "e", from: "app", to: "table", type: "depends_on", reason: "the arrow says that app depends on table, not that traffic flows" }], unconnected: ["table"] })) };
    expect(seen(over)).toBe("|Works, as far as Preflight can check|Every arrow works. What stays open is under Good to know.|See what breaks|Connections|App → Orders database|Works|[+Traffic and load]|[+Good to know (3)]|");
    const t = all(over);
    expect(t).toContain("|Traffic and load|Which ways a request takes, what each service has to carry, and how long an answer takes.|Check one path|");
    expect(t).toContain("The design draws more paths than are listed.");
    expect(t).toContain("|AWS writes this range another way.|Why AWS writes this range another way.|");
    expect(t).toContain("Not connected to anything|Orders table");
    expect(t).toContain("1 arrow carries no traffic|The arrow says that App depends on Orders table, not that traffic flows.|App → Orders table|");
    expect(seen({ ...over, selectedEdge: "e" })).toContain("|1 arrow carries no traffic|");
  });

  it("are no pass when nothing is connected, and lead back to the drawing", () => {
    const over = { test: tested(answer("could_not_check_everything", [], { unconnected: ["app", "table"] })) };
    expect(seen(over)).toBe("|Nothing is connected yet|Draw an arrow from one service to another, then test again.|Go to the drawing|[+Good to know (1)]|");
  });

  it("never read a path that ends at a looked-up name as working", () => {
    const journeys = [{ id: "web", name: "Shop name", path: ["internet", "app"], protocol: "tcp", port: 443, criticality: "" }];
    const flow = { JourneyID: "web", Flows: true, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "" };
    const r = answer("could_not_check_everything", [connection("works")], { journeys: [flow], journey_notes: [{ journey_id: "web", reason: "The last step is app: this step only looks up a name, so no traffic was checked there." }] });
    const t = all({ journeys, test: tested(r) });
    expect(t).toContain("|Works, as far as Preflight can check|Every arrow works. What stays open is under Traffic and load.|");
    expect(t).toContain("Shop name|Couldn't check|The last step is App: this step only looks up a name, so no traffic was checked there.");
    expect(markup({ journeys, test: tested(r) })).toContain('data-testid="journey-web" data-status="unknown"');
    // The server's answer today: not decided, at the lookup itself.
    const lookup = { From: "internet", To: "app", Allowed: false, NotAssessable: true, GroupIndex: 1, Reason: "", Step: "name_lookup" };
    const undecided = tested({ ...r, journeys: [{ ...flow, Flows: false, NotAssessable: true, BlockedAt: "app", BlockedReason: "Couldn't check app: a DNS record is only looked up", Hops: [lookup] }] });
    expect(all({ journeys, test: undecided })).toContain("Shop name|Couldn't check|The last step is App: this step only looks up a name, so no traffic was checked there.");
  });

  it("do not ask for a name or a region: the test does not need them", () => {
    const small = answer("problems_found", [noWay], { version_number: 0, assessment: { status: "workload_incomplete", missing: ["name", "regions"], guidance: ["Give the workload a name."] } });
    expect(seen({ test: tested(small) })).not.toMatch(/workload|region|name/i);
  });

  it("lead back to the drawing, with what it still needs, when nothing can be tried on it", () => {
    const small = answer("all_connections_work", [connection("works")], { version_number: 0, assessment: { status: "too_small", missing: ["entry_point"], guidance: ["Add an entry point (a DNS record or a load balancer)."] } });
    expect(seen({ test: tested(small) })).toContain("|Everything works|To see what breaks, the design needs more. Add an entry point (a DNS record or a load balancer).|Go to the drawing|");
    expect(seen({ test: tested(small) })).not.toContain("See what breaks");
  });

  it("show nothing of an earlier design", () => {
    expect(seen({ test: tested(answer("all_connections_work", [connection("works")])), stale: true })).toBe("|Design changed. Test again.|");
  });

  it("have what the server refuses in the same shape, each with the way to it", () => {
    const failed = { inputKey: "key", refused: "drawing" as const, message: "Put this right in the drawing, then test again.", problems: [{ id: "app", text: "App: it is in no subnet." }, { id: "gone-1", text: "gone-1: it is in no subnet." }] };
    expect(seen({ failed })).toBe("|2 things to fix|App: it is in no subnet.|Open App|gone-1: it is in no subnet.|Go to the drawing|");
    expect(seen({ failed: { inputKey: "key", refused: "workload", message: "The budget must be a number." } })).toBe("|1 thing to fix|The budget must be a number.|Open Traffic and limits|");
  });

  it("read as not checked when the server gave no answer, with a way to try again", () => {
    expect(seen({ failed: { inputKey: "key", message: "The server did not answer." } })).toBe("|Couldn't check just now|The server did not answer.|Retry|");
    const t = all({ journeys: [{ id: "web", name: "Checkout", path: ["internet", "app"], protocol: "tcp", port: 443, criticality: "" }],
      test: tested(answer("all_connections_work", [connection("works")], { journeys: [{ JourneyID: "web", Flows: true, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "" }] }), { loadError: { message: "The server did not answer." } }) });
    expect(t).toContain("Load and response time: couldn't check just now|The server did not answer.|Retry");
  });

  it("list every step of a traffic path, the ones after the stop as not checked", () => {
    const journeys = [{ id: "web", name: "Checkout", path: ["internet", "app", "aws_db_instance.db"], protocol: "tcp", port: 443, criticality: "" }];
    const flow = { JourneyID: "web", Flows: false, NotAssessable: true, ReachedByGroup: [], BlockedAt: "app", BlockedReason: "Couldn't check app: the network traffic of app is not modelled",
      Hops: [{ From: "internet", To: "app", Allowed: false, NotAssessable: true, GroupIndex: 1, Reason: "", Network: "could_not_check" as const, NetworkReason: "the network traffic of app is not modelled" }] };
    const t = all({ journeys, test: tested(answer("could_not_check_everything", [connection("works")], { journeys: [flow] })) });
    expect(t).toContain("Checkout|Couldn't check|At App: the network traffic of App is not modelled.|Internet clients → App → Orders database|Follow");
    expect(t).toContain("App → Orders database|Not checked, because the check stopped before this step.");
  });
});
