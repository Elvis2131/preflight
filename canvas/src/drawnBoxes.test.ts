import { describe, expect, it } from "vitest";
import { CONTAINER_SIZE, containerRank, reevaluate } from "./containment";
import { boxOf, showsPlacement } from "./drawnBoxes";
import { serialize } from "./serialize";
import { arrangeServiceView, visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

type Kind = ServiceNode["data"]["nodeType"];
const part = (id: string, serviceID: string, nodeType: Kind, x = 0, y = 0): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : {}),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const arrow = (source: string, target: string, edgeType: "routes_to" | "depends_on" | "contained_in", id = `${edgeType}:${source}:${target}`): ServiceEdge => ({ id, source, target, data: { edgeType } });

const rect = (n: ServiceNode) => {
  const s = (n.style ?? {}) as { width?: number; height?: number };
  return { left: n.position.x, top: n.position.y, right: n.position.x + (s.width ?? 230), bottom: n.position.y + (s.height ?? 130) };
};
const within = (a: ServiceNode, b: ServiceNode) => { const p = rect(a), q = rect(b); return p.left >= q.left && p.top >= q.top && p.right <= q.right && p.bottom <= q.bottom; };
const overlap = (a: ServiceNode, b: ServiceNode) => { const p = rect(a), q = rect(b); return p.left < q.right && q.left < p.right && p.top < q.bottom && q.top < p.bottom; };

// The parts of a shop drawn by hand, everything dropped on nearly the same spot.
const nodes: ServiceNode[] = [
  part("vpc", "aws_vpc", "network_boundary"), part("app-a", "aws_subnet", "network_boundary", 20, 60), part("app-b", "aws_subnet", "network_boundary", 20, 90),
  part("data-a", "aws_subnet", "network_boundary", 40, 60), part("stray", "aws_subnet", "network_boundary", 900, 0),
  part("igw", "aws_internet_gateway", "network_boundary", 10, 10), part("routes", "aws_route_table", "network_boundary", 12, 12),
  part("web-rules", "aws_security_group", "network_boundary", 14, 14), part("app-rules", "aws_security_group", "network_boundary", 16, 16),
  part("nat", "aws_nat_gateway", "network_boundary", 30, 80), part("name", "aws_route53_record", "dns"), part("lb", "aws_lb", "load_balancer"),
  part("app", "aws_instance", "compute", 30, 100), part("worker", "aws_instance", "compute", 40, 100), part("table", "aws_dynamodb_table", "managed_database"),
];
const edges: ServiceEdge[] = [
  ...["app-a", "app-b", "data-a", "igw"].map((id) => arrow(id, "vpc", "contained_in")), arrow("nat", "app-a", "contained_in"),
  arrow("lb", "app-a", "contained_in"), arrow("lb", "app-b", "contained_in"),
  arrow("app", "app-a", "contained_in", "auto-contain-app"), arrow("worker", "app-a", "contained_in"),
  arrow("app-a", "routes", "depends_on"), arrow("app", "app-rules", "depends_on"),
  arrow("name", "lb", "routes_to"), arrow("lb", "app", "routes_to"), arrow("app", "table", "routes_to"),
];

describe("Arrange with network parts drawn by hand", () => {
  const arranged = arrangeServiceView(nodes, edges);
  const get = (id: string) => arranged.find((n) => n.id === id)!;

  it("puts nothing on top of anything else, except a part inside its own box", () => {
    const parents = new Map(arranged.map((n) => [n.id, boxOf(n, arranged, edges)]));
    const holds = (a: ServiceNode, b: ServiceNode): boolean => { const up = parents.get(a.id); return !!up && (up === b.id || holds(get(up), b)); };
    for (const a of arranged) for (const b of arranged) if (a.id < b.id) {
      if (holds(a, b)) expect(within(a, b), `${a.id} in ${b.id}`).toBe(true);
      else if (holds(b, a)) expect(within(b, a), `${b.id} in ${a.id}`).toBe(true);
      else expect(overlap(a, b), `${a.id} over ${b.id}`).toBe(false);
    }
  });

  it("keeps a service in the one subnet it is placed in, and leaves one that spans two outside both", () => {
    for (const id of ["app", "worker", "nat"]) expect(boxOf(get(id), arranged, edges)).toBe("app-a");
    expect(boxOf(get("lb"), arranged, edges)).toBeNull();
    for (const id of ["app-a", "app-b", "data-a"]) expect(within(get(id), get("vpc"))).toBe(true);
  });

  it("changes nothing in the design, also when a part is touched afterwards", () => {
    expect(serialize(arranged, edges)).toEqual(serialize(nodes, edges));
    const meaning = (list: ServiceEdge[]) => list.map((e) => `${e.source} ${e.data!.edgeType} ${e.target}`).sort();
    expect(meaning(reevaluate(arranged, edges, arranged.map((n) => n.id)))).toEqual(meaning(edges));
  });

  it("follows the arrows from top to bottom, without an empty row where a service stays in its box", () => {
    expect(["name", "lb", "table"].map((id) => get(id).position.y)).toEqual([0, 190, 380]);
  });

  it("gives the same drawing the second time, and never makes a box smaller than it was drawn", () => {
    expect(arrangeServiceView(arranged, edges).map((n) => [n.id, n.position, n.style])).toEqual(arranged.map((n) => [n.id, n.position, n.style]));
    const large = nodes.map((n) => n.id === "vpc" ? { ...n, style: { width: 2000, height: 1500 } } : n);
    expect(arrangeServiceView(large, edges).find((n) => n.id === "vpc")!.style).toEqual({ width: 2000, height: 1500 });
  });

  it("leaves out only the arrows that say what the drawing shows already", () => {
    const left = (drawing: ServiceNode[]) => edges.filter((e) => showsPlacement(e, drawing)).map((e) => `${e.source} in ${e.target}`).sort();
    expect(left(arranged)).toEqual(["app in app-a", "app-a in vpc", "app-b in vpc", "data-a in vpc", "nat in app-a", "worker in app-a"]);
    // A load balancer in two subnets, a gateway of a VPC and a part that was dragged away keep theirs.
    expect(left(arranged.map((n) => n.id === "app" ? { ...n, position: { x: -5000, y: 0 } } : n))).not.toContain("app in app-a");
  });

  it("does not move or resize network parts that are not on the drawing", () => {
    const hidden = nodes.map((n) => containerRank(n.data.serviceID) ? { ...n, data: { ...n.data, placedOnCanvas: undefined } } : n);
    const after = arrangeServiceView(hidden, edges);
    for (const id of ["vpc", "app-a", "stray"]) expect(after.find((n) => n.id === id)).toBe(hidden.find((n) => n.id === id));
    expect(visibleServiceNodes(after, false).some((n) => n.id === "vpc")).toBe(false);
  });
});
