import { useEffect } from "react";
import { Handle, Position, getSmoothStepPath, useStore, type ConnectionLineComponentProps, type Node } from "@xyflow/react";
import { arrowPath, routeArrows } from "./arrowRoutes";
import { partOf } from "./drawnArrows";
import type { CanvasNodeData } from "./types";

// Where arrows start and end. An arrow can be drawn from the dot on any side of a service, and dropped anywhere on
// another one. The dots only start it: the drawing picks the sides of the finished arrow (arrowRoutes.ts).
const SIDES = [["bottom", Position.Bottom], ["right", Position.Right], ["top", Position.Top], ["left", Position.Left]] as const;

export function ArrowHandles({ isConnectable, box }: { isConnectable: boolean; box?: boolean }) {
  return <>
    {/* A box is met at its title line, so that an arrow that is let go inside a subnet does not end at the subnet. */}
    <Handle type="target" position={Position.Top} isConnectable={isConnectable} isConnectableStart={false} className={`arrow-target${box ? " box-title" : ""}`} />
    {SIDES.map(([side, position]) => <Handle key={side} id={side} type="source" position={position} isConnectable={isConnectable} className="arrow-dot" />)}
  </>;
}

// A drawing that was made small keeps dots that can be hit: they grow by what the drawing shrank.
export function DotSize() {
  const grow = useStore((s) => Math.min(2.2, Math.max(1, 1 / s.transform[2])).toFixed(2)), drawing = useStore((s) => s.domNode);
  useEffect(() => { drawing?.style.setProperty("--arrow-dot-grow", grow); }, [drawing, grow]);
  return null;
}

// The line while it is being drawn. Over a service it already runs as the finished arrow will.
export function ArrowPreview({ fromNode, toNode, fromX, fromY, toX, toY, fromPosition, toPosition, connectionStatus }: ConnectionLineComponentProps<Node<CanvasNodeData>>) {
  const over = connectionStatus === "valid" && toNode && fromNode.id !== toNode.id;
  const parts = over ? [fromNode, toNode].flatMap((n) => partOf(n) ?? []) : [];
  const route = parts.length === 2 ? routeArrows([{ id: "preview", source: parts[0].id, target: parts[1].id }], parts).get("preview") : undefined;
  const [path] = route ? [arrowPath(route.points)] : getSmoothStepPath({ sourceX: fromX, sourceY: fromY, sourcePosition: fromPosition, targetX: toX, targetY: toY, targetPosition: toPosition });
  return <path d={path} className="react-flow__connection-path" fill="none" />;
}
