import { describe, expect, it } from "vitest";
import type { CanvasChange } from "./api";
import { applyChange, changesNothing } from "./canvasChange";
import { serialize } from "./serialize";
import type { CanvasDocument } from "./types";
import { templateToCanvasState } from "./templateLoader";

const drawn = (): CanvasDocument => ({
  nodes: [
    { id: "vpc", type: "network_boundary", label: "Main", capability: {}, service_id: "aws_vpc", cidr_block: "10.0.1.0/24" },
    { id: "a", type: "network_boundary", label: "Private A", capability: {}, service_id: "aws_subnet", cidr_block: "10.0.2.0/16", availability_zone: "eu-west-1a" },
    { id: "app", type: "compute", label: "App", capability: { public: "false" }, service_id: "aws_instance" },
  ],
  edges: [
    { id: "a-vpc", type: "contained_in", from: "a", to: "vpc" },
    { id: "app-a", type: "contained_in", from: "app", to: "a" },
  ],
});
const change = (over: Partial<CanvasChange>): CanvasChange => ({ replace_nodes: [], add_nodes: [], add_edges: [], remove_edges: [], ...over });

describe("a change from the server, put into the drawing", () => {
  it("changes the parts it names and nothing else, and they stay where they stand", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: { a: { x: 40, y: 60, width: 300, height: 200 }, app: { x: 70, y: 120 } } });
    before.nodes[1].data = { ...before.nodes[1].data, servicePosition: { x: 5, y: 6 }, placedOnCanvas: true };
    const after = applyChange(before, change({ replace_nodes: [{ ...drawn().nodes[1], cidr_block: "10.0.1.0/26" }] }));

    const want = drawn();
    want.nodes[1].cidr_block = "10.0.1.0/26";
    expect(serialize(after.nodes, after.edges)).toEqual(want);
    expect(after.nodes[1]).toMatchObject({ position: { x: 40, y: 60 }, style: { width: 300, height: 200 }, data: { servicePosition: { x: 5, y: 6 }, placedOnCanvas: true } });
    expect(after.nodes[0]).toBe(before.nodes[0]);
    expect(after.nodes[2]).toBe(before.nodes[2]);
    expect(after.edges).toEqual(before.edges);
  });

  it("takes away what the new part no longer states", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    const after = applyChange(before, change({ replace_nodes: [{ ...drawn().nodes[1], cidr_block: undefined, availability_zone: undefined }] }));
    expect(serialize(after.nodes, after.edges).nodes[1]).toEqual({ id: "a", type: "network_boundary", label: "Private A", capability: {}, service_id: "aws_subnet" });
  });

  it("adds parts and arrows, and removes the arrows it names", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: { app: { x: 70, y: 120 } } });
    const group = { id: "sg", type: "network_boundary" as const, label: "App security group", capability: {}, service_id: "aws_security_group", security_group_rules: [{ direction: "egress" as const, protocol: "-1", cidr_blocks: ["0.0.0.0/0"] }] };
    const after = applyChange(before, change({ add_nodes: [group], add_edges: [{ id: "app-sg", type: "depends_on", from: "app", to: "sg" }], remove_edges: ["app-a"] }));
    const want = drawn();
    expect(serialize(after.nodes, after.edges)).toEqual({ nodes: [...want.nodes, group], edges: [want.edges[0], { id: "app-sg", type: "depends_on", from: "app", to: "sg" }] });
    // It starts beside what it belongs to, not in the corner of the drawing.
    expect(after.nodes[3].position).toEqual({ x: 390, y: 120 });
  });

  it("is the same made twice as made once", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    const group = { id: "sg", type: "network_boundary" as const, label: "App security group", capability: {}, service_id: "aws_security_group" };
    const both = change({ add_nodes: [group], add_edges: [{ id: "app-sg", type: "depends_on", from: "app", to: "sg" }], remove_edges: ["app-a"], replace_nodes: [{ ...drawn().nodes[1], cidr_block: "10.0.1.0/26" }] });
    const once = applyChange(before, both);
    expect(applyChange(once, both)).toEqual(once);
  });

  it("keeps the order of the parts, so that the same design is sent", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    const after = applyChange(before, change({ replace_nodes: [drawn().nodes[2], drawn().nodes[0]] }));
    expect(serialize(after.nodes, after.edges)).toEqual(drawn());
  });

  it("leaves out a part that is not on the drawing any more", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    const after = applyChange(before, change({ replace_nodes: [{ ...drawn().nodes[2], id: "gone" }] }));
    expect(serialize(after.nodes, after.edges)).toEqual(drawn());
  });

  it("takes away a setting the part no longer states, and leaves what belongs to the page", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    before.nodes[2].data = { ...before.nodes[2].data, sizing: { region: "eu-west-1" }, placedOnCanvas: true };
    const after = applyChange(before, change({ replace_nodes: [{ ...drawn().nodes[2], service_settings: { vpc_attached: "true" } }] }));
    expect(serialize(after.nodes, after.edges).nodes[2]).toEqual({ ...drawn().nodes[2], service_settings: { vpc_attached: "true" } });
    expect(after.nodes[2].data.placedOnCanvas).toBe(true);
  });

  it("that is empty changes nothing", () => {
    const before = templateToCanvasState({ canvas: drawn(), layout: {} });
    expect(applyChange(before, change({}))).toEqual(before);
    expect([changesNothing(change({})), changesNothing(change({ remove_edges: ["app-a"] }))]).toEqual([true, false]);
  });

  it("puts a new part where it was asked for", () => {
    const door = { id: "endpoint-1", type: "network_boundary" as const, label: "S3, private", capability: {}, service_id: "aws_vpc_endpoint" };
    expect(applyChange(templateToCanvasState({ canvas: drawn(), layout: {} }), change({ add_nodes: [door], add_edges: [{ id: "door-vpc", type: "contained_in", from: "endpoint-1", to: "vpc" }] }), { x: 900, y: 40 }).nodes.at(-1)!.position).toEqual({ x: 900, y: 40 });
  });
});
