import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { CheckedConnection, ConnectionVerdict, DerivedConnection, DesignTestResponse, HopStatus } from "./api";
import { TestResults, type TestResultsProps } from "./TestResults";
import type { DesignTest } from "./useDesignTest";

const names = (id: string) => ({ "aws_db_instance.db": "Orders database", table: "Orders table", app: "App", internet: "Internet clients" })[id] ?? id;
const nothing = () => {};
const provenance = { kind: "derived", source: "core/design_check" } as CheckedConnection["provenance"];
const connection = (status: HopStatus, over: Partial<CheckedConnection> = {}): CheckedConnection => ({
  edge_id: `${status}-1`, from: "app", to: "aws_db_instance.db", status, reason: "", provenance,
  check: { verdict: "possible", reason: "Code you run can reach a database.", provenance }, network: { answer: "open", reason: "the routes let it through" }, ...over,
});
const answer = (status: DesignTestResponse["status"], connections: CheckedConnection[], over: Partial<DesignTestResponse> = {}): DesignTestResponse => {
  const counts = { works: 0, makes_sense_network_not_checked: 0, blocked: 0, no_documented_way: 0, not_supported: 0, could_not_check: 0 };
  for (const c of connections) counts[c.status]++;
  return { session_id: "s", version_number: 1, reused_version: false, status, counts, connections, paths: [], not_checked_as_traffic: [], unconnected: [], journeys: [], provenance, ...over };
};
const tested = (result: DesignTestResponse, over: Partial<DesignTest> = {}): DesignTest => ({ inputKey: "key", result, simulation: null, ...over });
const markup = (over: Partial<TestResultsProps>) => renderToStaticMarkup(<TestResults test={null} failed={null} stale={false} busy={false} empty={false} journeys={[]} names={names}
  typeName={() => "Reads / writes data"} shownEdges={new Set(["works-1", "no_documented_way-1", "makes_sense_network_not_checked-1"])} selectedEdge={null} picked={false}
  onSelectEdge={nothing} onTest={nothing} onOpenConnection={nothing} drawnAnswer={() => undefined} onAccept={async () => {}} onWithdraw={async () => {}} onStatePort={nothing} onStateSetting={nothing} onOpenWorkload={nothing} onDraw={nothing} onOpenSettings={nothing} onBreak={nothing} onFollow={nothing} {...over} />);
// What is read without opening Details.
const text = (over: Partial<TestResultsProps>) => markup(over).replace(/<details class="simulation-diagnostics">[\s\S]*?<\/details>/g, "").replace(/<[^>]+>/g, "|").replace(/\|+/g, "|").replace(/&#x27;/g, "'").replace(/&quot;/g, '"');

const noWay = connection("no_documented_way", { from: "aws_db_instance.db", to: "table", network: { answer: "not_reached", reason: "not checked, because the connection itself is the problem" },
  check: { verdict: "no_documented_path", reason: "We found no documented way for this", fix: "Put a function between them.", provenance, evidence: [{ url: "https://docs.aws.amazon.com/rds.html", quote: "Amazon RDS sends events to SNS.", checked: "2026-12-25" }] } });

describe("test results", () => {
  it("go from an answer that is not a yes to the settings of its two services", () => {
    const row = (c: CheckedConnection) => markup({ test: tested(answer("problems_found", [c])), selectedEdge: c.edge_id });
    expect(row(connection("could_not_check"))).toContain("Settings of App</button>");
    expect(row(connection("could_not_check"))).toContain("Settings of Orders database</button>");
    expect(row(connection("works"))).not.toContain("Settings of");
  });

  it("list what is wrong with a refused drawing, each with the way to it", () => {
    const failed = { inputKey: "key", refused: "drawing" as const, message: "Put this right in the drawing, then test again.", problems: [{ id: "app", text: "App: it is in no subnet." }, { id: "gone-1", text: "gone-1: it is in no subnet." }] };
    expect(text({ failed })).toContain("App: it is in no subnet.");
    expect(markup({ failed })).toContain("Settings of App</button>");
    expect(markup({ failed })).not.toContain("Settings of gone-1");
  });

  it("say what to do before anything was tested, and why an empty canvas has no answer", () => {
    expect(text({ empty: true })).toContain("There is nothing to test yet.");
    expect(text({})).toContain("Not tested yet.");
    expect(text({ busy: true })).toBe("|Testing…|");
  });

  it("show both answers, what to do and the AWS page for the open connection, with no ids", () => {
    const t = text({ test: tested(answer("problems_found", [connection("works"), noWay])), selectedEdge: "no_documented_way-1" });
    expect(t).toContain("1 connection has no documented way. 1 works.");
    expect(t.indexOf("Orders database → Orders table")).toBeLessThan(t.indexOf("App → Orders database"));
    for (const words of ["What to do|Put a function between them.", "Does it make sense?|No documented way", "Is the network open?|Not checked", "Amazon RDS sends events to SNS.", "Checked 25 Dec 2026", "Open connection"]) expect(t).toContain(words);
    expect(t).not.toMatch(/aws_db_instance|no_documented|not_reached|works-1/);
  });

  it("let the reader say what decides an answer or a port, for the end it belongs to", () => {
    const engine = { end: "target" as const, service_id: "aws_db_instance", key: "engine", label: "engine", values: [{ value: "postgres", label: "PostgreSQL" }] };
    const signIn = { end: "source" as const, service_id: "aws_msk_cluster", key: "client_authentication", label: "sign-in", values: [{ value: "iam", label: "IAM", verdict: "possible" as const }] };
    const port = connection("makes_sense_network_not_checked", { network: { answer: "could_not_check", step: "port", reason: "Which port? AWS uses 5432 for PostgreSQL. Say which engine Orders database runs." }, port: { source: "unknown", provenance, missing_settings: [engine] } });
    const t = text({ test: tested(answer("could_not_check_everything", [port])), selectedEdge: "makes_sense_network_not_checked-1" });
    expect(t).toContain("Port number");
    expect(t).toContain("|Or say what decides it|Engine of Orders database|Not stated|PostgreSQL|");
    const use = connection("could_not_check", { check: { verdict: "not_assessable", reason: "It depends on the sign-in.", missing_settings: [signIn], provenance } });
    expect(text({ test: tested(answer("could_not_check_everything", [use])), selectedEdge: "could_not_check-1" })).toContain("|Settings that decide the answer|Sign-in of App|Not stated|IAM · Makes sense|");
  });

  it("offer each answer that is there as a filter", () => {
    const t = text({ test: tested(answer("problems_found", [connection("works"), noWay])) });
    expect(t).toContain("|All 2|No documented way 1|Works 1|");
    expect(t).not.toContain("Blocked");
  });

  it("keep an accepted warning a warning", () => {
    const accepted = { ...noWay, accepted: { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Our own bridge does this.", against_version: 1 } };
    const m = markup({ test: tested(answer("problems_found", [accepted])), selectedEdge: "no_documented_way-1" });
    expect(m).toContain('data-tone="warn"');
    expect(m).not.toContain('data-tone="ok"');
    const t = text({ test: tested(answer("problems_found", [accepted])), selectedEdge: "no_documented_way-1" });
    expect(t).toContain("No documented way (accepted by Ada)");
    expect(t).toContain("Our own bridge does this. It is still a warning.");
    const path = { nodes: ["aws_db_instance.db", "table"], status: "no_documented_way" as const, stopped_at: "table", provenance };
    const paths = (c: CheckedConnection) => text({ test: tested(answer("problems_found", [c], { paths: [path] })) }).split("|Paths|")[1];
    expect(paths(accepted)).toContain("No documented way (accepted by Ada)");
    expect(paths(noWay)).not.toContain("accepted");
  });

  it("offer to accept a warning, and only a warning", () => {
    const drawn = (verdict: ConnectionVerdict, over: Partial<DerivedConnection> = {}): DerivedConnection => ({ edge_id: "e", from: "a", to: "b", finding_id: "f", check: { verdict, reason: "", provenance }, ...over });
    const row = (c: CheckedConnection, d?: DerivedConnection) => text({ test: tested(answer("problems_found", [c])), selectedEdge: c.edge_id, drawnAnswer: () => d });
    expect(row(noWay, drawn("no_documented_path"))).toContain("Drawn as “Reads / writes data”.|Settings of Orders database|Settings of Orders table|Open connection|Accept this warning…|AWS pages (1)");
    expect(row(noWay)).not.toContain("Accept this warning");
    expect(row(connection("not_supported"), drawn("not_supported"))).not.toContain("Accept this warning");
    const accepted = { accepted_by: "Ada", finding_id: "f", accepted_at: "2026-12-25T10:00:00Z", reason: "Ours.", against_version: 1 };
    expect(row({ ...noWay, accepted }, drawn("no_documented_path", { accepted }))).not.toContain("Accept this warning");
  });

  it("never read a path that ends at a looked-up name as working", () => {
    const journeys = [{ id: "web", name: "Shop name", path: ["internet", "app"], protocol: "tcp", port: 443, criticality: "" }];
    const flow = { JourneyID: "web", Flows: true, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "" };
    const r = answer("could_not_check_everything", [connection("works")], { journeys: [flow], journey_notes: [{ journey_id: "web", reason: "The last step is app: this step only looks up a name, so no traffic was checked there." }] });
    const t = text({ journeys, test: tested(r) });
    expect(t).toContain("1 connection works. 1 traffic path you described couldn't be checked.");
    expect(t).toContain("Shop name|Couldn't check|The last step is App: this step only looks up a name, so no traffic was checked there.");
    expect(markup({ journeys, test: tested(r) })).toContain('data-testid="journey-web" data-status="unknown"');
    // The server's answer today: not decided, at the lookup itself. The note says what to add, and the path counts once.
    const lookup = { From: "internet", To: "app", Allowed: false, NotAssessable: true, GroupIndex: 1, Reason: "", Step: "name_lookup" };
    const undecided = tested({ ...r, journeys: [{ ...flow, Flows: false, NotAssessable: true, BlockedAt: "app", BlockedReason: "Couldn't check app: a DNS record is only looked up", Hops: [lookup] }] });
    expect(text({ journeys, test: undecided })).toContain("Shop name|Couldn't check|The last step is App: this step only looks up a name, so no traffic was checked there.");
    expect(text({ journeys, test: undecided })).toContain("1 connection works. 1 traffic path you described couldn't be checked.");
  });

  it("ask for the port when that is all that is missing", () => {
    const c = connection("makes_sense_network_not_checked", { port: { source: "unknown", provenance }, network: { answer: "could_not_check", step: "port", reason: "not checked, because no port is known" } });
    expect(text({ test: tested(answer("could_not_check_everything", [c])), selectedEdge: "makes_sense_network_not_checked-1" })).toContain("Port number|");
  });

  it("keep what else an arrow can stand for out of the way of an answer, and with a warning", () => {
    const hint = "This arrow can also stand for events.";
    const row = (c: CheckedConnection) => text({ test: tested(answer("problems_found", [{ ...c, check: { ...c.check!, hint } }])), selectedEdge: c.edge_id });
    expect(row(connection("works", { check: { verdict: "possible", reason: "", provenance } }))).toContain(`Other uses of this arrow|${hint}`);
    expect(row(noWay)).toContain(hint);
    expect(row(noWay)).not.toContain("Other uses of this arrow");
  });

  it("say what this connection is for would settle it, when the ways to use it get different answers", () => {
    const c = connection("makes_sense_network_not_checked", { network: { answer: "could_not_check", step: "connection_opener", reason: "this connection can work in more than one way, and the network answer differs" } });
    const t = text({ test: tested(answer("could_not_check_everything", [c])), selectedEdge: "makes_sense_network_not_checked-1" });
    expect(t).toContain("The network answer depends on what this connection is for, and the design does not say.");
    expect(t).toContain("Say what this connection is for. Open the connection to choose.");
  });

  it("still show the connections of a design that is too small, and name what is missing with the way to it", () => {
    const small = answer("problems_found", [noWay], { version_number: 0, assessment: { status: "too_small", missing: ["entry_point", "name"], guidance: ["Add an entry point.", "Give the workload a name."] } });
    const t = text({ test: tested(small) });
    expect(t).toContain("1 connection has no documented way.");
    expect(t).toContain("The connections are checked. To see what breaks, this design needs more:|Add an entry point.|Give the workload a name.");
    expect(t).toContain("Go to the drawing|Open Workload");
    expect(t).not.toContain("See what breaks");
  });

  it("show nothing of an earlier design", () => {
    const t = text({ test: tested(answer("all_connections_work", [connection("works")])), stale: true });
    expect(t).toBe("|Design changed. Test again.|");
  });

  it("read as not checked when the server gave no answer, with a way to try again", () => {
    expect(text({ failed: { inputKey: "key", message: "The server did not answer." } })).toBe("|Couldn't check just now|The server did not answer.|Retry|");
    expect(text({ failed: { inputKey: "key", refused: "workload", message: "The budget must be a number." } })).toContain("This design could not be tested|The budget must be a number.|Open Workload");
    const t = text({ journeys: [{ id: "web", name: "Checkout", path: ["internet", "app"], protocol: "tcp", port: 443, criticality: "" }],
      test: tested(answer("all_connections_work", [connection("works")], { journeys: [{ JourneyID: "web", Flows: true, Hops: [], ReachedByGroup: [], BlockedAt: "", BlockedReason: "" }] }), { loadError: { message: "The server did not answer." } }) });
    expect(t).toContain("Load and response time: couldn't check just now|The server did not answer.|Retry");
  });

  it("list every step of a traffic path, the ones after the stop as not checked", () => {
    const journeys = [{ id: "web", name: "Checkout", path: ["internet", "app", "aws_db_instance.db"], protocol: "tcp", port: 443, criticality: "" }];
    const flow = { JourneyID: "web", Flows: false, NotAssessable: true, ReachedByGroup: [], BlockedAt: "app", BlockedReason: "Couldn't check app: the network traffic of app is not modelled",
      Hops: [{ From: "internet", To: "app", Allowed: false, NotAssessable: true, GroupIndex: 1, Reason: "", Network: "could_not_check" as const, NetworkReason: "the network traffic of app is not modelled" }] };
    const t = text({ journeys, test: tested(answer("could_not_check_everything", [connection("works")], { journeys: [flow] })) });
    expect(t).toContain("Checkout|Couldn't check|At App: the network traffic of App is not modelled.|Internet clients → App → Orders database|Follow");
    expect(t).toContain("App → Orders database|Not checked, because the check stopped before this step.");
  });

  it("say when the list of paths was cut short, and what the test left out", () => {
    const t = text({ test: tested(answer("could_not_check_everything", [connection("works")], {
      paths: [{ nodes: ["app", "aws_db_instance.db"], status: "works" }], paths_truncated: { shown: 1, reason: "the design draws more paths than are listed" } as DesignTestResponse["paths_truncated"],
      not_checked_as_traffic: [{ edge_id: "e", from: "app", to: "table", type: "depends_on", reason: "the arrow says that app depends on table, not that traffic flows" }], unconnected: ["table"] })) });
    expect(t).toContain("The design draws more paths than are listed.");
    expect(t).toContain("Not checked as traffic|App → Orders table|The arrow says that App depends on Orders table, not that traffic flows.");
    expect(t).toContain("Not connected to anything|Orders table");
  });
});
