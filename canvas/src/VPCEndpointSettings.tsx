import { useEffect, useId, useState } from "react";
import { placeOf } from "./placement";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";
import { ServiceSettings } from "./ServiceSettings";
import { SettingSelect } from "./SettingSelect";
import { statedValues, stateValue, type StatedSettings } from "./statedSettings";
import type { CanvasDocument } from "./types";
import { useServiceCatalog } from "./useServiceCatalog";
import { useEndpointPlan, useEndpointServices } from "./useVPCEndpoints";
import { Kinds } from "./VPCEndpointDialog";
import type { DrawnEndpoint, EndpointKind, EndpointPlan } from "./vpcEndpointsApi";

// What the settings need to know about VPC endpoints, and what they can ask for.
export interface EndpointActions {
  doc: CanvasDocument;
  answers: DrawnEndpoint[];
  onPlan: (plan: EndpointPlan) => void;
  onAdd: (inside: string) => void;
  onOpen: (endpointID: string) => void;
}

interface Asked { service: string; kind?: EndpointKind; name?: string }

// The settings of a VPC endpoint in plain words. Another service or kind brings along what it needs, as adding one
// does. Its subnets, route tables and security groups are settings of the network and stand below.
export function VPCEndpointSettings({ node, endpoints: { doc, answers, onPlan }, onChange }: { node: ServiceNode; endpoints: EndpointActions; onChange: (nodeID: string, settings: StatedSettings) => void }) {
  const { services, failed, retry } = useEndpointServices();
  const { entries } = useServiceCatalog();
  const [asked, setAsked] = useState<Asked | null>(null);
  const { plan, failed: planFailed, retry: planAgain } = useEndpointPlan(asked && { canvas: doc, endpoint: node.id, ...asked });
  useEffect(() => {
    if (!plan || !asked) return;
    setAsked(null);
    onPlan({ ...plan, says: [plan.says, ...plan.notes].join(" ") });
  }, [plan, asked, onPlan]);

  if (failed) return <p className="setting-help" role="alert">Couldn&apos;t load the services just now. <button onClick={retry}>Retry</button></p>;
  if (!services) return <p className="setting-help" role="status">Loading the services…</p>;
  const answer = answers.find((a) => a.node_id === node.id), stated = node.data.serviceSettings ?? {};
  // A name Preflight has no service for, such as an endpoint service of somebody else, keeps the settings it states.
  if (answer?.name && !answer.service) return <ServiceSettings node={node} onChange={onChange} />;

  const service = services.find((s) => s.service === (asked?.service ?? answer?.service)), name = asked ? asked.name : answer?.name;
  const kind = asked ? asked.kind ?? service?.kinds[0].kind : answer?.kind, fits = service?.kinds.some((k) => k.kind === kind);
  const usualName = entries.find((e) => e.resource_type === node.data.serviceID)?.settings?.find((o) => o.key === "private_dns_enabled");
  return <section className="service-settings endpoint-settings" data-testid="endpoint-settings">
    {answer && !asked && <div className="endpoint-state" data-unfinished={answer.unfinished || !!answer.fix} data-refused={answer.refused} role="status"><p>{answer.says}</p>
      {answer.fix && service && <button className="primary-action" onClick={() => setAsked({ service: service.service, kind: fits ? kind as EndpointKind : undefined, name })}>{answer.fix}</button>}</div>}
    {asked && !planFailed && <p className="setting-help" role="status">Working out the rest…</p>}
    {planFailed && <p className="setting-help" role="alert">Couldn&apos;t change it just now. <button onClick={planAgain}>Retry</button> <button className="quiet-action" onClick={() => setAsked(null)}>Leave it</button></p>}
    <label className="setting-label">Which service is reached privately?
      <select value={service?.service ?? ""} onChange={(e) => setAsked({ service: e.target.value })}>
        {!service && <option value="">Choose a service…</option>}
        {services.map((s) => <option key={s.service} value={s.service}>{s.short_name}</option>)}
      </select></label>
    {service && service.names.length > 1 && <label className="setting-label">Which address of {service.short_name}?
      <select value={name ?? ""} onChange={(e) => setAsked({ service: service.service, kind: fits ? kind as EndpointKind : undefined, name: e.target.value })}>
        {!name && <option value="">Choose…</option>}
        {service.names.map((n) => <option key={n} value={n}>{n}</option>)}
      </select><small>Each needs an endpoint of its own.</small></label>}
    {service && <Kinds service={service} chosen={kind} onChoose={(k) => setAsked({ service: service.service, kind: k })} />}
    {service && kind === "address" && usualName && <>
      <SettingSelect label="Private DNS" stated={statedValues(node.data, usualName)} values={usualName.values} onChange={(value) => onChange(node.id, stateValue(node.data, usualName, value))} />
      <p className="setting-help">When it is on, calls to the usual name of {service.short_name} go to this endpoint, and your code stays as it is.</p></>}
    {service && <Policy key={service.service} stated={stated.policy ?? ""} problem={answer?.policy_problem} onChange={(policy) => onChange(node.id, stateValue(node.data, { key: "policy" }, policy))} />}
  </section>;
}

// Without a policy AWS gives full access. One that is taken off is kept while the settings are open.
function Policy({ stated, problem, onChange }: { stated: string; problem?: string; onChange: (policy: string) => void }) {
  const [open, setOpen] = useState(false), [kept, setKept] = useState("");
  const id = useId(), own = open || stated !== "";
  return <div className="endpoint-policy">
    <label className="setting-label">What it lets through
      <select value={own ? "own" : ""} onChange={(e) => { const mine = e.target.value === "own"; setOpen(mine); setKept(stated); onChange(mine ? kept : ""); }}>
        <option value="">Every call (AWS&apos;s default)</option>
        <option value="own">Only what my policy allows</option>
      </select></label>
    {own && <><label className="setting-label" htmlFor={id}>Policy, in JSON</label>
      <textarea id={id} rows={6} spellCheck={false} value={stated} aria-invalid={!!problem} aria-describedby={problem ? `${id}-problem` : undefined} placeholder={'{"Version": "2012-10-17", "Statement": […]}'}
        onChange={(e) => { setOpen(true); onChange(e.target.value); }} />
      {!stated && <p className="setting-help">There is no policy yet, so every call is let through.</p>}
      {problem && <p id={`${id}-problem`} className="setting-help endpoint-policy-problem" role="alert">{problem}</p>}</>}
  </div>;
}

// The endpoints of a VPC or subnet stand in its settings, and one can be added there.
export function EndpointsOfBox({ box, nodes, edges, endpoints }: { box: ServiceNode; nodes: ServiceNode[]; edges: ServiceEdge[]; endpoints: EndpointActions }) {
  const here = nodes.filter((n) => {
    const place = n.data.serviceID === "aws_vpc_endpoint" ? placeOf(n.id, { nodes, edges }) : null;
    return place?.vpc === box.id || place?.subnets.includes(box.id);
  });
  return <section className="configuration-section" data-testid="box-endpoints">
    <h3>VPC endpoints</h3>
    <p className="setting-help">A private way from here to a service of AWS, such as S3, without the internet.</p>
    {here.length > 0 && <div className="button-row">{here.map((n) => <button key={n.id} className="quiet-action" title={`Settings of ${n.data.label}`} onClick={() => endpoints.onOpen(n.id)}>{n.data.label}</button>)}</div>}
    <button onClick={() => endpoints.onAdd(box.id)}>+ VPC endpoint</button>
  </section>;
}
