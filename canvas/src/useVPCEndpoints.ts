import { useEffect, useState } from "react";
import { listEndpointServices, planEndpoint, type EndpointPlan, type EndpointPlanRequest, type EndpointService } from "./vpcEndpointsApi";

// The services that have a VPC endpoint are the same for every design, so they are fetched once.
let known: EndpointService[] | null = null;

export function useEndpointServices() {
  const [answer, setAnswer] = useState<{ services: EndpointService[] | null; failed: boolean }>({ services: known, failed: false });
  const [round, setRound] = useState(0);
  useEffect(() => {
    if (known) return;
    let gone = false;
    listEndpointServices().then((services) => { known = services; if (!gone) setAnswer({ services, failed: false }); })
      .catch(() => { if (!gone) setAnswer({ services: null, failed: true }); });
    return () => { gone = true; };
  }, [round]);
  return { ...answer, retry: () => { setAnswer({ services: null, failed: false }); setRound((n) => n + 1); } };
}

// useEndpointPlan is what the server would change for this request. An answer to an earlier request, or for the design
// as it was, is never given. null asks for nothing.
export function useEndpointPlan(request: EndpointPlanRequest | null): { plan: EndpointPlan | null; failed: boolean; retry: () => void } {
  const [answer, setAnswer] = useState<{ wire: string; plan: EndpointPlan | null } | null>(null);
  const [round, setRound] = useState(0);
  const wire = request ? JSON.stringify(request) : "";
  useEffect(() => {
    if (!wire) return;
    let gone = false;
    const say = (plan: EndpointPlan | null) => { if (!gone) setAnswer({ wire, plan }); };
    planEndpoint(JSON.parse(wire) as EndpointPlanRequest).then(say).catch(() => say(null));
    return () => { gone = true; };
  }, [wire, round]);
  const current = wire && answer?.wire === wire ? answer : null;
  return { plan: current?.plan ?? null, failed: !!current && !current.plan, retry: () => { setAnswer(null); setRound((n) => n + 1); } };
}
