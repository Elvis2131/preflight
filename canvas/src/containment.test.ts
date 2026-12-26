import { describe, it, expect } from "vitest";
import type { Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { boxesAt, boxesUnder, nameLines } from "./containment";
import { serialize } from "./serialize";

function node(id: string, x: number, y: number, serviceID?: string, w?: number, h?: number): Node<CanvasNodeData> {
  return {
    id,
    type: "golden",
    position: { x, y },
    ...(w ? { style: { width: w, height: h } } : {}),
    data: { nodeType: "network_boundary", label: id, capability: {}, serviceID },
  };
}

const vpc = node("vpc", 0, 0, "aws_vpc", 600, 400);
const subnet = node("sub", 20, 40, "aws_subnet", 260, 190);
const otherSubnet = node("sub2", 320, 40, "aws_subnet", 260, 190);

describe("which boxes a part lies in", () => {
  const card = (x: number, y: number) => ({ ...node("card", x, y), measured: { width: 220, height: 120 } });
  const under = (n: Node<CanvasNodeData>, drawn = [vpc, subnet, otherSubnet]) => boxesUnder(n, [...drawn, n]);

  it("a card inside a subnet inside a VPC lies in both", () => {
    expect(under(card(40, 80))).toEqual({ subnets: ["sub"], vpc: "vpc" });
  });

  it("a card beside the subnets lies in the VPC only, and one outside in nothing", () => {
    expect(under(card(100, 250))).toEqual({ subnets: [], vpc: "vpc" });
    expect(under(card(900, 900))).toEqual({ subnets: [], vpc: null });
  });

  it("a card laid across two subnets lies in both, the one with more of it first", () => {
    expect(under(card(180, 80)).subnets).toEqual(["sub", "sub2"]);
    expect(under(card(200, 80)).subnets).toEqual(["sub2", "sub"]);
  });

  it("counts from exactly a third of the card, on every side", () => {
    // sub is 20..280 by 40..230. A third of 220 is 73.33 and of 120 is 40.
    for (const [x, y, inside] of [[206.6, 80, true], [207, 80, false], [-126.6, 80, true], [-127, 80, false], [40, -40, true], [40, -41, false], [40, 190, true], [40, 191, false]] as const) {
      expect(under(card(x, y), [subnet]).subnets, `${x}, ${y}`).toEqual(inside ? ["sub"] : []);
    }
  });

  it("a corner needs a third of the area, not of the sides", () => {
    // Two thirds of the width on two thirds of the height is four ninths of the card; half on half is a quarter.
    expect(under(card(20 - 73, 0), [subnet]).subnets).toEqual(["sub"]);
    expect(under(card(20 - 110, 40 - 60), [subnet]).subnets).toEqual([]);
  });

  it("a part is in one VPC: the one that most of it lies on", () => {
    const next = node("next", 600, 0, "aws_vpc", 600, 400);
    expect(under(card(480, 250), [vpc, next]).vpc).toBe("vpc");
    expect(under(card(500, 250), [next, vpc]).vpc).toBe("next");
  });

  it("a card that bridges the space between two subnets is in both when they are in one VPC, and in neither between two VPCs", () => {
    const far = node("sub2", 380, 40, "aws_subnet", 260, 190), wide = node("vpc", 0, 0, "aws_vpc", 660, 400); // 100 px between the two
    expect(under(card(220, 80), [wide, subnet, far]).subnets.toSorted()).toEqual(["sub", "sub2"]);
    const [left, right] = [node("left", 0, 0, "aws_vpc", 300, 400), node("right", 360, 0, "aws_vpc", 300, 400)];
    expect(under(card(220, 80), [left, right, subnet, far]).subnets).toEqual([]);
  });

  it("a box is never in itself, and only what is drawn takes anything in", () => {
    expect(boxesUnder(subnet, [vpc, subnet])).toEqual({ subnets: [], vpc: "vpc" });
    expect(boxesUnder(vpc, [vpc])).toEqual({ subnets: [], vpc: null });
    expect(under(card(40, 80), [])).toEqual({ subnets: [], vpc: null });
  });

  it("something new goes where the mouse points, however much of the card would stick out", () => {
    expect(boxesAt({ x: 275, y: 225 }, [vpc, subnet, otherSubnet])).toEqual({ subnets: ["sub"], vpc: "vpc" });
    expect(boxesAt({ x: 300, y: 100 }, [vpc, subnet, otherSubnet])).toEqual({ subnets: [], vpc: "vpc" });
    expect(boxesAt({ x: -5, y: 100 }, [vpc, subnet, otherSubnet])).toEqual({ subnets: [], vpc: null });
  });

  it("the size a box was drawn with wins over a stale measured size", () => {
    const stale = { ...vpc, measured: { width: 150, height: 60 } };
    expect(boxesUnder(otherSubnet, [stale]).vpc).toBe("vpc");
  });
});

// As the browser draws them, on a card. Most of these are near the end of a line.
it.each<[number, string[]]>([
  [1, ["Database", "Elastic Load Balancing", "illicit little list item", "Payment rail (external)", "Web server in zone A", "Queue for e-mail"]],
  [2, ["Customer Orders Database", "Amazon EC2 Auto Scaling", "Payments ledger database", "Web servers in zone A and B", "Orders database (replica)", "MMMMMMMM WWWWWWWW", "Averyveryverylongnamewithoutanyspaceatall"]],
  [3, ["Order history and invoice archive for all customers in EU", "Customer-orders-database-primary-eu-west-1"]],
])("a name that takes %i lines on a card is known to do so before it is drawn", (lines, names) => {
  expect(names.map(nameLines)).toEqual(names.map(() => lines));
});

describe("serialize: placement fields (PC-105)", () => {
  it("emits availability_zone/cidr_block only when entered, never UI-only fields", () => {
    const n = node("sub", 20, 40, "aws_subnet", 260, 190);
    n.data.availabilityZone = "eu-west-1a";
    n.data.cidrBlock = "10.0.1.0/24";
    const out = serialize([n], []).nodes[0];
    expect(out).toMatchObject({ availability_zone: "eu-west-1a", cidr_block: "10.0.1.0/24", service_id: "aws_subnet" });
    expect(Object.keys(out)).not.toContain("position");
    expect(Object.keys(out)).not.toContain("style");
    expect(Object.keys(out)).not.toContain("zIndex");

    const blank = serialize([node("sub", 0, 0, "aws_subnet", 260, 190)], []).nodes[0];
    expect(Object.keys(blank)).not.toContain("availability_zone");
    expect(Object.keys(blank)).not.toContain("cidr_block");
  });
});

describe("serialize: routes and NACL rules (PC-138/PC-139)", () => {
  it("emits routes/nacl_rules only when authored, with the wire names, and no UI-only fields", () => {
    const rt = node("rt", 0, 0, "aws_route_table");
    rt.data.routes = [{ destination_cidr: "0.0.0.0/0", target: "igw" }];
    const nacl = node("nacl", 0, 0, "aws_network_acl");
    nacl.data.naclRules = [{ direction: "ingress", number: 100, protocol: "tcp", from_port: 443, to_port: 443, cidr_block: "0.0.0.0/0", action: "allow" }];
    const [a, b] = serialize([rt, nacl], []).nodes as unknown as Array<Record<string, unknown>>;
    expect(a.routes).toEqual([{ destination_cidr: "0.0.0.0/0", target: "igw" }]);
    expect(b.nacl_rules).toEqual([{ direction: "ingress", number: 100, protocol: "tcp", from_port: 443, to_port: 443, cidr_block: "0.0.0.0/0", action: "allow" }]);
    for (const out of [a, b]) for (const k of ["naclRules", "position", "style"]) expect(Object.keys(out)).not.toContain(k);

    const untouched = serialize([node("rt2", 0, 0, "aws_route_table"), node("n2", 0, 0, "aws_network_acl")], []).nodes as unknown as Array<Record<string, unknown>>;
    for (const out of untouched) {
      expect(Object.keys(out)).not.toContain("routes");
      expect(Object.keys(out)).not.toContain("nacl_rules");
    }
  });

  it("an emptied editor serializes as 'not authored', never an empty list", () => {
    const nacl = node("nacl", 0, 0, "aws_network_acl");
    nacl.data.naclRules = [];
    nacl.data.routes = [];
    const out = serialize([nacl], []).nodes[0] as unknown as Record<string, unknown>;
    expect(Object.keys(out)).not.toContain("nacl_rules");
    expect(Object.keys(out)).not.toContain("routes");
  });
});
