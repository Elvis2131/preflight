import { describe, expect, it } from "vitest";
import { arrange, arrangedWith, arrangeServices, openView, switchView } from "./arrange";
import { boxesUnder, containerRank, CONTAINER_SIZE, overlaps, rectOf } from "./containment";
import { summaryOf } from "./placement";
import type { PartPlace } from "./projects";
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

describe("a drawing that got something new", () => {
  const zone = (id: string, az: string) => { const n = part(id, "aws_subnet", "network_boundary"); return { ...n, data: { ...n.data, availabilityZone: az } }; };
  // Drawn as public, private and database: the order of the alphabet is another one.
  const boxes = [part("vpc", "aws_vpc", "network_boundary"), zone("Public A", "a"), zone("Public B", "b"), zone("Private A", "a"), zone("Private B", "b"), zone("Database A", "a"), zone("Database B", "b")];
  const inVPC = boxes.slice(1).map((n) => line(n.id, "vpc", "contained_in"));
  const before = { nodes: openView(boxes, inVPC, true, never).nodes, edges: inVPC };
  const next = { nodes: [...before.nodes, part("app", "aws_instance", "compute", 900, 900)], edges: [...inVPC, line("app", "Private B", "contained_in")] };
  const row = (list: ServiceNode[]) => ["Public", "Private", "Database"].map((kind) => ["A", "B"].map((z) => rectOf(list.find((n) => n.id === `${kind} ${z}`)!)));

  it("keeps its rows in line, in the order they were drawn, when nobody moved anything by hand", () => {
    const laid = arrangedWith(next, before, never)!;
    for (const [a, b] of row(laid)) expect([a.y, a.h]).toEqual([b.y, b.h]);
    const tops = row(laid).map(([a]) => a.y);
    expect(tops).toEqual([...tops].sort((a, b) => a - b));
    expect(boxesUnder(laid.find((n) => n.id === "app")!, laid).subnets).toEqual(["Private B"]);
    expect(arrangedWith(next, { ...before, nodes: laid.filter((n) => n.id !== "app") }, never), "its rows are higher now than without the service").toBeNull();
  });

  it("has a database of two zones under the server that writes to it, in the same row of subnets", () => {
    const flow = [...inVPC, line("app", "Private A", "contained_in"), line("db", "Private A", "contained_in"), line("db", "Private B", "contained_in"), line("app", "db", "routes_to")];
    const y = (id: string) => arrange([...boxes, part("db", "aws_db_instance", "managed_database"), part("app", "aws_instance", "compute")], flow, true, never).find((n) => n.id === id)!.position.y;
    expect(y("app")).toBeLessThan(y("db"));
  });

  it("keeps what was put there first on top while no arrow says who calls whom", () => {
    const inBoxes = [...inVPC, line("app", "Private A", "contained_in"), line("db", "Private A", "contained_in"), line("db", "Private B", "contained_in")];
    const app = part("app", "aws_instance", "compute"), db = part("db", "aws_db_instance", "managed_database");
    const order = (services: ServiceNode[], edges = inBoxes) => arrange([...boxes, ...services], edges, true, never).filter((n) => services.some((s) => s.id === n.id)).sort((a, b) => a.position.y - b.position.y).map((n) => n.id);
    expect(order([app, db])).toEqual(["app", "db"]);
    expect(order([db, app])).toEqual(["db", "app"]);
    expect(order([db, app], [...inBoxes, line("app", "db", "routes_to")]), "an arrow decides").toEqual(["app", "db"]);
  });

  it("is left as it is when somebody moved a part", () => {
    const moved = before.nodes.map((n) => n.id === "Public A" ? { ...n, position: { x: n.position.x + 5, y: n.position.y } } : n);
    expect(arrangedWith(next, { ...before, nodes: moved }, never)).toBeNull();
  });

  it("is left as it is without a VPC or a subnet on it", () => {
    expect(arrangedWith({ nodes, edges }, { nodes: nodes.slice(1), edges: [] }, never)).toBeNull();
  });
});

describe("a template that says where everything stands with the network", () => {
  const layouts = import.meta.glob<Record<string, PartPlace>>("../../golden/templates/*/layout.json", { eager: true, import: "default" });
  const own = Object.keys(files).filter((path) => Object.values(layouts[path.replace("canvas", "layout")]).some((p) => p.network_x !== undefined));
  it("is there", () => expect(own.map((path) => path.split("/").at(-2))).toEqual(["fleet-tracking"]));

  it.each(own)("%s is drawn like that, whichever view it opens in", (path) => {
    const layout = layouts[path.replace("canvas", "layout")], { nodes: loaded, edges: links } = templateToCanvasState({ canvas: files[path], layout });
    const direct = openView(loaded, links, true, never).nodes, later = switchView(openView(loaded, links, false, never).nodes, links, true, never);
    for (const list of [direct, later]) {
      const drawn = visibleServiceNodes(list, true, links);
      for (const n of drawn) {
        expect(n.position, n.id).toEqual({ x: layout[n.id].network_x, y: layout[n.id].network_y });
        if (containerRank(n.data.serviceID) > 0) continue;
        const inside = links.filter((e) => e.source === n.id && e.data?.edgeType === "contained_in" && e.target.startsWith("aws_subnet.")).map((e) => e.target).sort();
        expect(boxesUnder(n, list).subnets.sort(), `${n.data.label} lies over the subnets it is in`).toEqual(inside);
      }
      const cards = drawn.filter((n) => containerRank(n.data.serviceID) === 0);
      for (const a of cards) for (const b of cards) if (a.id < b.id) expect(overlaps(rectOf(a), rectOf(b)), `${a.id} on ${b.id}`).toBe(false);
    }
    expect(switchView(direct, links, false, never).filter((n) => layout[n.id].service_x !== undefined).map((n) => n.position)).toEqual(loaded.filter((n) => layout[n.id].service_x !== undefined).map((n) => ({ x: layout[n.id].service_x, y: layout[n.id].service_y })));
  });

  it("is laid out by Arrange when one part has no place", () => {
    const [path] = own, layout = { ...layouts[path.replace("canvas", "layout")] };
    layout["aws_lb.app"] = { x: 0, y: 0 };
    const { nodes: loaded, edges: links } = templateToCanvasState({ canvas: files[path], layout });
    expect(at(openView(loaded, links, true, never).nodes)).toEqual(at(openView(templateToCanvasState({ canvas: files[path], layout: Object.fromEntries(Object.entries(layout).map(([id, { x, y, width, height }]) => [id, { x, y, width, height }])) }).nodes, links, true, never).nodes));
  });
});
