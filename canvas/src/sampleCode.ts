// Code that comes with Preflight for the parts of a template. The server has it and says which part each piece is for
// (GET /samples); a part of the design is that part when its id and its service are the same. A link that is there already
// is somebody's own and is never replaced.
import { useEffect, useMemo, useState } from "react";
import { listSamples, type SampleApp } from "./api";
import { fromWire, isLinkable, type AppLink } from "./appLink";
import type { ServiceNode } from "./serviceConfiguration";

export type SampleCode = Map<string, AppLink>; // by the id of the part

// sampleCodeFor is the code for the parts of this design that have none yet.
export function sampleCodeFor(nodes: ServiceNode[], samples: SampleApp[]): SampleCode {
  const out: SampleCode = new Map();
  for (const n of nodes) {
    if (n.data.appLink || !isLinkable(n.data.nodeType)) continue;
    const part = samples.flatMap((s) => s.parts).find((p) => p.node_id === n.id && p.service_id === n.data.serviceID);
    if (part) out.set(n.id, fromWire(part.app_link));
  }
  return out;
}

export const withSampleCode = (nodes: ServiceNode[], code: SampleCode): ServiceNode[] =>
  nodes.map((n) => code.has(n.id) ? { ...n, data: { ...n.data, appLink: code.get(n.id), appBuild: undefined } } : n);

export const sampleOffer = (parts: number) => `There is sample code for ${parts === 1 ? "1 part" : `${parts} parts`} of this design.`;

// What was done, for the line with Undo.
export const sampleLinked = (names: string[]) => `Sample code linked to ${names.length === 1 ? names[0] : `${names.length} parts`}.`;

// A server that has no samples, or cannot say, offers nothing.
export function useSampleCode(nodes: ServiceNode[]): SampleCode {
  const [samples, setSamples] = useState<SampleApp[]>([]);
  useEffect(() => {
    let closed = false;
    listSamples().then((s) => { if (!closed) setSamples(s); }).catch(() => undefined);
    return () => { closed = true; };
  }, []);
  return useMemo(() => sampleCodeFor(nodes, samples), [nodes, samples]);
}
