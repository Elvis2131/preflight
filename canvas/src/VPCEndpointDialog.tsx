import { useEffect, useId, useRef, useState } from "react";
import { PageLink } from "./PageLink";
import { ServiceMark } from "./ServiceMark";
import type { ServiceNode } from "./serviceConfiguration";
import { pageWords } from "./sourcePages";
import type { CanvasDocument } from "./types";
import { useServiceCatalog } from "./useServiceCatalog";
import { useEndpointPlan, useEndpointServices } from "./useVPCEndpoints";
import { changesNothing } from "./canvasChange";
import { findServices, inDesign } from "./vpcEndpoints";
import type { EndpointKind, EndpointKindOption, EndpointPlan, EndpointService, PrivateWay } from "./vpcEndpointsApi";

// Where an endpoint was asked for: a VPC or subnet, or an arrow whose service it is for. at is a point of the drawing.
export interface EndpointAsk { in?: string; arrow?: string; service?: string; at?: { x: number; y: number } }

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

// Adding a VPC endpoint is one question. The server fills in the rest, and what that is stands above the button.
export function VPCEndpointDialog({ ask, doc, nodes, ways, onAdd, onClose }: {
  ask: EndpointAsk; doc: CanvasDocument; nodes: ServiceNode[]; ways: PrivateWay[]; onAdd: (plan: EndpointPlan) => void; onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null), search = useRef<HTMLInputElement>(null);
  const { services, failed, retry } = useEndpointServices();
  const { entries } = useServiceCatalog();
  const [query, setQuery] = useState("");
  const [picked, setPicked] = useState<string | null>(ask.service ?? null);
  const [kind, setKind] = useState<EndpointKind | null>(null);
  const [place, setPlace] = useState(ask.in);
  useEffect(() => {
    const element = dialog.current!, before = document.activeElement;
    element.showModal();
    return () => { element.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);

  const drawn = services ? inDesign(services, nodes, ways) : [], found = services ? findServices(services, entries, query) : [];
  const groups = query.trim() ? [{ title: "Found", items: found }]
    : [{ title: "In your design", items: drawn }, { title: drawn.length ? "All other services" : "All services", items: found.filter((s) => !drawn.includes(s)) }].filter((g) => g.items.length > 0);
  // The first one is chosen for whoever has nothing to add: what the design uses, or the best match of the search.
  const listed = groups.flatMap((g) => g.items), chosen = listed.find((s) => s.service === picked) ?? (query.trim() || drawn.length ? listed[0] : undefined);
  const { plan, failed: planFailed, retry: planAgain } = useEndpointPlan(chosen ? { canvas: doc, service: chosen.service, kind: kind ?? undefined, in: place, arrow: chosen.service === ask.service ? ask.arrow : undefined } : null);
  const nothing = !!plan && changesNothing(plan.change);
  const networks = nodes.filter((n) => n.data.serviceID === "aws_vpc");
  const pick = (service: string) => { setPicked(service); setKind(null); };

  return <dialog ref={dialog} className="template-confirmation endpoint-dialog" aria-labelledby="endpoint-dialog-title" onCancel={onClose} data-testid="endpoint-dialog">
    <h2 id="endpoint-dialog-title">Which service should be reached privately?</h2>
    <form onSubmit={(e) => { e.preventDefault(); if (plan && !nothing) onAdd(plan); }}>
      <div className="endpoint-dialog-body">
        <input ref={search} type="search" autoFocus value={query} placeholder="Search services…" aria-label="Search services" onChange={(e) => { setQuery(e.target.value); setKind(null); }} />
        {failed ? <p role="alert">The server did not answer. <button type="button" onClick={retry}>Retry</button></p>
          : !services ? <p role="status">Loading the services…</p>
          : <div className="endpoint-services" role="radiogroup" aria-labelledby="endpoint-dialog-title">
            {groups.map((group) => <Group key={group.title} title={group.title} items={group.items} chosen={chosen} onPick={pick} />)}
            {listed.length === 0 && <NoneFound />}
          </div>}
        {chosen && <Kinds key={chosen.service} service={chosen} chosen={kind ?? chosen.kinds[0].kind} onChoose={setKind} />}
        {chosen && networks.length > 1 && <label className="setting-label">In which VPC
          <select value={networks.some((n) => n.id === place) ? place : plan?.network ?? ""} onChange={(e) => setPlace(e.target.value)}>
            {!plan?.network && <option value="">Choose…</option>}
            {networks.map((n) => <option key={n.id} value={n.id}>{n.data.label}</option>)}
          </select></label>}
        <div role="status" className="endpoint-fills" data-testid="endpoint-fills">
          {chosen && !plan && !planFailed && <p>Working out the rest…</p>}
          {nothing ? <p>{plan.says}</p> : plan?.fills && <p><strong>Filled in for you:</strong> {plan.fills}.</p>}
          {plan?.notes.map((note) => <p key={note} className="endpoint-note">{note}</p>)}
        </div>
        {planFailed && <p role="alert">Couldn&apos;t work out the rest just now. <button type="button" onClick={planAgain}>Retry</button></p>}
      </div>
      <div className="template-confirmation-actions">
        <button type="button" onClick={onClose}>{nothing ? "Close" : "Cancel"}</button>
        <button type="submit" className="primary-action" disabled={!plan || nothing}>{plan?.label ?? "Add VPC endpoint"}</button>
      </div>
    </form>
  </dialog>;
}

// Preflight does not know every endpoint AWS has, so nothing found is not a no. AWS's own list is the last word.
const NoneFound = () => <div className="endpoint-none"><p>Preflight knows no VPC endpoint for this. Parts that run in your own VPC, such as a database, need none.</p>
  <PageLink href="https://docs.aws.amazon.com/vpc/latest/privatelink/aws-services-privatelink-support.html">Every service AWS has one for</PageLink></div>;

function Group({ title, items, chosen, onPick }: { title: string; items: EndpointService[]; chosen?: EndpointService; onPick: (service: string) => void }) {
  const id = useId();
  if (items.length === 0) return null;
  return <div role="group" aria-labelledby={id}>
    <h3 id={id}>{title}</h3>
    {items.map((s) => <label key={s.service} title={s.name}>
      <input type="radio" name="endpoint-service" value={s.service} checked={s === chosen} onChange={() => onPick(s.service)} />
      <span aria-hidden><ServiceMark serviceID={s.service} size={18} /></span><span>{s.short_name}</span></label>)}
  </div>;
}

// Kinds says which kind of endpoint it becomes, and why. Where the service has two, either can be chosen.
export function Kinds({ service, chosen, onChoose }: { service: EndpointService; chosen?: string; onChoose: (kind: EndpointKind) => void }) {
  const name = useId();
  const says = (k: EndpointKindOption) => <small>{k.says}{k.but && ` ${k.but}`}</small>;
  if (service.kinds.length === 1) {
    const [only] = service.kinds;
    return <div className="endpoint-kinds"><p><strong>{capital(only.name)}.</strong> {says(only)}</p><KindPage kind={only} /></div>;
  }
  return <fieldset className="endpoint-kinds"><legend>How</legend>
    {service.kinds.map((k) => <div key={k.kind} className="endpoint-kind">
      <label><input type="radio" name={name} value={k.kind} checked={k.kind === chosen} onChange={() => onChoose(k.kind)} /><span>{capital(k.name)}{says(k)}</span></label>
    </div>)}
    <KindPage kind={service.kinds.find((k) => k.kind === chosen) ?? service.kinds[0]} />
  </fieldset>;
}

const KindPage = ({ kind }: { kind: EndpointKindOption }) => kind.sources[0] ? <PageLink href={kind.sources[0].url} about={`about the ${kind.name}`}>{pageWords(kind.sources[0].url)}</PageLink> : null;
