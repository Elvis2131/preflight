import { describe, expect, it } from "vitest";
import { boxesOf, copiedWords, copyParts, needsRange, nextName, offerWords, unnamed, withContents, type Copies } from "./copyParts";
import { CONTAINER_SIZE } from "./containment";
import { placeOf, type Design, type Dropped } from "./placement";
import { attachedResources, SPECS, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { serialize } from "./serialize";
import { templateToCanvasState } from "./templateLoader";
import type { CanvasDocument } from "./types";

type Kind = ServiceNode["data"]["nodeType"];
const part = (id: string, serviceID: string, nodeType: Kind, data: Partial<ServiceNode["data"]> = {}): ServiceNode => ({
  id, type: "golden", position: { x: 0, y: 0 }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : { measured: { width: 220, height: 120 } }),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true, ...data },
});
const line = (source: string, target: string, edgeType: NonNullable<ServiceEdge["data"]>["edgeType"], more = {}): ServiceEdge => ({ id: `${source}>${target}`, source, target, data: { edgeType, ...more } });
const inside = (source: string, target: string) => line(source, target, "contained_in");

const shop: Design = {
  nodes: [
    part("Shop network", "aws_vpc", "network_boundary", { cidrBlock: "10.0.0.0/16" }),
    part("Zone A", "aws_subnet", "network_boundary", { cidrBlock: "10.0.1.0/24", availabilityZone: "eu-west-1a" }),
    part("Zone B", "aws_subnet", "network_boundary", { cidrBlock: "10.0.2.0/24", availabilityZone: "eu-west-1b" }),
    part("Entry", "aws_lb", "load_balancer"),
    part("Shop app", "aws_instance", "compute", { sizing: { instance_type: "t3.small" }, serviceSettings: { engine: "x" }, appLink: { source: { kind: "local", path: "/shop" }, dockerfile: "Dockerfile", context: "." }, appBuild: { status: "built" }, simState: "killed", networkPosition: { x: 1, y: 2, place: "" }, servicePosition: { x: 3, y: 4 } }),
    part("Orders", "aws_db_instance", "managed_database"),
    part("Files", "aws_s3_bucket", "object_store"),
    part("App rules", "aws_security_group", "network_boundary", { placedOnCanvas: false, securityGroupRules: [{ direction: "ingress", protocol: "tcp", source_security_group: "App rules" }, { direction: "egress", protocol: "tcp", source_security_group: "Other rules" }] }),
    part("Other rules", "aws_security_group", "network_boundary"),
    part("App role", "aws_iam_role", "identity"),
    part("Routes", "aws_route_table", "network_boundary", { placedOnCanvas: false, routes: [{ destination_cidr: "0.0.0.0/0", target: "Way out" }] }),
    part("Way out", "aws_nat_gateway", "network_boundary", { placedOnCanvas: false }),
    part("Internet", "aws_internet_gateway", "network_boundary", { placedOnCanvas: false }),
    part("Data subnets", "aws_db_subnet_group", "network_boundary", { placedOnCanvas: false }),
  ],
  edges: [
    inside("Zone A", "Shop network"), inside("Zone B", "Shop network"), inside("Internet", "Shop network"), inside("Way out", "Zone A"),
    inside("Entry", "Zone A"), inside("Entry", "Zone B"), inside("Shop app", "Zone A"),
    inside("Data subnets", "Zone A"), inside("Data subnets", "Zone B"), inside("Orders", "Data subnets"),
    line("Zone A", "Routes", "depends_on"), line("Zone B", "Routes", "depends_on"),
    line("Shop app", "App rules", "depends_on"), line("Shop app", "App role", "authenticates_via"),
    line("Entry", "Shop app", "routes_to", { purpose: "request" }), line("Shop app", "Orders", "reads/writes"), line("Shop app", "Files", "reads/writes", { severed: true }),
  ],
};

let made = 0;
const newID = (prefix: string) => `${prefix}~${++made}`;
const copy = (ids: string[], from = shop, into = from) => copyParts(ids, from, into, newID);
const after = (c: Copies, d = shop): Design => ({ nodes: [...d.nodes, ...c.nodes], edges: [...d.edges, ...c.edges] });
const called = (c: Copies, name: string) => c.nodes.find((n) => n.data.label === name)!;
const uses = (d: Design, id: string, spec: (typeof SPECS)[keyof typeof SPECS]) => attachedResources(id, spec, d.nodes, d.edges).map((n) => n.data.label);
const names = (c: Copies) => c.nodes.map((n) => n.data.label);

describe("the name of a copy", () => {
  it.each([
    ["Shop server", [], "Shop server 2"], ["Shop server", ["Shop server 2"], "Shop server 3"], ["Shop server 2", ["Shop server"], "Shop server 3"],
    ["Shop server", ["shop SERVER 2"], "Shop server 3"], ["Port 8080", [], "Port 8080 2"], ["  Shop ", [], "Shop 2"], ["2", [], "2 2"], ["", [], "Copy"],
  ])("of %j with %j in the design is %j", (name, others, expected) => {
    expect(nextName(name, [name, ...others])).toBe(expected);
  });

  it("knows a name that nobody typed, so that it can follow the service", () => {
    expect(["Amazon EC2", "Amazon EC2 2", "Amazon EC2 14"].every((name) => unnamed(name, "Amazon EC2"))).toBe(true);
    expect(["Amazon EC2 shop", "Shop", "Amazon EC2 2024", "Amazon ECS 2", ""].some((name) => unnamed(name, "Amazon EC2"))).toBe(false);
  });
});

describe("a copy of one service", () => {
  const c = copy(["Shop app"]), d = after(c), twin = c.nodes[0];

  it("keeps the settings, the security group, the role and the subnet, and shares them", () => {
    expect(names(c)).toEqual(["Shop app 2"]);
    expect(twin.data).toMatchObject({ serviceID: "aws_instance", sizing: { instance_type: "t3.small" }, serviceSettings: { engine: "x" } });
    expect(uses(d, twin.id, SPECS.security_groups)).toEqual(["App rules"]);
    expect(uses(d, twin.id, SPECS.iam_role)).toEqual(["App role"]);
    expect(placeOf(twin.id, d)).toEqual(placeOf("Shop app", shop));
  });

  it("does not take along what belongs to one service only: its app, a result, its places on the drawing", () => {
    for (const key of ["appLink", "appBuild", "simState", "networkPosition", "servicePosition"]) expect(twin.data).not.toHaveProperty(key);
    expect(shop.nodes.find((n) => n.id === "Shop app")!.data.appLink).toBeDefined();
  });

  it("has no arrows, and offers the ones of the original with their type and purpose", () => {
    expect(c.edges.some((e) => e.data!.edgeType === "routes_to" || e.data!.edgeType === "reads/writes")).toBe(false);
    expect(c.arrows.map((e) => [e.source, e.target, e.data])).toEqual([
      ["Entry", twin.id, { edgeType: "routes_to", purpose: "request" }], [twin.id, "Orders", { edgeType: "reads/writes" }], [twin.id, "Files", { edgeType: "reads/writes" }],
    ]);
  });

  it("shares nothing that is changed in place with the original", () => {
    expect(twin.data.sizing).not.toBe(shop.nodes.find((n) => n.id === "Shop app")!.data.sizing);
    expect(twin.data.capability).not.toBe(shop.nodes.find((n) => n.id === "Shop app")!.data.capability);
  });
});

describe("a copy of several parts", () => {
  it("copies the arrows between them and offers the others", () => {
    const c = copy(["Entry", "Shop app"]), [entry, app] = ["Entry 2", "Shop app 2"].map((n) => called(c, n).id);
    expect(c.edges.filter((e) => e.data!.edgeType === "routes_to").map((e) => [e.source, e.target, e.data!.purpose])).toEqual([[entry, app, "request"]]);
    expect(c.arrows.map((e) => [e.source, e.target])).toEqual([[app, "Orders"], [app, "Files"]]);
  });

  it("gives each its own name when two have the same", () => {
    const twins: Design = { nodes: [part("a", "aws_instance", "compute", { label: "Web" }), part("b", "aws_instance", "compute", { label: "Web" })], edges: [] };
    expect(names(copy(["a", "b"], twins))).toEqual(["Web 2", "Web 3"]);
  });

  it("a rule that names its own group names the copy, and any other group stays", () => {
    const c = copy(["App rules"]);
    expect(c.nodes[0].data.securityGroupRules!.map((r) => r.source_security_group)).toEqual([c.nodes[0].id, "Other rules"]);
  });
});

describe("a copy of a box", () => {
  it("a subnet takes along what is only in it, without its address range, and stays in its VPC with its route table", () => {
    const c = copy(["Zone A"]), d = after(c), zone = called(c, "Zone A 2");
    expect(names(c).sort()).toEqual(["Shop app 2", "Way out 2", "Zone A 2"]); // the load balancer and the database lie in Zone B as well
    expect(zone.data.cidrBlock).toBeUndefined();
    expect(placeOf(zone.id, d).vpc).toBe("Shop network");
    expect(uses(d, zone.id, SPECS.route_table)).toEqual(["Routes"]);
    expect(placeOf(called(c, "Shop app 2").id, d).subnets).toEqual([zone.id]);
  });

  it("a VPC takes along everything, with route tables and rules of its own that name each other, and shares only the role", () => {
    const c = copy(["Shop network"]), d = after(c), app = called(c, "Shop app 2");
    expect(names(c).sort()).toEqual(["App rules 2", "Data subnets 2", "Entry 2", "Internet 2", "Orders 2", "Routes 2", "Shop app 2", "Shop network 2", "Way out 2", "Zone A 2", "Zone B 2"]);
    expect(c.nodes.filter((n) => n.data.cidrBlock)).toEqual([]);
    expect(called(c, "Routes 2").data.routes).toEqual([{ destination_cidr: "0.0.0.0/0", target: called(c, "Way out 2").id }]);
    expect(uses(d, app.id, SPECS.security_groups)).toEqual(["App rules 2"]);
    expect(uses(d, app.id, SPECS.iam_role)).toEqual(["App role"]);
    expect(placeOf(called(c, "Orders 2").id, d)).toEqual({ subnets: [called(c, "Zone A 2").id, called(c, "Zone B 2").id], vpc: called(c, "Shop network 2").id });
    expect(c.arrows.map((e) => [e.source, e.target])).toEqual([[app.id, "Files"]]);
  });

  it("leaves the zone of one copied subnet open, for the next one, and keeps the others spread as they are", () => {
    const zones = (ids: string[]) => copy(ids).nodes.filter((n) => n.data.serviceID === "aws_subnet").map((n) => n.data.availabilityZone);
    expect(zones(["Zone A"])).toEqual([undefined]);
    expect(zones(["Zone A", "Zone B"])).toEqual(["eu-west-1a", "eu-west-1b"]);
    expect(zones(["Shop network"])).toEqual(["eu-west-1a", "eu-west-1b"]);
  });

  it("copies a part once when it is picked together with its box", () => {
    expect(names(copy(["Zone A", "Shop app"])).filter((n) => n.startsWith("Shop app"))).toEqual(["Shop app 2"]);
    expect([...withContents(["Zone A"], shop)].sort()).toEqual(["Shop app", "Way out", "Zone A"]);
  });
});

describe("a copy that is pasted later", () => {
  it("works when the original is gone, and leaves out what is gone with it", () => {
    const now: Design = { nodes: shop.nodes.filter((n) => !["Shop app", "App rules", "Orders"].includes(n.id)), edges: shop.edges.filter((e) => ![e.source, e.target].some((id) => ["Shop app", "App rules", "Orders"].includes(id))) };
    const c = copy(["Shop app"], shop, now), d = after(c, now);
    expect(names(c)).toEqual(["Shop app"]); // its own name is free again
    expect(uses(d, c.nodes[0].id, SPECS.security_groups)).toEqual([]);
    expect(placeOf(c.nodes[0].id, d).subnets).toEqual(["Zone A"]);
    expect(c.arrows.map((e) => [e.source, e.target])).toEqual([["Entry", c.nodes[0].id], [c.nodes[0].id, "Files"]]);
  });
});

describe("the words", () => {
  const words = (ids: string[]) => { const c = copy(ids), d = after(c); return [copiedWords(ids.map((id) => c.of.get(id)!), c, [], calledIn(d)), offerWords(c.arrows.length, ids.length)]; };
  const calledIn = (d: Design) => (id: string) => d.nodes.find((n) => n.id === id)!.data.label;
  // What is said when the copies are put down in other boxes.
  const put = (ids: string[], into: string[], more: Partial<Dropped> = {}) => {
    const c = copy(ids), copies = ids.map((id) => c.of.get(id)!);
    return copiedWords(copies, c, copies.map((id) => ({ node: c.nodes.find((n) => n.id === id)!, dropped: { edges: [], into, outOf: into.length ? [] : ["Zone A"], released: [], staysOutside: null, ...more } })), calledIn(after(c)));
  };
  it("say what was added, and what else can be copied", () => {
    expect(words(["Shop app"])).toEqual(["Shop app 2 added.", "Also copy its 3 connections"]);
    expect(words(["Files"])).toEqual(["Files 2 added.", "Also copy its connection"]);
    expect(words(["Entry", "Shop app"])).toEqual(["Entry 2 and Shop app 2 added.", "Also copy their 2 connections"]);
    expect(words(["Entry", "Shop app", "Files", "Orders"])[0]).toBe("4 copies added.");
  });
  it("name what came along in a box, its gateways too", () => {
    expect(words(["Zone B"])).toEqual(["Zone B 2 added.", null]);
    expect(words(["Zone A"])[0]).toBe("Zone A 2 added, with Shop app 2 and Way out 2 in it.");
    expect(words(["Shop network"])[0]).toBe("Shop network 2 added, with 7 parts in it.");
  });
  it("say what the copied boxes still need when nobody gave them a range", () => {
    expect([boxesOf(copy(["Shop app"])).length, needsRange(boxesOf(copy(["Zone A"])).length), needsRange(boxesOf(copy(["Shop network"])).length)])
      .toEqual([0, "The copied box needs an address range of its own.", "The 3 copied boxes need address ranges of their own."]);
  });
  it("name the place in the same sentence when it is one place for all", () => {
    expect(put(["Shop app"], ["Zone B"])).toBe("Shop app 2 added to Zone B.");
    expect(put(["Entry", "Shop app"], ["Zone B"])).toBe("Entry 2 and Shop app 2 added to Zone B.");
    expect(put(["Shop app"], [])).toBe("Shop app 2 added outside Zone A.");
  });
  it("leave out nothing else that the drop did", () => {
    expect(put(["Orders"], ["Zone B"], { released: [shop.nodes.find((n) => n.id === "Data subnets")!] })).toBe("Orders 2 added. Orders 2 is now in Zone B. It no longer uses the subnet group Data subnets.");
    expect(put(["Files"], [], { outOf: [], staysOutside: "Zone B" })).toBe("Files 2 added. Files 2 stays outside Zone B: AWS runs this service outside your network.");
  });
});

// ---- over every template and designs made by chance ------------------------------------------------------------------
const files = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
const chance = (seed: number) => () => ((seed = Math.imul(seed ^ (seed >>> 15), 0x2c1b3c6d) + 0x9e3779b9 | 0) >>> 0) / 2 ** 32;
function anyDesign(seed: number): Design {
  const r = chance(seed), pick = <T,>(list: T[]) => list[Math.floor(r() * list.length)];
  const kinds: [string, Kind][] = [["aws_vpc", "network_boundary"], ["aws_subnet", "network_boundary"], ["aws_instance", "compute"], ["aws_db_instance", "managed_database"], ["aws_security_group", "network_boundary"], ["aws_iam_role", "identity"], ["aws_db_subnet_group", "network_boundary"], ["aws_s3_bucket", "object_store"]];
  const nodes = Array.from({ length: 4 + Math.floor(r() * 12) }, (_, i) => part(`p${i}`, ...pick(kinds), { label: pick(["Web", "Web 2", "Data", "Zone A"]), cidrBlock: r() < .3 ? "10.0.0.0/24" : undefined }));
  const edges = Array.from({ length: Math.floor(r() * 24) }, (_, i) => ({ ...line(pick(nodes).id, pick(nodes).id, pick(["contained_in", "depends_on", "routes_to", "authenticates_via"])), id: `e${i}` })).filter((e) => e.source !== e.target);
  return { nodes, edges };
}
const designs: [string, Design][] = [...Object.entries(files).map(([name, canvas]): [string, Design] => [name, templateToCanvasState({ canvas, layout: {} })]), ...Array.from({ length: 120 }, (_, i): [string, Design] => [`by chance ${i}`, anyDesign(i + 1)])];

it.each(designs)("%s: whatever is copied, the design before is untouched and the whole is a design", (_, d) => {
  const before = JSON.stringify(serialize(d.nodes, d.edges));
  for (const n of d.nodes) {
    const c = copy([n.id], d), whole = serialize([...d.nodes, ...c.nodes], [...d.edges, ...c.edges, ...c.arrows]);
    expect(JSON.stringify(serialize(d.nodes, d.edges))).toBe(before);
    expect(JSON.stringify({ nodes: whole.nodes.slice(0, d.nodes.length), edges: whole.edges.slice(0, d.edges.length) })).toBe(before);
    const ids = [...whole.nodes, ...whole.edges].map((x) => x.id), known = new Set(whole.nodes.map((x) => x.id));
    expect(new Set(ids).size).toBe(ids.length);
    expect(whole.edges.filter((e) => !known.has(e.from) || !known.has(e.to) || e.from === e.to)).toEqual([]);
    const labels = c.nodes.map((x) => x.data.label.toLowerCase()), old = new Set(d.nodes.map((x) => x.data.label.toLowerCase()));
    expect(new Set(labels).size).toBe(labels.length);
    expect(labels.filter((l) => old.has(l))).toEqual([]);
    // The copy is where the original is, or in the copies of the boxes that came along.
    const to = c.of.get(n.id)!, all = { nodes: [...d.nodes, ...c.nodes], edges: [...d.edges, ...c.edges] };
    expect(placeOf(to, all).subnets).toEqual([...placeOf(n.id, d).subnets].map((id) => c.of.get(id) ?? id).sort((a, b) => all.nodes.findIndex((x) => x.id === a) - all.nodes.findIndex((x) => x.id === b)));
  }
});
