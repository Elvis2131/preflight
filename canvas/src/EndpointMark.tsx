import type { DrawnEndpoint } from "./vpcEndpointsApi";

// The one line on the card of a VPC endpoint that needs somebody. What it needs stands in its settings.
export function EndpointMark({ endpoint: { refused, unfinished, fix } }: { endpoint: DrawnEndpoint }) {
  const words = refused ? "AWS refuses this" : unfinished ? "Not finished yet" : fix ? "Needs a change" : null;
  return words && <div className="part-card-open" data-refused={refused}>{words}</div>;
}
