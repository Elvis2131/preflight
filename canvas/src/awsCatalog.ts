import { listCatalogCoverage, listLocalCoverage, listServiceCatalog, type CloudCoverage, type ServedCatalogEntry, type ServiceCatalogEntry } from "./api";
import { AWS_DIRECTORY_SERVICES } from "./awsServiceDirectory";

export interface AWSServiceCatalogEntry extends ServiceCatalogEntry {
  display_name?: string;
  category?: string;
  documentation_url?: string;
}

// Infrastructure entries supplement the AWS product directory. Model support is
// always supplied by the backend registry, including when the UI works offline.
export const DEFAULT_AWS_SERVICE_CATALOG: ServiceCatalogEntry[] = [
  { resource_type: "aws_lambda_function", node_type: "compute", capability_level: "UNMODELED" },
  { resource_type: "aws_eks_cluster", node_type: "container_workload", capability_level: "UNMODELED" },
  { resource_type: "aws_db_instance", node_type: "managed_database", capability_level: "UNMODELED" },
  { resource_type: "aws_dynamodb_table", node_type: "managed_database", capability_level: "UNMODELED" },
  { resource_type: "aws_elasticache_replication_group", node_type: "cache", capability_level: "UNMODELED" },
  { resource_type: "aws_lb", node_type: "load_balancer", capability_level: "UNMODELED" },
  { resource_type: "aws_sqs_queue", node_type: "queue/stream", capability_level: "UNMODELED" },
  { resource_type: "aws_sns_topic", node_type: "queue/stream", capability_level: "UNMODELED" },
  { resource_type: "aws_s3_bucket", node_type: "object_store", capability_level: "UNMODELED" },
  { resource_type: "aws_route53_record", node_type: "dns", capability_level: "UNMODELED" },
  { resource_type: "aws_vpc", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_subnet", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_internet_gateway", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_nat_gateway", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_route_table", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_network_acl", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_security_group", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_wafv2_web_acl", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_db_subnet_group", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_elasticache_subnet_group", node_type: "network_boundary", capability_level: "UNMODELED" },
  { resource_type: "aws_iam_role", node_type: "identity", capability_level: "UNMODELED" },
];

// CatalogInput is an entry straight from the server, or one this function already completed.
type CatalogInput = ServiceCatalogEntry | ServedCatalogEntry;

export function awsOnlyCatalog(entries: CatalogInput[]): AWSServiceCatalogEntry[] {
  const byID = new Map<string, AWSServiceCatalogEntry>();
  for (const entry of AWS_DIRECTORY_SERVICES) {
    byID.set(entry.resource_type, { ...entry, capability_level: "UNMODELED" });
  }
  for (const entry of DEFAULT_AWS_SERVICE_CATALOG) {
    byID.set(entry.resource_type, { ...byID.get(entry.resource_type), ...entry, capability_level: "UNMODELED" });
  }
  for (const entry of entries) {
    if (!entry.resource_type.startsWith("aws_")) continue;
    // The server lists some services by name only. Without a component type from it or the directory, there is
    // nowhere in the palette to put one.
    const { node_type, capability_level = "UNMODELED", ...known } = { ...byID.get(entry.resource_type), ...entry };
    if (node_type) byID.set(entry.resource_type, { ...known, node_type, capability_level });
  }
  return Array.from(byID.values());
}

// withLocalCoverage (PC-178) attaches the server's local-lab coverage to each entry that does
// not already carry it. Entries the server said nothing about stay without one: the UI shows no
// badge rather than an invented level.
export function withLocalCoverage<T extends ServiceCatalogEntry>(entries: T[], coverage: { resource_type: string; local_coverage: string }[]): T[] {
  const byType = new Map(coverage.map((c) => [c.resource_type, c.local_coverage]));
  return entries.map((e) => (e.local_coverage || !byType.has(e.resource_type) ? e : { ...e, local_coverage: byType.get(e.resource_type) }));
}

// Nobody has written down yet what this service connects to. The parts of a network (a subnet, a security group) are
// simulated as what they are and do not connect to anything themselves, so they carry no such note.
export const connectionsUnchecked = ({ coverage, connections_reviewed }: Pick<ServiceCatalogEntry, "coverage" | "connections_reviewed">) =>
  !!coverage && !connections_reviewed && coverage !== "simulated";

// loadCatalog asks for the services and for how much is known about them. Either can fail alone: what did not come is
// undefined, and never takes the other with it.
export async function loadCatalog(): Promise<{ entries?: AWSServiceCatalogEntry[]; coverage?: CloudCoverage }> {
  const [entries, coverage] = await Promise.all([loadServiceCatalog().catch(() => undefined), listCatalogCoverage().catch(() => undefined)]);
  return { entries, coverage: coverage?.find((c) => c.cloud === "aws") };
}

// loadServiceCatalog fetches the registry's services and its local coverage and merges them with
// the AWS directory. The coverage request failing never hides the catalog.
export async function loadServiceCatalog(): Promise<AWSServiceCatalogEntry[]> {
  const [list, coverage] = await Promise.all([listServiceCatalog(), listLocalCoverage().catch(() => [])]);
  return withLocalCoverage(awsOnlyCatalog(list), coverage);
}
