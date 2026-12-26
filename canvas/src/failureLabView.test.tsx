import type { Edge, Node } from "@xyflow/react";
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ConnectionUnderFault, SimulateResponse } from "./api";
import { FailureLab, type FailureLabProps } from "./FailureLab";
import type { CanvasEdgeData, CanvasNodeData } from "./types";

const NAMES: Record<string, string> = { lb: "Load balancer", app: "App cluster", db: "Orders database", rt: "Private routes" };
const names = (id: string) => NAMES[id] ?? id;
const node = (id: string, nodeType: CanvasNodeData["nodeType"], extra: Partial<CanvasNodeData> = {}): Node<CanvasNodeData> => ({ id, position: { x: 0, y: 0 }, data: { nodeType, label: names(id), capability: {}, ...extra } });
const nodes = [node("s1", "network_boundary", { serviceID: "aws_subnet", availabilityZone: "eu-west-1a" }), node("rt", "network_boundary", { serviceID: "aws_route_table" }), node("lb", "load_balancer"), node("app", "compute"), node("db", "managed_database")];
const provenance = { kind: "derived", source: "core/fault_connections" } as ConnectionUnderFault["provenance"];
const result: SimulateResponse = {
  journeys: [], flow_detail: [], load: [], severed_paths: ["db"], cascade: ["db"], verdict: { state: "assessed", value: "degraded" }, capacity: { state: "assessed", value: 500 },
  connections: [
    { edge_id: "1", from: "lb", to: "app", status: "flows_before_and_after", provenance },
    { edge_id: "2", from: "app", to: "db", status: "broken_by_fault", reason: "Blocked at db: it is lost in this fault", provenance },
  ],
};
const tried = { faults: [{ type: "node_loss", target: "db" }], result };
const show = (over: Partial<FailureLabProps> = {}) => renderToStaticMarkup(<FailureLab sessionID="s" nodes={nodes} edges={[] as Edge<CanvasEdgeData>[]} regions={["eu-west-1"]} busy={false} picked={null} tried={null} stale={false} failed={null}
  onRun={() => {}} onClear={() => {}} onDraw={() => {}} onTest={() => {}} onOpenWorkload={() => {}} onRerunAll={() => {}} onOpenSettings={() => {}} results={null} resultsVersion={null} labelForNode={names} journeyLabel={(id) => id} {...over} />);
// What is on the screen while nothing is unfolded.
const seen = (m: string) => { let was; do { was = m; m = m.replace(/<details(?:(?!<details)[\s\S])*?<\/details>/g, ""); } while (m !== was); return m.replace(/<[^>]+>/g, "|").replace(/\|+/g, "|").replace(/&#x27;/g, "'"); };
const buttons = (m: string) => [...m.matchAll(/<button([^>]*)>([\s\S]*?)<\/button>/g)].map(([, attrs, text]) => ({ attrs, text: text.replace(/<[^>]+>/g, "") }));

describe("See what breaks", () => {
  it("asks one thing: pick what fails. One press each, the likely ones first, and one main button", () => {
    const m = show();
    expect(seen(m)).toBe("|What if something fails?|Press one to see what still works. Your design stays as it is.|Lose zone eu-west-1a|Orders database stops|App cluster stops|Load balancer stops|Lose region eu-west-1|");
    expect(buttons(m).filter((b) => b.attrs.includes("primary-action")).map((b) => b.text)).toEqual(["Lose zone eu-west-1a"]);
  });

  it("folds the unlikely ones and the combinations away", () => {
    const m = show();
    expect(m).toMatch(/<summary>More that can fail \(1\)<\/summary>[\s\S]*Private routes stops/);
    expect(m).toContain("<summary>Several at once</summary>");
  });

  it("puts the service that is selected on the drawing first, also an unlikely one", () => {
    expect(buttons(show({ picked: "app" }))[0]).toMatchObject({ text: "App cluster stops", attrs: expect.stringContaining("primary-action") });
    expect(buttons(show({ picked: "rt" }))[0].text).toBe("Private routes stops");
    expect(show({ picked: "rt" })).not.toContain("More that can fail");
  });

  it("answers in one sentence with what still works, and says which failure it was", () => {
    const t = seen(show({ tried }));
    expect(t).toMatch(/^\|Orders database stops\|Part of the design stops\|Load balancer → App cluster still works\.\|/);
    expect(t).toContain("|Stops|Orders database is lost in this failure.|App cluster → Orders database|");
    // What to press next is there, and the one that is shown is marked.
    const m = show({ tried });
    expect(buttons(m).find((b) => b.text === "Orders database stops")!.attrs).toContain('aria-pressed="true"');
    expect(buttons(m).filter((b) => b.attrs.includes("primary-action"))).toHaveLength(1);
    expect(t).toContain("|Try another|");
  });

  it("keeps what could not be checked apart, once and calmly", () => {
    const m = show({ tried: { ...tried, result: { ...result, severed_paths: [], verdict: { state: "assessed", value: "unaffected" }, connections: [result.connections![0], { ...result.connections![1], status: "not_assessable", reason: "it depends on rt" }] } } });
    expect(seen(m)).toContain("|Nothing stops, as far as Preflight can check|");
    // Whether it is the design or Preflight that leaves it open is what Test says, with what to do about it.
    expect(seen(m)).toContain("|Preflight couldn't check 1 connection under this failure.|");
    expect(m).toMatch(/<summary>Which, and why<\/summary>[\s\S]*It depends on Private routes\.[\s\S]*App cluster → Orders database/);
    // The part that leaves it open is where it can be said, so its settings are one press away. Test has nothing on it.
    expect(m).not.toContain("Test says what you can do");
    expect(buttons(m).filter((b) => b.text.startsWith("Settings of")).map((b) => b.text)).toEqual(["Settings of Private routes"]);
  });

  it("folds everything that is not the answer into one place", () => {
    const m = show({ tried, traffic: <p>the load</p>, more: <p>the rest</p> });
    expect(seen(m)).not.toMatch(/the load|the rest/);
    expect(m).toMatch(/<summary>More about this<\/summary>[\s\S]*Still works[\s\S]*Traffic and load[\s\S]*the load[\s\S]*the rest/);
  });

  it("leads to the field when the server refused something that was typed", () => {
    const m = show({ failed: { message: "Availability needs a number.", refused: true, field: "limits" } });
    expect(seen(m)).toContain("|Availability needs a number.|");
    expect(buttons(m).filter((b) => b.attrs.includes("primary-action")).map((b) => b.text)).toEqual(["Open Traffic and limits"]);
  });

  it("never shows an answer for an earlier design", () => {
    const t = seen(show({ stale: true }));
    expect(t).toContain("|The design has changed. Press a failure again.|");
    expect(t).not.toContain("still works.");
  });

  it("a design the server refuses says why in the server's words, with the way back", () => {
    const m = show({ failed: { message: "This design is too small to check. Add an entry point.", refused: true } });
    expect(seen(m)).toContain("|Preflight can't try a failure on this design yet|This design is too small to check. Add an entry point.|Go to the drawing|");
    expect(buttons(m)).toHaveLength(1);
    expect(seen(show({ failed: { message: "Couldn't reach the server.", refused: false } }))).toContain("|Couldn't check just now|Couldn't reach the server. Press the failure again.|");
  });

  it("a drawing that can't be built leads to Test, which has the repairs", () => {
    const m = show({ failed: { message: "invalid placement (1 violation(s)): [PLACE-ALB-TWO-AZS] aws_lb.web: an Application Load Balancer needs subnets in at least two Availability Zones", refused: true, unbuildable: true } });
    expect(seen(m)).toBe("|Preflight can't try a failure on this design yet|Part of it can't be built the way it is drawn. Test shows what to fix.|Show what to fix|");
    expect(buttons(m)).toHaveLength(1);
  });

  it("with nothing drawn there is one button, and it leads to the drawing", () => {
    const m = show({ nodes: [] });
    expect(seen(m)).toBe("|What if something fails?|There is nothing that can fail yet. Draw a service first.|Go to the drawing|");
    expect(buttons(m)).toHaveLength(1);
  });

  it("shows at most six likely ones at once", () => {
    const many = [...nodes, ...["a", "b", "c", "d"].map((id) => node(id, "compute"))];
    const m = show({ nodes: many });
    expect(seen(m).match(/ stops\||Lose /g)).toHaveLength(6);
    expect(m).toContain("<summary>More that can fail (4)</summary>");
  });
});
