import { useEffect, useState } from "react";
import type { Node } from "@xyflow/react";
import type { CanvasNodeData, CanvasSecurityGroupRule, CanvasRoute, CanvasNACLRule } from "./types";
import { SIZING_FIELDS, type SizingFieldDef } from "./sizingFields";
import { resolveRegion, rowInRegion, REGION_PRICED_TYPES } from "./region";
import { labelForService } from "./awsIcons";
import { listPricingSnapshots, getPricingSnapshot, type PricingSnapshot } from "./api";
import { ServiceMark } from "./ServiceMark";
import { AppLinkPanel } from "./AppLinkPanel";
import { WiringPanel } from "./WiringPanel";
import { isLinkable } from "./appLink";
import { ServiceSettings } from "./ServiceSettings";
import { AddressSettings } from "./AddressSettings";
import { PartProblems } from "./PartProblems";
import { RuleHintNote } from "./RuleHintNote";
import type { StatedSettings } from "./statedSettings";
import { useServiceCatalog } from "./useServiceCatalog";
import { EndpointsOfBox, VPCEndpointSettings, type EndpointActions } from "./VPCEndpointSettings";
import { AvailabilityNote } from "./ServiceAvailabilityNote";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";
import { attachedResources, outsideIn, settableSpecs, type ConfigurationSpec, type ServiceNode, type ServiceEdge } from "./serviceConfiguration";
import { LOCAL_COVERAGE_COPY, LocalCoverageBadge, localCoverageOf } from "./LocalCoverageBadge";

// SERVICE_FOR_INSTANCE_TYPE_KIND maps a SizingFieldDef's own instanceTypeKind to the
// real AWS Price List `service` name PC-117's own cost engine matches against
// (core/cost.go: AmazonRDS, AmazonElastiCache; AmazonEC2 is not priced by that engine
// yet — PC-117's own costOneNode only switches on managed_database/cache/
// load_balancer — but the instance-type field is still real IR/contract vocabulary
// (PC-115), and filtering it by whatever a snapshot actually has is honest even
// before EC2 pricing exists: an empty filtered list for AmazonEC2 today is a real,
// correct "this snapshot prices no EC2 instance types," not a bug in this picker).
const SERVICE_FOR_INSTANCE_TYPE_KIND: Record<NonNullable<SizingFieldDef["instanceTypeKind"]>, string> = {
  compute: "AmazonEC2",
  managed_database: "AmazonRDS",
  cache: "AmazonElastiCache",
};

// usePricingSnapshot fetches the active pricing snapshot once (PC-116's own
// GET /pricing/snapshots + GET /pricing/snapshots/{id}) — null while loading or when
// none exists/is active, never thrown to the caller: "no snapshot" is this ticket's
// own explicitly-permitted fallback case ("If no snapshot exists yet, allow free
// text and flag it as unpriced"), not an error state.
function usePricingSnapshot(): { snapshot: PricingSnapshot | null; loading: boolean } {
  const [snapshot, setSnapshot] = useState<PricingSnapshot | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const list = await listPricingSnapshots();
        const active = list.find((s) => s.active);
        if (!active) {
          if (!cancelled) setLoading(false);
          return;
        }
        const full = await getPricingSnapshot(active.id);
        if (!cancelled) setSnapshot(full);
      } catch {
        // Network/backend unavailable, or no pricing endpoint at all — fall back to
        // free text silently; this picker is a convenience, not a hard dependency.
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  return { snapshot, loading };
}

// instanceTypesFor lists the types the active snapshot can price — FILTERED BY THE RESOLVED
// REGION (PC-110). With no resolved region it returns nothing: the architect must choose
// one first, and the first of several declared regions is never assumed.
function instanceTypesFor(snapshot: PricingSnapshot | null, kind: SizingFieldDef["instanceTypeKind"], region: string | null): string[] {
  if (!snapshot || !kind || region === null) return [];
  const service = SERVICE_FOR_INSTANCE_TYPE_KIND[kind];
  const types = new Set<string>();
  for (const e of snapshot.entries) {
    if (e.service !== service || !rowInRegion(e.region, region)) continue;
    const t = e.sku_attributes["instanceType"];
    if (t) types.add(t);
  }
  return Array.from(types).sort();
}

const labelStyle: React.CSSProperties = { display: "block", fontSize: 11, fontWeight: 600, marginTop: 10, marginBottom: 2 };
const inputStyle: React.CSSProperties = { width: "100%", fontSize: 12, padding: "4px 6px", boxSizing: "border-box" };

const rowStyle: React.CSSProperties = { display: "flex", gap: 8, alignItems: "center", marginBottom: 8 };
// A port has up to five digits, and a slip in one that is cut off is not seen.
const portStyle: React.CSSProperties = { ...inputStyle, flex: "1 1 0", minWidth: 0 };

// Rules are stated input on a real security-group resource, whether edited from
// its canvas node or inline in an attached service's settings. The server evaluates
// them; this editor never computes a security verdict.
function SecurityGroupRulesEditor({
  rules,
  onChange,
  groups = [],
}: {
  rules: CanvasSecurityGroupRule[];
  onChange: (rules: CanvasSecurityGroupRule[]) => void;
  groups?: Array<{ id: string; label: string }>;
}) {
  const updateRule = (i: number, patch: Partial<CanvasSecurityGroupRule>) => {
    const next = rules.slice();
    next[i] = { ...next[i], ...patch };
    onChange(next);
  };
  const removeRule = (i: number) => onChange(rules.filter((_, idx) => idx !== i));
  const addRule = () => onChange([...rules, { direction: "ingress", protocol: "tcp" }]);

  return (
    <div style={{ marginTop: 10, paddingTop: 8, borderTop: "1px solid var(--line)" }} data-testid="security-group-rules-editor">
      <strong style={labelStyle}>Security group rules</strong>
      <p style={{ fontSize: 11, color: "var(--subtle)", margin: "0 0 4px" }}>
        Which traffic can enter or leave the services in this group. Without rules, Preflight can&apos;t check what it lets through.
      </p>
      {rules.map((r, i) => (
        <div key={i} style={{ marginBottom: 6, paddingBottom: 6, borderBottom: "1px dashed var(--line-strong)" }}>
          <div style={rowStyle}>
            <select style={inputStyle} aria-label="Traffic direction" value={r.direction} onChange={(e) => updateRule(i, { direction: e.target.value as CanvasSecurityGroupRule["direction"] })}>
              <option value="ingress">Inbound traffic</option>
              <option value="egress">Outbound traffic</option>
            </select>
            <button className="icon-action quiet-action" aria-label={`Remove rule ${i + 1}`} onClick={() => removeRule(i)}>×</button>
          </div>
          <div style={rowStyle}>
            <input
              style={{ ...inputStyle, flex: "0 0 60px" }}
              placeholder="tcp"
              aria-label="Protocol"
              value={r.protocol}
              onChange={(e) => updateRule(i, { protocol: e.target.value })}
            />
            <input
              style={portStyle}
              type="number"
              placeholder="from"
              aria-label="From port"
              value={r.from_port ?? ""}
              onChange={(e) => updateRule(i, { from_port: e.target.value === "" ? undefined : Number(e.target.value) })}
            />
            <input
              style={portStyle}
              type="number"
              placeholder="to"
              aria-label="To port"
              value={r.to_port ?? ""}
              onChange={(e) => updateRule(i, { to_port: e.target.value === "" ? undefined : Number(e.target.value) })}
            />
          </div>
          <input
            style={{ ...inputStyle, marginTop: 4 }}
            aria-label="Allowed IP ranges"
            placeholder="IP ranges, e.g. 10.0.0.0/16"
            value={(r.cidr_blocks ?? []).join(", ")}
            onChange={(e) => {
              const cidrs = e.target.value.split(",").map((c) => c.trim()).filter((c) => c !== "");
              updateRule(i, { cidr_blocks: cidrs.length > 0 ? cidrs : undefined, source_security_group: cidrs.length > 0 ? undefined : r.source_security_group });
            }}
          />
          <select
            style={{ ...inputStyle, marginTop: 4 }}
            aria-label="Source security group"
            value={r.source_security_group ?? ""}
            onChange={(e) => updateRule(i, { source_security_group: e.target.value || undefined, cidr_blocks: e.target.value ? undefined : r.cidr_blocks })}
          >
            <option value="">Or choose a source security group…</option>
            {groups.map((group) => <option key={group.id} value={group.id}>{group.label}</option>)}
            {r.source_security_group && !groups.some((group) => group.id === r.source_security_group) && <option value={r.source_security_group}>{r.source_security_group} (not in this design)</option>}
          </select>
        </div>
      ))}
      <button onClick={addRule}>Add a rule</button>
    </div>
  );
}

// RoutesEditor (PC-138) authors the routes on a route-table node: destination CIDR to a
// target that is an internet gateway or NAT gateway node. Every field is stated input
// written verbatim into CanvasNodeData.routes — no routing logic here (route selection,
// longest-prefix match, public/private are all the server's). Targets offered are only
// the kinds the engine models; the server rejects anything else regardless.
function RoutesEditor({
  routes,
  targets,
  onChange,
}: {
  routes: CanvasRoute[];
  targets: Array<{ id: string; label: string }>;
  onChange: (routes: CanvasRoute[]) => void;
}) {
  const update = (i: number, patch: Partial<CanvasRoute>) => {
    const next = routes.slice();
    next[i] = { ...next[i], ...patch };
    onChange(next);
  };
  return (
    <div style={{ marginTop: 10, paddingTop: 8, borderTop: "1px solid var(--line)" }} data-testid="routes-editor">
      <strong style={labelStyle}>Routes</strong>
      <p style={{ fontSize: 11, color: "var(--subtle)", margin: "0 0 4px" }}>
        Where traffic that leaves the attached subnets goes: a range of addresses, and the internet or NAT gateway it is sent to.
      </p>
      {targets.length === 0 && (
        <p style={{ fontSize: 11, color: "var(--warning-ink)", margin: "0 0 4px" }}>
          This design has no internet gateway or NAT gateway to send traffic to. Add one to the VPC first.
        </p>
      )}
      {routes.map((r, i) => (
        <div key={i} style={rowStyle}>
          <input
            style={{ ...inputStyle, width: 110 }}
            placeholder="0.0.0.0/0"
            aria-label={`Destination range of route ${i + 1}`}
            value={r.destination_cidr}
            onChange={(e) => update(i, { destination_cidr: e.target.value })}
          />
          <select style={inputStyle} aria-label={`Gateway of route ${i + 1}`} value={r.target} onChange={(e) => update(i, { target: e.target.value })}>
            <option value="">Choose a gateway…</option>
            {targets.map((t) => (
              <option key={t.id} value={t.id}>
                {t.label}
              </option>
            ))}
          </select>
          <button className="icon-action quiet-action" aria-label={`Remove route ${i + 1}`} onClick={() => onChange(routes.filter((_, j) => j !== i))}>×</button>
        </div>
      ))}
      <button onClick={() => onChange([...routes, { destination_cidr: "", target: targets[0]?.id ?? "" }])}>Add a route</button>
    </div>
  );
}

// NACLRulesEditor (PC-139) authors the ordered rules on a network-ACL node. Rules are
// evaluated lowest number first by the server (AWS: "Rules are evaluated starting with
// the lowest numbered rule. As soon as a rule matches traffic, it's applied"); nothing
// is evaluated here. No rule at all means not authored — never an implied allow or deny.
// DefaultNACLNotice (PC-153) says what "default network ACL" means. Display-side explanation only:
// which subnets use it, and what the engine does, are decided server-side. Wording follows the VPC
// User Guide, "Default network ACL for a VPC".
function DefaultNACLNotice({ authored }: { authored: boolean }) {
  return (
    <div data-testid="default-nacl-notice" style={{ fontSize: 11, color: "var(--ink-secondary)", background: "var(--surface-soft)", borderRadius: 6, padding: 8, margin: "0 0 8px" }}>
      <strong>Default network ACL.</strong> A VPC comes with one. Every subnet in this VPC that you have <em>not</em> associated
      with another network ACL uses it. Choose its VPC in the settings above. A VPC has one default.
      {authored ? (
        <> The rules below <strong>replace</strong> AWS&apos;s default rules for those subnets.</>
      ) : (
        <> It has no rules here, so Preflight takes AWS&apos;s default: rule 100 allows all traffic in and out. Every answer that rests on this says so.</>
      )}
    </div>
  );
}

// The authorable NACL rule numbers (EC2 CreateNetworkAclEntry: 1-32766; 32767-65535 is
// reserved, and the catch-all deny lives there, engine-owned). Display-side guidance only —
// the server's NETCTL-NACL-RANGE check decides.
const NACL_RULE_NUMBER_MIN = 1;
const NACL_RULE_NUMBER_MAX = 32766;
const numberInRange = (n: number) => Number.isInteger(n) && n >= NACL_RULE_NUMBER_MIN && n <= NACL_RULE_NUMBER_MAX;

function NACLRulesEditor({ id, rules, onChange }: { id: string; rules: CanvasNACLRule[]; onChange: (rules: CanvasNACLRule[]) => void }) {
  const update = (i: number, patch: Partial<CanvasNACLRule>) => {
    const next = rules.slice();
    next[i] = { ...next[i], ...patch };
    onChange(next);
  };
  const nextNumber = rules.reduce((m, r) => Math.max(m, r.number), 0) + 10;
  return (
    <div style={{ marginTop: 10, paddingTop: 8, borderTop: "1px solid var(--line)" }} data-testid="nacl-editor">
      <strong style={labelStyle}>Network ACL rules</strong>
      <p style={{ fontSize: 11, color: "var(--subtle)", margin: "0 0 4px" }}>
        Which traffic can cross the edge of the subnet. The lowest number that matches decides. Replies need a rule of their own.
        Without rules, Preflight can&apos;t check it.
      </p>
      {rules.map((r, i) => (
        <div key={i} style={{ marginBottom: 6, paddingBottom: 6, borderBottom: "1px dashed var(--line-strong)" }}>
          <div className="acl-rule-line">
            <input
              aria-invalid={!numberInRange(r.number)}
              type="number"
              min={NACL_RULE_NUMBER_MIN}
              max={NACL_RULE_NUMBER_MAX}
              placeholder="100"
              aria-label={`Number of rule ${i + 1}`}
              title={`Rule numbers ${NACL_RULE_NUMBER_MIN}-${NACL_RULE_NUMBER_MAX}`}
              value={r.number}
              onChange={(e) => update(i, { number: Number(e.target.value) })}
            />
            <select aria-label={`Direction of rule ${i + 1}`} value={r.direction} onChange={(e) => update(i, { direction: e.target.value as CanvasNACLRule["direction"] })}>
              <option value="ingress">Inbound</option>
              <option value="egress">Outbound</option>
            </select>
            <select aria-label={`What rule ${i + 1} does`} value={r.action} onChange={(e) => update(i, { action: e.target.value as CanvasNACLRule["action"] })}>
              <option value="allow">Allow</option>
              <option value="deny">Deny</option>
            </select>
            <button className="icon-action quiet-action" aria-label={`Remove rule ${i + 1}`} onClick={() => onChange(rules.filter((_, j) => j !== i))}>×</button>
          </div>
          <div style={rowStyle}>
            <input style={{ ...inputStyle, flex: "0 0 60px" }} placeholder="tcp" aria-label={`Protocol of rule ${i + 1}`} value={r.protocol} onChange={(e) => update(i, { protocol: e.target.value })} />
            <input
              style={portStyle}
              type="number"
              placeholder="from"
              aria-label={`From port of rule ${i + 1}`}
              value={r.from_port ?? ""}
              onChange={(e) => update(i, { from_port: e.target.value === "" ? undefined : Number(e.target.value) })}
            />
            <input
              style={portStyle}
              type="number"
              placeholder="to"
              aria-label={`To port of rule ${i + 1}`}
              value={r.to_port ?? ""}
              onChange={(e) => update(i, { to_port: e.target.value === "" ? undefined : Number(e.target.value) })}
            />
          </div>
          <RuleHintNote id={id} rule={i} field="to_port" value={r.to_port} />
          <input style={{ ...inputStyle, marginTop: 4 }} placeholder="IP range, e.g. 0.0.0.0/0" aria-label={`IP range of rule ${i + 1}, ${r.direction === "ingress" ? "where it comes from" : "where it goes to"}`} value={r.cidr_block} onChange={(e) => update(i, { cidr_block: e.target.value })} />
          <RuleHintNote id={id} rule={i} field="cidr_block" value={r.cidr_block} />
        </div>
      ))}
      {rules.some((r) => !numberInRange(r.number)) && (
        <p style={{ fontSize: 11, color: "var(--danger-ink)", margin: "0 0 4px" }}>
          A rule number has to be from {NACL_RULE_NUMBER_MIN} to {NACL_RULE_NUMBER_MAX}. AWS keeps the higher ones for itself.
        </p>
      )}
      <div style={{ fontSize: 11, color: "var(--muted)", margin: "4px 0 6px" }} data-testid="nacl-catchall">
        <strong>Last rule:</strong> deny all. AWS adds it to every network ACL, and it can&apos;t be changed.
      </div>
      <button onClick={() => onChange([...rules, { direction: "ingress", number: Math.min(nextNumber, NACL_RULE_NUMBER_MAX), protocol: "tcp", cidr_block: "", action: "allow" }])}>Add a rule</button>
    </div>
  );
}

interface ConfigurationEditorProps {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  onRename: (nodeID: string, name: string) => void;
  onAttach: (nodeID: string, spec: ConfigurationSpec, resourceIDs: string[]) => void;
  onCreateResource: (nodeID: string, spec: ConfigurationSpec, name: string) => string;
  onSecurityGroupRulesChange: (nodeID: string, rules: CanvasSecurityGroupRule[]) => void;
  onPlacementChange: (nodeID: string, patch: { availabilityZone?: string; cidrBlock?: string }) => void;
  routeTargets: Array<{ id: string; label: string }>;
  onRoutesChange: (nodeID: string, routes: CanvasRoute[]) => void;
  onNACLRulesChange: (nodeID: string, rules: CanvasNACLRule[]) => void;
  onSettingsChange: (nodeID: string, settings: StatedSettings) => void;
}

// The server reads these from the subnet's routes.
const SUBNET_WORDS: Record<NonNullable<CanvasNodeData["subnetFact"]>["visibility"], string> = {
  public: "This is a public subnet: its routes lead to an internet gateway.",
  private: "This is a private subnet: its routes do not lead to an internet gateway.",
  isolated: "This is an isolated subnet: nothing in it reaches the internet, and nothing from there reaches it.",
  not_assessable: "Public or private is not known yet: this subnet has no route table.",
};

const CONFIGURATION_GUIDES: Record<string, string> = {
  security_groups: "Rules that control traffic to and from this service.",
  iam_role: "The identity this service uses to access other AWS services.",
  subnets: "Choose the network locations where this service runs.",
  vpc: "The private network it is in.",
  db_subnet_group: "A collection of subnets available to this database.",
  cache_subnet_group: "A collection of subnets available to this cache.",
  route_tables: "The subnets that use these route tables reach the service through this endpoint.",
  route_table: "Destinations and gateways for traffic leaving this subnet.",
  network_acl: "Traffic rules applied at the subnet boundary.",
  internet_gateway: "The gateway connecting this VPC to the internet.",
  nat_gateway: "A gateway for outbound connections from private subnets.",
};

function ResourceSettings({ node, ...props }: ConfigurationEditorProps & { node: ServiceNode }) {
  return (
    <>
      <label className="setting-label">
        Name
        <input value={node.data.label} onChange={(e) => props.onRename(node.id, e.target.value)} />
      </label>
      <PartProblems id={node.id} at="top" />
      <ServiceSettings node={node} onChange={props.onSettingsChange} />
      {node.data.serviceID === "aws_security_group" && (
        <SecurityGroupRulesEditor rules={node.data.securityGroupRules ?? []} groups={props.nodes.filter((n) => n.data.serviceID === "aws_security_group").map((n) => ({ id: n.id, label: n.data.label }))} onChange={(rules) => props.onSecurityGroupRulesChange(node.id, rules)} />
      )}
      {(node.data.serviceID === "aws_vpc" || node.data.serviceID === "aws_subnet") && (
        <>
          <AddressSettings node={node} nodes={props.nodes} edges={props.edges} onChange={props.onPlacementChange} />
          {node.data.subnetFact && <p className="setting-help">{SUBNET_WORDS[node.data.subnetFact.visibility]}</p>}
        </>
      )}
      {node.data.serviceID === "aws_route_table" && <RoutesEditor routes={node.data.routes ?? []} targets={props.routeTargets} onChange={(routes) => props.onRoutesChange(node.id, routes)} />}
      {node.data.serviceID === "aws_network_acl" && <NACLRulesEditor id={node.id} rules={node.data.naclRules ?? []} onChange={(rules) => props.onNACLRulesChange(node.id, rules)} />}
    </>
  );
}

// These controls edit the same resource nodes and edges as the detailed canvas.
// Expanding a shared resource edits it in place for every attached service.
function ServiceConfiguration({ node, ancestry = [], ...props }: ConfigurationEditorProps & { node: ServiceNode; ancestry?: string[] }) {
  const [expanded, setExpanded] = useState<string | null>(null);
  const [creating, setCreating] = useState<string | null>(null);
  const [name, setName] = useState("");
  const { entries } = useServiceCatalog();
  const specs = settableSpecs(node, props.nodes, props.edges, outsideIn(entries));
  return (
    <div className="service-configuration">
      {specs.map((spec) => {
        const assigned = attachedResources(node.id, spec, props.nodes, props.edges);
        const assignedIDs = assigned.map((resource) => resource.id);
        const available = props.nodes.filter((resource) => resource.data.serviceID === spec.serviceID && !assignedIDs.includes(resource.id) && !ancestry.includes(resource.id) && resource.id !== node.id);
        return (
          <section className="configuration-section" key={spec.id} data-testid={`configuration-${spec.id}`}>
            <h3>{spec.label}</h3>
            <p className="setting-help">{CONFIGURATION_GUIDES[spec.id]}</p>
            {assigned.length === 0 && <div className="setting-empty">None assigned</div>}
            {assigned.map((resource) => {
              const isOpen = expanded === resource.id;
              const sharedBy = new Set(props.edges.filter((edge) => edge.data?.edgeType === spec.edgeType && (spec.reverse ? edge.source : edge.target) === resource.id).map((edge) => spec.reverse ? edge.target : edge.source)).size;
              return (
                <div className="attached-resource" key={resource.id}>
                  <div className="attached-resource-row">
                    <ServiceMark serviceID={resource.data.serviceID!} size={22} />
                    <button className="resource-name quiet-action" title={resource.data.label} onClick={() => setExpanded(isOpen ? null : resource.id)} aria-expanded={isOpen} aria-label={`Edit ${resource.data.label}`}>
                      <span>{resource.data.label || labelForService(resource.data.serviceID!)}</span><span aria-hidden>{isOpen ? "⌃" : "⌄"}</span>
                    </button>
                    <button className="icon-action quiet-action" title="Stop using it here. It stays in the design." aria-label={`Unassign ${resource.data.label}`} onClick={() => props.onAttach(node.id, spec, assignedIDs.filter((id) => id !== resource.id))}>×</button>
                  </div>
                  {isOpen && (
                    <div className="attached-resource-editor" data-testid="attached-resource-editor">
                      {sharedBy > 1 && <p className="setting-help shared-resource-note">Shared by {sharedBy} services. Changes apply to each.</p>}
                      <ResourceSettings node={resource} {...props} />
                      {!ancestry.includes(resource.id) && <ServiceConfiguration node={resource} ancestry={[...ancestry, node.id]} {...props} />}
                    </div>
                  )}
                </div>
              );
            })}
            <div className="configuration-actions">
              <select value="" aria-label={`Assign ${spec.label}`} onChange={(e) => {
                if (e.target.value) props.onAttach(node.id, spec, spec.multiple ? [...assignedIDs, e.target.value] : [e.target.value]);
              }}>
                <option value="">{assigned.length && !spec.multiple ? "Replace with existing…" : "Choose existing…"}</option>
                {available.map((resource) => <option key={resource.id} value={resource.id}>{resource.data.label}</option>)}
              </select>
              <button aria-label={`+ New: ${spec.label}`} aria-expanded={creating === spec.id} onClick={() => { setCreating(creating === spec.id ? null : spec.id); setName(""); }}>+ New</button>
            </div>
            {creating === spec.id && (
              <form className="create-resource-form" onSubmit={(e) => {
                e.preventDefault();
                if (!name.trim()) return;
                setExpanded(props.onCreateResource(node.id, spec, name.trim()));
                setCreating(null);
                setName("");
              }}>
                <label className="setting-label">Name<input autoFocus required placeholder={`Name of the ${labelForService(spec.serviceID)}`} value={name} onChange={(e) => setName(e.target.value)} /></label>
                <div className="configuration-actions"><button type="submit" disabled={!name.trim()}>Create and use it</button><button type="button" onClick={() => setCreating(null)}>Cancel</button></div>
              </form>
            )}
          </section>
        );
      })}
    </div>
  );
}

// Inspector is PC-110's own new panel: sizing fields for the currently-selected
// node, per NodeType (SIZING_FIELDS). Absent from this codebase before this ticket —
// there was no per-node inspector of any kind (capability entry has no UI either;
// out of this ticket's own scope, which is sizing specifically). Values are stated
// input with Kind=stated, source "canvas" — the same boundary PC-86 already
// established for every other canvas-entered value; this component only ever writes
// plain strings into CanvasNodeData.sizing, never a default for a field left blank.
export function Inspector({
  node,
  onClose,
  onDelete,
  onDuplicate,
  onChange,
  onServiceChange,
  onSecurityGroupRulesChange,
  onPlacementChange,
  routeTargets,
  onRoutesChange,
  onNACLRulesChange,
  workloadRegions,
  nodes,
  edges,
  onRename,
  onAttach,
  onCreateResource,
  onAppLinkChange,
  onUseSample,
  onSettingsChange,
  onConnectTo,
  connectable = [],
  canEdit = true,
  capacity,
  endpoints,
  lead,
}: ConfigurationEditorProps & {
  // Drawing a connection without a mouse: the services it could go to.
  onConnectTo?: (targetID: string) => void;
  connectable?: { id: string; label: string }[];
  capacity?: React.ReactNode; // what this service can handle, from the workload
  endpoints?: EndpointActions;
  lead?: React.ReactNode; // what the local environment says about it
  onAppLinkChange?: (nodeID: string, link: CanvasNodeData["appLink"]) => void;
  onUseSample?: () => void; // there is sample code for this part
  canEdit?: boolean;
  node: Node<CanvasNodeData>;
  onClose: () => void;
  onDelete: () => void;
  onDuplicate: () => void;
  onChange: (nodeID: string, sizing: Record<string, string>) => void;
  onServiceChange: (nodeID: string, serviceID: string) => void;
  onSecurityGroupRulesChange: (nodeID: string, rules: CanvasSecurityGroupRule[]) => void;
  onPlacementChange: (nodeID: string, patch: { availabilityZone?: string; cidrBlock?: string }) => void;
  routeTargets: Array<{ id: string; label: string }>;
  onRoutesChange: (nodeID: string, routes: CanvasRoute[]) => void;
  onNACLRulesChange: (nodeID: string, rules: CanvasNACLRule[]) => void;
  workloadRegions: string[];
}) {
  const isEndpoint = !!endpoints && node.data.serviceID === "aws_vpc_endpoint";
  const { snapshot, loading } = usePricingSnapshot();
  const { entries: serviceEntries, status: catalogStatus } = useServiceCatalog();
  // A setting that is offered as a choice is not also asked for as free text.
  const offered = serviceEntries.find((s) => s.resource_type === node.data.serviceID)?.settings ?? [];
  const sizing = node.data.sizing ?? {};
  // A table or an API runs on no machine of yours, so there is no size to choose. One the design gives stays shown.
  const outside = outsideIn(serviceEntries), sizes = SIZING_FIELDS[node.data.nodeType];
  const noSize = !!sizes && outside(node);
  const fields = sizes?.filter((f) => !noSize || sizing[f.key]);

  // Region (PC-110): resolved per component — its own region, else the workload's only when
  // it declares exactly one, else unresolved (the architect must choose; the component is
  // unpriced until they do). Display-side guidance: the server prices and decides.
  const pricedByRegion = REGION_PRICED_TYPES.has(node.data.nodeType);
  const regionResolution = resolveRegion(sizing["region"], workloadRegions);
  const resolvedRegion = regionResolution.resolved ? regionResolution.region : null;

  // servicesForNodeType (PC-136): only entries whose OWN node_type matches the
  // selected node's declared NodeType are offered. The UI is AWS-only for now.
  // resolveCanvasCapabilityLevel enforces server-side (a mismatched ServiceID is
  // never trusted), applied here so the picker cannot even present a choice that
  // would fail server-side resolution.
  const servicesForNodeType = serviceEntries.filter((e) => e.node_type === node.data.nodeType && e.resource_type.startsWith("aws_"));

  const setField = (key: string, value: string) => {
    const next = { ...sizing };
    if (value === "") {
      delete next[key];
    } else {
      next[key] = value;
    }
    onChange(node.id, next);
  };

  return (
    <aside className="workspace-panel inspector-panel" onKeyDown={(e) => {
      // Back to the card on the drawing, whose settings stay open.
      if (e.key !== "Escape" || e.defaultPrevented) return;
      document.querySelector<HTMLElement>(`.react-flow__node[data-id="${CSS.escape(node.id)}"]`)?.focus();
    }} style={{ width: 310, borderLeft: "1px solid var(--line)", padding: 16, overflowY: "auto" }}>
      <div className="inspector-heading"><h2 id="service-settings-title" tabIndex={-1} style={{ fontSize: 14, margin: "0 0 4px" }}>Service settings</h2><button className="icon-action quiet-action" aria-label="Close service settings" onClick={onClose}>×</button></div>
      <p style={{ fontSize: 11, color: "var(--muted)", margin: "0 0 8px" }}>
        {node.data.label} <span style={{ color: "var(--subtle)" }}>({NODE_TYPE_LABELS[node.data.nodeType]})</span>
      </p>

      {lead}
      <PartProblems id={node.id} at="top" />
      <label className="setting-label">Name<input value={node.data.label} onChange={(e) => onRename(node.id, e.target.value)} /></label>

      {!isEndpoint && <label className="setting-label">Service
        <select value={node.data.serviceID ?? ""} onChange={(e) => onServiceChange(node.id, e.target.value)}>
          <option value="">Not chosen</option>
          {servicesForNodeType.map((s) => <option key={s.resource_type} value={s.resource_type}>{labelForService(s.resource_type)}</option>)}
          {node.data.serviceID && !servicesForNodeType.some((s) => s.resource_type === node.data.serviceID) && <option value={node.data.serviceID}>{labelForService(node.data.serviceID)}</option>}
        </select>
      </label>}
      {!node.data.serviceID && catalogStatus !== "loading" && <p className="setting-help">Choose the AWS service this stands for. Without one, its connections can&apos;t be checked.</p>}

      <AvailabilityNote availability={serviceEntries.find((s) => s.resource_type === node.data.serviceID)?.availability} />

      {(node.data.serviceID === "aws_vpc" || node.data.serviceID === "aws_subnet") && (
        <AddressSettings node={node} nodes={nodes} edges={edges} onChange={onPlacementChange} />
      )}

      {isEndpoint ? <VPCEndpointSettings node={node} endpoints={endpoints} onChange={onSettingsChange} /> : <ServiceSettings node={node} onChange={onSettingsChange} />}

      {/* No arrow is drawn to an endpoint: it goes to the service, and the endpoint is on the way. */}
      {onConnectTo && !isEndpoint && connectable.length > 0 && (
        <label className="setting-label">Connect to
          <select value="" onChange={(e) => { if (e.target.value) onConnectTo(e.target.value); }}>
            <option value="">Choose a service…</option>
            {connectable.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
          </select>
        </label>
      )}

      {node.data.serviceID && catalogStatus !== "failed" && serviceEntries.find((s) => s.resource_type === node.data.serviceID)?.capability_level === "UNMODELED" && (
        <div className="guide-card compact" role="note">
          Preflight does not know yet how this service behaves when something fails. Those answers will say “Couldn&apos;t check”.
        </div>
      )}

      {Object.keys(node.data.capability).some((key) => key.startsWith("design_")) && (
        <details className="architecture-notes" data-testid="architecture-notes">
          <summary>Architecture notes</summary>
          <p className="setting-help">Notes that came with the template. No check reads them.</p>
          {Object.entries(node.data.capability).filter(([key]) => key.startsWith("design_")).map(([key, value]) => {
            let formatted = value;
            try { formatted = JSON.stringify(JSON.parse(value), null, 2); } catch { /* Plain text notes remain plain text. */ }
            return <div key={key}><strong>{key.slice(7).replaceAll("_", " ")}</strong><pre>{formatted}</pre></div>;
          })}
        </details>
      )}

      {settableSpecs(node, nodes, edges, outside).length > 0 && (
        <>
          <p className="configuration-intro">Where this service runs, and who can reach it.</p>
          <ServiceConfiguration key={node.id} node={node} nodes={nodes} edges={edges} onRename={onRename} onAttach={onAttach} onCreateResource={onCreateResource}
            onSecurityGroupRulesChange={onSecurityGroupRulesChange} onPlacementChange={onPlacementChange} routeTargets={routeTargets} onRoutesChange={onRoutesChange} onNACLRulesChange={onNACLRulesChange} onSettingsChange={onSettingsChange} />
        </>
      )}

      {endpoints && (node.data.serviceID === "aws_vpc" || node.data.serviceID === "aws_subnet") && <EndpointsOfBox box={node} nodes={nodes} edges={edges} endpoints={endpoints} />}

      {node.data.serviceID === "aws_route_table" && (
        <RoutesEditor routes={node.data.routes ?? []} targets={routeTargets} onChange={(r) => onRoutesChange(node.id, r)} />
      )}

      {node.data.serviceID === "aws_default_network_acl" && <DefaultNACLNotice authored={(node.data.naclRules ?? []).length > 0} />}
      {(node.data.serviceID === "aws_network_acl" || node.data.serviceID === "aws_default_network_acl") && (
        <NACLRulesEditor id={node.id} rules={node.data.naclRules ?? []} onChange={(r) => onNACLRulesChange(node.id, r)} />
      )}

      {node.data.nodeType === "network_boundary" && (!node.data.serviceID || node.data.serviceID === "aws_security_group") && (
        <SecurityGroupRulesEditor
          rules={node.data.securityGroupRules ?? []}
          groups={nodes.filter((n) => n.data.serviceID === "aws_security_group").map((n) => ({ id: n.id, label: n.data.label }))}
          onChange={(rules) => onSecurityGroupRulesChange(node.id, rules)}
        />
      )}

      {onAppLinkChange && isLinkable(node.data.nodeType) && (
        <AppLinkPanel key={node.id} link={node.data.appLink} build={node.data.appBuild} editable={canEdit} onUseSample={onUseSample} onChange={(l) => onAppLinkChange(node.id, l)} />
      )}
      {onAppLinkChange && isLinkable(node.data.nodeType) && node.data.appLink && (
        <WiringPanel key={`wiring-${node.id}`} nodeID={node.id} nodes={nodes} edges={edges} link={node.data.appLink} editable={canEdit} onLinkChange={(l) => onAppLinkChange(node.id, l)} />
      )}

      {capacity}

      {noSize && !fields?.length && <section className="configuration-section"><h3>Cost</h3><p className="setting-help">Preflight has no prices for this service, so its cost stays unknown.</p></section>}
      {!!fields?.length && (
        <section className="configuration-section" data-testid="cost-settings">
          <h3>Cost</h3>
          <p className="setting-help">Used for the cost estimate. A cost you leave blank is shown as unknown.</p>
          {pricedByRegion && (
            <div data-testid="region-block">
              <label className="setting-label">Region
                <input
                  list="workload-regions"
                  placeholder={workloadRegions.length === 1 ? `${workloadRegions[0]}, the region of the project` : "e.g. eu-west-1"}
                  value={sizing["region"] ?? ""}
                  onChange={(e) => setField("region", e.target.value.trim())}
                />
              </label>
              <datalist id="workload-regions">
                {workloadRegions.map((r) => (
                  <option key={r} value={r} />
                ))}
              </datalist>
              {!regionResolution.resolved && <p className="setting-help" style={{ color: "var(--warning-ink)" }} data-testid="region-resolution">
                {workloadRegions.length > 1 ? "The project has more than one region. Say which one this runs in to get a price." : "Say here or in the project details which region this runs in to get a price."}
              </p>}
            </div>
          )}
          {fields.filter((f) => !offered.some((o) => o.sizing_field === f.key)).map((f) => {
            const value = sizing[f.key] ?? "";
            const types = f.instanceTypeKind ? instanceTypesFor(snapshot, f.instanceTypeKind, resolvedRegion) : [];
            const showPicker = f.instanceTypeKind && types.length > 0;
            return (
              <div key={f.key}>
                <label className="setting-label">{f.label}
                  {showPicker ? (
                    <select value={value} onChange={(e) => setField(f.key, e.target.value)}>
                      <option value="">Not stated</option>
                      {types.map((t) => <option key={t} value={t}>{t}</option>)}
                      {value && !types.includes(value) && <option value={value}>{value} (no price)</option>}
                    </select>
                  ) : (
                    <input type={f.kind === "int" ? "number" : "text"} value={value} onChange={(e) => setField(f.key, e.target.value)} placeholder={f.example} />
                  )}
                </label>
                {f.instanceTypeKind && !loading && !showPicker && !(resolvedRegion === null && pricedByRegion) && (
                  <p className="setting-help">Preflight has no prices for this{resolvedRegion ? ` in ${resolvedRegion}` : ""}, so its cost stays unknown.</p>
                )}
              </div>
            );
          })}
        </section>
      )}
      {(() => {
        const level = localCoverageOf(serviceEntries.find((s) => s.resource_type === node.data.serviceID)?.local_coverage);
        return level && (
          <section className="configuration-section" data-testid="local-coverage-note">
            <h3>On your machine <LocalCoverageBadge coverage={level} /></h3>
            <p className="setting-help">{LOCAL_COVERAGE_COPY[level].help}</p>
          </section>
        );
      })()}
      {canEdit && <div className="button-row settings-actions">
        <button onClick={onDuplicate}>Duplicate</button>
        <button className="danger-action" onClick={onDelete}>Delete this service</button>
      </div>}
    </aside>
  );
}
