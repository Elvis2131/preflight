import { describe, expect, it } from "vitest";
import { awsOnlyCatalog } from "./awsCatalog";
import { NODE_TYPES } from "./goldenVocabulary";
import { labelForService } from "./awsIcons";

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
