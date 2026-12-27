import { describe, expect, it } from "vitest";
import type { SampleApp } from "./api";
import { sampleCodeFor, sampleLinked, withSampleCode } from "./sampleCode";
import type { ServiceNode } from "./serviceConfiguration";

const node = (id: string, serviceID: string, nodeType: string, appLink?: unknown): ServiceNode =>
  ({ id, type: "canvasNode", position: { x: 0, y: 0 }, data: { label: id, serviceID, nodeType, appLink } }) as unknown as ServiceNode;
const part = (node_id: string, service_id: string) => ({ node_id, service_id, app_link: { source: { kind: "local" as const, path: "/samples/fleet" }, dockerfile: `${node_id}/Dockerfile`, context: ".", env_map: { PREFLIGHT_TABLE_A_DYNAMODB_NAME: "TABLE" } } });
const samples: SampleApp[] = [{ id: "fleet", name: "Fleet", template: "fleet", parts: [part("writer", "aws_lambda_function"), part("services", "aws_eks_cluster"), part("taken", "aws_lambda_function")] }];
const own = { source: { kind: "local", path: "/my/app" }, dockerfile: "Dockerfile", context: "." };

describe("sampleCodeFor", () => {
  const nodes = [node("writer", "aws_lambda_function", "compute"), node("services", "aws_ecs_cluster", "container_workload"), node("taken", "aws_lambda_function", "compute", own), node("other", "aws_lambda_function", "compute")];
  const code = sampleCodeFor(nodes, samples);
  it("takes a part only when its id and its service are the same, and never one that has its own code", () => {
    expect([...code.keys()]).toEqual(["writer"]);
  });
  it("links it as the server says, and leaves the other parts as they are", () => {
    const after = withSampleCode(nodes, code);
    expect(after[0].data.appLink).toMatchObject({ source: { kind: "local", path: "/samples/fleet" }, dockerfile: "writer/Dockerfile", envMap: { PREFLIGHT_TABLE_A_DYNAMODB_NAME: "TABLE" } });
    expect(after.slice(1)).toEqual(nodes.slice(1));
    expect(sampleCodeFor(after, samples).size).toBe(0);
  });
  it("names one part and counts more", () => {
    expect(sampleLinked(["Position writer"])).toBe("Sample code linked to Position writer.");
    expect(sampleLinked(["a", "b"])).toBe("Sample code linked to 2 parts.");
  });
});
