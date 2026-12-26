// What the server says about private endpoints: which services have one, which calls of a design could go through one,
// and what to change to get one. Every shape is a Go one, by field name (server/endpoints.go, server/endpoint_plan.go).
// The canvas shows the answers and applies the change; it works none of it out.
import { ASSESSD_BASE_URL, getJSON, postJSON, type CanvasChange, type ConnectionEvidence } from "./api";
import type { CanvasDocument } from "./types";

export type EndpointKind = "route" | "address";

export interface EndpointKindOption {
  kind: EndpointKind;
  // What an endpoint of this kind states in its service_settings.
  value: string;
  name: string;
  says: string;
  but?: string;
  sources: ConnectionEvidence[];
}

export interface EndpointService {
  service: string;
  name: string;
  short_name: string;
  // Each name needs an endpoint of its own.
  names: string[];
  // The first is the one Preflight takes when nobody chooses.
  kinds: EndpointKindOption[];
}

export interface PrivateWay {
  edge_id: string;
  service: string;
  name: string;
  state: "no_way_out" | "instead_of_gateway" | "in_use" | "not_known";
  through?: string[];
  says: string;
}

export interface DrawnEndpoint {
  node_id: string;
  service?: string;
  name?: string;
  kind?: EndpointKind;
  kind_name?: string;
  used_by: string[];
  // Something is missing without which no call goes through it.
  unfinished: boolean;
  // The provider does not make it as it is drawn.
  refused?: boolean;
  says: string;
  // The button that puts it right, by asking for a plan for this endpoint. Absent when no press can.
  fix?: string;
  // Why its policy cannot be read.
  policy_problem?: string;
}

export interface EndpointPlanRequest {
  canvas: CanvasDocument;
  service: string;
  kind?: EndpointKind;
  name?: string;
  in?: string;
  arrow?: string;
  endpoint?: string;
}

export interface EndpointPlan {
  label: string;
  fills: string;
  says: string;
  change: CanvasChange;
  notes: string[];
  network?: string;
}

export const listEndpointServices = (baseURL: string = ASSESSD_BASE_URL): Promise<EndpointService[]> => getJSON(`${baseURL}/catalog/endpoints`);

export const planEndpoint = (request: EndpointPlanRequest, baseURL: string = ASSESSD_BASE_URL): Promise<EndpointPlan> => postJSON(`${baseURL}/canvas/endpoint-plan`, request);
