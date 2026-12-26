import type { FlowHop } from "./api";

// Helpers for the "Trace a flow" panel. Display and input handling only: which connections exist and
// whether traffic flows are answered by the server (/flow/paths, /flow/check), never here.

export const INTERNET_ID = "internet";
// The checked flow is replayed through the same player as a declared journey. This ID is never saved.
export const FLOW_CHECK_JOURNEY_ID = "flow-check";

export interface FlowNodeOption {
  id: string;
  label: string;
}

interface CanvasNodeLike {
  id: string;
  type: string;
  label?: string;
}

// Services only. Network plumbing (VPCs, subnets, security groups, route tables) is evaluated between two
// services by the server and is never a start, an end or a hop.
export function flowNodeOptions(nodes: CanvasNodeLike[]): FlowNodeOption[] {
  return nodes
    .filter((n) => n.type !== "network_boundary")
    .map((n) => ({ id: n.id, label: n.label?.trim() || n.id }))
    .sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
}

// A port the user may type. Whole numbers 1-65535, nothing else. Blank is "not given", never a default.
export function parsePort(text: string): number | null {
  if (!/^\d{1,5}$/.test(text.trim())) return null;
  const n = Number(text);
  return n >= 1 && n <= 65535 ? n : null;
}

// The ports to send, keyed by each hop's destination, or the first hop that still needs one.
export function collectPorts(hops: FlowHop[], typed: Record<string, string>): { ports: Record<string, number>; missing: FlowHop | null } {
  const ports: Record<string, number> = {};
  for (const h of hops) {
    if (!h.needs_port) continue;
    const p = parsePort(typed[h.to] ?? "");
    if (p === null) return { ports, missing: h };
    ports[h.to] = p;
  }
  return { ports, missing: null };
}

// Initial text for each port box: the port a declared journey already uses for that destination.
export function suggestedPorts(hops: FlowHop[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const h of hops) if (h.needs_port && h.suggested_port) out[h.to] = String(h.suggested_port);
  return out;
}

// The checked flow as a journey path for the replay's DNS-lookup display: the same path with DNS records
// (hops that take no port) left out, which is how a declared journey lists it.
export function replayPath(nodes: string[], hops: FlowHop[]): string[] {
  const lookups = new Set(hops.filter((h) => !h.needs_port).map((h) => h.to));
  return nodes.filter((id) => !lookups.has(id));
}
