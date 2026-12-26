import type { AssessmentEnvelope, BaselineValidity, JourneyBaseline, SimulateResponse } from "./api";
import { serverText } from "./designTest";
import { Details } from "./Details";
import { alreadyBlocked, connectionLabel, faultHeadline, groupDestinations, namesIn, plainNames, sentence, stopText, type ResultLabel, type Tone } from "./simulationLabels";

interface Props {
  result: SimulateResponse;
  runKind: "baseline" | "fault";
  labelForNode: (id: string) => string;
  onSetCapacity: () => void;
  animationStep: { index: number; total: number } | null;
  // Display name for a declared journey id; falls back to the id. Optional.
  journeyLabel?: (id: string) => string;
}

// PC-161: the first thing the architect sees is whether traffic flowed BEFORE the fault. Every word comes
// from the server's own baseline answer; nothing here decides whether a journey flows.
function baselineLine(j: JourneyBaseline, name: string, labelForNode: (id: string) => string): { text: string; tone: Tone } {
  switch (j.status) {
    case "flows_before_and_after": return { text: `${name}: still gets through.`, tone: "ok" };
    case "already_blocked": return { text: `${name}: did not get through even before the fault. ${sentence(stopText(j.baseline_reason, j.baseline_blocked_at, false, labelForNode))}`, tone: "warn" };
    case "broken_by_fault": return { text: `${name}: broken by the fault, at ${labelForNode(j.after_fault_blocked_at ?? "")}.`, tone: "bad" };
    case "degraded_by_fault": return { text: `${name}: now gets through only on its fallback path${j.degraded_via ? ` (${namesIn(j.degraded_via, labelForNode)})` : ""}.`, tone: "warn" };
    default: return {
      text: !j.baseline_reason && j.after_fault_reason
        ? `${name}: got through before the fault. Whether it still does could not be checked: ${stopText(j.after_fault_reason, j.after_fault_blocked_at, true, labelForNode)}`
        : `${name}: could not be checked before the fault. ${sentence(stopText(j.baseline_reason, j.baseline_blocked_at, true, labelForNode))}`,
      tone: "unknown",
    };
  }
}

// The same server answer when no fault was injected: there is no "before", only whether it flows.
function noFaultLine(j: JourneyBaseline, name: string, labelForNode: (id: string) => string): { text: string; tone: Tone } {
  switch (j.status) {
    case "flows_before_and_after": return { text: `${name}: gets through.`, tone: "ok" };
    case "already_blocked": return { text: `${name}: does not get through. ${sentence(stopText(j.baseline_reason, j.baseline_blocked_at, false, labelForNode))}`, tone: "warn" };
    default: return { text: `${name}: could not be checked. ${sentence(stopText(j.baseline_reason, j.baseline_blocked_at, true, labelForNode))}`, tone: "unknown" };
  }
}

// Listed journeys each carry their own reason, so the summary does not repeat them all in one line.
function shownBaselineReason(baseline: BaselineValidity | undefined): string | undefined {
  return baseline?.journeys.length ? undefined : baseline?.summary.reason;
}

function baselineSummary(baseline: BaselineValidity | undefined, noFault: boolean): ResultLabel {
  if (!baseline) return { text: "The server did not say whether traffic gets through. See each traffic path's own result.", tone: "unknown" };
  const { state, value } = baseline.summary;
  if (state === "not_assessable") {
    const reason = shownBaselineReason(baseline);
    const more = baseline.journeys.length > 0 ? ". Each traffic path is listed below." : reason ? `: ${reason}` : ".";
    return { text: `${noFault ? "Traffic" : "Traffic before the fault"} was not fully checked${more}`, tone: "unknown" };
  }
  if (value === "all_declared_journeys_flow") {
    return { text: noFault ? "Every traffic path gets through." : "Yes, on every traffic path.", tone: "ok" };
  }
  if (value === "some_declared_journeys_blocked") {
    return { text: noFault ? "Some traffic paths do not get through." : "Some traffic paths did not get through even before the fault, so it cannot be judged for them.", tone: "warn" };
  }
  return { text: `Traffic result not recognised: ${String(value)}`, tone: "unknown" };
}

// The capacity of the application, or what is missing for it, with a way to state it.
export function CapacityNote({ capacity, noFault, labelForNode, onSetCapacity }: { capacity: AssessmentEnvelope; noFault: boolean; labelForNode: (id: string) => string; onSetCapacity: () => void }) {
  const unknown = capacity.state === "not_assessable" && capacity.reason?.startsWith("capacity_unknown: ") ? capacity.reason.slice("capacity_unknown: ".length) : null;
  return <p className="simulation-capacity" data-testid="capacity-note">{capacity.state === "assessed"
    ? `${noFault ? "Application" : "Surviving application"} capacity: ${String(capacity.value)} requests/second.`
    : unknown !== null
      ? unknown.startsWith('"app_node_rps"') ? "Application capacity is not set. Add the requests per second it was tested to handle in Workload." : `Application capacity is not known: ${namesIn(unknown, labelForNode)}.`
      : "Capacity couldn't be checked. The reason is under Details."}
    {unknown !== null && <button onClick={onSetCapacity}>Set capacity</button>}
  </p>;
}

// Labels for the engine's existing outcomes, never a new assessment.
export function SimulationStatus({ result, runKind, labelForNode, onSetCapacity, animationStep, journeyLabel = (id) => id }: Props) {
  const noFault = runKind === "baseline";
  const baseline = result.baseline;
  const summary = baselineSummary(baseline, noFault);
  const baselineBlocked = alreadyBlocked(result);
  const withheld = baselineBlocked && result.traffic?.state !== "assessed";
  const traffic = faultHeadline(result);
  const connections = connectionLabel(result.verdict);
  const baselineReason = shownBaselineReason(baseline);
  const uncheckedListed = result.traffic?.state === "not_assessable" && !!baseline?.journeys.some((j) => j.status === "not_assessable");
  const trafficReason = uncheckedListed ? "The traffic paths that couldn't be checked are listed below." : traffic.reason === baselineReason ? undefined : traffic.reason;
  const connectionReason = withheld || connections.reason === traffic.reason || connections.reason === baselineReason ? undefined : connections.reason;
  const destinations = groupDestinations(result.journeys);
  const severed = [...new Set([...(result.severed_paths ?? []), ...destinations.lost])];
  // Only worth saying after a fault, when the question is what is still connected.
  const notReported = noFault ? [] : destinations.notReported.filter((id) => !severed.includes(id));
  const names = (ids: string[] | null) => ids?.length ? ids.map(labelForNode).join(", ") : "None";
  // An empty list means "none" only when the server could work it out. It could not for a design that does not
  // say what is connected, or a fault it could not apply. A verdict withheld because the design was already
  // broken is different: the lists are still facts.
  const structureKnown = result.verdict.state === "assessed" || baselineBlocked;
  const known = (ids: string[] | null, complete: boolean) => ids?.length || complete ? names(ids) : "Not known";
  // What the fault does break stays visible when the answer for the design as a whole cannot be given.
  const broken = result.traffic?.state === "assessed" ? [] : (baseline?.journeys ?? []).filter((j) => j.status === "broken_by_fault").map((j) => journeyLabel(j.journey_id));
  const evidence = noFault
    ? { baseline: result.baseline, flow_detail: result.flow_detail, capacity: result.capacity }
    : { baseline: result.baseline, traffic: result.traffic, verdict: result.verdict, journeys: result.journeys, severed_paths: result.severed_paths, cascade: result.cascade, flow_detail: result.flow_detail, capacity: result.capacity };
  const paths = !!baseline?.journeys.length && <ul className="simulation-paths">{baseline.journeys.map((j) => {
    const line = (noFault ? noFaultLine : baselineLine)(j, journeyLabel(j.journey_id), labelForNode);
    return <li key={j.journey_id} data-testid={`baseline-journey-${j.journey_id}`} data-status={j.status} data-tone={line.tone}>{line.text}</li>;
  })}</ul>;
  return <section className="simulation-status" data-testid="simulation-status" aria-label="Simulation result">
    {(baseline || noFault) && <div className="simulation-baseline" data-testid="baseline-summary" data-tone={summary.tone} data-state={baseline?.summary.state ?? "not_reported"}>
      <div className="simulation-status-heading"><strong>{noFault ? "Does traffic get through?" : "Did traffic get through before the fault?"}</strong>{noFault && <span>With nothing broken</span>}</div>
      <span>{plainNames(summary.text, labelForNode)}</span>
      {noFault && paths}
    </div>}
    {!noFault && <>
      <div className="simulation-status-heading"><span>With the fault</span><strong data-testid="traffic-result" data-tone={traffic.tone}>{traffic.text}</strong></div>
      {(broken.length > 0 || trafficReason) && <p className="simulation-reason">{broken.length > 0 && `The fault does break ${broken.join(", ")}. `}{trafficReason && serverText(trafficReason, labelForNode)}</p>}
      {paths}
      <div className="simulation-impact" data-testid="connection-result" data-state={result.verdict.state}>
        <span>Connections only: {connections.text}{connectionReason ? ` ${serverText(connectionReason, labelForNode)}` : ""}</span>
        {destinations.connected.length > 0 && <span>Still connected: {names(destinations.connected)}</span>}
        <span>Cut off: {known(severed, structureKnown && destinations.notChecked.length + notReported.length === 0)}</span>
        <span>Affected: {known(result.cascade, structureKnown)}</span>
      </div>
    </>}
    {(destinations.neverConnected.length > 0 || destinations.notChecked.length > 0 || notReported.length > 0) && <div className="simulation-impact" data-testid="unconfirmed-destinations">
      {destinations.neverConnected.length > 0 && <span>No entry point leads to: {names(destinations.neverConnected)}</span>}
      {destinations.notChecked.length > 0 && <span>Couldn't check: {names(destinations.notChecked)}</span>}
      {notReported.length > 0 && <span>No answer from the server: {names(notReported)}</span>}
    </div>}
    <CapacityNote capacity={result.capacity} noFault={noFault} labelForNode={labelForNode} onSetCapacity={onSetCapacity} />
    {!noFault && <p className="simulation-status-note">"Connections only" says which services are still joined by arrows. It says nothing about ports, security groups, network ACLs or routes. The traffic answer covers those.</p>}
    {animationStep && <span>Showing step {animationStep.index} of {animationStep.total}</span>}
    <Details value={evidence} />
  </section>;
}
