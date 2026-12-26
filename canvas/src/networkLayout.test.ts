import { describe, expect, it } from "vitest";
import { boxesUnder, containerRank, CONTAINER_SIZE, holds, NOWHERE, overlaps, rectOf } from "./containment";
import { arrangeNetwork } from "./networkLayout";
import { dropPart, placeIsShown, placeOf, takes } from "./placement";
import { serialize } from "./serialize";
import { visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { templateToCanvasState } from "./templateLoader";
import { everyDesign, templateFiles } from "./testDesigns";

const outside = (n: ServiceNode) => ["aws_s3_bucket", "aws_sqs_queue", "aws_dynamodb_table"].includes(n.data.serviceID ?? "");

const isBox = (n: ServiceNode) => containerRank(n.data.serviceID) > 0;
const drawnOf = (nodes: ServiceNode[]) => nodes.filter((n) => isBox(n) || visibleServiceNodes([n], false).length > 0);

describe("Arrange with the network on the drawing", () => {
  it.each(everyDesign)("%s: changes positions and box sizes only, and what lies where means the same as the design", (_, { nodes, edges }) => {
    const arranged = arrangeNetwork(nodes, edges, drawnOf(nodes), outside), drawn = drawnOf(arranged), design = { nodes: arranged, edges };
    expect(serialize(arranged, edges)).toEqual(serialize(nodes, edges));

    for (const n of drawn) {
      const under = boxesUnder(n, drawn), place = placeOf(n.id, design);
      if (takes(n) === "nothing") continue;
      // Dropping it where it lies changes nothing.
      expect(dropPart(n, under, under, design, outside).edges, `${n.id} dropped where it lies`).toBe(edges);
      if (isBox(n)) continue;
      // Its place can be read from the drawing, or it lies beside its subnets and in none.
      if (!placeIsShown(n, design, drawn)) expect(under.subnets, `${n.id}, in ${place.subnets}`).toEqual([]);
      if (place.subnets.length === 1) expect(under.subnets, n.id).toEqual(place.subnets);
      if (placeIsShown(n, design, drawn) && place.subnets.length) expect(placeOf(n.id, { ...design, edges: dropPart(n, NOWHERE, under, { nodes: arranged, edges: edges.filter((e) => e.source !== n.id) }, () => false).edges }).subnets).toEqual(place.subnets);
    }

    // Nothing lies on anything it does not belong to.
    for (const a of drawn) for (const b of drawn) {
      if (a.id === b.id) continue;
      const over = overlaps(rectOf(a), rectOf(b));
      if (!isBox(a) && !isBox(b)) expect(over, `${a.id} on ${b.id}`).toBe(false);
      if (isBox(a) && isBox(b)) {
        const belongs = placeOf(a.id, design).vpc === b.id || placeOf(b.id, design).vpc === a.id;
        expect(over, `${a.id} on ${b.id}`).toBe(belongs);
        if (placeOf(a.id, design).vpc === b.id) expect(holds(rectOf(b), rectOf(a)), `${a.id} in ${b.id}`).toBe(true);
      }
      if (!isBox(a) && containerRank(b.data.serviceID) === 2) {
        const { subnets } = placeOf(a.id, design);
        if (over) expect(subnets, `${a.id} on ${b.id}`).toContain(b.id);
        if (takes(a) !== "nothing" && subnets.length === 1 && subnets[0] === b.id) expect(holds(rectOf(b), rectOf(a)), `${a.id} in ${b.id}`).toBe(true);
      }
    }
  });

  it("sets two services with the same neighbours side by side, with the one before them over their middle", () => {
    const node = (id: string, serviceID: string): ServiceNode => ({ id, type: "golden", position: { x: 0, y: 0 }, ...(CONTAINER_SIZE[serviceID] ? {} : { measured: { width: 220, height: 64 } }), data: { label: id, serviceID, nodeType: "external_dependency", capability: {} } });
    const nodes = [node("vpc", "aws_vpc"), node("zone", "aws_subnet"), node("entry", "aws_lb"), node("office", "x"), node("line", "aws_dx_connection"), node("backup", "aws_vpn_connection"), node("hub", "aws_ec2_transit_gateway")];
    const link = (source: string, target: string, edgeType: "contained_in" | "routes_to" = "routes_to"): ServiceEdge => ({ id: `${source}>${target}`, source, target, data: { edgeType } });
    const edges = [link("zone", "vpc", "contained_in"), link("entry", "zone", "contained_in"), link("office", "line"), link("office", "backup"), link("line", "hub"), link("backup", "hub"), link("hub", "entry")];
    const at = new Map(arrangeNetwork(nodes, edges, nodes, outside).map((n) => [n.id, rectOf(n)]));
    const [office, line, backup, hub, vpc] = ["office", "line", "backup", "hub", "vpc"].map((id) => at.get(id)!);
    expect(backup.y).toBe(line.y);
    const middle = (backup.x + line.x) / 2;
    expect([office.x, hub.x]).toEqual([middle, middle]);
    expect(office.y < line.y && line.y < hub.y).toBe(true);
    expect(Math.max(line.x, backup.x) + 220).toBeLessThan(vpc.x);
  });

  it("gives the same drawing the second time", () => {
    for (const [name, { nodes, edges }] of everyDesign) {
      const once = arrangeNetwork(nodes, edges, drawnOf(nodes), outside), twice = arrangeNetwork(once, edges, drawnOf(once), outside);
      expect(twice.map((n) => [n.id, rectOf(n)]), name).toEqual(once.map((n) => [n.id, rectOf(n)]));
    }
  });

  it("lays a load balancer and a database of two zones across both, with the traffic from top to bottom", () => {
    const { nodes, edges } = templateToCanvasState({ canvas: templateFiles["../../golden/templates/three-tier-vpc/canvas.json"], layout: {} });
    const arranged = arrangeNetwork(nodes, edges, drawnOf(nodes), outside), drawn = drawnOf(arranged);
    const get = (id: string) => arranged.find((n) => n.id === id)!;
    const across = (id: string) => boxesUnder(get(id), drawn).subnets.sort();
    expect(across("aws_lb.web")).toEqual(["aws_subnet.public_a", "aws_subnet.public_b"]);
    expect(across("aws_eks_cluster.app")).toEqual(["aws_subnet.private_a", "aws_subnet.private_b"]);
    expect(across("aws_db_instance.db")).toEqual(["aws_subnet.data_a", "aws_subnet.data_b"]);
    const down = ["aws_lb.web", "aws_eks_cluster.app", "aws_db_instance.db"].map((id) => get(id).position.y);
    expect([...down].sort((a, b) => a - b)).toEqual(down);
    // One zone is one column.
    expect(new Set(["public_a", "private_a", "data_a"].map((id) => get(`aws_subnet.${id}`).position.x)).size).toBe(1);
    // The DNS name comes before the VPC.
    expect(get("aws_route53_record.app").position.x).toBeLessThan(get("aws_vpc.main").position.x);
  });
});
