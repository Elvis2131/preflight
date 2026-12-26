import type { CanvasDocument } from "./types";
import { useEndpointPlan, useEndpointServices } from "./useVPCEndpoints";
import { changesNothing } from "./canvasChange";
import type { EndpointPlan, PrivateWay } from "./vpcEndpointsApi";

// What stands with an arrow to a service that has a VPC endpoint: how its calls get there now, and one press to reach
// it privately. Without any way out that is what to do next. With one it is another way.
export function PrivateWayOffer({ way, doc, onAdd, onChoose }: { way: PrivateWay; doc: CanvasDocument; onAdd: (plan: EndpointPlan) => void; onChoose: () => void }) {
  const offers = way.state !== "in_use";
  const { plan, failed, retry } = useEndpointPlan(offers ? { canvas: doc, service: way.service, arrow: way.edge_id } : null);
  const kinds = useEndpointServices().services?.find((s) => s.service === way.service)?.kinds ?? [];
  const useful = plan && !changesNothing(plan.change), next = way.state === "no_way_out", label = plan?.label ?? `Reach ${way.name} privately`;
  const offer = failed ? <p role="alert">Couldn&apos;t work out a private way just now. <button onClick={retry}>Retry</button></p>
    : plan && !useful ? <p className="private-way-about">{plan.says}</p>
    : <>
      <p className="private-way-about">With a VPC endpoint the calls need no way out to the internet.{kinds[0] && ` ${kinds[0].says}`}</p>
      {plan?.fills && <p className="private-way-about">Filled in for you: {plan.fills}.</p>}
      {plan?.notes.map((note) => <p key={note} className="private-way-about">{note}</p>)}
      <div className="button-row">
        <button className={next ? "primary-action" : undefined} disabled={!plan} onClick={() => plan && onAdd(plan)}>{label}</button>
        {kinds.length > 1 && <button className="quiet-action" onClick={onChoose}>Choose the kind…</button>}
      </div>
    </>;
  return <div className="private-way" data-state={way.state} data-testid="private-way">
    <p>{way.says}</p>
    {offers && (next ? offer : <details><summary>{label}{way.state === "instead_of_gateway" && " instead"}</summary>{offer}</details>)}
  </div>;
}
