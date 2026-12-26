import { useState } from "react";
import type { DesignTestResponse, JourneyFlowResult } from "./api";
import { Answer, StepAnswers } from "./AnswerMark";
import { connectionWords } from "./connectionWords";
import { Details } from "./Details";
import { journeyReason, journeyWords, lookupNote, pathName, pathReason, pathReplay, serverText, stopOf } from "./designTest";
import { FLOW_CHECK_JOURNEY_ID } from "./flowTrace";
import { ComponentLoads, Latency } from "./JourneyPanel";
import { CapacityNote } from "./SimulationStatus";
import type { DesignTest } from "./useDesignTest";
import type { WorkloadField } from "./workloadModel";
import type { DeclaredJourney } from "./workloadTypes";

export interface TrafficActions {
  onFollow: (what: { id: string; name: string; nodes: string[]; flow: JourneyFlowResult }) => void;
  onOpenWorkload: (field: WorkloadField) => void;
  onTest: () => void;
  // Picks one path from a start to an end, and checks it.
  onCheckPath: () => void;
}

interface Props extends TrafficActions { test: DesignTest; journeys: DeclaredJourney[]; names: (id: string) => string }

// Every way through the drawing, the traffic the workload describes, how much each service has to carry and how long
// an answer takes. Nobody needs it to see whether the design works, so it stands under a fold.
export function TrafficAndLoad(p: Props) {
  return <>
    <button data-testid="open-flow-trace" onClick={p.onCheckPath}>Check one path</button>
    {p.test.result.paths.length > 0 && <Paths r={p.test.result} {...p} />}
    <Described {...p} />
  </>;
}

const FIRST_PATHS = 6;
function Paths({ r, names, onFollow }: { r: DesignTestResponse } & Pick<Props, "names" | "onFollow">) {
  const [all, setAll] = useState(false);
  const paths = all ? r.paths : r.paths.slice(0, FIRST_PATHS);
  return <section aria-labelledby="test-paths" data-testid="test-paths">
    <h3 id="test-paths">Ways through the drawing</h3>
    <ul className="test-plain">
      {paths.map((path) => {
        const name = pathName(path.nodes, names);
        const reason = pathReason(path, r.connections, names);
        const accepted = stopOf(path, r.connections)?.accepted;
        const flow = pathReplay(FLOW_CHECK_JOURNEY_ID, path, r.connections);
        return <li key={path.nodes.join(" ")} data-status={path.status}>
          <strong>{name}</strong>
          <Answer words={connectionWords(path.status, accepted?.accepted_by)} accepted={!!accepted} />
          {reason && <p>{reason}</p>}
          {!!flow.Hops?.length && <button className="quiet-action" aria-label={`Follow ${name}`} onClick={() => onFollow({ id: FLOW_CHECK_JOURNEY_ID, name, nodes: path.nodes, flow })}>Follow</button>}
        </li>;
      })}
    </ul>
    {r.paths.length > paths.length && <button className="quiet-action" onClick={() => setAll(true)}>Show all {r.paths.length} paths</button>}
    {r.paths_truncated && <p className="test-note" data-testid="paths-truncated">{serverText(r.paths_truncated.reason, names)}</p>}
  </section>;
}

function Described({ test, journeys, names, onFollow, onOpenWorkload, onTest }: Props) {
  const { result: r, simulation, loadError } = test;
  const nameOf = (id: string) => journeys.find((j) => j.id === id)?.name ?? id;
  const fallbackOf = (id: string) => journeys.find((j) => j.id === id)?.fallback?.path ?? [];
  const stepName = (step: string) => step.split("|").map(names).join(" or ");
  const rows = [
    ...r.journeys.map((flow) => ({ flow, name: nameOf(flow.JourneyID), nodes: journeys.find((j) => j.id === flow.JourneyID)?.path ?? [], fallback: false })),
    ...(r.journey_fallbacks ?? []).map((flow) => ({ flow, name: `${nameOf(flow.JourneyID)}, fallback`, nodes: fallbackOf(flow.JourneyID), fallback: true })),
  ];
  if (rows.length === 0) return <section aria-labelledby="test-described" data-testid="test-described">
    <h3 id="test-described">Traffic you described</h3>
    <p>None yet. Add a traffic path to check load, response time and ports.</p>
    <button onClick={() => onOpenWorkload("paths")}>Describe traffic</button>
  </section>;
  const missingRate = journeys.filter((j) => j.peak_rps === undefined);
  return <section aria-labelledby="test-described" data-testid="test-described">
    <h3 id="test-described">Traffic you described</h3>
    <ul className="test-plain">
      {rows.map(({ flow, name, nodes, fallback }, i) => {
        const latency = fallback ? undefined : simulation?.latency?.find((l) => l.journey_id === flow.JourneyID)?.result;
        const note = lookupNote(r, flow, fallback);
        const reason = note ? serverText(note, names) : journeyReason(flow, names);
        // A fallback has the name of its own traffic path in the results, so it is played as a path of its own.
        const id = fallback ? FLOW_CHECK_JOURNEY_ID : flow.JourneyID;
        // The server stops at the first step that does not get through.
        const reached = flow.Hops?.at(-1)?.GroupIndex ?? 0;
        const rest = flow.Flows ? [] : nodes.slice(reached + 1).map((_, n) => nodes.slice(reached + n, reached + n + 2).map(stepName).join(" → "));
        return <li key={i} data-testid={fallback ? undefined : `journey-${flow.JourneyID}`} data-status={flow.NotAssessable || note ? "unknown" : flow.Flows ? "flows" : "stopped"}>
          <strong>{name}</strong>
          <div className="test-journey-answer"><Answer words={note ? connectionWords("could_not_check") : journeyWords(flow)} />{reason && <p>{reason}</p>}</div>
          <p className="test-note">{nodes.map(stepName).join(" → ")}</p>
          <div className="button-row">
            {!!flow.Hops?.length && <button className="quiet-action" aria-label={`Follow ${name}`} data-testid="follow-traffic" data-journey={flow.JourneyID} onClick={() => onFollow({ id, name, nodes, flow: fallback ? { ...flow, JourneyID: id } : flow })}>Follow</button>}
            <details className="test-more"><summary>Steps and response time</summary>
              <StepAnswers flow={flow} names={names} rest={rest} />
              {latency && <Latency result={latency} labelForNode={names} />}
              <Details value={flow} />
            </details>
          </div>
        </li>;
      })}
    </ul>
    {simulation ? <div className="test-load" data-testid="test-load">
      <ComponentLoads journeys={journeys} flowDetail={simulation.flow_detail ?? []} load={simulation.load} labelForNode={names} />
      {missingRate.length > 0 && <button onClick={() => onOpenWorkload("paths")}>Add requests per second</button>}
      <CapacityNote capacity={simulation.capacity} noFault labelForNode={names} onSetCapacity={() => onOpenWorkload("capacity")} />
    </div>
      : loadError ? <div className="test-failure" role="alert"><strong>Load and response time: couldn't check just now</strong><p>{loadError.message}</p><button onClick={onTest}>Retry</button>{loadError.details && <Details value={loadError.details} />}</div>
      : r.version_number < 1 ? <p className="test-note">Load and response time can't be worked out for this design yet. {r.assessment?.guidance.join(" ")}</p>
      : <p className="test-note">Working out load and response time…</p>}
  </section>;
}
