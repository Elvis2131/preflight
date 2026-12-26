import type { Edge, Node } from "@xyflow/react";
import type { NodeType, EdgeType } from "./goldenVocabulary";
import type { ServiceCatalogEntry } from "./api";
import type { CanvasNodeData, CanvasEdgeData } from "./types";
import { containerRank } from "./containment";

export type ServiceNode = Node<CanvasNodeData>;
export type ServiceEdge = Edge<CanvasEdgeData>;

const CONFIGURATION_SERVICES = new Set([
  "aws_vpc", "aws_subnet", "aws_security_group", "aws_iam_role",
  "aws_route_table", "aws_network_acl", "aws_db_subnet_group",
  "aws_elasticache_subnet_group", "aws_internet_gateway", "aws_nat_gateway", "aws_vpc_endpoint",
]);

export function isConfigurationNode(node: ServiceNode): boolean {
  return CONFIGURATION_SERVICES.has(node.data.serviceID ?? "");
}

export const isVPCEndpoint = (node: ServiceNode) => node.data.serviceID === "aws_vpc_endpoint";

// What is on the drawing: the services, the VPCs, subnets and VPC endpoints while the network is shown, and of the other
// parts a service uses (security groups, roles, route tables) the ones somebody put there. An endpoint with an arrow of
// its own is there as long as the arrow.
export function visibleServiceNodes(nodes: ServiceNode[], network: boolean, edges: ServiceEdge[] = []): ServiceNode[] {
  const hasArrow = (id: string) => edges.some((e) => (e.source === id || e.target === id) && !["contained_in", "depends_on", "authenticates_via"].includes(e.data?.edgeType ?? ""));
  return nodes.filter((n) => containerRank(n.data.serviceID) > 0 ? network : isVPCEndpoint(n) ? network || hasArrow(n.id) : !isConfigurationNode(n) || n.data.placedOnCanvas);
}

export interface ConfigurationSpec {
  id: string;
  label: string;
  serviceID: string;
  nodeType: NodeType;
  edgeType: EdgeType;
  multiple?: boolean;
  reverse?: boolean;
}

export const SPECS = {
  security_groups: { id: "security_groups", label: "Security groups", serviceID: "aws_security_group", nodeType: "network_boundary", edgeType: "depends_on", multiple: true },
  iam_role: { id: "iam_role", label: "IAM role", serviceID: "aws_iam_role", nodeType: "identity", edgeType: "authenticates_via" },
  subnets: { id: "subnets", label: "Subnets", serviceID: "aws_subnet", nodeType: "network_boundary", edgeType: "contained_in", multiple: true },
  one_subnet: { id: "subnets", label: "Subnet", serviceID: "aws_subnet", nodeType: "network_boundary", edgeType: "contained_in" },
  vpc: { id: "vpc", label: "VPC", serviceID: "aws_vpc", nodeType: "network_boundary", edgeType: "contained_in" },
  db_subnet_group: { id: "db_subnet_group", label: "DB subnet group", serviceID: "aws_db_subnet_group", nodeType: "network_boundary", edgeType: "contained_in" },
  cache_subnet_group: { id: "cache_subnet_group", label: "Cache subnet group", serviceID: "aws_elasticache_subnet_group", nodeType: "network_boundary", edgeType: "contained_in" },
  route_table: { id: "route_table", label: "Route table", serviceID: "aws_route_table", nodeType: "network_boundary", edgeType: "depends_on" },
  route_tables: { id: "route_tables", label: "Route tables", serviceID: "aws_route_table", nodeType: "network_boundary", edgeType: "depends_on", multiple: true },
  network_acl: { id: "network_acl", label: "Network ACL", serviceID: "aws_network_acl", nodeType: "network_boundary", edgeType: "depends_on" },
  internet_gateway: { id: "internet_gateway", label: "Internet gateway", serviceID: "aws_internet_gateway", nodeType: "network_boundary", edgeType: "contained_in", reverse: true },
  nat_gateway: { id: "nat_gateway", label: "NAT gateway", serviceID: "aws_nat_gateway", nodeType: "network_boundary", edgeType: "contained_in", reverse: true },
} satisfies Record<string, ConfigurationSpec>;

export function configurationSpecs(node: ServiceNode): ConfigurationSpec[] {
  const service = node.data.serviceID;
  if (service === "aws_vpc") return [SPECS.internet_gateway];
  if (service === "aws_default_network_acl") return [SPECS.vpc];
  if (service === "aws_subnet") return [SPECS.vpc, SPECS.route_table, SPECS.network_acl, SPECS.nat_gateway];
  if (service === "aws_db_subnet_group" || service === "aws_elasticache_subnet_group") return [SPECS.subnets];
  if (service === "aws_nat_gateway") return [SPECS.one_subnet];
  if (service === "aws_vpc_endpoint") {
    // A gateway endpoint is a route in route tables; an interface endpoint is an address in subnets.
    const route = [SPECS.vpc, SPECS.route_tables], address = [SPECS.subnets, SPECS.security_groups];
    const type = node.data.serviceSettings?.vpc_endpoint_type;
    return type === "Gateway" ? route : type === "Interface" ? address : [...route, ...address];
  }
  if (isConfigurationNode(node)) return [];
  if (["compute", "container_workload", "managed_database", "cache", "load_balancer"].includes(node.data.nodeType)) {
    const network = service === "aws_db_instance" ? SPECS.db_subnet_group
      : service === "aws_elasticache_replication_group" ? SPECS.cache_subnet_group : SPECS.subnets;
    const role = ["compute", "container_workload"].includes(node.data.nodeType) ? [SPECS.iam_role] : [];
    return [SPECS.security_groups, ...role, network];
  }
  return [];
}

// Which services AWS runs outside the network of a design is a fact of the server's catalogue. They are in no subnet
// and have no security group. Without the server nothing is claimed about any service.
export type Outside = (node: ServiceNode) => boolean;
export function outsideIn(catalogue: ServiceCatalogEntry[]): Outside {
  const ids = new Set(catalogue.filter((s) => s.outside_network?.length).map((s) => s.resource_type));
  return (node) => ids.has(node.data.serviceID ?? "");
}

// What the settings of a part ask for. A place that the design gives in another way is there as well, so that the
// settings never say less than the drawing: a database that was dropped into a subnet, a security group of a VPC. Such a
// database needs no subnet group, so nobody is asked for one.
export function settableSpecs(node: ServiceNode, nodes: ServiceNode[], edges: ServiceEdge[], outside: Outside): ConfigurationSpec[] {
  const given = (spec: ConfigurationSpec) => attachedResources(node.id, spec, nodes, edges).length > 0;
  const all = configurationSpecs(node), groups: ConfigurationSpec[] = [SPECS.db_subnet_group, SPECS.cache_subnet_group];
  const specs = given(SPECS.subnets) ? all.filter((spec) => !groups.includes(spec) || given(spec)) : all;
  const places = [SPECS.subnets, SPECS.vpc].filter((spec) => !specs.some((s) => s.id === spec.id) && given(spec));
  return [...(outside(node) ? specs.filter(given) : specs), ...places];
}

export function attachedResources(ownerID: string, spec: ConfigurationSpec, nodes: ServiceNode[], edges: ServiceEdge[]): ServiceNode[] {
  const ids = new Set(edges.filter((e) => e.data?.edgeType === spec.edgeType && (spec.reverse ? e.target : e.source) === ownerID)
    .map((e) => spec.reverse ? e.source : e.target));
  return nodes.filter((n) => ids.has(n.id) && n.data.serviceID === spec.serviceID);
}

// Settings author ordinary graph relationships. No resource is duplicated or
// deleted when it is shared, and unrelated dependency edges remain untouched.
export function replaceAttachment(ownerID: string, spec: ConfigurationSpec, targetIDs: string[], nodes: ServiceNode[], edges: ServiceEdge[]): ServiceEdge[] {
  const validIDs = new Set(nodes.filter((n) => n.data.serviceID === spec.serviceID && n.id !== ownerID).map((n) => n.id));
  const requested = [...new Set(targetIDs)].filter((id) => validIDs.has(id));
  const selected = spec.multiple ? requested : requested.slice(0, 1);
  const old = attachedResources(ownerID, spec, nodes, edges);
  const oldIDs = new Set(old.map((n) => n.id));
  const remaining = edges.filter((e) => !(e.data?.edgeType === spec.edgeType && (spec.reverse ? e.target : e.source) === ownerID && oldIDs.has(spec.reverse ? e.source : e.target)));
  return remaining.concat(selected.map((id) => {
    const source = spec.reverse ? id : ownerID;
    const target = spec.reverse ? ownerID : id;
    const previous = edges.find((e) => e.source === source && e.target === target && e.data?.edgeType === spec.edgeType);
    return previous ?? { id: `setting:${spec.id}:${source}:${target}`, source, target, type: "default", data: { edgeType: spec.edgeType } };
  }));
}
