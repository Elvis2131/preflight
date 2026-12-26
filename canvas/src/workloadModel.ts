import type { NodeType } from "./goldenVocabulary";
import type { CanvasNodeData } from "./types";
import { isConfigurationNode, type ServiceNode } from "./serviceConfiguration";
import type { DeclaredJourney, NetworkRange, Requirement, RequirementPriority, Workload } from "./workloadTypes";
import { NUMERIC_REQUIREMENT_IDS, WORKLOAD_SCHEMA_VERSION } from "./workloadTypes";

// What the workload drawer holds while it is being edited, and the only way to and from a core.Workload. Every
// number is kept as the text the person typed: blank means "not stated" and is left out of the workload, never
// sent as 0. Nothing here decides what a value means; the server does.

export interface CapacityRow {
  key: string;
  valueText: string;
}

export interface RequirementRow {
  id: string;
  value: string;
  priority: RequirementPriority;
  rankText: string; // kept from a loaded workload; not on the screen, because no check reads it
  loaded?: Requirement; // as it was loaded, so a value that was not edited is sent back exactly
}

// One traffic path. pathText is a comma-separated list of steps: component ids, "internet", or components side by
// side ("a|b").
export interface JourneyRow {
  id: string; // made once by newPath and never shown
  name: string; // blank: withPathNames names it after its two ends
  pathText: string;
  protocol: string;
  port: string;
  criticality: string;
  peakRPSText: string;
  steadyRPSText: string;
  requestBytesText?: string;
  responseBytesText?: string;
  hopPorts?: Record<string, number | string>; // by the step it leads to; text while it is being typed
  loaded?: DeclaredJourney; // as it was loaded; carries the fields this row does not hold
  missingStep?: boolean; // set by onDrawing: a step is not on the drawing
}

export interface WorkloadFormValue {
  // Name to networkRanges are set in the project's details (ProjectDetails.tsx) and not in the drawer.
  name: string;
  description: string;
  owner: string;
  criticality: string;
  regionsText: string; // comma-separated
  networkRanges: NetworkRange[];
  dataClassification: string;
  complianceProfiles: string[];
  capacityRows: CapacityRow[]; // for every component of a type
  nodeCapacity: Record<string, string>; // for one component, by its id
  requirementRows: RequirementRow[];
  journeyRows: JourneyRow[];
  loaded?: Workload; // as it was loaded; carries the fields this form does not hold
}

export function emptyWorkloadFormValue(): WorkloadFormValue {
  return {
    name: "",
    description: "",
    owner: "",
    criticality: "",
    regionsText: "",
    networkRanges: [],
    dataClassification: "",
    complianceProfiles: [],
    capacityRows: [],
    nodeCapacity: {},
    requirementRows: [],
    journeyRows: [],
  };
}

// The two tabs of the form, and the fields another screen can open it at.
export type WorkloadTab = "targets" | "traffic";
export type WorkloadField = "name" | "region" | "limits" | "paths" | "capacity";
// The name and the region are the project's, the rest is in the drawer Traffic and limits.
export const placeOf = (field: WorkloadField) => field === "name" || field === "region" ? "Project details" : "Traffic and limits";
export const TAB_OF: Record<WorkloadField, WorkloadTab> = { name: "targets", region: "targets", limits: "targets", paths: "traffic", capacity: "traffic" };

// ---- Numbers ---------------------------------------------------------------------------------------------------

// numberIn reads a typed number. undefined: blank, or not a number (amountProblem says so beside the field).
function numberIn(text: string | undefined): number | undefined {
  if (text === undefined || text.trim() === "") return undefined;
  const n = Number(text);
  return Number.isFinite(n) ? n : undefined;
}

const textOf = (n: number | undefined) => (n === undefined ? "" : String(n));

// capacityProblem says why a typed capacity cannot be used, or null. Blank is fine: it means unknown.
export function capacityProblem(text: string): string | null {
  const n = numberIn(text);
  return text.trim() === "" || (n !== undefined && n > 0) ? null : "Enter a number greater than 0, or leave it blank if you do not know it.";
}

export function amountProblem(text: string): string | null {
  const n = numberIn(text);
  return text.trim() === "" || (n !== undefined && n >= 0) ? null : "Enter a number, 0 or more, or leave it blank if you do not know it.";
}

export function percentProblem(text: string): string | null {
  const n = numberIn(text);
  return text.trim() === "" || (n !== undefined && n >= 0 && n <= 100) ? null : "Enter a percentage from 0 to 100, for example 99.95.";
}

const isPort = (n: number) => Number.isInteger(n) && n >= 1 && n <= 65535;

export type DurationUnit = "seconds" | "minutes" | "hours";
export const DURATION_UNITS: DurationUnit[] = ["seconds", "minutes", "hours"];
const SECONDS_IN: Record<DurationUnit, number> = { seconds: 1, minutes: 60, hours: 3600 };

// durationParts shows stored seconds in the largest unit that divides them evenly.
export function durationParts(seconds: string): { text: string; unit: DurationUnit } {
  const n = numberIn(seconds);
  if (n === undefined || n === 0) return { text: seconds, unit: "seconds" };
  const unit = [...DURATION_UNITS].reverse().find((u) => n % SECONDS_IN[u] === 0) ?? "seconds";
  return { text: String(n / SECONDS_IN[unit]), unit };
}

// secondsIn is the reverse. Text that is not a number stays as typed, so the server can say what is wrong with it.
export function secondsIn(text: string, unit: DurationUnit): string {
  const n = numberIn(text);
  return n === undefined ? text.trim() : String(Number((n * SECONDS_IN[unit]).toFixed(6)));
}

// ---- Requirements ----------------------------------------------------------------------------------------------

export const RPO = "rpo_seconds";
export const RTO = "rto_seconds";
export const BUDGET = "monthly_cost_budget_usd";
export const AVAILABILITY = "availability.target";
const FIELDS = [RPO, BUDGET, RTO, AVAILABILITY];
export const TARGET_LABELS: Record<string, string> = {
  [RPO]: "Data you can afford to lose (RPO)",
  [BUDGET]: "Monthly budget",
  [RTO]: "Time to recover (RTO)",
  [AVAILABILITY]: "Availability",
};

// targetIndex is the row a target field edits: when a workload states one twice, the one the server goes by (the
// first hard one, otherwise the first; core.decidingRequirement). -1 when it is not stated.
export function targetIndex(rows: RequirementRow[], id: string): number {
  const hard = rows.findIndex((r) => r.id === id && r.priority === "hard");
  return hard >= 0 ? hard : rows.findIndex((r) => r.id === id);
}

export const target = (v: WorkloadFormValue, id: string): RequirementRow | undefined => v.requirementRows[targetIndex(v.requirementRows, id)];

// withTarget states a target, or takes it out when the value is blank.
export function withTarget(v: WorkloadFormValue, id: string, value: string, priority: RequirementPriority): WorkloadFormValue {
  const i = targetIndex(v.requirementRows, id);
  if (value.trim() === "") return i < 0 ? v : { ...v, requirementRows: v.requirementRows.filter((_, k) => k !== i) };
  if (i < 0) return { ...v, requirementRows: [...v.requirementRows, { id, value, priority, rankText: "" }] };
  return { ...v, requirementRows: v.requirementRows.map((r, k) => (k === i ? { ...r, value, priority } : r)) };
}

// otherRequirements lists the declared requirements that no field shows, with their place in the list.
export function otherRequirements(v: WorkloadFormValue): Array<{ row: RequirementRow; index: number }> {
  const shown = new Set(FIELDS.map((id) => targetIndex(v.requirementRows, id)));
  return v.requirementRows.map((row, index) => ({ row, index })).filter(({ row, index }) => row.id.trim() !== "" && !shown.has(index));
}

function valueText(value: unknown): string {
  return typeof value === "string" ? value : JSON.stringify(value) ?? "";
}

// requirementValue reads the field back. A target the server compares as a number is sent as one. Anything else,
// including text typed for such a target, is sent as typed, so the server can say what is wrong with it.
function requirementValue(row: RequirementRow): unknown {
  const id = row.id.trim();
  if (row.loaded && row.loaded.id === id && valueText(row.loaded.value) === row.value) return row.loaded.value;
  const num = Number(row.value);
  return NUMERIC_REQUIREMENT_IDS.includes(id) && row.value.trim() !== "" && Number.isFinite(num) ? num : row.value;
}

// ---- Compliance frameworks --------------------------------------------------------------------------------------

// The frameworks this product has checks for (core/compliance_catalog.go), and one it has none for yet.
export interface FrameworkOption {
  id: string;
  label: string;
  comingSoon?: string; // why it cannot be chosen
}
export const COMPLIANCE_FRAMEWORK_OPTIONS: FrameworkOption[] = [
  { id: "cis_aws", label: "CIS AWS Foundations Benchmark" },
  { id: "pci_dss_4", label: "PCI DSS v4.0.1" },
  { id: "soc2", label: "SOC 2" },
  { id: "hipaa", label: "HIPAA", comingSoon: "no checks for it yet" },
];

// ---- Lists written as text -------------------------------------------------------------------------------------

export function listIn(text: string): string[] {
  return text.split(",").map((s) => s.trim()).filter((s) => s.length > 0);
}

// ---- The services on the drawing --------------------------------------------------------------------------------

// DrawnService is one component of the drawing, as this form speaks of it.
export interface DrawnService {
  id: string;
  name: string;
  nodeType: NodeType;
  serviceID?: string;
  isStep: boolean; // traffic goes to or through it, so a path can name it
}

type DrawnNode = { id: string; data: Pick<CanvasNodeData, "label" | "nodeType" | "serviceID"> };

// drawnServices names every component. Two with one name are told apart by a number.
export function drawnServices(nodes: DrawnNode[]): DrawnService[] {
  const label = (n: DrawnNode) => n.data.label?.trim() || "Unnamed service";
  const total = new Map<string, number>();
  for (const n of nodes) total.set(label(n), (total.get(label(n)) ?? 0) + 1);
  const seen = new Map<string, number>();
  return nodes.map((n) => {
    const nth = (seen.get(label(n)) ?? 0) + 1;
    seen.set(label(n), nth);
    return {
      id: n.id, nodeType: n.data.nodeType, serviceID: n.data.serviceID,
      name: total.get(label(n))! > 1 ? `${label(n)} (${nth})` : label(n),
      isStep: !isConfigurationNode(n as ServiceNode) && n.data.serviceID !== "aws_default_network_acl",
    };
  });
}

// ---- Traffic paths ---------------------------------------------------------------------------------------------

export const INTERNET = "internet";

export type StepNames = (id: string) => string | undefined;

export const namesOf = (services: DrawnService[]): StepNames => {
  const names = new Map(services.map((s) => [s.id, s.name]));
  return (id) => (id === INTERNET ? "Internet" : names.get(id));
};

const partsOf = (step: string) => step.split("|").map((s) => s.trim()).filter((s) => s !== "");

export const stepName = (step: string, names: StepNames): string => partsOf(step).map((id) => names(id) ?? "Missing service").join(" / ");

export const stepsOf = (row: JourneyRow): string[] => listIn(row.pathText);

export const pathTitle = (row: JourneyRow, names: StepNames): string => stepsOf(row).map((s) => stepName(s, names)).join(" → ");

export const hasMissingStep = (row: JourneyRow, names: StepNames): boolean => stepsOf(row).some((s) => partsOf(s).some((id) => names(id) === undefined));

let pathsMade = 0;

// newPath starts an empty path. Its id is made here, once: results and saved decisions refer to it.
export function newPath(v: WorkloadFormValue): JourneyRow {
  const used = new Set([...v.journeyRows, ...(v.loaded?.journeys ?? [])].map((j) => j.id));
  let id = `path-${++pathsMade}`;
  while (used.has(id)) id = `path-${++pathsMade}`;
  return { id, name: "", pathText: "", protocol: "tcp", port: "", criticality: "", peakRPSText: "", steadyRPSText: "" };
}

export function withPath(v: WorkloadFormValue, index: number, patch: Partial<JourneyRow>): WorkloadFormValue {
  return { ...v, journeyRows: v.journeyRows.map((r, i) => (i === index ? { ...r, ...patch } : r)) };
}

const setSteps = (v: WorkloadFormValue, index: number, steps: string[]) => withPath(v, index, { pathText: steps.join(", ") });

// addStep puts a component at the end of a path. The same one twice in a row is a double click, not a step.
export function addStep(v: WorkloadFormValue, index: number, step: string): WorkloadFormValue {
  const row = v.journeyRows[index];
  if (!row) return v;
  const steps = stepsOf(row);
  return steps[steps.length - 1] === step ? v : setSteps(v, index, [...steps, step]);
}

export const removeStep = (v: WorkloadFormValue, index: number, at: number): WorkloadFormValue =>
  setSteps(v, index, stepsOf(v.journeyRows[index]).filter((_, i) => i !== at));

// withStatedPort takes the port a person gives for one arrow: it goes to the path along that arrow they had begun, or
// makes one. The result is applied to the form as it is then.
export function withStatedPort(v: WorkloadFormValue, { from, to }: { from: string; to: string }, port: number): (v: WorkloadFormValue) => WorkloadFormValue {
  const made: JourneyRow = { ...newPath(v), pathText: `${from}, ${to}`, port: String(port) };
  return (now) => {
    const begun = now.journeyRows.findIndex((r) => r.port.trim() === "" && r.pathText === made.pathText);
    return begun < 0 ? { ...now, journeyRows: [...now.journeyRows, made] } : withPath(now, begun, { port: made.port });
  };
}

const hopPortText = (row: JourneyRow, step: string) => String(row.hopPorts?.[step] ?? "").trim();

// pathGaps says what a path still needs before it can be used, in words that follow "needs". buildWorkload sends a
// path only when the list is empty, so what the card says and what is sent cannot differ.
export function pathGaps(row: JourneyRow, names: StepNames = (id) => id): string[] {
  const steps = stepsOf(row);
  const gaps: string[] = [];
  if (steps.length === 0) gaps.push("a start");
  if (steps.length < 2) gaps.push("an end");
  if (row.missingStep || hasMissingStep(row, names)) gaps.push("another service in place of the missing one");
  const port = row.port.trim();
  // A port that was loaded and not touched is the server's to judge.
  if (port === "") gaps.push("a port");
  else if (!isPort(Number(port)) && !(row.loaded && String(row.loaded.port) === port)) gaps.push("a port from 1 to 65535");
  if (row.protocol.trim() === "") gaps.push("a protocol");
  for (const step of new Set(steps.slice(1))) {
    const own = hopPortText(row, step);
    if (own === "") continue;
    if (!isPort(Number(own))) gaps.push(`a port from 1 to 65535 for ${stepName(step, names)}`);
    else if (steps.filter((s) => s === step).length > 1) gaps.push(`one port for ${stepName(step, names)}, which is on the path twice: clear its own port`);
  }
  return gaps;
}

// onDrawing ties the paths to the drawing, for the server and the other screens: a path the person has not named is
// named after its two ends, and one with a step that is not drawn is marked. The form itself keeps the name blank, so
// that it follows the drawing.
export function onDrawing(v: WorkloadFormValue, names: StepNames): WorkloadFormValue {
  const taken = new Set(v.journeyRows.map((r) => r.name.trim()));
  const journeyRows = v.journeyRows.map((r) => {
    const name = r.name.trim() || pathName(r, names, taken);
    taken.add(name);
    return { ...r, name, missingStep: hasMissingStep(r, names) };
  });
  return { ...v, journeyRows };
}

export function pathName(row: JourneyRow, names: StepNames, taken: ReadonlySet<string> = new Set()): string {
  const steps = stepsOf(row).map((s) => stepName(s, names));
  if (steps.length < 2) return "New path";
  const ends = `${steps[0]} to ${steps[steps.length - 1]}`;
  if (!taken.has(ends)) return ends;
  const full = steps.length > 2 ? `${ends} through ${steps.slice(1, -1).join(", ")}` : ends;
  let name = full;
  for (let n = 2; taken.has(name); n++) name = `${full} (${n})`;
  return name;
}

// ---- Capacity --------------------------------------------------------------------------------------------------

const TYPE_WORDS: Record<NodeType, string> = {
  compute: "server or function",
  container_workload: "container service",
  managed_database: "database",
  cache: "cache",
  load_balancer: "load balancer",
  "queue/stream": "queue or stream",
  object_store: "object store",
  dns: "DNS service",
  network_boundary: "network part",
  identity: "identity service",
  external_dependency: "external service",
};
export const APP_TIER_KEY = "app_node_rps";
export const typeKey = (t: NodeType) => `${t}_rps`;

// typeCapacityLabel names a value set for a whole type, or gives undefined for a key no check knows.
export function typeCapacityLabel(key: string): string | undefined {
  if (key === APP_TIER_KEY) return "For every server, function and container service";
  const type = (Object.keys(TYPE_WORDS) as NodeType[]).find((t) => typeKey(t) === key);
  return type && `For every ${TYPE_WORDS[type]}`;
}

// typeCapacity is the value a component gets from its type when it has none of its own, in the server's order
// (core.resolveNodeCapacity): shown beside the empty field, never sent.
export function typeCapacity(v: WorkloadFormValue, nodeType: NodeType): CapacityRow | undefined {
  const keys = [typeKey(nodeType), ...(nodeType === "compute" || nodeType === "container_workload" ? [APP_TIER_KEY] : [])];
  return keys.map((k) => v.capacityRows.find((r) => r.key === k && r.valueText.trim() !== "")).find((r) => r !== undefined);
}

export function withServiceCapacity(v: WorkloadFormValue, id: string, text: string): WorkloadFormValue {
  const { [id]: _old, ...rest } = v.nodeCapacity;
  return { ...v, nodeCapacity: text === "" ? rest : { ...rest, [id]: text } };
}

// A deleted service takes its own capacity with it: the server refuses a value for a component that is not there.
export function forgetServices(v: WorkloadFormValue, ids: ReadonlySet<string>): WorkloadFormValue {
  const kept = Object.entries(v.nodeCapacity).filter(([id]) => !ids.has(id));
  return kept.length === Object.keys(v.nodeCapacity).length ? v : { ...v, nodeCapacity: Object.fromEntries(kept) };
}

// Traffic is looked up at these, not sent through them.
const NAME_ONLY = ["aws_route53_record", "aws_route53_zone"];

// carriesTraffic says whether to ask for one component's capacity: it is a service, or a step of a path, or has a
// value already. A network part or a DNS service is asked about only when a path goes through it.
export function carriesTraffic(s: DrawnService, v: WorkloadFormValue): boolean {
  if (v.nodeCapacity[s.id] !== undefined) return true;
  if (!s.isStep || NAME_ONLY.includes(s.serviceID ?? "")) return false;
  if (s.nodeType !== "network_boundary" && s.nodeType !== "dns") return true;
  return v.journeyRows.some((r) => stepsOf(r).some((step) => partsOf(step).includes(s.id)));
}

// ---- What a loaded workload holds that no field shows -------------------------------------------------------------

const SHOWN_FIELDS = new Set(["schema_version", "name", "description", "owner", "criticality", "data_classification", "regions", "network_ranges", "compliance_profiles", "requirements",
  "capacity", "node_capacity_rps", "journeys"]);
const FIELD_WORDS: Record<string, string> = { service_time_ms: "Service time, in milliseconds", service_time_scv: "How much the service time varies" };

// unshownFields lists them in words, read only, so that nothing in the workload is hidden.
export function unshownFields(w: Workload | undefined): Array<{ label: string; value: string }> {
  return Object.entries(w ?? {}).filter(([k, v]) => !SHOWN_FIELDS.has(k) && v !== undefined).flatMap(([k, v]) => {
    if (!FIELD_WORDS[k] || typeof v !== "object" || v === null) return [{ label: k, value: valueText(v) }];
    return Object.entries(v).map(([key, n]) => {
      const who = typeCapacityLabel(key);
      return { label: `${FIELD_WORDS[k]}, ${who ? who[0].toLowerCase() + who.slice(1) : key}`, value: valueText(n) };
    });
  });
}

// ---- To and from a workload ------------------------------------------------------------------------------------

// workloadToFormValue is buildWorkload's inverse. What a workload does not state stays blank; what the form does
// not hold travels in `loaded`, so nothing declared is lost.
export function workloadToFormValue(w: Workload): WorkloadFormValue {
  return {
    name: w.name,
    description: w.description ?? "",
    owner: w.owner ?? "",
    criticality: w.criticality ?? "",
    regionsText: (w.regions ?? []).join(", "),
    networkRanges: w.network_ranges ?? [],
    dataClassification: w.data_classification ?? "",
    complianceProfiles: w.compliance_profiles ?? [],
    capacityRows: Object.entries(w.capacity ?? {}).map(([key, v]) => ({ key, valueText: String(v) })),
    nodeCapacity: Object.fromEntries(Object.entries(w.node_capacity_rps ?? {}).map(([id, v]) => [id, String(v)])),
    requirementRows: (w.requirements ?? []).map((r) => ({
      id: r.id,
      value: valueText(r.value),
      priority: r.priority,
      rankText: textOf(r.rank),
      loaded: r,
    })),
    journeyRows: (w.journeys ?? []).map((j) => ({
      id: j.id,
      name: j.name,
      pathText: j.path.join(", "),
      protocol: j.protocol,
      port: String(j.port),
      criticality: j.criticality ?? "",
      peakRPSText: textOf(j.peak_rps),
      steadyRPSText: textOf(j.steady_rps),
      requestBytesText: textOf(j.avg_request_bytes),
      responseBytesText: textOf(j.avg_response_bytes),
      ...(j.hop_ports ? { hopPorts: { ...j.hop_ports } } : {}),
      loaded: j,
    })),
    loaded: w,
  };
}

function numbersIn(entries: Array<[string, string]>): Record<string, number> {
  const out: Record<string, number> = {};
  for (const [key, text] of entries) {
    const n = numberIn(text);
    if (key.trim() !== "" && n !== undefined) out[key.trim()] = n;
  }
  return out;
}

function buildPath(r: JourneyRow): DeclaredJourney {
  const path = stepsOf(r);
  const { hop_ports: _ports, peak_rps: _peak, steady_rps: _steady, criticality: _criticality, avg_request_bytes, avg_response_bytes, ...unshown } = r.loaded ?? {};
  const j: DeclaredJourney = { ...unshown, id: r.id.trim(), name: r.name.trim() || pathName(r, (id) => id), path, protocol: r.protocol.trim(), port: Number(r.port) };
  if (r.criticality.trim()) j.criticality = r.criticality.trim();
  const hopPorts = Object.fromEntries(Object.keys(r.hopPorts ?? {}).filter((step) => path.slice(1).includes(step) && hopPortText(r, step) !== "")
    .map((step) => [step, Number(hopPortText(r, step))]));
  if (Object.keys(hopPorts).length) j.hop_ports = hopPorts;
  const amounts = {
    peak_rps: numberIn(r.peakRPSText),
    steady_rps: numberIn(r.steadyRPSText),
    avg_request_bytes: r.requestBytesText === undefined ? avg_request_bytes : numberIn(r.requestBytesText),
    avg_response_bytes: r.responseBytesText === undefined ? avg_response_bytes : numberIn(r.responseBytesText),
  };
  for (const [field, n] of Object.entries(amounts)) if (n !== undefined) j[field as keyof typeof amounts] = n;
  return j;
}

// buildWorkload is the only way from the form to a core.Workload. A blank number is left out, never 0. A path that
// is not finished is left out too, and its card says so (pathGaps). A hard requirement never carries a rank.
export function buildWorkload(v: WorkloadFormValue): Workload {
  const requirements: Requirement[] = v.requirementRows
    .filter((r) => r.id.trim() !== "")
    .map((r) => {
      const req: Requirement = { id: r.id.trim(), value: requirementValue(r), priority: r.priority };
      const rank = numberIn(r.rankText);
      if (r.priority === "preference" && rank !== undefined) req.rank = rank;
      return req;
    });
  const journeys = v.journeyRows.filter((r) => r.id.trim() !== "" && pathGaps(r).length === 0).map(buildPath);
  const capacity = numbersIn(v.capacityRows.map((r) => [r.key, r.valueText]));
  const nodeCapacity = numbersIn(Object.entries(v.nodeCapacity));

  // What is empty now is left out, unless the loaded workload declared it empty.
  const declared = <T extends object>(value: T, key: keyof Workload): T | undefined =>
    Object.keys(value).length > 0 || (v.loaded?.[key] != null && Object.keys(v.loaded[key] as object).length === 0) ? value : undefined;
  // Two lists are stated as empty when a person filled in the form themselves.
  const list = <T,>(value: T[], key: keyof Workload): T[] | undefined => (value.length > 0 || !v.loaded || v.loaded[key] != null ? value : undefined);
  return {
    schema_version: WORKLOAD_SCHEMA_VERSION,
    ...v.loaded,
    name: v.name.trim(),
    description: v.description.trim() || undefined,
    owner: v.owner.trim() || undefined,
    criticality: v.criticality.trim() || undefined,
    data_classification: v.dataClassification.trim() || undefined,
    regions: listIn(v.regionsText),
    network_ranges: v.networkRanges.length > 0 ? v.networkRanges : undefined,
    compliance_profiles: list(v.complianceProfiles, "compliance_profiles"),
    requirements: list(requirements, "requirements"),
    capacity: declared(capacity, "capacity"),
    node_capacity_rps: declared(nodeCapacity, "node_capacity_rps"),
    journeys: declared(journeys, "journeys"),
  };
}

// ---- A refusal in the form's words -------------------------------------------------------------------------------

const REFUSED = /^(server: )?(load workload: )?inline workload does not satisfy the frozen workload schema: /;
const AMOUNT_WORDS: Record<string, string> = {
  peak_rps: "requests per second at peak",
  steady_rps: "requests per second on average",
  avg_request_bytes: "request size",
  avg_response_bytes: "response size",
};

// refusedField is where the form can be put right after such a refusal.
export function refusedField(message: string): WorkloadField {
  const about = message.replace(REFUSED, "");
  if (/^(node_)?capacity/.test(about)) return "capacity";
  if (about.startsWith("journey ")) return "paths";
  if (about.startsWith("requirement ")) return "limits";
  return about.includes("'Workload.Name'") ? "name" : about.includes("'Workload.Regions'") ? "region" : "limits";
}

// inFormWords says which field of this form the server refused, by its label. The reason stays the server's, and so
// does any message that is not about the workload.
export function inFormWords(message: string, v: WorkloadFormValue, names: StepNames): string {
  if (!REFUSED.test(message)) return message;
  const needs = [["Workload.Name", "a name"], ["Workload.Regions", "a region"]].filter(([key]) => message.includes(`'${key}'`)).map(([, word]) => word);
  if (needs.length > 0) return `The project needs ${needs.join(" and ")}.`;
  return message.replace(REFUSED, "")
    .replace(/^node_capacity_rps "(.+?)"/, (_, id: string) => `How much ${names(id) ?? id} can handle`)
    .replace(/^capacity "(.+?)"/, (_, key: string) => `What you entered ${(typeCapacityLabel(key) ?? `for ${key}`).replace(/^For/, "for")}`)
    .replace(/^requirement "(.+?)"/, (_, id: string) => TARGET_LABELS[id] ?? id)
    .replace(/^journey "(.+?)": (\w+)/, (_, id: string, field: string) => {
      const row = v.journeyRows.find((r) => r.id === id);
      return `Traffic path ${row ? row.name.trim() || pathName(row, names) : id}: ${AMOUNT_WORDS[field] ?? field}`;
    });
}
