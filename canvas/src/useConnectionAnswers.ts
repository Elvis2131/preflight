import { useCallback, useEffect, useMemo, useState } from "react";
import { deriveCanvas, type DeriveQuestion, type DeriveResult, type DerivedConnection, type DesignProblem, type RuleHint, type SubnetFact } from "./api";
import type { DrawnEndpoint, PrivateWay } from "./vpcEndpointsApi";
import type { CanvasDocument } from "./types";
import { answersKey, hasAnswers, type AnswersState } from "./connectionAnswers";

// The server is asked about the drawing a moment after each change. Nothing is worked out here: an answer that did
// not come is a failure the canvas shows, never a connection that looks fine.
const PAUSE_MS = 250;
const GIVE_UP_MS = 5000;
const NONE: DesignProblem[] = [], NO_HINTS: RuleHint[] = [], NO_ENDPOINTS: DrawnEndpoint[] = [];

function ask(doc: CanvasDocument, question: DeriveQuestion): Promise<DeriveResult> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("The server did not answer in time.")), GIVE_UP_MS);
    deriveCanvas(doc, question).then((reply) => hasAnswers(reply) ? resolve(reply) : reject(new Error("The server's reply says nothing about the arrows."))).catch(reject).finally(() => clearTimeout(timer));
  });
}

interface Answered { key: string; result?: DeriveResult }

// useDrawingAnswer keeps the answer for the drawing as it is now. key is what the answer depends on.
function useDrawingAnswer(doc: CanvasDocument | null, key: string, question: DeriveQuestion, pause: number) {
  const [answered, setAnswered] = useState<Answered | null>(null);
  const [round, setRound] = useState(0);
  const wire = JSON.stringify([doc, question]);
  useEffect(() => {
    if (!doc) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      ask(doc, question)
        .then((result) => { if (!cancelled) setAnswered({ key, result }); })
        .catch(() => { if (!cancelled) setAnswered({ key }); });
    }, pause);
    return () => { cancelled = true; clearTimeout(timer); };
    // wire is everything the request is made of.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wire, round]);
  const current = answered?.key === key ? answered : null;
  const refresh = useCallback(() => setRound((n) => n + 1), []);
  const retry = useCallback(() => { setAnswered(null); setRound((n) => n + 1); }, []);
  const state: AnswersState = !doc ? "empty" : !current ? "checking" : current.result ? "ready" : "failed";
  return { state, result: current?.result, latest: answered?.result, refresh, retry };
}

export interface ConnectionAnswers {
  state: AnswersState;
  byEdge: Map<string, DerivedConnection>;
  subnets: SubnetFact[];
  problems: DesignProblem[]; // of the network, the worst first
  ruleHints: RuleHint[]; // about fields that look like a slip
  ranges: Map<string, string>; // how many addresses a VPC or subnet has, by id
  privateWays: PrivateWay[]; // the calls that could go through a VPC endpoint, or do
  endpoints: DrawnEndpoint[];
  refresh: () => void; // the drawing is the same, but what is accepted has changed
  retry: () => void;
}

// project is the regions and the range of the project, which say where a zone and a range belong.
export function useConnectionAnswers(doc: CanvasDocument, sessionID: string, project: DeriveQuestion["workload"]): ConnectionAnswers {
  const { state, result, latest, refresh, retry } = useDrawingAnswer(doc.nodes.length ? doc : null, answersKey(doc) + JSON.stringify(project), { sessionID, workload: project }, PAUSE_MS);
  const byEdge = useMemo(() => new Map((result?.connections ?? []).map((c) => [c.edge_id, c])), [result]);
  // The subnet labels stay up while the next answer is on its way, so they do not blink with every key pressed.
  const subnets = useMemo(() => (doc.nodes.length && state !== "failed" ? latest?.subnets : undefined) ?? [], [doc.nodes.length, state, latest]);
  // So does what is wrong: its line goes when the server says that it is put right.
  const shown = doc.nodes.length && state !== "failed" ? latest : undefined;
  const ranges = useMemo(() => new Map((shown?.ranges ?? []).map((r) => [r.id, r.says])), [shown]);
  const privateWays = useMemo(() => result?.private_ways ?? [], [result]);
  return { state, byEdge, subnets, problems: shown?.problems ?? NONE, ruleHints: shown?.rule_hints ?? NO_HINTS, ranges, privateWays, endpoints: shown?.endpoints ?? NO_ENDPOINTS, refresh, retry };
}

// useOneConnection asks about the arrow a card is open for: what it is now, and what else it could be. A new arrow is
// asked about as if it were drawn, under an id of its own.
export function useOneConnection(doc: CanvasDocument, edge: { id: string; from: string; to: string }, sessionID: string) {
  const asked = useMemo(() => doc.edges.some((e) => e.id === edge.id) ? doc
    : { ...doc, edges: [...doc.edges, { id: edge.id, type: "routes_to" as const, from: edge.from, to: edge.to }] }, [doc, edge.id, edge.from, edge.to]);
  // A service drawn to itself has no other end to offer choices for.
  const question = { sessionID, ...(edge.from === edge.to ? {} : { candidate: { from: edge.from, to: edge.to } }) };
  const { state, result, latest, refresh, retry } = useDrawingAnswer(asked, JSON.stringify(asked), question, 0);
  const shown = result ?? (state === "checking" ? latest : undefined);
  return { state, answer: shown?.connections.find((c) => c.edge_id === edge.id), options: shown?.options, refresh, retry };
}
