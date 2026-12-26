import { describe, expect, it } from "vitest";
import { arrange } from "./arrange";
import { roomFor, roomForTaller, takenAlong, withLaid } from "./boxRoom";
import { boxesUnder, CONTAINER_SIZE, holds, overlaps, rectOf } from "./containment";
import { placeIsShown, type Design } from "./placement";
import { visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { findServices, inDesign } from "./vpcEndpoints";
import type { EndpointService } from "./vpcEndpointsApi";
import type { ServiceCatalogEntry } from "./api";

const part = (id: string, serviceID: string, nodeType: ServiceNode["data"]["nodeType"], more: Partial<ServiceNode["data"]> = {}, x = 0, y = 0): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : serviceID === "aws_vpc_endpoint" ? {} : { measured: { width: 220, height: 104 } }),
  data: { label: id, serviceID, nodeType, capability: {}, ...more },
});
const line = (source: string, target: string, edgeType: NonNullable<ServiceEdge["data"]>["edgeType"] = "contained_in"): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType } });
const box = (id: string, serviceID: string, x: number, y: number) => part(id, serviceID, "network_boundary", {}, x, y);
const endpoint = (id: string, type: "Gateway" | "Interface", x = 0, y = 0) => part(id, "aws_vpc_endpoint", "network_boundary", { serviceSettings: { vpc_endpoint_type: type } }, x, y);
const never = () => false;

const network = (): Design => ({
  nodes: [{ ...box("Main", "aws_vpc", 0, 0), style: { width: 640, height: 420 } }, box("A", "aws_subnet", 24, 60), box("B", "aws_subnet", 330, 60), part("app", "aws_instance", "compute", {}, 40, 110), part("files", "aws_s3_bucket", "object_store", {}, 800, 100)],
  edges: [line("A", "Main"), line("B", "Main"), line("app", "A"), line("app", "files", "reads/writes")],
});
const at = (d: Design, id: string) => rectOf(d.nodes.find((n) => n.id === id)!);
const placed = (d: Design, ids: string[]): Design => ({ ...d, nodes: withLaid(d.nodes, roomFor(ids, d, visibleServiceNodes(d.nodes, true), { drop: false, outside: never })) });

// Half of the card is in the VPC and half of it is not.
function onTheEdge(d: Design, id: string, vpc: string) {
  const card = at(d, id), around = at(d, vpc);
  expect(Math.abs(card.y + card.h / 2 - around.y), "it sits on the upper edge").toBeLessThan(1);
  expect(card.x >= around.x && card.x + card.w <= around.x + around.w, "between its corners").toBe(true);
  expect(boxesUnder(d.nodes.find((n) => n.id === id)!, d.nodes)).toEqual({ subnets: [], vpc });
}

describe("a VPC endpoint on the drawing", () => {
  it("is a part of the network: shown with it, and without it only when an arrow leads to it", () => {
    const d = network(), nodes = [...d.nodes, endpoint("door", "Gateway")], shown = (edges: ServiceEdge[], network: boolean) => visibleServiceNodes(nodes, network, edges).some((n) => n.id === "door");
    expect(shown(d.edges, true)).toBe(true);
    expect(shown([...d.edges, line("door", "Main")], false)).toBe(false);
    expect(shown([...d.edges, line("app", "door", "routes_to")], false)).toBe(true);
  });

  it("of the gateway kind goes to the edge of its VPC, which stays as large as it is", () => {
    const d = network(), before = at(d, "Main");
    const next = placed({ nodes: [...d.nodes, endpoint("door", "Gateway"), endpoint("other", "Gateway")], edges: [...d.edges, line("door", "Main"), line("other", "Main")] }, ["door", "other"]);
    onTheEdge(next, "door", "Main");
    onTheEdge(next, "other", "Main");
    expect(overlaps(at(next, "door"), at(next, "other"))).toBe(false);
    expect(at(next, "Main")).toEqual(before);
    expect(takenAlong(["Main"], next, next.nodes, never)).toContain("door");
  });

  it("stays there with a name of three lines, close above the subnets, and goes inside only when others fill the edge", () => {
    const d = network(), start: Design = { nodes: d.nodes.map((n) => n.id === "A" || n.id === "B" ? { ...n, position: { ...n.position, y: 46 } } : n), edges: d.edges };
    const doors = ["one", "two", "three"], high = (id: string) => ({ ...endpoint(id, "Gateway"), measured: { width: 220, height: 79 } });
    let next = start;
    for (const id of doors) next = placed({ nodes: [...next.nodes, high(id)], edges: [...next.edges, line(id, "Main")] }, [id]);
    onTheEdge(next, "one", "Main");
    onTheEdge(next, "two", "Main");
    expect(holds(at(next, "Main"), at(next, "three")), "640 wide has room for two").toBe(true);
    for (const a of doors) for (const b of doors) if (a < b) expect(overlaps(at(next, a), at(next, b)), `${a} and ${b}`).toBe(false);

    const one = placed({ nodes: [...start.nodes, endpoint("door", "Gateway")], edges: [...start.edges, line("door", "Main")] }, ["door"]), was = rectOf(one.nodes.find((n) => n.id === "door")!).h;
    const taller: Design = { ...one, nodes: one.nodes.map((n) => n.id === "door" ? { ...n, measured: { width: 220, height: 79 } } : n) };
    const after: Design = { ...taller, nodes: withLaid(taller.nodes, roomForTaller(new Map([["door", was]]), taller, visibleServiceNodes(taller.nodes, true), never)) };
    onTheEdge(after, "door", "Main");
    expect(at(after, "Main")).toEqual(at(start, "Main"));
  });

  it("goes there from far away too, and stays there with a VPC of the same size when it is measured", () => {
    const d = network(), before = at(d, "Main");
    const next = placed({ nodes: [...d.nodes, endpoint("door", "Gateway", 1400, 60)], edges: [...d.edges, line("door", "Main")] }, ["door"]);
    onTheEdge(next, "door", "Main");
    const nodes = next.nodes.map((n) => n.id === "door" ? { ...n, measured: { width: 180, height: 60 } } : n);
    const taller = { ...next, nodes: withLaid(nodes, roomForTaller(new Map([["door", 49]]), { nodes, edges: next.edges }, nodes, never)) };
    onTheEdge(taller, "door", "Main");
    expect(at(taller, "Main")).toEqual(before);
  });

  it("stays on the edge when the VPC grows upwards", () => {
    const d = network(), withDoor = placed({ nodes: [...d.nodes, endpoint("door", "Gateway")], edges: [...d.edges, line("door", "Main")] }, ["door"]);
    const nodes = withDoor.nodes.map((n) => n.id === "app" ? { ...n, position: { x: 40, y: 10 } } : n);
    const grown = { nodes: withLaid(nodes, roomFor(["app"], { nodes, edges: withDoor.edges }, nodes, { drop: true, before: withDoor.nodes, outside: never })), edges: withDoor.edges };
    expect(at(grown, "Main").y).toBeLessThan(0);
    onTheEdge(grown, "door", "Main");
  });

  it("of the interface kind lies across its two subnets, below what is there", () => {
    const d = network();
    const next = placed({ nodes: [...d.nodes, endpoint("door", "Interface")], edges: [...d.edges, line("door", "A"), line("door", "B")] }, ["door"]);
    expect(placeIsShown(next.nodes.find((n) => n.id === "door")!, next, next.nodes)).toBe(true);
    expect(overlaps(at(next, "door"), at(next, "app"))).toBe(false);
  });

  it("pushes nothing away and is pushed by nothing: a subnet that grows for another endpoint leaves the top of the VPC", () => {
    // The subnets start right under the name of the VPC, as they do on a drawing that was arranged.
    const d = network(), app = { ...d.nodes[3], measured: { width: 220, height: 120 } }, high = d.nodes.with(3, app).map((n) => n.data.serviceID === "aws_subnet" ? { ...n, position: { ...n.position, y: 46 } } : n);
    const first = placed({ nodes: [...high, endpoint("door", "Gateway")], edges: [...d.edges, line("door", "Main")] }, ["door"]);
    const next = placed({ nodes: [...first.nodes, endpoint("other", "Interface", 1200, 0)], edges: [...first.edges, line("other", "A"), line("other", "B")] }, ["other"]);
    onTheEdge(next, "door", "Main");
    expect([at(next, "Main").y, at(next, "A").y, at(next, "door").y]).toEqual([at(first, "Main").y, at(first, "A").y, at(first, "door").y]);
    expect(at(next, "A").h, "the test is about a subnet that has to grow").toBeGreaterThan(at(first, "A").h);
  });

  it("is where it belongs after Arrange, which does not take it for the first step of the traffic", () => {
    const d = network(), edges = [...d.edges, line("lb", "A"), line("lb", "B"), line("lb", "app", "routes_to"), line("route", "Main"), line("address", "A"), line("address", "B")];
    const nodes = arrange([...d.nodes, part("lb", "aws_lb", "load_balancer"), endpoint("route", "Gateway"), endpoint("address", "Interface")], edges, true, never), next = { nodes, edges };
    onTheEdge(next, "route", "Main");
    expect(placeIsShown(nodes.find((n) => n.id === "address")!, next, nodes)).toBe(true);
    expect(at(next, "address").y).toBeGreaterThan(at(next, "lb").y);
    for (const id of ["A", "B"]) expect(holds(at(next, "Main"), at(next, id))).toBe(true);
    const cards = ["app", "lb", "route", "address", "files"];
    for (const a of cards) for (const b of cards) if (a < b) expect(overlaps(at(next, a), at(next, b)), `${a} on ${b}`).toBe(false);
  });
});

describe("the services to choose from", () => {
  const service = (id: string): EndpointService => ({ service: id, name: id, short_name: id, names: [id], kinds: [] });
  const all = ["aws_dynamodb_table", "aws_kms_key", "aws_s3_bucket"].map(service), d = network();
  const names = (list: EndpointService[]) => list.map((s) => s.service);

  it("starts with the ones the design uses, those without a way out first", () => {
    const nodes = [...d.nodes, part("table", "aws_dynamodb_table", "managed_database")];
    const way = (edge_id: string, id: string, state: "no_way_out" | "in_use") => ({ edge_id, service: id, name: id, state, says: "" });
    expect(names(inDesign(all, nodes, []))).toEqual(["aws_dynamodb_table", "aws_s3_bucket"]);
    expect(names(inDesign(all, nodes, [way("1", "aws_s3_bucket", "no_way_out")]))).toEqual(["aws_s3_bucket", "aws_dynamodb_table"]);
    expect(names(inDesign(all, nodes, [way("1", "aws_dynamodb_table", "in_use")]))).toEqual(["aws_s3_bucket", "aws_dynamodb_table"]);
  });

  it("finds one by every name the library knows it by, best first, and by its own when the library is not there", () => {
    const entry = (resource_type: string, searched_as: string[]) => ({ resource_type, node_type: "object_store", searched_as }) as unknown as ServiceCatalogEntry;
    expect(names(findServices(all, [entry("aws_s3_bucket", ["bucket"]), entry("aws_lb", ["bucket brigade"])], " Bucket "))).toEqual(["aws_s3_bucket"]);
    expect(names(findServices(all, [], "kms"))).toEqual(["aws_kms_key"]);
    expect(names(findServices(all, [], ""))).toEqual(names(all));
    expect(findServices(all, [], "nothing like it")).toEqual([]);
  });
});
