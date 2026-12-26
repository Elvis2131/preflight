import type { Node, Edge } from "@xyflow/react";
import type { CanvasNodeData, CanvasEdgeData, CanvasDocument } from "./types";
import { toWire } from "./appLink";

// serialize is the ONE function permitted to turn React Flow's live state into a
// CanvasDocument — PC-85's own acceptance criterion: "no UI-only fields leaking into
// it." React Flow's own Node/Edge carry position, selected, dragging, sourceHandle,
// draggable, and more (verified directly against @xyflow/system's real NodeBase/
// EdgeBase type declarations, not assumed) — every one of those is deliberately left
// out below. Only id/type/label/capability/sizing/service_id/service_settings/security_group_rules/
// availability_zone/cidr_block/routes/nacl_rules/app_link (nodes) and id/type/from/to/purpose (edges) ever cross into
// the serialized document, and what a newer version wrote there (unknownFields).
export function serialize(
  nodes: Node<CanvasNodeData>[],
  edges: Edge<CanvasEdgeData>[],
): CanvasDocument {
  return {
    nodes: nodes.map((n) => ({
      id: n.id,
      type: n.data.nodeType,
      label: n.data.label,
      capability: n.data.capability,
      // sizing (PC-110) is only included when the architect actually entered at
      // least one value — an empty object would still be honest (buildCanvasSizing
      // treats both the same), but omitting it keeps a node nobody ever sized
      // looking identical to how it looked before this ticket.
      ...(n.data.sizing && Object.keys(n.data.sizing).length > 0 ? { sizing: n.data.sizing } : {}),
      // service_id (PC-136) is only included once the architect has actually picked
      // one — omitted, never an empty string, so "no service chosen yet" stays
      // indistinguishable-by-design from "chosen but blank" (there is no such state).
      // An AWS directory entry sends its identity too: the server records which service it is,
      // and answers "not enough information" for anything it does not model.
      ...(n.data.serviceID ? { service_id: n.data.serviceID } : {}),
      ...statedSettings(n.data),
      // security_group_rules (PC-137) is only included when at least one rule was
      // actually authored — an empty array would still be honest (ingest treats
      // both the same), but omitting it keeps a node nobody ever gave a rule
      // looking identical to how it looked before this ticket.
      ...(n.data.securityGroupRules && n.data.securityGroupRules.length > 0
        ? { security_group_rules: n.data.securityGroupRules }
        : {}),
      // availability_zone/cidr_block (PC-105): only once the architect actually entered
      // one — omitted, never an empty string, so "unknown" stays unknown.
      ...(n.data.availabilityZone ? { availability_zone: n.data.availabilityZone } : {}),
      ...(n.data.cidrBlock ? { cidr_block: n.data.cidrBlock } : {}),
      // routes/nacl_rules (PC-138/PC-139): only when at least one was actually authored —
      // an empty list would read as "authored, none", which is not what a node nobody
      // touched means (core leaves the NACL key unset: not authored, never allow/deny-all).
      ...(n.data.routes && n.data.routes.length > 0 ? { routes: n.data.routes } : {}),
      ...(n.data.naclRules && n.data.naclRules.length > 0 ? { nacl_rules: n.data.naclRules } : {}),
      // app_link (PC-168): the link, never the build result (appBuild is server-reported state).
      ...(n.data.appLink ? { app_link: toWire(n.data.appLink) } : {}),
      ...n.data.kept,
    })),
    edges: edges.map((e) => ({
      id: e.id,
      type: (e.data?.edgeType ?? "depends_on") as CanvasEdgeData["edgeType"],
      from: e.source,
      to: e.target,
      ...(e.data?.purpose ? { purpose: e.data.purpose } : {}),
      ...e.data?.kept,
    })),
  };
}

const NODE_FIELDS = new Set(["id", "type", "label", "capability", "sizing", "service_id", "service_settings", "security_group_rules", "availability_zone", "cidr_block", "routes",
  "nacl_rules", "app_link"]);
const EDGE_FIELDS = new Set(["id", "type", "from", "to", "purpose"]);

// unknownFields is what a document says about a part that serialize would not write, for data.kept.
export function unknownFields(part: object, of: "node" | "edge"): { kept?: Record<string, unknown> } {
  const known = of === "node" ? NODE_FIELDS : EDGE_FIELDS, kept = Object.entries(part).filter(([key]) => !known.has(key));
  return kept.length > 0 ? { kept: Object.fromEntries(kept) } : {};
}

// statedSettings is the settings the architect filled in. They describe the chosen service, so without one there
// is nothing they could mean.
function statedSettings({ serviceID, serviceSettings }: CanvasNodeData): { service_settings?: Record<string, string> } {
  const stated = Object.entries(serviceSettings ?? {}).filter(([, value]) => value.trim() !== "");
  return serviceID && stated.length > 0 ? { service_settings: Object.fromEntries(stated) } : {};
}
