import { describe, it, expect } from "vitest";
import type { Edge, Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import { targetsFor, registeredTargets, buildFault, sgRuleToFault, killedTargets, describeFault, ruleLabel, FAULT_KINDS } from "./faultBuilder";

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

describe("faultBuilder (PC-131): names faults, never decides what they break", () => {
  it("offers only what a kind can apply to, from the actual design", () => {
    expect(targetsFor("external_dependency_outage", nodes, []).map((t) => t.value)).toEqual(["rail"]);
    expect(targetsFor("nat_gateway_loss", nodes, []).map((t) => t.value)).toEqual(["nat1"]);
    expect(targetsFor("sg_rule_removal", nodes, []).map((t) => t.value)).toEqual(["sg"]);
    expect(targetsFor("region_loss", nodes, ["eu-west-1"]).map((t) => t.value)).toEqual(["eu-west-1"]);
    // containers are not "lost" as a node; everything else is
    expect(targetsFor("node_loss", nodes, []).map((t) => t.value)).toEqual(["rail", "nat1", "sg", "db"]);
  });

  it("offers each availability zone the subnets are in, once", () => {
    const sub = (id: string, availabilityZone?: string) => n(id, "network_boundary", { serviceID: "aws_subnet", availabilityZone });
    const zoned = [...nodes, sub("s2", "eu-west-1b"), sub("s1", "eu-west-1a"), sub("s3", "eu-west-1b"), n("db2", "managed_database", { availabilityZone: "eu-west-1c" })];
    expect(targetsFor("zone_loss", zoned, [])).toEqual([{ value: "eu-west-1a", label: "eu-west-1a" }, { value: "eu-west-1b", label: "eu-west-1b" }]);
    // No subnet states a zone: the server could not work one out either, so there is nothing to pick.
    expect(targetsFor("zone_loss", nodes, [])).toEqual([]);
    const fault = buildFault("zone_loss", "eu-west-1a");
    expect(fault).toEqual({ type: "zone_loss", target: "eu-west-1a" });
    expect(describeFault(fault)).toBe("lose availability zone eu-west-1a");
    expect(killedTargets([fault])).toEqual([]); // which components go with the zone is the server's answer
  });

  it("an empty design offers nothing, so nothing can be added", () => {
    for (const k of FAULT_KINDS) expect(targetsFor(k.id, [], [])).toEqual([]);
  });

  it("builds the exact declared fault the server expects", () => {
    expect(buildFault("node_loss", "db")).toEqual({ type: "node_loss", target: "db" });
    expect(buildFault("external_dependency_outage", "rail")).toEqual({ type: "external_dependency_outage", target: "rail" });
    const rule = nodes[4].data.securityGroupRules![0];
    expect(buildFault("sg_rule_removal", "sg", rule)).toEqual({
      type: "sg_rule_change",
      target: "sg",
      // core.SGRule has no json tags, so its own field names go on the wire
      sg_rule_remove: { Direction: "ingress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, CIDRs: ["10.0.1.0/24"] },
    });
  });

  it("an SG rule removal without the rule is refused, never guessed", () => {
    expect(() => buildFault("sg_rule_removal", "sg")).toThrow();
  });

  it("omits an empty CIDR/SG source rather than sending a blank one", () => {
    expect(sgRuleToFault({ direction: "egress", protocol: "-1" })).toEqual({ Direction: "egress", Protocol: "-1", FromPort: 0, ToPort: 0 });
  });

  it("paints as 'killed' only the nodes a fault targets as lost", () => {
    const faults = [buildFault("node_loss", "db"), buildFault("external_dependency_outage", "rail"), buildFault("region_loss", "eu-west-1"), buildFault("sg_rule_removal", "sg", nodes[4].data.securityGroupRules![0])];
    expect(killedTargets(faults)).toEqual(["db", "rail"]);
  });

  it("describes a fault in words", () => {
    expect(describeFault({ type: "node_loss", target: "db" })).toBe("lose db");
    expect(describeFault({ type: "mystery", target: "x" })).toBe("mystery x");
    const name = (id: string) => ({ db: "Orders database", lb: "Web balancer", app: "Orders app", nat1: "NAT A", egress: "Way out", acl: "Public rules" })[id] ?? id;
    expect(describeFault({ type: "nat_gateway_loss", target: "nat1" }, name)).toBe("lose NAT A");
    expect(describeFault({ type: "nat_gateway_loss", target: "egress" }, name)).toBe("lose NAT gateway Way out");
    expect(describeFault({ type: "nacl_rule_change", target: "acl" }, name)).toBe("nacl rule change Public rules"); // saved through the API
    expect(describeFault({ type: "node_loss", target: "db" }, name)).toBe("lose Orders database");
    expect(describeFault({ type: "target_deregistration", target: "lb", deregister_target: "app" }, name)).toBe("take Orders app out of Web balancer");
    expect(describeFault({ type: "zone_loss", target: "db" }, name)).toBe("lose availability zone db"); // a zone is not a component
  });
});

describe("target deregistration (PC-130)", () => {
  const lbNodes = [n("lb", "load_balancer"), n("lb2", "load_balancer"), n("app", "container_workload"), n("db", "managed_database")];
  const e = (id: string, source: string, target: string, edgeType: CanvasEdgeData["edgeType"]): Edge<CanvasEdgeData> => ({ id, source, target, data: { edgeType } as CanvasEdgeData });
  const edges = [e("1", "lb", "app", "routes_to"), e("2", "app", "db", "reads/writes")];

  it("offers only a load balancer that has drawn targets", () => {
    expect(targetsFor("target_deregistration", lbNodes, [], edges).map((t) => t.value)).toEqual(["lb"]);
    expect(targetsFor("target_deregistration", lbNodes, [], [])).toEqual([]);
    const names = (id: string) => ({ lb: "Web balancer", app: "Orders app" })[id] ?? id;
    expect(targetsFor("target_deregistration", lbNodes, [], edges, names)).toEqual([{ value: "lb", label: "Web balancer" }]);
    expect(registeredTargets("lb", lbNodes, edges, names)).toContainEqual({ value: "app", label: "Orders app" });
  });

  it("lists a load balancer's own routes_to targets, nothing else", () => {
    expect(registeredTargets("lb", lbNodes, edges).map((t) => t.value)).toEqual(["app"]);
    expect(registeredTargets("lb2", lbNodes, edges)).toEqual([]);
  });

  it("builds the declared fault, refusing to guess the target", () => {
    expect(buildFault("target_deregistration", "lb", undefined, "app")).toEqual({ type: "target_deregistration", target: "lb", deregister_target: "app" });
    expect(() => buildFault("target_deregistration", "lb")).toThrow();
    expect(describeFault({ type: "target_deregistration", target: "lb", deregister_target: "app" })).toBe("take app out of lb");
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
