import { afterEach, describe, expect, it, vi } from "vitest";
import { awsOnlyCatalog, connectionsUnchecked, loadCatalog } from "./awsCatalog";
import { NODE_TYPES } from "./goldenVocabulary";
import { labelForService } from "./awsIcons";

describe("loading what the server knows", () => {
  afterEach(() => vi.unstubAllGlobals());
  const service = { resource_type: "aws_db_instance", node_type: "managed_database", settings: [{ key: "engine", label: "database engine", values: [] }] };
  const replies = (failing: string) => vi.stubGlobal("fetch", async (url: string) => url.includes(failing) ? new Response("{}", { status: 500 })
    : new Response(JSON.stringify(url.endsWith("/services") ? [service] : url.endsWith("/catalog/coverage") ? [{ cloud: "aws", listed: 1, reviewed: 1, simulated: 1 }] : [])));

  it("keeps the services and their settings when only the counts fail", async () => {
    replies("/catalog/coverage");
    const loaded = await loadCatalog();
    expect(loaded.entries?.find((e) => e.resource_type === "aws_db_instance")?.settings).toHaveLength(1);
    expect(loaded.coverage).toBeUndefined();
  });

  it("keeps the counts when only the services fail, and gives no list to mistake for one", async () => {
    replies("/catalog/services");
    expect(await loadCatalog()).toEqual({ entries: undefined, coverage: { cloud: "aws", listed: 1, reviewed: 1, simulated: 1 } });
  });
});

describe("AWS service catalog fallback", () => {
  it("contains the authored AWS canvas services even when the backend catalog is unavailable", () => {
    const ids = new Set(awsOnlyCatalog([]).map((e) => e.resource_type));
    for (const id of [
      "aws_vpc",
      "aws_subnet",
      "aws_route_table",
      "aws_security_group",
      "aws_network_acl",
      "aws_lambda_function",
      "aws_db_instance",
      "aws_lb",
    ]) {
      expect(ids.has(id), id).toBe(true);
    }
  });

  it("keeps the UI AWS-only and lets backend AWS rows override fallback rows", () => {
    const merged = awsOnlyCatalog([
      { resource_type: "google_sql_database", node_type: "managed_database", capability_level: "known" },
      { resource_type: "aws_lb", node_type: "load_balancer", capability_level: "backend" },
    ]);
    expect(merged.some((e) => !e.resource_type.startsWith("aws_"))).toBe(false);
    expect(merged.find((e) => e.resource_type === "aws_lb")?.capability_level).toBe("backend");
    expect(merged.length).toBe(awsOnlyCatalog([]).length);
    expect(merged.find((e) => e.resource_type === "aws_lb")?.documentation_url).toBeTruthy();
  });

  it("covers the AWS product directory with unique services assigned to real core types", () => {
    const catalog = awsOnlyCatalog([]);
    expect(catalog.length).toBeGreaterThan(250);
    expect(new Set(catalog.map((s) => s.resource_type)).size).toBe(catalog.length);
    for (const entry of catalog) {
      expect(NODE_TYPES).toContain(entry.node_type);
      expect(labelForService(entry.resource_type)).not.toBe(entry.resource_type);
      expect(labelForService(entry.resource_type)).not.toMatch(/azure/i);
    }
    for (const [id, group] of [
      ["aws_instance", "compute"], ["aws_ecs_service", "container_workload"],
      ["aws_rds_cluster", "managed_database"], ["aws_memorydb_cluster", "managed_database"],
      ["aws_cloudwatch_event_bus", "queue/stream"], ["aws_cloudfront_distribution", "load_balancer"],
      ["aws_route53_resolver_endpoint", "dns"], ["aws_networkfirewall_firewall", "network_boundary"],
      ["aws_cognito_user_pool", "identity"], ["aws_service:bedrock", "external_dependency"],
    ]) expect(catalog.find((s) => s.resource_type === id)?.node_type).toBe(group);
  });

  it("never treats directory breadth as backend simulation support", () => {
    expect(awsOnlyCatalog([]).every((s) => s.capability_level === "UNMODELED")).toBe(true);
    const merged = awsOnlyCatalog([{ resource_type: "aws_lambda_function", node_type: "compute", capability_level: "CONNECTIVITY" }]);
    expect(merged.find((s) => s.resource_type === "aws_lambda_function")?.capability_level).toBe("CONNECTIVITY");
    expect(merged.find((s) => s.resource_type === "aws_instance")?.capability_level).toBe("UNMODELED");
  });
});

describe("services the server lists by name only", () => {
  const listed = (resource_type: string, extra = {}) => ({ resource_type, coverage: "listed" as const, connections_reviewed: false, settings: [], ...extra });

  it("keep what the directory says about them and gain what the server says", () => {
    const engine = { key: "engine", label: "database engine", values: [{ value: "mysql", label: "MySQL" }, { value: "postgres", label: "PostgreSQL" }] };
    const merged = awsOnlyCatalog([listed("aws_rds_cluster", { coverage: "reviewed", connections_reviewed: true, settings: [engine] })]);
    const aurora = merged.find((e) => e.resource_type === "aws_rds_cluster");
    expect(aurora).toMatchObject({ node_type: "managed_database", capability_level: "UNMODELED", coverage: "reviewed", settings: [engine] });
    expect(merged.length).toBe(awsOnlyCatalog([]).length);
  });

  it("are not added to the palette when nothing says what kind of component they are", () => {
    const merged = awsOnlyCatalog([listed("aws_eip"), listed("aws_eks_fargate_profile")]);
    expect(merged.length).toBe(awsOnlyCatalog([]).length);
    expect(merged.every((e) => NODE_TYPES.includes(e.node_type as never))).toBe(true);
  });
});

// PC-178: coverage comes from the server, never invented.
import { withLocalCoverage } from "./awsCatalog";
describe("withLocalCoverage (PC-178)", () => {
  const entries = [
    { resource_type: "aws_instance", node_type: "compute", capability_level: "UNMODELED" },
    { resource_type: "aws_sqs_queue", node_type: "queue/stream", capability_level: "UNMODELED", local_coverage: "real_backend" },
    { resource_type: "aws_service:bedrock", node_type: "external_dependency", capability_level: "UNMODELED" },
  ];
  it("attaches the server's level to an entry that lacks one, and leaves the rest alone", () => {
    const out = withLocalCoverage(entries, [
      { resource_type: "aws_instance", local_coverage: "api_only" },
      { resource_type: "aws_sqs_queue", local_coverage: "api_only" },
    ]);
    expect(out.find((e) => e.resource_type === "aws_instance")?.local_coverage).toBe("api_only");
    expect(out.find((e) => e.resource_type === "aws_sqs_queue")?.local_coverage).toBe("real_backend");
    expect(out.find((e) => e.resource_type === "aws_service:bedrock")?.local_coverage).toBeUndefined();
  });
  it("does not invent coverage when the server sent none", () => {
    expect(withLocalCoverage(entries, []).every((e) => e.resource_type === "aws_sqs_queue" || e.local_coverage === undefined)).toBe(true);
  });
});

describe("connectionsUnchecked", () => {
  it("marks a service nobody has checked the connections of, and not one that is only a part of a network", () => {
    expect(connectionsUnchecked({ coverage: "listed", connections_reviewed: false })).toBe(true);
    expect(connectionsUnchecked({ coverage: "reviewed", connections_reviewed: true })).toBe(false);
    expect(connectionsUnchecked({ coverage: "simulated", connections_reviewed: false })).toBe(false);
    expect(connectionsUnchecked({})).toBe(false); // the server said nothing
  });
});
