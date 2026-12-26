import { describe, expect, it } from "vitest";
import type { Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { applyCanvasNodeChanges } from "./containerResize";
import { boxesUnder } from "./containment";
import { noSmaller } from "./boxRoom";
import { serialize } from "./serialize";

const container = (id: string, serviceID: string, width: number, height: number): Node<CanvasNodeData> => ({
  id, position: { x: 0, y: 0 }, style: { width, height }, measured: { width, height },
  data: { nodeType: "network_boundary", label: id, serviceID, capability: {} },
});

describe("container resizing", () => {
  it.each([
    { parentService: "aws_vpc", childService: "aws_subnet", width: 560, height: 380 },
    { parentService: "aws_subnet", childService: "aws_instance", width: 260, height: 190 },
  ])("new drop geometry uses resized $parentService bounds, while assessment input is unchanged", ({ parentService, childService, width, height }) => {
    const parent = container("parent", parentService, width, height);
    const child = { ...container("child", childService, 220, 100), position: { x: width + 10, y: height + 10 } };
    const before = serialize([parent, child], []);
    const lies = (drawing: Node<CanvasNodeData>[]) => { const { subnets, vpc } = boxesUnder(child, drawing); return subnets.includes(parent.id) || vpc === parent.id; };
    expect(lies([parent, child])).toBe(false);
    const resized = applyCanvasNodeChanges([{ id: parent.id, type: "dimensions", dimensions: { width: width + 400, height: height + 300 }, resizing: true, setAttributes: true }], [parent, child]);
    expect(lies(resized)).toBe(true);
    expect(serialize(resized, [])).toEqual(before);
    expect(lies([parent, child])).toBe(false); // Original state is immutable.
  });

  it("ordinary measurement notifications do not replace an explicit container size", () => {
    const parent = container("vpc", "aws_vpc", 560, 380);
    const [measured] = applyCanvasNodeChanges([{ id: parent.id, type: "dimensions", dimensions: { width: 150, height: 60 } }], [parent]);
    const child = { ...container("subnet", "aws_subnet", 260, 190), position: { x: 20, y: 60 } };
    expect(boxesUnder(child, [measured, child]).vpc).toBe(parent.id);
    expect(measured.style).toEqual(parent.style);
  });

  it("stops at what is in the box, on the side that is dragged", () => {
    const subnet = container("subnet", "aws_subnet", 400, 300), app = { ...container("app", "aws_instance", 220, 130), position: { x: 100, y: 100 }, style: undefined };
    const nodes = [subnet, app], edges = [{ id: "e", source: "app", target: "subnet", data: { edgeType: "contained_in" as const } }];
    const small = applyCanvasNodeChanges([
      { id: "subnet", type: "position", position: { x: 260, y: 170 } },
      { id: "subnet", type: "dimensions", dimensions: { width: 140, height: 130 }, resizing: true, setAttributes: true },
    ], nodes, (box, wanted) => noSmaller(box, wanted, { nodes, edges }, nodes, () => false))[0];
    expect({ ...small.position, ...small.style }).toEqual({ x: 84, y: 54, width: 316, height: 246 });
    expect(serialize([small, app], edges)).toEqual(serialize(nodes, edges));
  });
});
