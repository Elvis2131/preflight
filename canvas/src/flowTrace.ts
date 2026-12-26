import type { FlowHop } from "./api";

// Helpers for the "Check one path" panel. Display and input handling only: which connections exist and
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

export type FlowProtocol = "tcp" | "udp";

// What the server suggests for a hop: a port a declared journey uses, or a documented default. A default is
// documented for one protocol, so it is not offered for the other.
function suggestion(h: FlowHop, protocol: FlowProtocol): string | undefined {
  if (!h.needs_port || !h.suggested_port) return undefined;
  if (h.suggested_source === "assumed" && !h.default_ports?.some((p) => p.number === h.suggested_port && p.protocol === protocol)) return undefined;
  return String(h.suggested_port);
}

// The box still holds the documented default the server suggested: nobody stated this port.
export const isUntouchedDefault = (h: FlowHop, typed: Record<string, string>, protocol: FlowProtocol) =>
  h.suggested_source === "assumed" && suggestion(h, protocol) !== undefined && typed[h.to] === suggestion(h, protocol);

// The ports to send, keyed by each hop's destination, or the first hop that still needs one. A default nobody
// changed is left out: the server then fills it in itself and tags it assumed, not stated.
export function collectPorts(hops: FlowHop[], typed: Record<string, string>, protocol: FlowProtocol): { ports: Record<string, number>; missing: FlowHop | null } {
  const ports: Record<string, number> = {};
  for (const h of hops) {
    if (!h.needs_port || isUntouchedDefault(h, typed, protocol)) continue;
    const p = parsePort(typed[h.to] ?? "");
    if (p === null) return { ports, missing: h };
    ports[h.to] = p;
  }
  return { ports, missing: null };
}

// Initial text for each port box.
export function suggestedPorts(hops: FlowHop[], protocol: FlowProtocol): Record<string, string> {
  const out: Record<string, string> = {};
  for (const h of hops) {
    const s = suggestion(h, protocol);
    if (s !== undefined) out[h.to] = s;
  }
  return out;
}

// The boxes after the protocol changes: what the user typed stays, an untouched default goes, and an empty box gets
// the default of the new protocol.
export function portsForProtocol(hops: FlowHop[], typed: Record<string, string>, from: FlowProtocol, to: FlowProtocol): Record<string, string> {
  const kept = Object.fromEntries(Object.entries(typed).filter(([id, text]) => text !== "" && !hops.some((h) => h.to === id && isUntouchedDefault(h, typed, from))));
  return { ...suggestedPorts(hops, to), ...kept };
}

// The checked flow as a journey path for the replay's DNS-lookup display: the same path with DNS records
// left out, which is how a declared journey lists it.
export function replayPath(nodes: string[], hops: FlowHop[]): string[] {
  const lookups = new Set(hops.filter((h) => h.name_lookup).map((h) => h.to));
  return nodes.filter((id) => !lookups.has(id));
}
