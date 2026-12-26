import { describe, it, expect } from "vitest";
import type { Node, Edge } from "@xyflow/react";
import { serialize } from "./serialize";
import { awsOnlyCatalog } from "./awsCatalog";
import { labelForService } from "./awsIcons";
import type { NodeType } from "./goldenVocabulary";
import type { CanvasNodeData, CanvasEdgeData } from "./types";

// PC-85's own acceptance criterion, verbatim: "canvas state ... is serialisable to a
// plain JSON document with no UI-only fields leaking into it." This test constructs
// nodes/edges carrying the exact UI-only fields React Flow's own NodeBase/EdgeBase
// types define (position, selected, dragging, sourceHandle, etc. — verified directly
// against @xyflow/system's real type declarations, not guessed) and proves none of
// them survive serialization.

describe("serialize", () => {
  it("strips all UI-only fields from nodes", () => {
    const nodes: Node<CanvasNodeData>[] = [
      {
        id: "n1",
        type: "golden",
        position: { x: 123, y: 456 },
        selected: true,
        dragging: true,
        draggable: true,
        width: 200,
        height: 80,
        data: {
          nodeType: "managed_database",
          label: "Payments DB",
          capability: { encryption_mechanism: "true" },
        },
      },
    ];

    const doc = serialize(nodes, []);

    expect(doc.nodes).toEqual([
      {
        id: "n1",
        type: "managed_database",
        label: "Payments DB",
        capability: { encryption_mechanism: "true" },
      },
    ]);
    // Explicit negative check, not just a shape match: prove the UI-only keys are
    // genuinely absent, not merely unchecked.
    const serializedNode = doc.nodes[0] as unknown as Record<string, unknown>;
    for (const uiOnlyField of ["position", "selected", "dragging", "draggable", "width", "height"]) {
      expect(serializedNode[uiOnlyField]).toBeUndefined();
    }
  });

  it("includes sizing when the architect entered at least one value (PC-110)", () => {
    const nodes: Node<CanvasNodeData>[] = [
      {
        id: "n1",
        type: "golden",
        position: { x: 0, y: 0 },
        data: {
          nodeType: "managed_database",
          label: "DB",
          capability: {},
          sizing: { instance_class: "db.r6g.xlarge" },
        },
      },
    ];
    const doc = serialize(nodes, []);
    expect(doc.nodes[0]).toEqual({
      id: "n1",
      type: "managed_database",
      label: "DB",
      capability: {},
      sizing: { instance_class: "db.r6g.xlarge" },
    });
  });

  it("omits sizing entirely when nothing was entered — never an empty object", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "n1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "compute", label: "App", capability: {} } },
    ];
    const doc = serialize(nodes, []);
    expect(Object.prototype.hasOwnProperty.call(doc.nodes[0], "sizing")).toBe(false);
  });

  it("omits sizing when present but empty", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "n1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "compute", label: "App", capability: {}, sizing: {} } },
    ];
    const doc = serialize(nodes, []);
    expect(Object.prototype.hasOwnProperty.call(doc.nodes[0], "sizing")).toBe(false);
  });

  it("includes service_id when the architect picked one (PC-136)", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "n1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "managed_database", label: "DB", capability: {}, serviceID: "aws_db_instance" } },
    ];
    const doc = serialize(nodes, []);
    expect(doc.nodes[0].service_id).toBe("aws_db_instance");
  });

  it("sends an AWS directory service with its identity, label and core type", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "ai", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "external_dependency", label: "Amazon Bedrock", capability: {}, serviceID: "aws_service:bedrock" } },
    ];
    expect(serialize(nodes, []).nodes[0]).toEqual({ id: "ai", type: "external_dependency", label: "Amazon Bedrock", capability: {}, service_id: "aws_service:bedrock" });
  });

  it("sends the identity of every service in the palette", () => {
    const palette = awsOnlyCatalog([]);
    expect(palette.length).toBeGreaterThan(250);
    const nodes = palette.map((entry, i): Node<CanvasNodeData> => ({
      id: `n${i}`, type: "golden", position: { x: 0, y: 0 },
      data: { nodeType: entry.node_type as NodeType, label: labelForService(entry.resource_type), capability: {}, serviceID: entry.resource_type },
    }));
    expect(serialize(nodes, []).nodes.map((n) => n.service_id)).toEqual(palette.map((entry) => entry.resource_type));
  });

  it("sends the settings the design states, and nothing for the ones it leaves blank", () => {
    const node = (data: Partial<CanvasNodeData>): Node<CanvasNodeData> => ({ id: "n", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "managed_database", label: "DB", capability: {}, ...data } });
    const sent = (data: Partial<CanvasNodeData>) => serialize([node(data)], []).nodes[0];
    expect(sent({ serviceID: "aws_db_instance", serviceSettings: { engine: "mysql", other: "", spaces: "  " } }).service_settings).toEqual({ engine: "mysql" });
    const nothingToSend: Partial<CanvasNodeData>[] = [
      { serviceID: "aws_db_instance" },
      { serviceID: "aws_db_instance", serviceSettings: {} },
      { serviceID: "aws_db_instance", serviceSettings: { engine: "" } },
      { serviceSettings: { engine: "mysql" } }, // no service they could describe; the server would refuse them
    ];
    for (const data of nothingToSend) expect(sent(data)).not.toHaveProperty("service_settings");
  });

  it("sends why a connection exists only when the design says so", () => {
    const edge = (data: CanvasEdgeData): Edge<CanvasEdgeData> => ({ id: "e", source: "a", target: "b", data });
    const sent = serialize([], [edge({ edgeType: "routes_to", purpose: "event" }), edge({ edgeType: "routes_to" })]).edges;
    expect(sent[0]).toEqual({ id: "e", type: "routes_to", from: "a", to: "b", purpose: "event" });
    expect(sent[1]).toEqual({ id: "e", type: "routes_to", from: "a", to: "b" });
  });

  it("omits service_id entirely when no service was picked — never a guessed default", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "n1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "managed_database", label: "DB", capability: {} } },
    ];
    const doc = serialize(nodes, []);
    expect(Object.prototype.hasOwnProperty.call(doc.nodes[0], "service_id")).toBe(false);
  });

  it("includes security_group_rules when the architect authored at least one (PC-137)", () => {
    const nodes: Node<CanvasNodeData>[] = [
      {
        id: "sg1",
        type: "golden",
        position: { x: 0, y: 0 },
        data: {
          nodeType: "network_boundary",
          label: "DB SG",
          capability: {},
          securityGroupRules: [{ direction: "ingress", protocol: "tcp", from_port: 5432, to_port: 5432, cidr_blocks: ["0.0.0.0/0"] }],
        },
      },
    ];
    const doc = serialize(nodes, []);
    expect(doc.nodes[0].security_group_rules).toEqual([
      { direction: "ingress", protocol: "tcp", from_port: 5432, to_port: 5432, cidr_blocks: ["0.0.0.0/0"] },
    ]);
  });

  it("omits security_group_rules entirely when none were authored — never an empty array", () => {
    const nodes: Node<CanvasNodeData>[] = [
      { id: "sg1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "network_boundary", label: "SG", capability: {} } },
    ];
    const doc = serialize(nodes, []);
    expect(Object.prototype.hasOwnProperty.call(doc.nodes[0], "security_group_rules")).toBe(false);
  });

  it("strips all UI-only fields from edges and maps source/target to from/to", () => {
    const edges: Edge<CanvasEdgeData>[] = [
      {
        id: "e1",
        source: "n1",
        target: "n2",
        sourceHandle: "bottom",
        targetHandle: "top",
        selected: true,
        animated: true,
        label: "reads/writes",
        data: { edgeType: "reads/writes" },
      },
    ];

    const doc = serialize([], edges);

    expect(doc.edges).toEqual([
      { id: "e1", type: "reads/writes", from: "n1", to: "n2" },
    ]);
    const serializedEdge = doc.edges[0] as unknown as Record<string, unknown>;
    for (const uiOnlyField of ["sourceHandle", "targetHandle", "selected", "animated", "label", "source", "target"]) {
      expect(serializedEdge[uiOnlyField]).toBeUndefined();
    }
  });

  it("defaults an edge's type to depends_on if data is somehow missing", () => {
    const edges: Edge<CanvasEdgeData>[] = [
      { id: "e1", source: "n1", target: "n2" },
    ];
    const doc = serialize([], edges);
    expect(doc.edges[0].type).toBe("depends_on");
  });

  it("produces an empty document for an empty canvas", () => {
    const doc = serialize([], []);
    expect(doc).toEqual({ nodes: [], edges: [] });
  });
});

// PC-168: the link crosses into the document in the contract's shape; build state does not.
describe("serialize app_link (PC-168)", () => {
  it("emits app_link in wire form and never appLink or appBuild", () => {
    const node = {
      id: "c1", type: "golden", position: { x: 0, y: 0 },
      data: {
        nodeType: "compute", label: "API", capability: {},
        appLink: { source: { kind: "github", repo: "acme/payments", tokenEnv: "GITHUB_TOKEN" }, dockerfile: "Dockerfile", context: "." },
        appBuild: { status: "failed", log: "boom" },
      },
    } as unknown as Parameters<typeof serialize>[0][number];
    const doc = serialize([node], []);
    const out = doc.nodes[0] as unknown as Record<string, unknown>;
    expect(out.app_link).toEqual({ source: { kind: "github", repo: "acme/payments", token_env: "GITHUB_TOKEN" }, dockerfile: "Dockerfile" });
    expect(out.appLink).toBeUndefined();
    expect(out.appBuild).toBeUndefined();
    expect(JSON.stringify(doc)).not.toContain("boom");
  });
  it("omits app_link for a box with no app attached", () => {
    const node = { id: "c1", type: "golden", position: { x: 0, y: 0 }, data: { nodeType: "compute", label: "API", capability: {} } } as unknown as Parameters<typeof serialize>[0][number];
    expect("app_link" in (serialize([node], []).nodes[0] as object)).toBe(false);
  });
});
