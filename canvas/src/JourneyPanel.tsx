import type { DeclaredJourney } from "./workloadTypes";
import type { JourneyFlowResult, ComponentLoad, JourneyLatency, JourneyLatencyEstimate } from "./api";
import { Details } from "./Details";
import { DESIGN_CHANGED, loadNote, namesIn, RATES_ADD_UP, sentence, stopText } from "./simulationLabels";

// JourneyPanel (PC-127) is a thin, read-only view over /simulate's own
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
  labelForNode: (id: string) => string;
}

// At most two decimals: a rate split across parallel components can be a long fraction. A figure that would
// round to 0 says so instead.
const figure = (n: number) => n > 0 && n < 0.01 ? "less than 0.01" : `${Number(n.toFixed(2))}`;
const requestRate = (rps: number) => `${figure(rps)} req/s`;

// Why a journey gives no load, from its own declared rate and the server's answer for its flow.
function noLoadReason(j: DeclaredJourney, flow: JourneyFlowResult | undefined): string {
  if (j.peak_rps === undefined) return `${j.name} declares no peak rate, so how much traffic it sends is not known.`;
  if (flow?.NotAssessable) return `${j.name}: whether its traffic gets through could not be checked.`;
  if (flow && !flow.Flows) return `${j.name}: its traffic does not get through.`;
  return `${j.name}: the server returned no load for it.`;
}

export function JourneyPanel({ journeys, flowDetail, load, stale, latency, selectedJourneyID, onSelectJourney, labelForNode }: JourneyPanelProps) {
  if (journeys.length === 0) {
    return (
      <div className="result-panel" style={{ padding: 16, fontSize: 12, color: "var(--muted)" }}>
        No journeys declared — add one in the Workload form to see traffic flow and
        utilization here.
      </div>
    );
  }

  const flow = flowDetail?.find((f) => f.JourneyID === selectedJourneyID) ?? null;
  const lat = latency?.find((l) => l.journey_id === selectedJourneyID)?.result ?? null;
  const latEstimate = lat?.state === "assessed" ? (lat.value as JourneyLatencyEstimate) : null;

  return (
    <div className="result-panel" style={{ padding: 16, fontSize: 12, overflowY: "auto" }}>
      <h3 style={{ fontSize: 13, margin: "0 0 8px" }}>Journey flow &amp; utilization</h3>
      <label style={{ display: "block", marginBottom: 8 }}>
        Journey:{" "}
        <select value={selectedJourneyID ?? ""} onChange={(e) => onSelectJourney(e.target.value)}>
          <option value="" disabled>
            select a journey
          </option>
          {journeys.map((j) => (
            <option key={j.id} value={j.id}>
              {j.name}
            </option>
          ))}
        </select>
      </label>

      {!flow && (
        <p style={{ color: "var(--muted)" }} role="status">
          {stale ? DESIGN_CHANGED
            : flowDetail === null ? "Run a simulation (baseline or a fault) to see this journey's flow and the load on each component."
              : "The server returned no flow result for this journey."}
        </p>
      )}

      {flow && (
        <div style={{ marginBottom: 12 }}>
          <div style={{ fontWeight: 600, overflowWrap: "anywhere", color: flow.Flows ? "var(--success-ink)" : flow.NotAssessable ? "var(--muted)" : flow.Degraded ? "var(--warning-ink)" : "var(--danger-ink)" }}>
            {flow.Flows ? "Flows end-to-end"
              : flow.NotAssessable ? `Could not check: ${stopText(flow.BlockedReason, flow.BlockedAt, true, labelForNode)}`
                : sentence(stopText(flow.BlockedReason, flow.BlockedAt, false, labelForNode))}
          </div>
          {flow.Degraded && (
            <div style={{ color: "var(--warning-ink)", fontSize: 12 }}>
              {flow.NotAssessable ? "The declared fallback flows" : "Degraded, not failed — the declared fallback flows"}: {namesIn(flow.DegradedVia ?? "", labelForNode)}
            </div>
          )}
          <table style={{ width: "100%", marginTop: 6, borderCollapse: "collapse" }}>
            <thead>
              <tr style={{ textAlign: "left", color: "var(--muted)" }}>
                <th>hop</th>
                <th>allowed</th>
                <th>reason</th>
              </tr>
            </thead>
            <tbody>
              {(flow.Hops ?? []).map((hop, i) => (
                <tr key={i} style={{ borderTop: "1px solid var(--line)" }}>
                  <td>
                    {labelForNode(hop.From)} &rarr; {labelForNode(hop.To)}
                  </td>
                  <td style={{ color: hop.Allowed ? "var(--success-ink)" : hop.NotAssessable ? "var(--muted)" : "var(--danger-ink)" }}>{hop.Allowed ? "yes" : hop.NotAssessable ? "could not check" : "no"}</td>
                  <td style={{ color: "var(--muted)", overflowWrap: "anywhere" }}>{hop.Allowed ? namesIn(hop.Reason, labelForNode) : sentence(stopText(hop.Reason, hop.To, hop.NotAssessable, labelForNode))}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <Details value={flow} />
        </div>
      )}
      {flow && lat && (
        <div style={{ marginBottom: 12 }} data-testid="latency">
          <div style={{ fontWeight: 600 }}>Estimated latency</div>
          {latEstimate ? (
            <>
              <div>{namesIn(latEstimate.statement, labelForNode)}</div>
              <Details value={latEstimate}>
                <div>Inputs: {latEstimate.inputs.map((i) => `${i.name} = ${i.value} (${i.source})`).join("; ")}</div>
                <div>Assumed: {latEstimate.assumptions.join("; ")}</div>
              </Details>
            </>
          ) : (
            <div style={{ color: "var(--subtle)" }}>Could not be worked out: {namesIn(lat.reason ?? "", labelForNode)}</div>
          )}
        </div>
      )}


      {flowDetail && <h4 style={{ fontSize: 12, margin: "8px 0 4px" }}>Component load</h4>}
      {flowDetail && <p style={{ color: "var(--muted)", margin: "0 0 6px" }}>{RATES_ADD_UP}</p>}
      {flowDetail && (!load?.length ? (
        <div style={{ color: "var(--muted)" }}>
          No load could be worked out.
          <ul style={{ margin: "4px 0 0", paddingLeft: 16 }}>{journeys.map((j) => <li key={j.id}>{noLoadReason(j, flowDetail.find((f) => f.JourneyID === j.id))}</li>)}</ul>
        </div>
      ) : (
        <table style={{ width: "100%", borderCollapse: "collapse" }} data-testid="component-load">
          <thead>
            <tr style={{ textAlign: "left", color: "var(--muted)" }}>
              <th>component</th>
              <th>arriving</th>
              <th>utilization</th>
            </tr>
          </thead>
          <tbody>
            {load.map((l) => (
              <tr key={l.NodeID} data-testid={`load-${l.NodeID}`} style={{ borderTop: "1px solid var(--line)", overflowWrap: "anywhere" }}>
                {l.Utilization === null ? (
                  <td colSpan={3}>
                    {labelForNode(l.NodeID)}: {l.OfferedRPS > 0 && `${l.Capacity === null ? "" : "at least "}${requestRate(l.OfferedRPS)} arriving, `}{loadNote(l)?.toLowerCase()}.{" "}
                    {l.NotAssessableReason && <div style={{ color: "var(--muted)" }} title={l.NotAssessableReason}>Reason: {namesIn(l.NotAssessableReason, labelForNode)}</div>}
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
      ))}
    </div>
  );
}
