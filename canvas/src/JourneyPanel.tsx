import type { DeclaredJourney } from "./workloadTypes";
import type { AssessmentEnvelope, JourneyFlowResult, JourneyHopFlow, ComponentLoad, JourneyLatency, JourneyLatencyEstimate } from "./api";
import { networkWords, serverText } from "./designTest";
import { Details } from "./Details";
import { DESIGN_CHANGED, loadNote, namesIn, plainNames, sentence, stopText } from "./simulationLabels";

// JourneyPanel (PC-127) shows, in the Failure Lab, what a fault does to one described traffic path. Test results show
// the same load and response time for all of them. It is a thin, read-only view over /simulate's own
// flow_detail/load — same discipline as ReportView.tsx (PC-123): every number and
// verdict shown here is exactly what the server returned, never recomputed,
// reinterpreted, or summarised differently. The panel's only job is picking which
// declared journey to show and mapping the server's already-computed Utilization
// ratio to a display band (see GoldenNode.tsx's own utilizationColor, same rule
// applied to the table below).
export interface JourneyPanelProps {
  journeys: DeclaredJourney[];
  // null: no simulation has been run for the design on screen.
  flowDetail: JourneyFlowResult[] | null;
  load: ComponentLoad[] | null;
  // A simulation was run, but for an earlier version of the design.
  stale?: boolean;
  latency?: JourneyLatency[];
  selectedJourneyID: string | null;
  onSelectJourney: (id: string) => void;
  // Plays the shown result on the canvas.
  onFollow?: (flow: JourneyFlowResult) => void;
  labelForNode: (id: string) => string;
}

// The path goes on past a DNS name, and the server checked no traffic there.
const onlyFollowed = (hop: JourneyHopFlow) => hop.Allowed && hop.Network === "not_reached";

// At most two decimals: a rate split across parallel components can be a long fraction. A figure that would
// round to 0 says so instead.
const figure = (n: number) => n > 0 && n < 0.01 ? "less than 0.01" : `${Number(n.toFixed(2))}`;
const requestRate = (rps: number) => `${figure(rps)} req/s`;

// Why traffic paths give no load, from their own declared rate and the server's answer for their flow. Paths with the
// same reason share a line.
function noLoadReasons(journeys: DeclaredJourney[], flows: JourneyFlowResult[]): string[] {
  const names = new Map<string, string[]>();
  for (const j of journeys) {
    const flow = flows.find((f) => f.JourneyID === j.id);
    const reason = j.peak_rps === undefined ? "no peak rate is stated."
      : flow?.NotAssessable ? "whether its traffic gets through couldn't be checked."
        : flow && !flow.Flows ? "its traffic does not get through."
          : "the server returned no load.";
    names.set(reason, [...names.get(reason) ?? [], j.name]);
  }
  return [...names].map(([reason, of]) => `${of.join(", ")}: ${reason}`);
}

const RATES_SHARED = "Where paths share a service, their peak rates add up. A peak rate of 0 means the traffic is already counted in another path.";

export function JourneyPanel({ journeys, flowDetail, load, stale, latency, selectedJourneyID, onSelectJourney, onFollow, labelForNode }: JourneyPanelProps) {
  if (journeys.length === 0) {
    return (
      <div className="result-panel" style={{ padding: 16, fontSize: 12, color: "var(--muted)" }}>
        No traffic path is described yet. Add one in Workload to see what a fault does to it.
      </div>
    );
  }

  const flow = flowDetail?.find((f) => f.JourneyID === selectedJourneyID) ?? null;
  const lat = latency?.find((l) => l.journey_id === selectedJourneyID)?.result ?? null;

  return (
    <div className="result-panel" style={{ padding: 16, fontSize: 12, overflowY: "auto" }} data-testid="journey-panel">
      <h3 style={{ fontSize: 13, margin: "0 0 8px" }}>Traffic and load</h3>
      <div className="journey-choice">
        <label>
          Traffic path{" "}
          <select value={selectedJourneyID ?? ""} onChange={(e) => onSelectJourney(e.target.value)}>
            <option value="" disabled>
              Select a traffic path
            </option>
            {journeys.map((j) => (
              <option key={j.id} value={j.id}>
                {j.name}
              </option>
            ))}
          </select>
        </label>
        {onFollow && <button data-testid="follow-traffic" disabled={!flow} onClick={() => flow && onFollow(flow)} title="Play this traffic on the canvas, step by step">Follow</button>}
      </div>

      {!flow && (
        <p style={{ color: "var(--muted)" }} role="status">
          {stale ? DESIGN_CHANGED
            : flowDetail === null ? "Test the design or run a fault to see whether this traffic gets through, and the load on each service."
              : "The server returned no result for this traffic path."}
        </p>
      )}

      {flow && (
        <div style={{ marginBottom: 12 }}>
          <div style={{ fontWeight: 600, overflowWrap: "anywhere", color: flow.Flows ? "var(--success-ink)" : flow.NotAssessable ? "var(--muted)" : flow.Degraded ? "var(--warning-ink)" : "var(--danger-ink)" }}>
            {flow.Flows ? "Works"
              : flow.NotAssessable ? `Couldn't check: ${stopText(flow.BlockedReason, flow.BlockedAt, true, labelForNode)}`
                : sentence(stopText(flow.BlockedReason, flow.BlockedAt, false, labelForNode))}
          </div>
          {flow.Degraded && (
            <div style={{ color: "var(--warning-ink)", fontSize: 12 }}>
              {flow.NotAssessable ? "The fallback path works" : "Weaker, not broken. The fallback path works"}: {namesIn(flow.DegradedVia ?? "", labelForNode)}
            </div>
          )}
          <table style={{ width: "100%", marginTop: 6, borderCollapse: "collapse" }}>
            <thead>
              <tr style={{ textAlign: "left", color: "var(--muted)" }}>
                <th>Step</th>
                <th>Gets through</th>
                <th>Why</th>
              </tr>
            </thead>
            <tbody>
              {(flow.Hops ?? []).map((hop, i) => (
                <tr key={i} style={{ borderTop: "1px solid var(--line)" }}>
                  <td>
                    {labelForNode(hop.From)} &rarr; {labelForNode(hop.To)}
                  </td>
                  <td style={{ color: onlyFollowed(hop) || hop.NotAssessable ? "var(--muted)" : hop.Allowed ? "var(--success-ink)" : "var(--danger-ink)" }}>{onlyFollowed(hop) ? networkWords(hop.Network).text : hop.Allowed ? "Yes" : hop.NotAssessable ? "Couldn't check" : "No"}</td>
                  <td style={{ color: "var(--muted)", overflowWrap: "anywhere" }}>{hop.Allowed ? serverText(hop.NetworkReason || hop.Reason, labelForNode) : sentence(stopText(hop.Reason, hop.To, hop.NotAssessable, labelForNode))}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <Details value={flow} />
        </div>
      )}
      {flow && lat && <Latency result={lat} labelForNode={labelForNode} />}
      {flowDetail && <ComponentLoads journeys={journeys} flowDetail={flowDetail} load={load} labelForNode={labelForNode} />}
    </div>
  );
}

// The server's estimate of how long one traffic path takes, or what is missing for one.
export function Latency({ result: lat, labelForNode }: { result: AssessmentEnvelope; labelForNode: (id: string) => string }) {
  const estimate = lat.state === "assessed" ? (lat.value as JourneyLatencyEstimate) : null;
  return (
    <div style={{ marginBottom: 12 }} data-testid="latency">
      <div style={{ fontWeight: 600 }}>Estimated response time</div>
      {estimate ? (
        <>
          <div>{plainNames(estimate.statement, labelForNode)}</div>
          <Details value={estimate}>
            <div>Inputs: {estimate.inputs.map((i) => `${i.name} = ${i.value} (${i.source})`).join("; ")}</div>
            <div>Assumed: {estimate.assumptions.join("; ")}</div>
          </Details>
        </>
      ) : (
        <div style={{ color: "var(--muted)" }}>Couldn't be worked out: {plainNames(lat.reason ?? "", labelForNode)}</div>
      )}
    </div>
  );
}

// The load on each component, as the server worked it out from the declared rates and capacities.
export function ComponentLoads({ journeys, flowDetail, load, labelForNode }: { journeys: DeclaredJourney[]; flowDetail: JourneyFlowResult[]; load: ComponentLoad[] | null; labelForNode: (id: string) => string }) {
  return (
    <>
      <h4 style={{ fontSize: 12, margin: "8px 0 4px" }}>Load on each service</h4>
      {!load?.length ? (
        <div style={{ color: "var(--muted)" }}>
          The load couldn't be worked out.
          <ul style={{ margin: "4px 0 0", paddingLeft: 16 }}>{noLoadReasons(journeys, flowDetail).map((line) => <li key={line}>{line}</li>)}</ul>
        </div>
      ) : (<>
        <p style={{ color: "var(--muted)", margin: "0 0 6px" }}>{RATES_SHARED}</p>
        <table style={{ width: "100%", borderCollapse: "collapse" }} data-testid="component-load">
          <thead>
            <tr style={{ textAlign: "left", color: "var(--muted)" }}>
              <th>Service</th>
              <th>Arriving</th>
              <th>Of its capacity</th>
            </tr>
          </thead>
          <tbody>
            {load.map((l) => (
              <tr key={l.NodeID} data-testid={`load-${l.NodeID}`} style={{ borderTop: "1px solid var(--line)", overflowWrap: "anywhere" }}>
                {l.Utilization === null ? (
                  <td colSpan={3}>
                    {labelForNode(l.NodeID)}: {l.OfferedRPS > 0 && `${l.Capacity === null ? "" : "at least "}${requestRate(l.OfferedRPS)} arriving, `}{loadNote(l)?.toLowerCase()}.{" "}
                    {l.NotAssessableReason && <div style={{ color: "var(--muted)" }}>Reason: {plainNames(l.NotAssessableReason, labelForNode)}</div>}
                  </td>
                ) : (
                  <>
                    <td>{labelForNode(l.NodeID)}</td>
                    <td>{requestRate(l.OfferedRPS)}</td>
                    <td>{figure(l.Utilization * 100)}%</td>
                  </>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </>)}
    </>
  );
}
