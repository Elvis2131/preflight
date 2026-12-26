import { describe, expect, it } from "vitest";
import { boxesUnder, CONTAINER_SIZE, NOWHERE } from "./containment";
import { arrowWords, dropHints, dropPart, droppedWords, placeInto, placeIsShown, placeOf, summaryOf, takes } from "./placement";
import { attachedResources, configurationSpecs, settableSpecs, SPECS, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

type Kind = ServiceNode["data"]["nodeType"];
const part = (id: string, serviceID: string | undefined, nodeType: Kind, x = 0, y = 0): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID ?? ""] ? { style: { ...CONTAINER_SIZE[serviceID!] } } : { measured: { width: 220, height: 120 } }),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const inside = (source: string, target: string): ServiceEdge => ({ id: `old:${source}:${target}`, source, target, data: { edgeType: "contained_in" } });

// A and B lie side by side in the VPC, C lies apart from them.
const nodes: ServiceNode[] = [
  part("Main", "aws_vpc", "network_boundary"), part("Zone A", "aws_subnet", "network_boundary", 20, 60), part("Zone B", "aws_subnet", "network_boundary", 300, 60),
  { ...part("Zone C", "aws_subnet", "network_boundary", 20, 900) }, part("Other", "aws_vpc", "network_boundary", 2000, 0),
  part("db-subnets", "aws_db_subnet_group", "network_boundary", 0, 2000),
  part("Shop app", "aws_instance", "compute", 40, 110), part("Orders", "aws_db_instance", "managed_database"), part("Files", "aws_s3_bucket", "object_store"),
  part("Gateway", "aws_nat_gateway", "network_boundary"), part("Internet", "aws_internet_gateway", "network_boundary"), part("Something", "aws_service:new-thing", "external_dependency"),
  part("App rules", "aws_security_group", "network_boundary"),
];
const network = [inside("Zone A", "Main"), inside("Zone B", "Main"), inside("Zone C", "Main")];
const get = (id: string, list = nodes) => list.find((n) => n.id === id)!;
const nameOf = (id: string) => id;
const never = () => false;
const boxes = nodes.filter((n) => CONTAINER_SIZE[n.data.serviceID ?? ""]);

// Moves a part on the drawing and drops it there.
function drop(id: string, from: [number, number] | null, to: [number, number], edges: ServiceEdge[], outside: (n: ServiceNode) => boolean = never) {
  const at = ([x, y]: [number, number]) => boxesUnder({ ...get(id), position: { x, y } }, boxes);
  const result = dropPart(get(id), from ? at(from) : NOWHERE, at(to), { nodes, edges }, outside);
  return { ...result, place: placeOf(id, { nodes, edges: result.edges }), words: droppedWords(get(id), result, nameOf), hints: [...dropHints(result, nameOf)] };
}
const IN_A: [number, number] = [40, 100], ACROSS: [number, number] = [180, 100], BESIDE: [number, number] = [160, 255], AWAY: [number, number] = [900, 500];

describe("dropping a part on the drawing", () => {
  it("into a subnet puts it there, and out of it takes it away again", () => {
    const placed = drop("Shop app", null, IN_A, network);
    expect(placed.place).toEqual({ subnets: ["Zone A"], vpc: "Main" });
    expect(placed.words).toBe("Shop app is now in Zone A.");
    expect(placed.hints).toEqual([["Zone A", "Into Zone A"]]);
    const away = drop("Shop app", IN_A, AWAY, placed.edges);
    expect(away.edges).toEqual(network);
    expect(away.words).toBe("Shop app is no longer in Zone A.");
    expect(away.hints).toEqual([["Zone A", "Out of Zone A"]]);
  });

  it("across two subnets puts it in both, and the settings say the same", () => {
    const placed = drop("Shop app", IN_A, ACROSS, [...network, inside("Shop app", "Zone A")]);
    expect(placed.place.subnets).toEqual(["Zone A", "Zone B"]);
    expect(placed.words).toBe("Shop app is now in Zone A and Zone B.");
    expect(placed.hints).toEqual([["Zone A", "Into Zone A"], ["Zone B", "and Zone B"]]);
    expect(attachedResources("Shop app", SPECS.subnets, nodes, placed.edges).map((n) => n.id)).toEqual(["Zone A", "Zone B"]);
    // The edge that was there already is kept as it is, id and all.
    expect(placed.edges).toContainEqual(inside("Shop app", "Zone A"));
  });

  it("names the boxes as they are read, from left to right, also when more of the card lies on the right one", () => {
    const placed = drop("Shop app", null, [205, 100], network);
    expect(placed.words).toBe("Shop app is now in Zone A and Zone B.");
    expect(placed.hints).toEqual([["Zone A", "Into Zone A"], ["Zone B", "and Zone B"]]);
    expect(drop("Gateway", null, [205, 100], network).words).toBe("Gateway is now in Zone B.");
  });

  it("where it was in the first place changes nothing and says nothing", () => {
    const edges = [...network, inside("Shop app", "Zone A")];
    const again = drop("Shop app", IN_A, [45, 110], edges);
    expect(again.edges).toBe(edges);
    expect([again.words, again.hints]).toEqual([null, []]);
    expect(drop("Shop app", AWAY, [1000, 700], network).words).toBeNull();
    expect(drop("Shop app", AWAY, BESIDE, network).words).toBeNull();
  });

  it("a part whose subnets are far apart can be moved around in the VPC, and leaves them when it leaves the VPC", () => {
    const edges = [...network, inside("db-subnets", "Zone A"), inside("db-subnets", "Zone C"), inside("Orders", "db-subnets")];
    expect(placeOf("Orders", { nodes, edges })).toEqual({ subnets: ["Zone A", "Zone C"], vpc: "Main" });
    expect(drop("Orders", BESIDE, [200, 250], edges).edges).toBe(edges);
    const onA = drop("Orders", BESIDE, IN_A, edges);
    expect(onA.place.subnets).toEqual(["Zone A"]);
    expect(onA.words).toBe("Orders is now in Zone A. It no longer uses the subnet group db-subnets.");
    const away = drop("Orders", BESIDE, AWAY, edges);
    expect(away.place).toEqual({ subnets: [], vpc: null });
    expect(away.words).toBe("Orders is no longer in Zone A and Zone C. It no longer uses the subnet group db-subnets.");
    // The group itself stays in the design.
    expect(placeOf("db-subnets", { nodes, edges: away.edges }).subnets).toEqual(["Zone A", "Zone C"]);
  });

  it("a database across the subnets of its group is where it says it is", () => {
    const edges = [...network, inside("db-subnets", "Zone A"), inside("db-subnets", "Zone B"), inside("Orders", "db-subnets")];
    expect(drop("Orders", null, ACROSS, edges).edges).toBe(edges);
    expect(placeIsShown({ ...get("Orders"), position: { x: 180, y: 100 } }, { nodes, edges }, boxes)).toBe(true);
    expect(placeIsShown({ ...get("Orders"), position: { x: 40, y: 100 } }, { nodes, edges }, boxes)).toBe(false);
  });

  it("a subnet and an internet gateway go into a VPC, a NAT gateway into one subnet", () => {
    const loose = network.filter((e) => e.source !== "Zone C");
    expect(drop("Zone C", null, [20, 280], loose).words).toBe("Zone C is now in Main.");
    expect(drop("Internet", null, [20, 280], network).place.vpc).toBe("Main");
    expect(drop("Internet", null, IN_A, network).place).toEqual({ subnets: [], vpc: "Main" });
    expect(drop("Gateway", null, [195, 100], network).place.subnets).toEqual(["Zone B"]);
    expect(drop("Zone A", [20, 60], [2050, 100], network).words).toBe("Zone A is now in Other.");
  });

  it("a security group, a role or a subnet group is in no place, so its card stays where it is put", () => {
    for (const id of ["App rules", "db-subnets", "Other"]) {
      expect(takes(get(id))).toBe("nothing");
      expect(drop(id, null, IN_A, network).edges).toBe(network);
    }
  });

  it("what AWS runs outside the network stays outside and says why; what is unknown can be dropped in", () => {
    const outside = (n: ServiceNode) => n.data.serviceID === "aws_s3_bucket";
    const files = drop("Files", null, IN_A, network, outside);
    expect(files.edges).toBe(network);
    expect(files.words).toBe("Files stays outside Zone A: AWS runs this service outside your network.");
    expect(files.hints).toEqual([["Zone A", "Stays outside"]]);
    expect(drop("Files", null, AWAY, network, outside).words).toBeNull();
    expect(drop("Something", null, IN_A, network, outside).words).toBe("Something is now in Zone A.");
  });

  it("an old design that puts such a service in a subnet keeps it there until somebody moves it out", () => {
    const outside = (n: ServiceNode) => n.data.serviceID === "aws_s3_bucket", old = [...network, inside("Files", "Zone A")];
    expect(drop("Files", IN_A, [45, 110], old, outside)).toMatchObject({ edges: old, words: null });
    expect(drop("Files", IN_A, AWAY, old, outside)).toMatchObject({ edges: network, words: "Files is no longer in Zone A." });
    expect(drop("Files", IN_A, [320, 100], old, outside)).toMatchObject({ edges: network, words: "Files stays outside Zone B: AWS runs this service outside your network." });
  });

  it("a service that an old design puts in a VPC directly keeps that until it leaves the VPC", () => {
    const edges = [...network, inside("Shop app", "Main")];
    expect(drop("Shop app", BESIDE, [180, 260], edges).edges).toBe(edges);
    expect(drop("Shop app", BESIDE, AWAY, edges).words).toBe("Shop app is no longer in Main.");
  });
});

describe("an arrow to a box", () => {
  it("puts the part into the box and keeps the subnets it has", () => {
    const first = placeInto(get("Shop app"), get("Zone A"), { nodes, edges: network }, never);
    expect(droppedWords(get("Shop app"), first, nameOf)).toBe("Shop app is now in Zone A.");
    const second = placeInto(get("Shop app"), get("Zone C"), { nodes, edges: first.edges }, never);
    expect(placeOf("Shop app", { nodes, edges: second.edges }).subnets).toEqual(["Zone A", "Zone C"]);
    expect(placeInto(get("Shop app"), get("Zone A"), { nodes, edges: second.edges }, never).edges).toEqual(second.edges);
  });

  it("puts a subnet into a VPC, and says nothing for a service, which goes into a subnet", () => {
    const loose = network.filter((e) => e.source !== "Zone C");
    expect(placeOf("Zone C", { nodes, edges: placeInto(get("Zone C"), get("Main"), { nodes, edges: loose }, never).edges }).vpc).toBe("Main");
    expect(droppedWords(get("Shop app"), placeInto(get("Shop app"), get("Main"), { nodes, edges: network }, never), nameOf)).toBeNull();
  });

  it("puts the rules of a VPC in it, which no drop does", () => {
    const rules = placeInto(get("App rules"), get("Main"), { nodes, edges: network }, never);
    expect(droppedWords(get("App rules"), rules, nameOf)).toBe("App rules is now in Main.");
    expect(attachedResources("App rules", SPECS.vpc, nodes, rules.edges).map((n) => n.id)).toEqual(["Main"]);
    expect(settableSpecs(get("App rules"), nodes, rules.edges, never).map((s) => s.id)).toEqual(["vpc"]);
    const role = part("App role", "aws_iam_role", "identity"), all = [...nodes, role];
    expect(placeInto(role, get("Main"), { nodes: all, edges: network }, never).edges).toBe(network);
  });

  it.each([
    ["Orders", "Main", "Choose a subnet in Main. A service is in a subnet, not in the VPC itself."],
    ["Shop app", "Main", "Shop app is in Main already."],
    ["Shop app", "Zone A", "Shop app is in Zone A already."],
    ["Zone A", "Main", "Zone A is in Main already."],
    ["Other", "Main", "A VPC is not in another VPC."],
    ["Zone B", "Zone A", "A subnet is not in another subnet."],
    ["App rules", "Zone A", "App rules is not in a subnet. Choose it in the settings of the services that use it."],
    ["Routes", "Zone A", "Choose Routes in the settings of Zone A."],
    ["db-subnets", "Zone A", "Choose Zone A in the settings of db-subnets."],
    ["db-subnets", "Main", "Choose the subnets in the settings of db-subnets."],
    ["App role", "Main", "App role is not in a VPC. Choose it in the settings of the services that use it."],
  ])("says what is true when an arrow from %s to %s changes nothing", (from, to, words) => {
    const all = [...nodes, part("App role", "aws_iam_role", "identity"), part("Routes", "aws_route_table", "network_boundary")], edges = [...network, inside("Shop app", "Zone A")];
    expect(placeInto(get(from, all), get(to), { nodes: all, edges }, never).edges).toEqual(edges);
    expect(arrowWords(get(from, all), get(to), { nodes: all, edges })).toBe(words);
  });
});

describe("the settings say what the drawing says", () => {
  it("show the subnet of a database that has no subnet group, and the VPC of a part that was put in one", () => {
    const { edges } = drop("Orders", null, IN_A, network);
    expect(configurationSpecs(get("Orders")).map((s) => s.id)).not.toContain("subnets");
    expect(settableSpecs(get("Orders"), nodes, edges, never).map((s) => s.id)).toEqual(["security_groups", "subnets"]);
    // Without a subnet it can get either.
    expect(settableSpecs(get("Orders"), nodes, network, never).map((s) => s.id)).toEqual(["security_groups", "db_subnet_group"]);
    expect(settableSpecs(get("Internet"), nodes, [inside("Internet", "Main")], never).map((s) => s.id)).toEqual(["vpc"]);
  });
});

describe("what a card says about its parts while the network is hidden", () => {
  it("fits on one line, and only a line that is too long says less", () => {
    const role = part("The role of the shop application", "aws_iam_role", "identity"), rules = part("The rules of the shop application", "aws_security_group", "network_boundary");
    const all = [...nodes.filter((n) => n.id !== "Zone B"), { ...get("Zone B"), data: { ...get("Zone B").data, label: "A long name for the second zone" } }, role, rules];
    const uses = [...network, { id: "r", source: "Shop app", target: role.id, data: { edgeType: "authenticates_via" as const } }, { id: "g", source: "Shop app", target: rules.id, data: { edgeType: "depends_on" as const } }];
    const says = (...subnets: string[]) => summaryOf(get("Shop app"), { nodes: all, edges: [...uses, ...subnets.map((id) => inside("Shop app", id))] }, [get("Shop app")], false, never)?.parts;
    expect(says("Zone B")).toBe("1 subnet · 1 security group · IAM role");
    expect(says("Zone A", "Zone B")).toBe("2 subnets · 1 security group · role");
  });
});
