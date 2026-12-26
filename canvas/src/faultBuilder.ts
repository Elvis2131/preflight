import type { Edge, Node } from "@xyflow/react";
import type { Fault, FaultSGRule } from "./api";
import { containerRank } from "./containment";
import type { NodeType } from "./goldenVocabulary";
import { isConfigurationNode } from "./serviceConfiguration";
import type { CanvasEdgeData, CanvasNodeData, CanvasSecurityGroupRule } from "./types";

// faultBuilder.ts (PC-131): what can fail in the design on the canvas, and the declared Fault the server simulates for
// it. It only NAMES faults: which one applies to which service is a menu, and whether it breaks anything is the server's
// answer. Faults are always declared exactly (the Card: no "random misconfiguration" generator), so results repeat.

// The names on the drawing.
type Names = (id: string) => string;

export interface Failure { label: string; fault: Fault }

// The order in which somebody asks: a zone first, then what holds the data, runs the application and lets people in.
const ORDER: NodeType[] = ["managed_database", "cache", "compute", "container_workload", "load_balancer", "queue/stream", "object_store", "dns", "external_dependency"];

// Everything that can fail in this design, as one list: the likely ones first, and more, which is what few people look
// for. It is empty when nothing is drawn.
export function failures(nodes: Node<CanvasNodeData>[], edges: Edge<CanvasEdgeData>[], regions: string[], labelForNode: Names = (id) => id): { likely: Failure[]; more: Failure[] } {
  if (nodes.length === 0) return { likely: [], more: [] };
  const subnets = new Set(nodes.filter((n) => n.data.serviceID === "aws_subnet").map((n) => n.id));
  const services = nodes.filter((n) => containerRank(n.data.serviceID) === 0);
  // Two services with one name are told apart by where they are.
  const names: Names = (id) => {
    const name = labelForNode(id), twice = services.filter((n) => labelForNode(n.id) === name).length > 1;
    const place = twice && edges.find((e) => e.source === id && e.data?.edgeType === "contained_in" && subnets.has(e.target))?.target;
    return place ? `${name} in ${labelForNode(place)}` : name;
  };
  const failure = (fault: Fault): Failure => ({ label: describeFault(fault, names), fault });
  const stops = (n: Node<CanvasNodeData>) => failure({ type: n.data.nodeType === "external_dependency" ? "external_dependency_outage" : n.data.serviceID === NAT ? "nat_gateway_loss" : "node_loss", target: n.id });

  // The zones the subnets are in: the only zones the server can work out a loss for.
  const zones = [...new Set(nodes.flatMap((n) => subnets.has(n.id) && n.data.availabilityZone ? [n.data.availabilityZone] : []))].sort();
  const main = services.filter((n) => !isConfigurationNode(n) && ORDER.includes(n.data.nodeType)).sort((a, b) => ORDER.indexOf(a.data.nodeType) - ORDER.indexOf(b.data.nodeType));
  const nat = services.filter((n) => n.data.serviceID === NAT);
  return {
    likely: [
      ...zones.map((target) => failure({ type: "zone_loss", target })), ...main.map(stops), ...nat.map(stops),
      ...regions.map((target) => failure({ type: "region_loss", target })),
    ],
    more: [
      ...services.filter((n) => !main.includes(n) && !nat.includes(n)).map(stops),
      ...nodes.flatMap((n) => (n.data.securityGroupRules ?? []).map((rule) => failure({ type: "sg_rule_change", target: n.id, sg_rule_remove: sgRuleToFault(rule) }))),
      // Without a drawn target it is not known what is registered, and the server refuses the fault rather than guess.
      ...nodes.filter((n) => n.data.nodeType === "load_balancer").flatMap((n) => registeredTargets(n.id, nodes, edges).map((target) => failure({ type: "target_deregistration", target: n.id, deregister_target: target }))),
    ],
  };
}
const NAT = "aws_nat_gateway";

// The targets drawn for a load balancer: its outgoing routes_to edges.
export function registeredTargets(lbID: string, nodes: Node<CanvasNodeData>[], edges: Edge<CanvasEdgeData>[]): string[] {
  const drawn = new Set(nodes.map((n) => n.id));
  return edges.filter((e) => e.source === lbID && e.data?.edgeType === "routes_to" && drawn.has(e.target)).map((e) => e.target);
}

export function ruleLabel(r: CanvasSecurityGroupRule, labelForNode: Names = (id) => id): string {
  const inbound = r.direction === "ingress", protocol = r.protocol.trim().toLowerCase(), any = protocol === "-1" || protocol === "all";
  const ports = any ? "all ports" : r.from_port === undefined && r.to_port === undefined ? "no ports given"
    : r.from_port === r.to_port ? `port ${r.from_port}` : `ports ${r.from_port ?? 0} to ${r.to_port ?? "?"}`;
  const other = r.source_security_group ? labelForNode(r.source_security_group) : (r.cidr_blocks ?? []).join(", ");
  return [
    `${inbound ? "Inbound" : "Outbound"}${any ? " any protocol" : protocol ? ` ${protocol.toUpperCase()}` : ""}`,
    protocol ? ports : "no protocol given",
    other ? `${inbound ? "from" : "to"} ${other}` : `no ${inbound ? "source" : "destination"} given`,
  ].join(", ");
}

// sgRuleToFault names the EXACT authored rule to remove, in core.SGRule's own (untagged)
// field names, so the server matches it against the rule it ingested — never a fuzzy match.
export function sgRuleToFault(r: CanvasSecurityGroupRule): FaultSGRule {
  return {
    Direction: r.direction,
    Protocol: r.protocol,
    FromPort: r.from_port ?? 0,
    ToPort: r.to_port ?? 0,
    ...(r.cidr_blocks && r.cidr_blocks.length > 0 ? { CIDRs: r.cidr_blocks } : {}),
    ...(r.source_security_group ? { SourceSG: r.source_security_group } : {}),
  };
}

const ruleOf = (r: FaultSGRule): CanvasSecurityGroupRule => ({ direction: r.Direction as CanvasSecurityGroupRule["direction"], protocol: r.Protocol, from_port: r.FromPort, to_port: r.ToPort, cidr_blocks: r.CIDRs, source_security_group: r.SourceSG });

// What a fault is, in the words of the list, also for a scenario that was saved. A zone or region is its own name.
export function describeFault(f: Fault, labelForNode: Names = (id) => id): string {
  const name = labelForNode(f.target);
  switch (f.type) {
    case "node_loss":
    case "external_dependency_outage":
    case "nat_gateway_loss":
      return `${name} stops`;
    case "zone_loss":
      return `Lose zone ${f.target}`;
    case "region_loss":
      return `Lose region ${f.target}`;
    case "target_deregistration":
      return `Take ${labelForNode(f.deregister_target ?? "")} out of ${name}`;
    case "sg_rule_change":
      if (f.sg_rule_remove) return `${name} loses a rule: ${ruleLabel(ruleOf(f.sg_rule_remove), labelForNode)}`;
  }
  return `${name}: ${f.type.replaceAll("_", " ")}`; // one this page cannot build, saved through the API
}

// killedTargets: which node IDs the canvas should paint as the ones the architect
// targeted. Presentation only — what is severed or cascaded comes from the server.
export function killedTargets(faults: Fault[]): string[] {
  return faults
    .filter((f) => f.type === "node_loss" || f.type === "external_dependency_outage" || f.type === "nat_gateway_loss")
    .map((f) => f.target);
}
