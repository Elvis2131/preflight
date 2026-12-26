import type { Node, Edge } from "@xyflow/react";
import type { CanvasNodeData, CanvasEdgeData } from "./types";
import type { Template } from "./api";
import { CONTAINER_SIZE, containerRank } from "./containment";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";
import { fromWire } from "./appLink";
import { unknownFields } from "./serialize";
import type { PartPlace } from "./projects";

// templateToCanvasState (PC-108) turns a template into the SAME React Flow node/edge
// state a hand-drawn design has — nothing about the result says "template". Positions
// come from the template's UI-only layout; everything else is the canvas document.
// Every node and edge keeps the id it has in the document.
export function templateToCanvasState(t: Pick<Template, "canvas"> & { layout: Record<string, PartPlace> }): { nodes: Node<CanvasNodeData>[]; edges: Edge<CanvasEdgeData>[] } {
  const nodes: Node<CanvasNodeData>[] = t.canvas.nodes.map((n) => {
    const pos: PartPlace = t.layout[n.id] ?? { x: 0, y: 0 };
    const rank = containerRank(n.service_id);
    const size = pos.width && pos.height ? { width: pos.width, height: pos.height } : CONTAINER_SIZE[n.service_id ?? ""];
    return {
      id: n.id,
      type: "golden",
      position: { x: pos.x, y: pos.y },
      ...(rank > 0 && size ? { style: { width: size.width, height: size.height }, zIndex: -(4 - rank) } : {}),
      data: {
        nodeType: n.type,
        label: n.label || NODE_TYPE_LABELS[n.type],
        capability: n.capability ?? {},
        ...(typeof pos.service_x === "number" && typeof pos.service_y === "number" ? { servicePosition: { x: pos.service_x, y: pos.service_y } } : {}),
        ...(typeof pos.network_x === "number" && typeof pos.network_y === "number" ? { networkPosition: { x: pos.network_x, y: pos.network_y, place: pos.network_place ?? "" } } : {}),
        ...(pos.placed ? { placedOnCanvas: true } : {}),
        ...unknownFields(n, "node"),
        ...(n.sizing ? { sizing: n.sizing } : {}),
        ...(n.service_id ? { serviceID: n.service_id } : {}),
        ...(n.service_settings ? { serviceSettings: n.service_settings } : {}),
        ...(n.security_group_rules ? { securityGroupRules: n.security_group_rules } : {}),
        ...(n.availability_zone ? { availabilityZone: n.availability_zone } : {}),
        ...(n.cidr_block ? { cidrBlock: n.cidr_block } : {}),
        ...(n.routes ? { routes: n.routes } : {}),
        ...(n.nacl_rules ? { naclRules: n.nacl_rules } : {}),
        ...(n.app_link ? { appLink: fromWire(n.app_link) } : {}),
      },
    };
  });

  const edges: Edge<CanvasEdgeData>[] = t.canvas.edges.map((e) => (
    { id: e.id, source: e.from, target: e.to, type: "default", label: e.type, data: { edgeType: e.type, ...(e.purpose ? { purpose: e.purpose } : {}), ...unknownFields(e, "edge") } }));

  return { nodes, edges };
}
