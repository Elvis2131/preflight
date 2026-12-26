import type { ServiceCatalogEntry } from "./api";
import type { ServiceNode } from "./serviceConfiguration";
import { searchOrder } from "./serviceLibrary";
import type { EndpointService, PrivateWay } from "./vpcEndpointsApi";

// vpcEndpoints.ts: the order in which services are offered. Which service has an endpoint, of which kind, and what comes
// with it is the server's answer.

// The services of the design that can be reached privately. The ones nothing gets to now come first, and those that go
// through an endpoint already last.
export function inDesign(services: EndpointService[], nodes: ServiceNode[], ways: PrivateWay[]): EndpointService[] {
  const drawn = new Set(nodes.map((n) => n.data.serviceID));
  const rank = ({ service }: EndpointService) => {
    const states = ways.filter((w) => w.service === service).map((w) => w.state);
    return states.includes("no_way_out") ? 0 : states.length > 0 && states.every((s) => s === "in_use") ? 2 : 1;
  };
  return services.filter((s) => drawn.has(s.service)).sort((a, b) => rank(a) - rank(b));
}

// Found by the words of the library, best first.
export function findServices(services: EndpointService[], entries: ServiceCatalogEntry[], query: string): EndpointService[] {
  if (!query.trim()) return services;
  const known = new Map(services.map((s) => [s.service, s]));
  const listed = services.map((s) => entries.find((e) => e.resource_type === s.service) ?? { resource_type: s.service, node_type: "", display_name: s.name } as unknown as ServiceCatalogEntry);
  return searchOrder(listed, query).map((e) => known.get(e.resource_type)!);
}
