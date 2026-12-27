// api.ts is the ONLY place this app talks to assessd (P1) over HTTP — PC-88's own
// scope note: "the canvas never computes a fault result itself." Every type below
// mirrors a real Go response shape by field name, not guessed — cross-checked against
// server/canvas.go's AssessResponse and core/simulate.go's SimulateResponse/
// AssessmentEnvelope before being typed here.
import type { CanvasDocument, CanvasEdge, CanvasNode, ConnectionPurpose } from "./types";
import type { EdgeType } from "./goldenVocabulary";
import type { WireAppLink } from "./appLink";
import type { Provenance } from "./analyze/api";
import type { Workload } from "./workloadTypes";
import type { DrawnEndpoint, PrivateWay } from "./vpcEndpointsApi";
import type { TestOffer, TestSend, TrafficFrame, TrafficProblem } from "./liveTraffic";

// Overridable for a dev machine where 8080 is taken (VITE_ASSESSD_URL=http://localhost:8099).
export const ASSESSD_BASE_URL: string = import.meta.env.VITE_ASSESSD_URL ?? "http://localhost:8080";

export interface AssessmentEnvelope {
  state: "assessed" | "not_assessable";
  value?: unknown;
  reason?: string;
}

export interface AssessResponse {
  session_id: string;
  version_number: number;
  // Present when the latest version already held this very design and workload, so no new one was made.
  reused_version?: boolean;
  findings: unknown[];
  scorecard: unknown;
  assurance_delta?: unknown[];
  graph: string | null;
  degraded: boolean;
}

export type DestinationStatus = "survives" | "lost" | "never_connected" | "not_assessable";

// Journey is one (entry point, data store) pair of the structural answer: is the store still joined to the
// entry point after the fault. survives is true only for status "survives". status is optional so an older
// server's response still parses; without it, survives alone does not show that the store was ever connected.
export interface Journey {
  entry_point: string;
  target: string;
  survives: boolean;
  status?: DestinationStatus;
}

// Is this arrow a connection the provider documents? These mirror core.ConnectionCheck and what it is made of. The
// server decides (ADR-009); the canvas shows the answer and never works one out.
export type ConnectionVerdict = "possible" | "no_documented_path" | "not_supported" | "not_assessable" | "not_traffic";

export type ConnectionOpener = "source" | "target" | "service_side" | "unknown";

export interface ConnectionEvidence {
  url: string;
  quote: string;
  checked: string;
}

export interface ConnectionCheck {
  verdict: ConnectionVerdict;
  reason: string;
  conditions?: string[];
  fix?: string;
  checked?: string;
  evidence?: ConnectionEvidence[];
  purposes?: ConnectionPurpose[];
  opener?: ConnectionOpener;
  ways?: ConnectionWay[];
  ports?: SuggestedPort[];
  hint?: string;
  missing_settings?: MissingSetting[];
  provenance: Provenance;
}

export interface ConnectionWay {
  mechanism: string;
  summary: string;
  purposes: ConnectionPurpose[];
  opener: ConnectionOpener;
  sender: "customer_code" | "service";
  conditions?: string[];
  only_if?: string;
  evidence: ConnectionEvidence[];
}

// SuggestedPort is a documented default, tagged assumed. It is shown and editable, never applied silently.
export interface SuggestedPort {
  number: number;
  protocol: "tcp" | "udp";
  evidence: ConnectionEvidence[];
  provenance: Provenance;
}

export interface MissingSetting {
  end: "source" | "target";
  service_id: string;
  key: string;
  label: string;
  values: MissingSettingChoice[];
}

export interface MissingSettingChoice {
  value: string;
  label: string;
  verdict?: ConnectionVerdict;
}

// JourneyHopFlow/JourneyFlowResult mirror core.JourneyHopFlow/core.JourneyFlowResult
// (core/journey_flow.go, PC-125) — no json tags on the Go structs, so field names are
// the default Go-encoding/json PascalCase, not guessed or snake_cased. GroupIndex/
// ReachedByGroup (PC-125/126's own follow-up) expose "|"-separated parallel Path
// groups: GroupIndex is the destination's own position in Path; ReachedByGroup[i] is
// the sorted list of Path[i]'s own declared members actually reached.
export interface JourneyHopFlow {
  From: string;
  To: string;
  Allowed: boolean;
  Reason: string;
  GroupIndex: number;
  // Set when the server could not decide this hop. Allowed is false then too, but it is not a deny.
  NotAssessable?: boolean;
  // The name of the check that stopped the hop. A detail, never shown as part of the answer.
  Step?: string;
  // Two separate answers. Connection: do these two services connect at all (absent when the internet is at one
  // end). Network: what the routes, network ACLs, security groups and permissions say, whatever Connection says.
  // An older server sends neither, which means "not reported", never "open".
  Connection?: ConnectionCheck;
  // The two services Connection is about, when the hop goes through a part of the network.
  ConnectionFrom?: string;
  ConnectionTo?: string;
  Network?: NetworkAnswer;
  NetworkReason?: string;
}

// NetworkAnswer mirrors core.NetworkAnswer. not_reached: an earlier step stopped the request, or a DNS name is followed to what it leads to.
export type NetworkAnswer = "open" | "blocked" | "could_not_check" | "not_reached";

export interface JourneyFlowResult {
  JourneyID: string;
  Flows: boolean;
  // null when the journey stopped before its first hop: its starting component is gone.
  Hops: JourneyHopFlow[] | null;
  ReachedByGroup: string[][];
  BlockedAt: string;
  BlockedReason: string;
  // PC-131: set only when the primary path does not flow but the journey's own
  // declared fallback does (omitted from the wire otherwise). Never computed here.
  Degraded?: boolean;
  DegradedVia?: string;
  // Set when the hop this journey stopped at could not be decided: "could not check", never "blocked".
  NotAssessable?: boolean;
}

// ComponentLoad mirrors core.ComponentLoad (core/load.go, PC-126) — again no json
// tags, so PascalCase. Capacity/Utilization are nullable exactly as the Go doc
// comment states: nil means undeclared/not_assessable, never a guessed default.
// LoadDivisionNote (PC-126's own follow-up) is non-empty only for a component that is
// actually a member of a currently-reached parallel group of more than one.
export interface ComponentLoad {
  NodeID: string;
  NodeType: string;
  OfferedRPS: number;
  CapacityKey: string;
  Capacity: number | null;
  Utilization: number | null;
  NotAssessableReason: string;
  LoadDivisionNote: string;
}

export interface SimulateResponse {
  journeys: Journey[] | null;
  capacity: AssessmentEnvelope;
  // core.Simulate (core/simulate.go) now initializes severed_paths/journeys as a
  // non-nil empty slice, so a real assessd never actually sends null here — fixed at
  // the Go source, not patched only in this file (the null-ability below is
  // boundary-level defense-in-depth against a differently-versioned or malformed
  // server, matching CLAUDE.md's "validate at system boundaries" carve-out, not a
  // guard against a bug this codebase still has).
  severed_paths: string[] | null;
  cascade: string[] | null;
  // verdict is the STRUCTURAL answer only: which services are still joined up after the fault. It says
  // nothing about whether traffic flows; that is traffic, below.
  verdict: AssessmentEnvelope;
  // traffic: what the fault did to the declared journeys that flowed before it (all_journeys_flow,
  // some_journeys_broken, all_journeys_broken), or not_assessable with a reason. Optional so an older
  // server's response still parses; absent means "not reported", never "flows".
  traffic?: AssessmentEnvelope;
  // flow_detail/load (PC-127): PC-125/126's own real per-journey flow and
  // per-component utilization, exposed so this UI never recomputes either
  // client-side — see core/simulate.go's own SimulateResponse doc comment.
  // load lists components with a known utilisation first, then those without one and why
  // (NotAssessableReason): the capacity is unknown, or OfferedRPS is only the part of the traffic that
  // could be counted. An older server drops the second kind and can send null.
  flow_detail: JourneyFlowResult[];
  load: ComponentLoad[] | null;
  // latency (PC-128): Layer 3 per-journey latency/saturation, assessed (a conditional
  // statement + the declared inputs it was computed from) or not_assessable naming
  // what is missing. Shown verbatim — never recomputed here.
  latency?: JourneyLatency[];
  // baseline (PC-161): did traffic flow BEFORE the fault, per declared journey. Shown verbatim, never
  // recomputed here. Optional so an older server's response still parses.
  baseline?: BaselineValidity;
  // What the fault does to each connection that is drawn, whether or not the workload describes traffic over it.
  // Optional so an older server's response still parses.
  connections?: ConnectionUnderFault[];
}

export interface ConnectionUnderFault {
  edge_id: string;
  from: string;
  to: string;
  status: JourneyBaselineStatus;
  // Why it stops, or why nobody can tell.
  reason?: string;
  provenance: Provenance;
}

export type JourneyBaselineStatus =
  | "flows_before_and_after"
  | "already_blocked"
  | "broken_by_fault"
  | "degraded_by_fault"
  | "not_assessable";

export interface JourneyBaseline {
  journey_id: string;
  status: JourneyBaselineStatus;
  // For not_assessable: baseline_reason says the design as drawn could not be decided; after_fault_reason
  // alone says it flowed before and only the result under the fault could not be.
  baseline_blocked_at?: string;
  baseline_reason?: string;
  after_fault_blocked_at?: string;
  after_fault_reason?: string;
  degraded_via?: string;
}

export interface BaselineValidity {
  summary: AssessmentEnvelope;
  journeys: JourneyBaseline[];
}

export interface JourneyLatencyEstimate {
  statement: string;
  mean_ms?: number;
  saturated_at?: string;
  inputs: Array<{ name: string; value: number; source: string }>;
  assumptions: string[];
  seed: string;
}

export interface JourneyLatency {
  journey_id: string;
  result: AssessmentEnvelope;
}

// APIError (PC-95) mirrors server.APIError's own wire shape ({error_code, message}) —
// `code` is the stable, machine-readable signal a caller can branch on; `message` is
// the same human-readable text a plain error would have carried. Thrown instead of a
// bare Error whenever assessd's response body actually parses as that shape, so a
// catch site can do `err instanceof APIError && err.code === "..."` rather than
// pattern-matching the message string — the entire point PC-95 exists to enable.
export class APIError extends Error {
  code: string;
  status: number;
  constructor(status: number, code: string, message: string) {
    super(message.replace(/^server: /, "")); // the server's own prefix for its log
    this.name = "APIError";
    this.status = status;
    this.code = code;
  }
}

// describeSimError (PC-95) is the ONE function that turns anything a failure that
// was tried might throw into display text — the same "one function, unit-tested,
// negative-controlled" discipline serialize.ts/buildWorkload already established,
// rather than inlining this branch directly in App.tsx where only a live browser
// click could ever exercise it. session_not_found gets a distinct, actionable
// message (this app's own proof that the structured signal is actually read
// somewhere, not just parsed and discarded — PC-95's own acceptance criterion); every
// other error — a plain Error, a different APIError code, a non-Error thrown value —
// falls back to its own message text unchanged, exactly as before PC-95 existed.
export function describeSimError(err: unknown): string {
  if (err instanceof APIError && err.code === "session_not_found") {
    return `This design no longer exists on the server (it may have restarted). Try again to send it once more.`;
  }
  return err instanceof Error ? err.message : String(err);
}

// PriceEntry/PricingSnapshot mirror pricing.PriceEntry/pricing.Snapshot's own wire
// shape (server/pricing.go, ADR-006 §4) field-for-field — cross-checked against that
// Go source before typing, not guessed.
export interface PriceEntry {
  service: string;
  region: string;
  sku_attributes: Record<string, string>;
  unit: string;
  price: number;
  currency: string;
}

export interface PricingSnapshot {
  id: string;
  fetched_at: string;
  source: string;
  disclaimer: string;
  entries: PriceEntry[];
  active: boolean;
}

// NO_ANSWER is what a person reads when no answer came at all. The browser's own words, "Failed to fetch", say nothing.
export const NO_ANSWER = "The server did not answer. See that it is running, then try again.";
const request = (url: string, init?: RequestInit) => fetch(url, init).catch((cause) => { throw new Error(NO_ANSWER, { cause }); });

export async function getJSON<T>(url: string): Promise<T> {
  const res = await request(url);
  if (!res.ok) {
    const text = await res.text();
    try {
      const parsed = JSON.parse(text) as { error_code?: string; message?: string };
      if (parsed.error_code && parsed.message) {
        throw new APIError(res.status, parsed.error_code, parsed.message);
      }
    } catch (parseErr) {
      if (parseErr instanceof APIError) throw parseErr;
    }
    throw new Error(`${res.status} ${res.statusText}: ${text}`);
  }
  return res.json() as Promise<T>;
}

// listPricingSnapshots/getPricingSnapshot (PC-110) back the Design inspector's
// instance-type picker: GET /pricing/snapshots (PC-116) lists what exists; a caller
// picks the active one (or none, if the array is empty / nothing is marked active)
// and fetches its full row set to filter instance-type choices by what a real
// pinned snapshot can actually price. Read-only — this app never writes pricing data.
export function listPricingSnapshots(baseURL: string = ASSESSD_BASE_URL): Promise<PricingSnapshot[]> {
  return getJSON(`${baseURL}/pricing/snapshots`);
}

export function getPricingSnapshot(id: string, baseURL: string = ASSESSD_BASE_URL): Promise<PricingSnapshot> {
  return getJSON(`${baseURL}/pricing/snapshots/${id}`);
}

// ServedCatalogEntry mirrors server.ServiceCatalogEntry (server/catalog.go): one service a design can name, and what
// Preflight knows about it. node_type, capability_level and local_coverage are absent for a service with no resource
// mapping the canvas can author.
export interface ServedCatalogEntry {
  resource_type: string;
  node_type?: string;
  capability_level?: string;
  // PC-178: how much of this service the local lab (Floci) can exercise — not_emulated,
  // api_only or real_backend. The UI shows nothing when absent rather than guess.
  local_coverage?: string;
  // listed: only the name. reviewed: what it can connect to is written down, with sources. simulated: faults can be
  // applied to it, which says nothing about its connections: read connections_reviewed for those.
  coverage: "listed" | "reviewed" | "simulated";
  connections_reviewed: boolean;
  settings: ServiceSettingOption[];
  // Other names of the service, so that a search finds it under an old one.
  also_called?: string[];
  // Words people look for it with, such as "bucket". They are not names of it.
  searched_as?: string[];
  availability?: ServiceAvailability;
  // The pages that show AWS runs this service outside the design's network, so that it is in no subnet. Absent when
  // nothing is known about that.
  outside_network?: ConnectionEvidence[];
}

// ServiceAvailability is what AWS says about a service that it has ended, will end or has closed to new customers, in
// the server's words. It is information: no answer about a design changes with it.
export interface ServiceAvailability {
  ended_on?: string;
  summary: string;
  note?: string;
  sources: ConnectionEvidence[];
}

// ServiceSettingOption is a design choice that changes what the service can connect to. It is stated in the node's
// service_settings, or in its sizing under sizing_field when that is set. Older designs state one with a
// capability_field among the node's capabilities, which counts as well. With in_capability that is its only place.
export interface ServiceSettingOption {
  key: string;
  label: string;
  values: ServiceSettingValue[];
  sizing_field?: string;
  capability_field?: string;
  in_capability?: boolean;
}

export interface ServiceSettingValue {
  value: string;
  label: string;
}

// ServiceCatalogEntry is a service the palette can offer: what the server says, completed from the AWS directory
// (awsCatalog.ts). The server's part is missing while it cannot be reached.
export interface ServiceCatalogEntry extends Partial<Omit<ServedCatalogEntry, "resource_type">> {
  resource_type: string;
  node_type: string;
  capability_level: string;
}

// listServiceCatalog: GET /catalog/services — every service the server can name, never a second copy of its data.
export function listServiceCatalog(baseURL: string = ASSESSD_BASE_URL): Promise<ServedCatalogEntry[]> {
  return getJSON(`${baseURL}/catalog/services`);
}

// CloudCoverage counts one cloud's services. One service can be in all three counts.
export interface CloudCoverage {
  cloud: string;
  listed: number;
  reviewed: number;
  simulated: number;
}

export function listCatalogCoverage(baseURL: string = ASSESSD_BASE_URL): Promise<CloudCoverage[]> {
  return getJSON(`${baseURL}/catalog/coverage`);
}

// listLocalCoverage (PC-178): GET /catalog/local-coverage — every node mapping's local-lab
// coverage, including services the catalog omits because the canvas cannot author them
// (EC2), so the palette can badge anything it shows.
export interface LocalCoverageEntry {
  resource_type: string;
  local_coverage: string;
}

export function listLocalCoverage(baseURL: string = ASSESSD_BASE_URL): Promise<LocalCoverageEntry[]> {
  return getJSON(`${baseURL}/catalog/local-coverage`);
}

// listVersions (PC-123) backs the Report mode's own version picker — GET
// /sessions/{id}/versions (PC-92) returns one AssessResponse-shaped entry per stored
// version. The picker reads version_number, and the change table the titles of findings a later version no longer has.
export interface VersionSummary {
  version_number: number;
  findings?: { id: string; title: string; dimensions?: { affected_components?: unknown } }[];
}
export function listVersions(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<VersionSummary[]> {
  return getJSON(`${baseURL}/sessions/${sessionID}/versions`);
}

// Report mirrors core.Report (preflight/core/report.go) field-for-field, cross-checked
// against that Go source before typing, not guessed — PC-120's own seventh frozen
// contract (report.schema.json). Nested value shapes the Report view never inspects
// beyond "does it exist / what's its own display text" are typed loosely
// (Record<string, unknown> / unknown[]) rather than fully mirrored, since a UI that
// only ever displays server-provided fields verbatim (never computes from them) has
// no need to know their full internal shape — the same "thin, computes nothing"
// boundary this ticket's own Card requires.
export interface ComplianceCatalogCounts {
  Assessable: number;
  Partial: number;
  NotAssessable: number;
}
export interface ComplianceResultCounts {
  Satisfied: number;
  Applicable: number;
  Partial: number;
  Unsatisfied: number;
  NotAssessable: number;
}
export interface ReportExecutiveSummary {
  scorecard_status_counts: Record<string, number>;
  compliance_catalog_counts: Record<string, ComplianceCatalogCounts>;
  compliance_result_counts: Record<string, ComplianceResultCounts>;
  nfr_evaluated_count: number;
  nfr_not_evaluated_count: number;
}
export interface ReportNFREntry {
  requirement_id: string;
  priority: string;
  value: unknown;
  evaluated: boolean;
  finding_ids?: string[];
  reason?: string;
}
export interface ReportComplianceFrameworkSection {
  framework: string;
  catalog_counts: ComplianceCatalogCounts;
  result_counts: ComplianceResultCounts;
  controls: Array<{
    ControlID: string;
    RequirementID: string;
    Title: string;
    Classification: string;
    NodeID?: string;
    Result: { status: string; provenance: unknown };
    Rationale: string;
  }>;
}
// RiskAcceptance mirrors core.RiskAcceptance: a person living with a warning. status is that warning, and it is still there.
export interface RiskAcceptance {
  accepted_by: string;
  reason: string;
  accepted_at: string;
  expires_at?: string;
  status: string;
}
export interface ReportFailureModesSection {
  available: boolean;
  unavailable_reason?: string;
  findings?: Array<{ id: string; title: string; dimensions: Record<string, unknown>; outcome: { state: string; value?: unknown; reason?: string }; evidence?: { description: string }[] }>;
  accepted_risks?: Array<RiskAcceptance & { finding_id: string }>;
}
export interface ReportTrafficSection {
  available: boolean;
  unavailable_reason?: string;
  flows?: JourneyFlowResult[];
  load?: unknown[];
}
export interface UsageBasedCostEntry {
  JourneyID: string;
  Kind: string;
  Decision: string;
  MonthlyAmount: number;
  Currency: string;
  Reason: string;
}
export interface ReportCostSection {
  available: boolean;
  unavailable_reason?: string;
  disclaimer: string;
  report?: {
    SnapshotID: string;
    PricedTotal: number;
    Currency: string;
    UnpricedCount: number;
    Components: Array<{
      NodeID: string;
      Decision: string;
      MonthlyAmount: number;
      Currency: string;
      Reason: string;
      // PC-110: the region this component was priced in and which resolution step supplied
      // it (component | workload) — absent when no region resolved.
      Region?: string;
      RegionSource?: string;
      // The page that says there is no charge, when Decision is "no_charge".
      SourceURL?: string;
    }>;
  };
  usage_based_charges: UsageBasedCostEntry[];
}
export interface DeltaEntry {
  finding_id: string;
  kind: string;
  old_status?: string;
  new_status?: string;
  reason?: string;
}
export interface ReportAssumption {
  kind: string;
  source: string;
  reason?: string;
}
export interface Report {
  session_id: string;
  version_number: number;
  // project is what the project is called now, what it is for and whose it is. Left out when it has no name.
  project?: { name: string; description?: string; owner?: string };
  graph: string;
  executive_summary: ReportExecutiveSummary;
  inventory: Array<{ node_id: string; type: string; resolution: string }>;
  nfr_conformance: ReportNFREntry[];
  compliance: ReportComplianceFrameworkSection[];
  failure_modes: ReportFailureModesSection;
  traffic: ReportTrafficSection;
  cost: ReportCostSection;
  delta: DeltaEntry[];
  // scenarios (PC-131): saved Failure Lab scenarios evaluated by the server against THIS
  // report's version — shown verbatim, never recomputed here.
  scenarios?: ScenarioResult[];
  // local_run (PC-176): the local lab's results, when the session ran anything locally.
  local_run?: ReportLocalRun;
  assumptions: ReportAssumption[];
}

// getReport (PC-123) fetches the JSON report — the "generate and display" half of
// Report mode. format is a thin passthrough to the same query param the server
// already understands (PC-122); this function never renders anything itself.
export function getReport(sessionID: string, versionNumber: number, baseURL: string = ASSESSD_BASE_URL): Promise<Report> {
  return getJSON(`${baseURL}/sessions/${sessionID}/versions/${versionNumber}/report`);
}

// reportExportURL (PC-123) builds the URL for the HTML/PDF export links. The server
// renders both formats (PC-122); the browser only opens the page or saves the file.
export function reportExportURL(sessionID: string, versionNumber: number, format: "html" | "pdf", baseURL: string = ASSESSD_BASE_URL): string {
  return `${baseURL}/sessions/${sessionID}/versions/${versionNumber}/report?format=${format}`;
}

export async function postJSON<T>(url: string, body: unknown): Promise<T> {
  return (await sendJSON("POST", url, body)).json() as Promise<T>;
}

async function sendJSON(method: "POST" | "PUT" | "DELETE", url: string, body?: unknown): Promise<Response> {
  const res = await request(url, {
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    const text = await res.text();
    // A real assessd always sends {error_code, message} JSON for a classified
    // failure (server/apierror.go) — but this parse is defensive, not assumed: an
    // older/differently-versioned server, or a failure that never reached
    // writeError at all (a raw net/http 500, a proxy's own error page), sends plain
    // text instead. Falling back to a bare Error for anything that doesn't parse
    // keeps every existing catch site (which only ever read err.message) working
    // unchanged.
    try {
      const parsed = JSON.parse(text) as { error_code?: string; message?: string };
      if (parsed.error_code && parsed.message) {
        throw new APIError(res.status, parsed.error_code, parsed.message);
      }
    } catch (parseErr) {
      if (parseErr instanceof APIError) throw parseErr;
      // fall through to the generic error below — text wasn't {error_code, message} JSON
    }
    throw new Error(`${res.status} ${res.statusText}: ${text}`);
  }
  return res;
}

// assessCanvas posts the current CanvasDocument to POST /sessions/{id}/canvas
// (PC-86), together with a real inline Workload (PC-87's own NFR form output —
// server/canvas.go's AssessCanvasRequest.Workload) rather than a server-filesystem
// path: a browser has no meaningful way to hand assessd a WorkloadPath, since there is
// no client-writable path on the SERVER's own disk that would mean anything.
// An unchanged design keeps the version it has, so a simulation or a check of one path adds nothing to the version list.
// again: make a new version all the same, as pricing the design again does.
export function assessCanvas(
  sessionID: string,
  canvas: CanvasDocument,
  workload: Workload,
  again = false,
  baseURL: string = ASSESSD_BASE_URL,
): Promise<AssessResponse> {
  return postJSON(`${baseURL}/sessions/${sessionID}/canvas`, {
    canvas,
    workload,
    ...(again ? {} : { reuse_unchanged: true }),
  });
}

// simulateBaseline (PC-127) posts an empty faults list — core.Simulate/resolveFaults
// treats that as a real, legitimate no-fault scenario (an empty killed set), not a
// special case this file invents. Gives the journey/utilization panel a genuine
// server-computed "before" to compare a fault's "after" against, rather than
// synthesizing one client-side.
export function simulateBaseline(
  sessionID: string,
  versionNumber: number,
  baseURL: string = ASSESSD_BASE_URL,
): Promise<SimulateResponse> {
  return postJSON(`${baseURL}/simulate`, {
    session_id: sessionID,
    version_number: versionNumber,
    faults: [],
  });
}

// Reference-architecture templates (PC-108): pure reads of checked-in data. Loading one
// into the canvas and assessing it uses the ordinary assessCanvas path — there is no
// "assess template" endpoint, so no template-specific code path can exist.
export interface TemplateMeta {
  id: string;
  name: string;
  description: string;
  // The server's words for a design it can only check in part; absent when it checks all of it.
  label?: string;
  note?: string;
}

export interface Template {
  meta: TemplateMeta;
  canvas: CanvasDocument;
  workload: Workload;
  // UI-only node placement — never part of the frozen canvas contract.
  layout: Record<string, { x: number; y: number; width?: number; height?: number; service_x?: number; service_y?: number; network_x?: number; network_y?: number }>;
}

export async function listTemplates(): Promise<TemplateMeta[]> {
  const res = await request(`${ASSESSD_BASE_URL}/templates`);
  if (!res.ok) throw new Error(res.status === 404
    ? "This server does not support templates. Connect to an updated backend and retry."
    : `Could not load templates (HTTP ${res.status}). Please retry.`);
  return res.json();
}

export async function getTemplate(id: string): Promise<Template> {
  const res = await request(`${ASSESSD_BASE_URL}/templates/${encodeURIComponent(id)}`);
  if (!res.ok) throw new Error(`getTemplate(${id}): HTTP ${res.status}`);
  return res.json();
}

// Failure Lab scenarios (PC-131). A fault is NAMED here (type + target, plus the exact
// rule for a rule removal); what it breaks is the server's decision. Field names of the
// rule mirror core.SGRule, which has no json tags.
export interface FaultSGRule {
  Direction: string;
  Protocol: string;
  FromPort: number;
  ToPort: number;
  CIDRs?: string[];
  SourceSG?: string;
}

export interface Fault {
  type: string;
  target: string;
  sg_rule_remove?: FaultSGRule;
  // target_deregistration: Target is the load balancer, this the registered target dropped.
  deregister_target?: string;
}

export interface SavedScenario {
  name: string;
  faults: Fault[];
}

export interface ScenarioResult extends SavedScenario {
  // Structural answer only, as in SimulateResponse. traffic is optional: absent means "not reported".
  verdict: AssessmentEnvelope;
  traffic?: AssessmentEnvelope;
  severed_paths: string[];
  cascade: string[];
  failed_journeys: string[];
  degraded_journeys: string[];
  // PC-161: journeys that did not flow BEFORE the fault (never counted as failed by it) and those whose
  // pre-fault flow could not be decided. Optional so an older server's response still parses.
  already_blocked_journeys?: string[];
  unchecked_journeys?: string[];
}

export function simulateFaults(
  sessionID: string,
  versionNumber: number,
  faults: Fault[],
  baseURL: string = ASSESSD_BASE_URL,
): Promise<SimulateResponse> {
  return postJSON(`${baseURL}/simulate`, { session_id: sessionID, version_number: versionNumber, faults });
}

export function listScenarios(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<SavedScenario[]> {
  return getJSON(`${baseURL}/sessions/${sessionID}/scenarios`);
}

export async function saveScenario(sessionID: string, sc: SavedScenario, baseURL: string = ASSESSD_BASE_URL): Promise<SavedScenario> {
  const res = await request(`${baseURL}/sessions/${sessionID}/scenarios/${encodeURIComponent(sc.name)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ faults: sc.faults }),
  });
  if (!res.ok) throw new Error(`saveScenario: ${res.status} ${await res.text()}`);
  return res.json();
}

export async function deleteScenario(sessionID: string, name: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/scenarios/${encodeURIComponent(name)}`, { method: "DELETE" });
  if (!res.ok && res.status !== 404) throw new Error(`deleteScenario: ${res.status} ${await res.text()}`);
}

// evaluateScenarios asks the server to re-run every saved scenario against one stored
// version, now — never a stored result.
export function evaluateScenarios(sessionID: string, versionNumber: number, baseURL: string = ASSESSD_BASE_URL): Promise<ScenarioResult[]> {
  return getJSON(`${baseURL}/sessions/${sessionID}/versions/${versionNumber}/scenarios`);
}

// Derived, read-only facts about a canvas document: each subnet's AZ, region and route-derived
// public/private classification (PC-105), and an answer for each arrow. The browser draws exactly what the server
// returns and derives none of it. POST /canvas/derive stores nothing and works on a
// half-drawn design.
export interface SubnetFact {
  node_id: string;
  availability_zone?: string;
  region?: string;
  visibility: "public" | "private" | "isolated" | "not_assessable";
  reason?: string;
}

// AcceptedRisk mirrors core.Waiver: who accepted a warning, and why. The warning stays.
export interface AcceptedRisk {
  accepted_by: string;
  finding_id: string;
  accepted_at: string;
  reason: string;
  against_version: number;
  expires_at?: string;
}

// DrawnCall is a call that is drawn through a private endpoint. An arrow that is a part of one has the answer of the
// call, and several arrows may be about the same one.
export interface DrawnCall {
  from: string;
  to: string;
  through: string;
}

export interface DerivedConnection {
  edge_id: string;
  from: string;
  to: string;
  check: ConnectionCheck;
  // What a warning about this arrow is accepted by.
  finding_id: string;
  call?: DrawnCall;
  accepted?: AcceptedRisk;
}

// ConnectionOption is one arrow that could be drawn between the candidate's ends. The server puts the documented ones
// first and marks the likely ones recommended. purpose is absent when the option leaves it unstated.
export interface ConnectionOption {
  edge_type: EdgeType;
  purpose?: ConnectionPurpose;
  verdict: ConnectionVerdict;
  reason: string;
  conditions?: string[];
  recommended: boolean;
  hint?: string;
  fix?: string;
  checked?: string;
  evidence?: ConnectionEvidence[];
  provenance: Provenance;
}

export interface DeriveResult {
  subnets: SubnetFact[];
  connections: DerivedConnection[];
  // How many addresses each VPC and subnet has, in the server's words.
  ranges: RangeWords[];
  // What is wrong with the design, the worst first, and one change that puts all of it right.
  problems: DesignProblem[];
  fix_all: DesignFix | null;
  // Fields of network ACL rules that look like a slip. They are no problems.
  rule_hints: RuleHint[];
  options?: ConnectionOption[];
  // Set when none of the options is documented: the server's own sentence about it.
  options_note?: string;
  // One per arrow to a service that can be reached privately, and one per private endpoint of the design.
  private_ways: PrivateWay[];
  endpoints: DrawnEndpoint[];
}

export interface RangeWords {
  id: string;
  says: string;
}

export interface DeriveQuestion {
  sessionID?: string;
  // Only read for the regions and the range of the project, so it may be incomplete.
  workload?: Partial<Workload>;
  candidate?: { from: string; to: string };
}

export async function deriveCanvas(doc: CanvasDocument, ask: DeriveQuestion = {}, baseURL: string = ASSESSD_BASE_URL): Promise<DeriveResult> {
  return postJSON(`${baseURL}/canvas/derive`, { canvas: doc, session_id: ask.sessionID, workload: ask.workload, candidate: ask.candidate });
}

// ---- Addresses, zones and repairs -------------------------------------------------------------
// These mirror core/design_problem.go, core/network_facts.go, core/address_plan.go and server/network.go. The server
// finds what is wrong and works out every range and zone; the page shows them and applies the fix somebody presses.
export interface DesignProblem {
  id: string;
  code: string;
  level: "must_fix" | "advice";
  // The parts it is about, the one to look at first in front, and the connections it stops.
  about: string[];
  arrows: string[];
  title: string;
  why: string;
  // What is wrong with each part, for the place where it is set, when the problem is about more than one.
  parts?: { id: string; says: string }[];
  source: ConnectionEvidence | null;
  // The best one first. Empty when only a person can decide.
  fixes: DesignFix[];
  // Nothing in the design says which of the fixes is meant, so each is offered like the others.
  choose?: boolean;
  provenance: Provenance;
}

// Mirrors core.RuleHint: a question about one field of a network ACL rule. typed is what the field said when it was asked.
export interface RuleHint {
  node_id: string;
  rule: number; // its place in the list, the first is 0
  field: "to_port" | "cidr_block";
  typed: string;
  says: string;
  fix: DesignFix | null;
  source: ConnectionEvidence | null;
  provenance: Provenance;
}

export interface DesignFix {
  label: string;
  says: string;
  change: CanvasChange;
}

// A replaced node keeps its id and its arrows.
export interface CanvasChange {
  replace_nodes: CanvasNode[];
  add_nodes: CanvasNode[];
  add_edges: CanvasEdge[];
  remove_edges: string[];
}

export interface Region {
  id: string;
  name: string;
  zones: string[];
  // What the provider does not say about these zones. Empty when it names them.
  zones_note: string;
}

export function listRegions(baseURL: string = ASSESSD_BASE_URL): Promise<{ regions: Region[]; source: ConnectionEvidence }> {
  return getJSON(`${baseURL}/catalog/regions`);
}

// ---- Code that comes with Preflight ------------------------------------------------------------
// Mirrors server/samples.go: links that are ready for the parts of a template.
export interface SampleApp {
  id: string;
  name: string;
  template: string;
  parts: { node_id: string; service_id: string; app_link: WireAppLink }[];
}

export function listSamples(baseURL: string = ASSESSD_BASE_URL): Promise<SampleApp[]> {
  return getJSON(`${baseURL}/samples`);
}

export interface StarterNetwork {
  region: string;
  range: string;
  zones: 2 | 3;
  database_subnets: boolean;
}

export function starterNetwork(ask: StarterNetwork, baseURL: string = ASSESSD_BASE_URL): Promise<{ canvas: CanvasDocument }> {
  return postJSON(`${baseURL}/canvas/starter-network`, ask);
}

// A change the server worked out, and one line that says what it does. The line comes without a change when something
// could not be worked out.
export interface DesignChange {
  says: string;
  change: CanvasChange;
}

export interface PlaceQuestion {
  ids: string[];
  // The VPC a service was let go on, beside its subnets.
  vpc_id?: string;
  // Nobody pointed at a place.
  anywhere?: boolean;
}

// placeParts asks what new parts of a drawing need: a range, a zone, their subnets and their security group.
export function placeParts(canvas: CanvasDocument, workload: Partial<Workload> | undefined, ask: PlaceQuestion, baseURL: string = ASSESSD_BASE_URL): Promise<DesignChange> {
  return postJSON(`${baseURL}/canvas/place`, { canvas, workload, ...ask });
}

// addZone asks for the subnets of a VPC once more, in the next zone.
export function addZone(canvas: CanvasDocument, workload: Partial<Workload> | undefined, vpcID: string, baseURL: string = ASSESSD_BASE_URL): Promise<DesignChange> {
  return postJSON(`${baseURL}/canvas/add-zone`, { canvas, workload, vpc_id: vpcID });
}

// AcceptRiskRequest: a person lives with the warning that a connection has no documented way (ADR-009). The server
// needs a stored version that has the warning, and refuses anything else with a reason.
export interface AcceptRiskRequest {
  finding_id: string;
  accepted_by: string;
  reason: string;
  expires_at?: string;
  version_number?: number;
}

export async function acceptRisk(sessionID: string, risk: AcceptRiskRequest, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  await sendJSON("PUT", `${baseURL}/sessions/${sessionID}/accepted-risks`, risk);
}

export async function withdrawRisk(sessionID: string, findingID: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  await sendJSON("DELETE", `${baseURL}/sessions/${sessionID}/accepted-risks?finding_id=${encodeURIComponent(findingID)}`);
}

// ---- PC-170: code-analysis privacy (consent, disclosure, sent-code log) ----------------------
// These mirror server/codeprivacy.go and codeprivacy/types.go field for field. The canvas decides
// nothing here: whether analysis may run, what the disclosure says and what was sent are all the
// server's answers.

export interface CodeDisclosure {
  version: string;
  provider: "nvidia" | "local";
  destination: string;
  leavesMachine: boolean;
  willSend: string[];
  neverSent: string[];
}

export interface CodeConsent {
  sessionId: string;
  granted: boolean;
  provider?: string;
  destination?: string;
  disclosureVersion?: string;
  decidedAt?: string;
}

export interface CodePrivacyState {
  available: boolean;
  unavailableReason?: string;
  disclosure?: CodeDisclosure;
  // consent: null if the user was never asked. A withdrawal is a recorded granted:false.
  consent: CodeConsent | null;
  // covered: the recorded consent covers sending under the CURRENT disclosure.
  covered: boolean;
  // consentStale: why a GRANTED consent no longer covers the current disclosure, most significant
  // first ("provider" | "destination" | "disclosure"). Names what changed, never the new value.
  consentStale: string[];
}

export interface SentSnippet {
  seq: number;
  path: string;
  startLine: number;
  endLine: number;
  purpose: string;
  content: string;
  redactions?: Record<string, number>;
}

export interface SentRun {
  runId: string;
  sessionId: string;
  provider: string;
  destination: string;
  startedAt: string;
  snippets: SentSnippet[];
  error?: { code: string; detail: string };
}

// SentRunSummary is one row of the sent-code log list: counts, no code (codeprivacy.SentRunSummary).
export interface SentRunSummary {
  runId: string;
  sessionId: string;
  provider: string;
  destination: string;
  startedAt: string;
  snippetCount: number;
  redactions?: Record<string, number>;
  error?: { code: string; detail: string };
}

// DisclosureChangedError is a refused grant (409 disclosure_changed): the user agreed to a
// disclosure that is no longer in force. `disclosure` is the current one, to show and ask again.
export class DisclosureChangedError extends Error {
  readonly disclosure: CodeDisclosure;
  constructor(message: string, disclosure: CodeDisclosure) {
    super(message);
    this.disclosure = disclosure;
  }
}

export function getCodePrivacy(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<CodePrivacyState> {
  return getJSON(`${baseURL}/sessions/${sessionID}/code-privacy`);
}

// setCodeConsent grants (naming the disclosure version the user read) or withdraws. Withdrawing
// never needs a version and is never refused for a changed disclosure.
export async function setCodeConsent(sessionID: string, granted: boolean, disclosureVersion?: string, baseURL: string = ASSESSD_BASE_URL): Promise<CodePrivacyState> {
  const res = await request(`${baseURL}/sessions/${sessionID}/code-privacy/consent`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(granted ? { granted, disclosureVersion } : { granted }),
  });
  if (!res.ok) {
    const text = await res.text();
    let message = `${res.status} ${res.statusText}`;
    let parsed: { message?: string; error_code?: string; disclosure?: CodeDisclosure } = {};
    try {
      parsed = JSON.parse(text);
      if (parsed.message) message = parsed.message;
    } catch { /* plain text or empty: keep the status line */ }
    if (res.status === 409 && parsed.error_code === "disclosure_changed" && parsed.disclosure) throw new DisclosureChangedError(message, parsed.disclosure);
    throw new Error(message);
  }
  return res.json();
}

export function listCodeRuns(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<SentRunSummary[]> {
  return getJSON(`${baseURL}/sessions/${sessionID}/code-privacy/runs`);
}

export function getCodeRun(sessionID: string, runID: string, baseURL: string = ASSESSD_BASE_URL): Promise<SentRun> {
  return getJSON(`${baseURL}/sessions/${sessionID}/code-privacy/runs/${encodeURIComponent(runID)}`);
}

// ---- PC-169: the wiring preview ---------------------------------------------------------------
// Mirrors generate.AppWiring (generate/wiring.go). Names and values are the server's; the
// canvas only displays them and lets the user rename a variable for their own app.

export interface WiredVar {
  name: string;
  value: string;
  secret?: boolean;
  source: string;
  alias?: string;
  // pending: the name is known from the design; the value only after the environment is built.
  pending?: boolean;
}

export interface AppWiring {
  nodeId: string;
  vars: WiredVar[];
  unusedMappings?: string[];
  unreachable?: string[];
  // What can keep this app from the environment.
  warnings?: string[];
}

export function planWiring(canvas: CanvasDocument, outputs?: Record<string, string>, baseURL: string = ASSESSD_BASE_URL): Promise<AppWiring[]> {
  return postJSON(`${baseURL}/canvas/wiring`, { canvas, ...(outputs ? { outputs } : {}) });
}

// ---- PC-181: where Floci runs --------------------------------------------------------------
// Mirrors server/settings.go. The server shape-checks and stores the choice; the connection
// test is run by the runner (P3). The canvas only shows what they say.

export interface FlociSettings {
  mode: "managed" | "external";
  endpoint?: string;
  warnings?: string[];
}

// FlociCheck: ok false is a normal outcome (this server is not usable), with the layer that
// refused: "endpoint" (the address itself), "reachability" or "identity".
export interface FlociCheck {
  ok: boolean;
  managed?: boolean;
  layer?: "endpoint" | "reachability" | "identity";
  message: string;
  flociVersion?: string;
}

export function getFlociSettings(baseURL: string = ASSESSD_BASE_URL): Promise<FlociSettings> {
  return getJSON(`${baseURL}/settings/floci`);
}

export async function putFlociSettings(s: { mode: "managed" | "external"; endpoint?: string }, baseURL: string = ASSESSD_BASE_URL): Promise<FlociSettings> {
  const res = await request(`${baseURL}/settings/floci`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(s) });
  if (!res.ok) {
    const text = await res.text();
    let message = `${res.status} ${res.statusText}`;
    try {
      const parsed = JSON.parse(text) as { message?: string };
      if (parsed.message) message = parsed.message;
    } catch { /* keep the status line */ }
    throw new Error(message);
  }
  return res.json();
}

export async function checkFlociConnection(endpoint?: string, baseURL: string = ASSESSD_BASE_URL): Promise<FlociCheck> {
  const res = await request(`${baseURL}/settings/floci/check`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(endpoint ? { endpoint } : {}) });
  if (!res.ok) {
    const text = await res.text();
    let message = `${res.status} ${res.statusText}`;
    try {
      const parsed = JSON.parse(text) as { message?: string };
      if (parsed.message) message = parsed.message;
    } catch { /* keep the status line */ }
    throw new Error(message);
  }
  return res.json();
}

// ---- PC-173: the local run (progress timeline) ---------------------------------------------
// Mirrors server/timeline.go. The canvas only displays this projection; it never decides what
// happened, how long a step will take, or whether the environment is usable.

export type RunStatus = "idle" | "running" | "ready" | "failed" | "cancelling" | "cancelled" | "stopped";
export type StepState = "waiting" | "running" | "done" | "failed" | "skipped";

export interface AIExplanation {
  what_went_wrong: string;
  likely_cause: string;
  suggested_fix: string;
  cited: string[];
  label: string;
  applied: false;
}

// What helps next, by the server: build again, change the service, or change the Floci server in Settings.
export type NextStep = "retry" | "design" | "settings";
export interface HelpLink { label: string; url: string }

export interface StepFailure {
  nodeId?: string;
  address?: string;
  code: string;
  explanation?: string;
  fix?: string;
  next?: NextStep;
  link?: HelpLink;
  ai?: AIExplanation;
  aiPending?: boolean;
  raw: string; // the tool's own text, or empty
  logTail?: string[];
}

export interface TimelineLine { at: string; nodeId?: string; text: string; kind: "info" | "log" | "ok" | "warn" | "error" }

export interface TimelineStep {
  id: string;
  label: string;
  status: StepState;
  startedAt?: string;
  finishedAt?: string;
  durationMs?: number;
  estimateMs?: number;
  progress?: { done: number; total: number };
  detail: TimelineLine[];
  failures?: StepFailure[];
}

export interface NodeRunState { state: "waiting" | "building" | "ready" | "failed" | "left_out" | "partly"; message?: string; failure?: StepFailure; function?: boolean } // function: its linked code runs as a function, and message says what starts it

export interface Timeline {
  generation: number;
  status: RunStatus;
  pendingChanges: boolean;
  startedAt?: string;
  finishedAt?: string;
  steps: TimelineStep[];
  nodes: Record<string, NodeRunState>;
  notices: string[];
  hasEnvironment: boolean;
  notBuilt?: string[]; // services of the design that are not part of the local environment
  notBuiltWhy?: Record<string, string>; // the reason for each, by its id
  open?: OpenApp[]; // the apps of the environment that can be opened
}

export interface OpenApp { nodeId: string; url: string; others?: { port: number; url: string }[] }

export interface LocalView { runnerAvailable: boolean; active: boolean; timeline: Timeline }

// One thing a local build needs from this computer and does not find.
export interface LocalNeed { code: string; what: string; todo: string; next: "retry" | "settings"; link?: HelpLink; details?: string }

// A build that was not started, because this computer lacks something. The design was not looked at.
export class NotReadyError extends APIError {
  needs: LocalNeed[];
  constructor(status: number, code: string, message: string, needs: LocalNeed[]) {
    super(status, code, message);
    this.needs = needs;
  }
}

async function localError(res: Response): Promise<Error> {
  const text = await res.text();
  let said: { error_code?: string; message?: string; needs?: LocalNeed[] } = {};
  try { said = JSON.parse(text) as typeof said; } catch { /* keep the status line */ }
  const message = said.message ?? `${res.status} ${res.statusText}`, code = said.error_code ?? "";
  return said.needs ? new NotReadyError(res.status, code, message, said.needs) : new APIError(res.status, code, message);
}

export async function submitLocalDesign(sessionID: string, canvas: CanvasDocument, region?: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/local/design`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas, ...(region ? { region } : {}) }),
  });
  if (!res.ok) throw await localError(res);
}

// checkLocalNeeds asks what this computer lacks for a build of the design. It starts nothing.
export async function checkLocalNeeds(sessionID: string, canvas: CanvasDocument, baseURL: string = ASSESSD_BASE_URL): Promise<LocalNeed[]> {
  const res = await request(`${baseURL}/sessions/${sessionID}/local/check`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas }) });
  if (!res.ok) throw await localError(res);
  return ((await res.json()) as { needs: LocalNeed[] }).needs;
}

async function postLocal(path: string, sessionID: string, baseURL: string): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/local/${path}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!res.ok) throw await localError(res);
}
export const cancelLocalRun = (sessionID: string, baseURL: string = ASSESSD_BASE_URL) => postLocal("cancel", sessionID, baseURL);
export const stopLocalRun = (sessionID: string, baseURL: string = ASSESSD_BASE_URL) => postLocal("stop", sessionID, baseURL);

export function getLocalView(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<LocalView> {
  return getJSON(`${baseURL}/sessions/${sessionID}/local`);
}

// streamLocalView follows the server's projected view. The server sends the whole view on every
// change, so a dropped connection loses nothing: the next message is complete. Returns a closer.
export function streamLocalView(sessionID: string, onView: (v: LocalView) => void, baseURL: string = ASSESSD_BASE_URL): () => void {
  const es = new EventSource(`${baseURL}/sessions/${sessionID}/local/stream`);
  es.addEventListener("view", (e) => {
    try { onView(JSON.parse((e as MessageEvent).data) as LocalView); } catch { /* a malformed frame is skipped; the next is complete */ }
  });
  return () => es.close();
}

// ---- PC-171: AI code analysis hypotheses ---------------------------------------------------
// Mirrors server/codeanalysis.go and codeanalysis/types.go. Every hypothesis arrives "not yet
// confirmed"; only the server, from a real local test result, ever changes that.

export type HypothesisStatus = "not_yet_confirmed" | "confirmed" | "not_confirmed";

export interface CodeCitation { path: string; startLine: number; endLine: number }

export interface CodeHypothesis {
  id: string;
  nodeId: string;
  pattern: string;
  title: string;
  explanation: string;
  citations: CodeCitation[];
  checkKind: string;
  checkDetail: string;
  status: HypothesisStatus;
  label: string;
  runId: string;
  result?: { outcome: string; detail: string; kind: string };
}

export interface CodeAnalysisApp {
  nodeId: string;
  label: string;
  status: "analysed" | "refused" | "no_snippets" | "source_error";
  detail?: string;
  refusalCode?: string;
  runId?: string;
  snippetsSent: number;
}

export interface CodeAnalysisState {
  hypotheses: CodeHypothesis[];
  rejected: { pattern?: string; reason: string }[];
  apps: CodeAnalysisApp[];
  updatedAt?: string;
}

export function getCodeAnalysis(sessionID: string, baseURL: string = ASSESSD_BASE_URL): Promise<CodeAnalysisState> {
  return getJSON(`${baseURL}/sessions/${sessionID}/code-analysis`);
}

export async function runCodeAnalysis(sessionID: string, canvas: CanvasDocument, baseURL: string = ASSESSD_BASE_URL): Promise<CodeAnalysisState> {
  const res = await request(`${baseURL}/sessions/${sessionID}/code-analysis`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas }),
  });
  if (!res.ok) throw await localError(res);
  return res.json();
}

// ---- PC-172: live journeys on the local environment ----------------------------------------
// Mirrors server/journeylive.go. The server compares the live run with the static answer; the
// canvas shows both side by side and never decides which is right.

export interface LiveRequest { method: string; path: string; body?: string; port: number }

// notReached: the test ended before this step.
export interface LiveHop { from: string; to: string; status: "passed" | "failed" | "cant_test_locally"; reason: string; measuredMs?: number; notReached?: boolean }

export interface HopComparison {
  from: string;
  to: string;
  static: { evaluated: boolean; allowed: boolean; notAssessable?: boolean; reason?: string };
  live: LiveHop;
  verdict: "agree" | "mismatch" | "not_compared";
  explanation: string;
}

export interface LiveJourney {
  journeyId: string;
  name?: string;
  entry?: { nodeId: string; status: "passed" | "failed"; reason: string; measuredMs?: number };
  hops: HopComparison[];
  mismatches: number;
  requestSent: boolean;
  // How it ended, in one sentence, and the part that is the cause when it stopped.
  outcome?: "passed" | "stopped" | "unclear";
  says?: string;
  culprit?: TrafficProblem;
  timingLabel: string;
  evidenceTier: string;
  startedAt: string;
}

// getTestOffers says for each path where a test goes in and what to send, filled in.
export async function getTestOffers(sessionID: string, versionNumber: number, baseURL: string = ASSESSD_BASE_URL): Promise<TestOffer[]> {
  return (await getJSON<{ offers?: TestOffer[] }>(`${baseURL}/sessions/${sessionID}/journeys/live?version=${versionNumber}`)).offers ?? [];
}

const FIRST_WAIT_MS = 1000, LONGEST_WAIT_MS = 15000;

// streamLocalTraffic follows what the running environment shows of its own traffic. A browser opens a stream that broke again by
// itself, but not one that was refused, as while the server starts. That one is asked for again here, less and less often. The
// first frame of every stream stands alone, so nothing is lost in between. Returns a closer.
export function streamLocalTraffic(sessionID: string, onFrame: (f: TrafficFrame) => void, baseURL: string = ASSESSD_BASE_URL): () => void {
  let source: EventSource, again: ReturnType<typeof setTimeout> | undefined, wait = FIRST_WAIT_MS;
  const open = () => {
    source = new EventSource(`${baseURL}/sessions/${sessionID}/local/traffic`);
    source.addEventListener("frame", (e) => {
      wait = FIRST_WAIT_MS;
      try { onFrame(JSON.parse((e as MessageEvent).data) as TrafficFrame); } catch { /* a malformed frame is skipped */ }
    });
    source.onerror = () => {
      if (source.readyState !== EventSource.CLOSED) return;
      again = setTimeout(open, wait);
      wait = Math.min(2 * wait, LONGEST_WAIT_MS);
    };
  };
  open();
  return () => { clearTimeout(again); source.close(); };
}

export async function runLiveJourneys(sessionID: string, versionNumber: number, journeys: { id: string; request: TestSend }[], baseURL: string = ASSESSD_BASE_URL): Promise<{ journeys: LiveJourney[] }> {
  const res = await request(`${baseURL}/sessions/${sessionID}/journeys/live`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ version_number: versionNumber, journeys }),
  });
  if (!res.ok) throw await localError(res);
  return res.json();
}

// ---- PC-174: local fault injection ---------------------------------------------------------
// Mirrors server/faultslocal.go. The server decides outcomes and records them against
// hypotheses; the canvas shows the observation and the evidence.

export interface LocalFault { kind: string; latencyMs?: number; jitterMs?: number; dropPercent?: number; rateKBps?: number; deadAfterMs?: number }

export interface FaultObservation { status: number; ms: number; error?: string; timedOut?: boolean }

export interface LocalFaultResult {
  fault: LocalFault;
  nodeId: string;
  baseline: FaultObservation;
  during: FaultObservation;
  after: FaultObservation;
  pattern?: string;
  outcome: "confirmed" | "not_confirmed" | "inconclusive";
  evidence: string;
  label: string;
  startedAt: string;
}

export interface LocalFaultReport { result: LocalFaultResult; hypothesis?: CodeHypothesis; recorded: boolean; notes?: string[] }

export interface FaultCatalog {
  faults: { kind: string; name: string; description: string; params?: string[] }[];
  unsupported: { id: string; name: string; reason: string }[];
  scope: string;
}

export function getFaultCatalog(baseURL: string = ASSESSD_BASE_URL): Promise<FaultCatalog> {
  return getJSON(`${baseURL}/catalog/local-faults`);
}

export async function runLocalFault(sessionID: string, body: { nodeId?: string; fault: LocalFault; request: LiveRequest; hypothesisId?: string }, baseURL: string = ASSESSD_BASE_URL): Promise<LocalFaultReport> {
  const res = await request(`${baseURL}/sessions/${sessionID}/faults/local`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  if (!res.ok) throw await localError(res);
  return res.json();
}

// ---- PC-175: local load tests --------------------------------------------------------------
// Mirrors validate/loadtest (the runner's result, passed through by server/loadlocal.go) plus what
// P1 adds. Every figure is what this machine did; none is a performance claim.

export interface LoadPlan { shape: "ramp" | "spike" | "soak"; concurrency: number; seconds: number; request: LiveRequest }

export interface LoadSample {
  t: number; requests: number; errors: number; avgMs: number; p95Ms: number; vus: number;
  appCpuPercent: number; appMemMiB: number; genCpuPercent: number; appConnections: number;
}

export interface LoadTotals {
  requests: number; errors: number; errorRate: number; medianMs: number; p95Ms: number; peakVus: number;
  droppedIterations: number; peakConnections: number; peakAppCpuPercent: number; peakAppMemMiB: number;
}

export interface LoadResult {
  runId: string;
  nodeId: string;
  status: "running" | "done" | "failed" | "cancelled";
  error?: string;
  plan: LoadPlan;
  samples: LoadSample[];
  totals: LoadTotals;
  generatorCheck: { claimTiming: boolean; reasons: string[]; generatorAvgCpuPercent: number; medianMs: number; droppedIterations: number };
  costs: { available: boolean; cpuMsPerRequest: number; peakMemMiB: number; connectionsPerUser: number; tag: string; why: string };
  pattern?: string;
  verdict?: { outcome: "confirmed" | "not_confirmed" | "inconclusive"; evidence: string };
  label: string;
  hypothesisId?: string;
  recorded?: boolean;
  hypothesis?: CodeHypothesis;
  acceptedCosts?: { runId: string; tag: string };
}

export async function startLocalLoad(sessionID: string, body: { nodeId?: string; plan: LoadPlan; hypothesisId?: string; declaredConnectionLimit?: number }, baseURL: string = ASSESSD_BASE_URL): Promise<string> {
  const res = await request(`${baseURL}/sessions/${sessionID}/loadtests/local`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  if (!res.ok) throw await localError(res);
  return (await res.json()).runId as string;
}

export function getLocalLoad(sessionID: string, runID: string, baseURL: string = ASSESSD_BASE_URL): Promise<LoadResult> {
  return getJSON(`${baseURL}/sessions/${sessionID}/loadtests/local/${runID}`);
}

export async function cancelLocalLoad(sessionID: string, runID: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/loadtests/local/${runID}/cancel`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!res.ok) throw await localError(res);
}

export async function acceptLocalCosts(sessionID: string, runID: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/loadtests/local/${runID}/accept-costs`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!res.ok) throw await localError(res);
}

// ---- PC-177: export as an infrastructure repository ----------------------------------------
// Mirrors server/exportrepo.go. The server builds the repository, has the runner check it, and
// withholds it when a check fails; the canvas only shows the steps and offers what is allowed.

export type ExportStatus = "planned" | "needs_acknowledgement" | "checking" | "failed" | "needs_unverified_acknowledgement" | "ready";

// detail and todo are sentences for a person: why a step failed or could not run, and what to do. output is the tool's own text.
export interface ExportStep { id: string; label: string; tool?: string; status: "running" | "passed" | "failed" | "not_verified"; detail?: string; todo?: string; output?: string; durationMs?: number }

export interface ExportView {
  id?: string;
  status: ExportStatus;
  included: { node_id: string; service_id: string }[];
  // incomplete: the component is in the repository, and reason lists what it still needs. With not_in_code it needs nothing,
  // and reason is a sentence about a value of the drawing that its code does not have.
  omitted: { node_id: string; service_id?: string; reason: string; dropped_edges?: string[]; incomplete?: boolean; not_in_code?: boolean }[];
  // The values the person fills in before the code can be used, each with the sentence that says what to put there.
  openValues: { name: string; what: string }[];
  steps: ExportStep[];
  unverified: string[];
  checks: string[];
  files: string[];
}

export async function startExport(sessionID: string, body: { canvas: CanvasDocument; name?: string; version_number?: number; acknowledgeOmitted?: boolean; planOnly?: boolean }, baseURL: string = ASSESSD_BASE_URL): Promise<ExportView> {
  const res = await request(`${baseURL}/sessions/${sessionID}/export/repo`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  if (!res.ok) throw await localError(res);
  return res.json();
}

export function getExport(sessionID: string, exportID: string, baseURL: string = ASSESSD_BASE_URL): Promise<ExportView> {
  return getJSON(`${baseURL}/sessions/${sessionID}/export/repo/${exportID}`);
}

export async function acknowledgeExport(sessionID: string, exportID: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/export/repo/${exportID}/acknowledge`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!res.ok) throw await localError(res);
}

export async function pushExport(sessionID: string, exportID: string, repo: string, branch: string, baseURL: string = ASSESSD_BASE_URL): Promise<void> {
  const res = await request(`${baseURL}/sessions/${sessionID}/export/repo/${exportID}/push`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ repo, branch }) });
  if (!res.ok) throw await localError(res);
}

export const exportDownloadURL = (sessionID: string, exportID: string, baseURL: string = ASSESSD_BASE_URL) => `${baseURL}/sessions/${sessionID}/export/repo/${exportID}/download.zip`;

// ---- PC-176: the report's local run section ------------------------------------------------
// Mirrors core.ReportLocalRun (contracts/report.schema.json 1.10.0). Shown verbatim: the section
// is a projection of stored records and the canvas computes nothing in it.

export interface ReportLocalRun {
  available: boolean;
  unavailable_reason?: string;
  disclaimer: string;
  tier: string;
  as_of: string;
  build?: { record_id: string; status: string; steps: { id: string; label: string; status: string; duration_ms?: number }[];
    failures: { node_id?: string; address?: string; code: string; explanation?: string; fix?: string; ai_explanation?: string; ai_label?: string; raw: string }[];
    boxes_ready: number; boxes_failed: number; notices: string[] };
  journeys: { record_id: string; journey_id: string; name?: string; mismatches: number;
    hops: { from: string; to: string; static_answer: string; live_status: string; live_reason: string; live_measured_ms?: number; verdict: string }[] }[];
  hypotheses: { id: string; node_id: string; pattern: string; title: string; citations: { path: string; start_line: number; end_line: number }[];
    status: string; check_kind: string; evidence?: string; evidence_record_id?: string; sent_run_id: string }[];
  faults: { record_id: string; node_id: string; injected: string; outcome: string; evidence: string; hypothesis_id?: string }[];
  load_tests: { record_id: string; node_id: string; shape: string; concurrency: number; seconds: number; status: string; requests: number; error_rate: number;
    median_ms: number; peak_users: number; peak_connections: number; claim_timing: boolean; no_claim_reasons: string[]; verdict?: string; evidence?: string }[];
  not_tested_locally: { what: string; reason: string }[];
  privacy: { code_analysis_enabled: boolean; provider?: string; destination?: string; sent_runs: { run_id: string; snippets: number; locations: string[]; refused?: string }[]; pointer: string };
  records: { id: string; kind: string }[];
}

// ---- Settings: the k6 image and the language-model endpoint --------------------------------
// Mirrors server/settings_k6.go and server/settings_llm.go. The server (and the worker behind it)
// decide what is allowed; the screen only shows the answers. No key is ever sent or held here.

export interface K6SettingsView { image: string; defaultImage: string; isDefault: boolean; notes: string[] }
export interface K6Check { ok: boolean; message: string; image?: string }

export interface LLMSettings { baseUrl?: string; model?: string; keyEnv?: string }
export interface LLMSettingsView { settings: LLMSettings; kind: "nvidia" | "local" | "custom"; destination: string; defaultBaseUrl: string; keyEnvPrefix: string; notes?: string[] }
export interface LLMCheck { ok: boolean; kind?: string; destination?: string; model?: string; message: string }

async function putSettings<T>(path: string, body: unknown, baseURL: string): Promise<T> {
  const res = await request(`${baseURL}${path}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  if (!res.ok) throw await localError(res);
  return res.json();
}

async function postCheck<T>(path: string, baseURL: string): Promise<T> {
  const res = await request(`${baseURL}${path}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!res.ok) throw await localError(res);
  return res.json();
}

export const getK6Settings = (baseURL: string = ASSESSD_BASE_URL): Promise<K6SettingsView> => getJSON(`${baseURL}/settings/k6`);
export const putK6Settings = (image: string, baseURL: string = ASSESSD_BASE_URL) => putSettings<K6SettingsView>("/settings/k6", { image }, baseURL);
export const checkK6Image = (baseURL: string = ASSESSD_BASE_URL) => postCheck<K6Check>("/settings/k6/check", baseURL);

export const getLLMSettings = (baseURL: string = ASSESSD_BASE_URL): Promise<LLMSettingsView> => getJSON(`${baseURL}/settings/llm`);
export const putLLMSettings = (s: LLMSettings, baseURL: string = ASSESSD_BASE_URL) => putSettings<LLMSettingsView>("/settings/llm", s, baseURL);
export const checkLLMEndpoint = (baseURL: string = ASSESSD_BASE_URL) => postCheck<LLMCheck>("/settings/llm/check", baseURL);

// Check a flow you pick yourself (no declared journey). The server finds which connections the design
// draws between a start and an end, and gives the same per-hop verdict a declared journey gets. The browser
// never searches or decides anything: it names two components and shows what comes back.
export interface FlowHop {
  from: string;
  to: string;
  // False when no port is checked on this hop; no_port_reason says why.
  needs_port: boolean;
  no_port_reason?: string;
  // Asks for the port in a sentence, when the default depends on something the design leaves open.
  port_question?: string;
  // A hop into a DNS record: a name is looked up there, no traffic is sent to it.
  name_lookup?: boolean;
  // A port to pre-fill. "stated": a declared journey (suggested_from) already uses it for this destination.
  // "assumed": the provider's documented default, whose source is in default_ports.
  suggested_port?: number;
  suggested_source?: "stated" | "assumed";
  suggested_from?: string;
  default_ports?: SuggestedPort[];
}

export interface FlowPath {
  nodes: string[];
  hops: FlowHop[];
}

export interface FlowPathsResponse {
  paths: FlowPath[];
  reason?: string;
  // Present when the design draws more paths than are listed, or may.
  paths_truncated?: PathsTruncated;
  provenance: Provenance;
}

export interface PathsTruncated {
  shown: number;
  limit: number;
}

// PortUsed says where a checked port came from: the caller (stated), or a documented default (assumed).
export interface PortUsed {
  number: number;
  protocol: string;
  source: "stated" | "assumed";
  evidence?: ConnectionEvidence[];
  provenance: Provenance;
}

export interface FlowCheckResponse {
  path: string[];
  protocol: string;
  ports: Record<string, number>;
  port_sources: Record<string, PortUsed>;
  // Every port nobody stated, in words.
  assumptions?: string[];
  flow: JourneyFlowResult;
  // stated, or assumed when any port is a documented default.
  ports_provenance: Provenance;
  provenance: Provenance;
}

export function findFlowPaths(
  sessionID: string,
  versionNumber: number,
  start: string,
  end: string,
  baseURL: string = ASSESSD_BASE_URL,
): Promise<FlowPathsResponse> {
  return postJSON(`${baseURL}/sessions/${encodeURIComponent(sessionID)}/flow/paths`, { version_number: versionNumber, start, end });
}

export function checkFlow(
  sessionID: string,
  versionNumber: number,
  path: string[],
  protocol: string,
  ports: Record<string, number>,
  baseURL: string = ASSESSD_BASE_URL,
): Promise<FlowCheckResponse> {
  return postJSON(`${baseURL}/sessions/${encodeURIComponent(sessionID)}/flow/check`, { version_number: versionNumber, path, protocol, ports });
}

// ---- Test design: POST /sessions/{id}/test --------------------------------------------------
// These mirror server/designtest.go and core/design_check.go. The server tests every connection, every path and every
// declared journey in one go, and stores the design as a version. The page shows the answers and works out none.
export type DesignStatus = "problems_found" | "could_not_check_everything" | "all_connections_work";
export type HopStatus = "works" | "makes_sense_network_not_checked" | "blocked" | "no_documented_way" | "not_supported" | "could_not_check";

export interface CheckedPort {
  number?: number;
  protocol?: string;
  source: "stated" | "assumed" | "unknown";
  evidence?: ConnectionEvidence[];
  // The settings that decide which default port an unknown one is.
  missing_settings?: MissingSetting[];
  // Ports to offer when nobody says which one it is, the most likely first.
  suggestions?: SuggestedPort[];
  provenance: Provenance;
}

// What is missing for an answer, and who can do something about it: port, purpose, setting, place and design can be put
// right in the design; for preflight nothing in the design would change the answer.
export type GapKind = "port" | "purpose" | "setting" | "place" | "design" | "preflight";

export interface ConnectionGap {
  kind: GapKind;
  // The parts it is about.
  about: string[];
  // The same text for every connection with the same gap.
  reason: string;
}

export interface CheckedConnection {
  edge_id: string;
  from: string;
  to: string;
  purpose?: ConnectionPurpose;
  status: HopStatus;
  reason: string;
  call?: DrawnCall;
  // Absent when the design does not have one of the two components.
  check?: ConnectionCheck;
  // at: the part where it is blocked, or could not be checked.
  network: { answer: NetworkAnswer; step?: string; at?: string; reason: string };
  // Absent when no port plays a part.
  port?: CheckedPort;
  // Only for a connection without an answer. An older server leaves it out.
  gap?: ConnectionGap;
  accepted?: AcceptedRisk;
  provenance: Provenance;
}

export interface CheckedPath {
  nodes: string[];
  // The answer of the first connection that stops the traffic; when none does, the weakest one.
  status: HopStatus;
  stopped_at?: string;
  reason?: string;
}

export interface UncheckedArrow {
  edge_id: string;
  from: string;
  to: string;
  type: EdgeType;
  reason: string;
}

// DesignAssessment says whether the design was also stored and assessed. When it was not, version_number is 0 and the
// connection answers are still there. An older server leaves it out, which means it was stored.
export interface DesignAssessment {
  status: "stored" | "too_small" | "workload_incomplete" | "must_fix_first";
  reason?: string;
  missing: string[];
  guidance: string[];
}

// JourneyNote is said of a described path, or its fallback, that ends at a DNS name. It reads as flowing, because a
// lookup sends nothing through the network. That is not checked traffic.
export interface JourneyNote {
  journey_id: string;
  fallback?: boolean;
  reason: string;
}

export interface DesignTestResponse {
  session_id: string;
  version_number: number;
  reused_version: boolean;
  assessment?: DesignAssessment;
  // What is wrong with the design, the worst first: the same list as while drawing. An older server leaves it out.
  problems?: DesignProblem[];
  // One change that puts all of it right, when every problem that must be fixed has a fix.
  fix_all?: DesignFix | null;
  status: DesignStatus;
  counts: Record<HopStatus, number>;
  connections: CheckedConnection[];
  paths: CheckedPath[];
  paths_truncated?: PathsTruncated & { reason: string };
  not_checked_as_traffic: UncheckedArrow[];
  unconnected: string[];
  journeys: JourneyFlowResult[];
  journey_fallbacks?: JourneyFlowResult[];
  journey_notes?: JourneyNote[];
  provenance: Provenance;
}

export function testDesign(sessionID: string, canvas: CanvasDocument, workload: Workload, baseURL: string = ASSESSD_BASE_URL): Promise<DesignTestResponse> {
  return postJSON(`${baseURL}/sessions/${encodeURIComponent(sessionID)}/test`, { canvas, workload });
}
