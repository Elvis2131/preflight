import { describe, expect, it } from "vitest";
import { arrange, arrangeServices, openView, switchView } from "./arrange";
import { boxesUnder, CONTAINER_SIZE, overlaps, rectOf } from "./containment";
import { summaryOf } from "./placement";
import { serialize } from "./serialize";
import { templateToCanvasState } from "./templateLoader";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";
import { visibleServiceNodes } from "./serviceConfiguration";
import type { CanvasDocument } from "./types";

const files = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
const never = () => false;
const part = (id: string, serviceID: string, nodeType: ServiceNode["data"]["nodeType"], x = 0, y = 0): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : {}), data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const line = (source: string, target: string, edgeType: "routes_to" | "contained_in"): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType } });

const nodes = [part("name", "aws_route53_record", "dns"), part("lb", "aws_lb", "load_balancer"), part("app", "aws_instance", "compute"), part("table", "aws_dynamodb_table", "managed_database"), part("rules", "aws_security_group", "network_boundary")];
const edges = [line("name", "lb", "routes_to"), line("lb", "app", "routes_to"), line("app", "table", "routes_to")];
const at = (list: ServiceNode[]) => list.map((n) => [n.id, n.position]);

describe("Arrange without a network on the drawing", () => {
  it("follows the arrows from top to bottom, with the parts put there by hand beside the services", () => {
    const arranged = arrangeServices(nodes, edges), y = (id: string) => arranged.find((n) => n.id === id)!.position.y;
    expect(["name", "lb", "app", "table"].map(y)).toEqual([0, 190, 380, 570]);
    for (const a of arranged) for (const b of arranged) if (a.id < b.id) expect(overlaps(rectOf(a), rectOf(b)), `${a.id} on ${b.id}`).toBe(false);
    expect(serialize(arranged, edges)).toEqual(serialize(nodes, edges));
    expect(at(arrangeServices(arranged, edges))).toEqual(at(arranged));
  });

  it("does not hang on arrows that go round in a circle", () => {
    const circle = arrangeServices(nodes.slice(1, 3), [line("lb", "app", "routes_to"), line("app", "lb", "routes_to")]);
    expect(circle[0].position).not.toEqual(circle[1].position);
  });

  it("does not move or resize a network that is not on the drawing", () => {
    const hidden = [...nodes, part("vpc", "aws_vpc", "network_boundary", 10, 20)];
    expect(arrange(hidden, edges, false, never).at(-1)).toBe(hidden.at(-1));
  });
});

describe("the two views of one design", () => {
  it.each(Object.entries(files))("%s: showing and hiding the network never changes the design, and each view comes back as it was", (_, canvas) => {
    const { nodes: loaded, edges: links } = templateToCanvasState({ canvas, layout: {} }), doc = serialize(loaded, links);
    const opened = openView(loaded, links, false, never);
    expect(opened.network).toBe(false);
    const shown = switchView(opened.nodes, links, true, never), hidden = switchView(shown, links, false, never), again = switchView(hidden, links, true, never);
    for (const list of [opened.nodes, shown, hidden, again]) expect(serialize(list, links)).toEqual(doc);
    const seen = (list: ServiceNode[], network: boolean) => at(visibleServiceNodes(list, network));
    expect(seen(hidden, false)).toEqual(seen(opened.nodes, false));
    expect(seen(again, true)).toEqual(seen(shown, true));
    expect(openView(loaded, links, true, never).network).toBe(true);
  });

  it("a card across two subnets does not say so in words, not before it is measured and not because a line makes it higher", () => {
    const small = [part("vpc", "aws_vpc", "network_boundary"), part("web-a", "aws_subnet", "network_boundary"), part("web-b", "aws_subnet", "network_boundary"), part("entry", "aws_lb", "load_balancer")];
    const both = [line("web-a", "vpc", "contained_in"), line("web-b", "vpc", "contained_in"), line("entry", "web-a", "contained_in"), line("entry", "web-b", "contained_in")];
    const drawn = openView(small, both, true, never).nodes, says = (n: ServiceNode) => summaryOf(n, { nodes: drawn, edges: both }, drawn, true, never)?.place;
    expect(says(drawn[3])).toBeUndefined();
    for (const height of [63, 99, 135]) expect(says({ ...drawn[3], measured: { width: 220, height } }), String(height)).toBeUndefined();
    expect(says({ ...drawn[3], position: { x: drawn[3].position.x, y: 2000 } })).toBe("In web-a and web-b");
  });

  it("puts a service where the design says when its place changed while the network was hidden", () => {
    const small = [part("vpc", "aws_vpc", "network_boundary"), part("a", "aws_subnet", "network_boundary", 20, 60), part("b", "aws_subnet", "network_boundary", 304, 60), part("app", "aws_instance", "compute", 36, 106)];
    const inA = [line("a", "vpc", "contained_in"), line("b", "vpc", "contained_in"), line("app", "a", "contained_in")], inB = [...inA.slice(0, 2), line("app", "b", "contained_in")];
    const hidden = switchView(small, inA, false, never);
    expect(at(hidden)).toEqual(at(small)); // hiding the network for the first time moves nothing
    const shown = switchView(hidden, inB, true, never);
    expect(boxesUnder(shown[3], shown).subnets).toEqual(["b"]);
    const fresh = switchView([...hidden, part("new", "aws_lb", "load_balancer")], inA, true, never);
    expect(boxesUnder(fresh[4], fresh)).toEqual({ subnets: [], vpc: null });
  });

  it("moves nothing when the design has no VPC and no subnet to show", () => {
    const placed = nodes.map((n, i) => ({ ...n, position: { x: i * 300, y: 40 } }));
    expect(at(switchView(placed, edges, true, never))).toEqual(at(placed));
    expect(at(switchView(switchView(placed, edges, false, never), edges, true, never))).toEqual(at(placed));
  });
});
