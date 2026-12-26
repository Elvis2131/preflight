import { describe, it, expect } from "vitest";
import type { Edge, Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import { failures, registeredTargets, sgRuleToFault, killedTargets, describeFault, ruleLabel } from "./faultBuilder";

function n(id: string, nodeType: CanvasNodeData["nodeType"], extra: Partial<CanvasNodeData> = {}): Node<CanvasNodeData> {
  return { id, type: "golden", position: { x: 0, y: 0 }, data: { nodeType, label: id.toUpperCase(), capability: {}, ...extra } };
}

const nodes = [
  n("vpc", "network_boundary", { serviceID: "aws_vpc" }),
  n("sub", "network_boundary", { serviceID: "aws_subnet" }),
  n("rail", "external_dependency"),
  n("nat1", "network_boundary", { serviceID: "aws_nat_gateway" }),
  n("sg", "network_boundary", { securityGroupRules: [{ direction: "ingress", protocol: "tcp", from_port: 5432, to_port: 5432, cidr_blocks: ["10.0.1.0/24"] }] }),
  n("db", "managed_database"),
];

const said = (list: { label: string }[]) => list.map((f) => f.label);

describe("the list of what can fail: names faults, never decides what they break", () => {
  it("is one list from the actual design, with the likely ones first and the rest apart", () => {
    const sub = (id: string, availabilityZone?: string) => n(id, "network_boundary", { serviceID: "aws_subnet", availabilityZone });
    const drawn = [...nodes, sub("s2", "eu-west-1b"), sub("s1", "eu-west-1a"), sub("s3", "eu-west-1b"), n("lb", "load_balancer"), n("app", "compute"), n("rt", "network_boundary", { serviceID: "aws_route_table" })];
    const { likely, more } = failures(drawn, [], ["eu-west-1"]);
    expect(said(likely)).toEqual(["Lose zone eu-west-1a", "Lose zone eu-west-1b", "db stops", "app stops", "lb stops", "rail stops", "nat1 stops", "Lose region eu-west-1"]);
    // A VPC and a subnet are places. They go with a zone or a region, and do not fail by themselves.
    expect(said(more)).toEqual(["sg stops", "rt stops", "sg loses a rule: Inbound TCP, port 5432, from 10.0.1.0/24"]);
  });

  it("each is the exact fault the server expects", () => {
    const { likely, more } = failures([...nodes, n("s1", "network_boundary", { serviceID: "aws_subnet", availabilityZone: "eu-west-1a" })], [], ["eu-west-1"]);
    expect(likely.map((f) => f.fault)).toEqual([
      { type: "zone_loss", target: "eu-west-1a" }, { type: "node_loss", target: "db" }, { type: "external_dependency_outage", target: "rail" },
      { type: "nat_gateway_loss", target: "nat1" }, { type: "region_loss", target: "eu-west-1" },
    ]);
    // core.SGRule has no json tags, so its own field names go on the wire.
    expect(more.at(-1)!.fault).toEqual({ type: "sg_rule_change", target: "sg", sg_rule_remove: { Direction: "ingress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, CIDRs: ["10.0.1.0/24"] } });
  });

  it("no subnet states a zone: the server could not work one out either, so there is none to lose", () => {
    expect(said(failures(nodes, [], []).likely)).toEqual(["db stops", "rail stops", "nat1 stops"]);
  });

  it("an empty design offers nothing, so nothing can be picked", () => {
    expect(failures([], [], [])).toEqual({ likely: [], more: [] });
  });

  it("two services with one name are told apart by where they are", () => {
    const names = (id: string) => ({ a: "Amazon EC2", b: "Amazon EC2", s1: "Public A", s2: "Public B" })[id] ?? id;
    const drawn = [n("s1", "network_boundary", { serviceID: "aws_subnet" }), n("s2", "network_boundary", { serviceID: "aws_subnet" }), n("a", "compute"), n("b", "compute")];
    const inside = (source: string, target: string) => ({ id: source + target, source, target, data: { edgeType: "contained_in" } }) as Edge<CanvasEdgeData>;
    expect(said(failures(drawn, [inside("a", "s1"), inside("b", "s2")], [], names).likely)).toEqual(["Amazon EC2 in Public A stops", "Amazon EC2 in Public B stops"]);
  });

  it("omits an empty CIDR/SG source rather than sending a blank one", () => {
    expect(sgRuleToFault({ direction: "egress", protocol: "-1" })).toEqual({ Direction: "egress", Protocol: "-1", FromPort: 0, ToPort: 0 });
  });

  it("paints as lost only the nodes a fault targets", () => {
    const { likely, more } = failures(nodes, [], ["eu-west-1"]);
    // Which services go with a zone or a region is the server's answer.
    expect(killedTargets([...likely, ...more.filter((f) => f.fault.type === "sg_rule_change")].map((f) => f.fault))).toEqual(["db", "rail", "nat1"]);
    expect(killedTargets([{ type: "zone_loss", target: "eu-west-1a" }])).toEqual([]);
  });

  it("says a saved failure in the same words as the list", () => {
    const name = (id: string) => ({ db: "Orders database", lb: "Web balancer", app: "Orders app", nat1: "NAT A", acl: "Public rules" })[id] ?? id;
    expect(describeFault({ type: "nat_gateway_loss", target: "nat1" }, name)).toBe("NAT A stops");
    expect(describeFault({ type: "node_loss", target: "db" }, name)).toBe("Orders database stops");
    expect(describeFault({ type: "external_dependency_outage", target: "app" }, name)).toBe("Orders app stops");
    expect(describeFault({ type: "target_deregistration", target: "lb", deregister_target: "app" }, name)).toBe("Take Orders app out of Web balancer");
    expect(describeFault({ type: "zone_loss", target: "db" }, name)).toBe("Lose zone db"); // a zone is not a service
    expect(describeFault({ type: "region_loss", target: "eu-west-1" }, name)).toBe("Lose region eu-west-1");
    // Saved through the API: this page cannot build them.
    expect(describeFault({ type: "nacl_rule_change", target: "acl" }, name)).toBe("Public rules: nacl rule change");
    expect(describeFault({ type: "sg_rule_change", target: "acl" }, name)).toBe("Public rules: sg rule change");
  });
});

describe("target deregistration (PC-130)", () => {
  const lbNodes = [n("lb", "load_balancer"), n("lb2", "load_balancer"), n("app", "container_workload"), n("db", "managed_database")];
  const e = (id: string, source: string, target: string, edgeType: CanvasEdgeData["edgeType"]): Edge<CanvasEdgeData> => ({ id, source, target, data: { edgeType } as CanvasEdgeData });
  const edges = [e("1", "lb", "app", "routes_to"), e("2", "app", "db", "reads/writes")];

  it("offers it only for a load balancer that has drawn targets, with the target by name", () => {
    const names = (id: string) => ({ lb: "Web balancer", app: "Orders app" })[id] ?? id;
    expect(failures(lbNodes, edges, [], names).more).toEqual([{ label: "Take Orders app out of Web balancer", fault: { type: "target_deregistration", target: "lb", deregister_target: "app" } }]);
    expect(failures(lbNodes, [], []).more).toEqual([]);
  });

  it("lists a load balancer's own routes_to targets, nothing else", () => {
    expect(registeredTargets("lb", lbNodes, edges)).toEqual(["app"]);
    expect(registeredTargets("lb2", lbNodes, edges)).toEqual([]);
  });
});

describe("ruleLabel", () => {
  it("says a rule in words, with the other group by its name", () => {
    const names = (id: string) => ({ sg_lb: "Load balancer firewall" })[id] ?? id;
    expect(ruleLabel({ direction: "ingress", protocol: "tcp", from_port: 443, to_port: 443, cidr_blocks: ["0.0.0.0/0"] }, names)).toBe("Inbound TCP, port 443, from 0.0.0.0/0");
    expect(ruleLabel({ direction: "ingress", protocol: "tcp", from_port: 8080, to_port: 8090, source_security_group: "sg_lb" }, names)).toBe("Inbound TCP, ports 8080 to 8090, from Load balancer firewall");
    expect(ruleLabel({ direction: "egress", protocol: "-1", from_port: 0, to_port: 0, cidr_blocks: ["0.0.0.0/0"] }, names)).toBe("Outbound any protocol, all ports, to 0.0.0.0/0");
    expect(ruleLabel({ direction: "ingress", protocol: "all", cidr_blocks: ["10.0.0.0/8"] }, names)).toBe("Inbound any protocol, all ports, from 10.0.0.0/8");
  });

  // The server cannot check such a rule and says so. "All ports, from anywhere" would say the opposite of an unfinished rule.
  it("says what an unfinished rule leaves out", () => {
    expect(ruleLabel({ direction: "ingress", protocol: "tcp" })).toBe("Inbound TCP, no ports given, no source given");
    expect(ruleLabel({ direction: "egress", protocol: "-1" })).toBe("Outbound any protocol, all ports, no destination given");
    expect(ruleLabel({ direction: "ingress", protocol: "", cidr_blocks: ["10.0.0.0/8"] })).toBe("Inbound, no protocol given, from 10.0.0.0/8");
  });
});
