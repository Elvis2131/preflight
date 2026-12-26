import type { JourneyFlowResult } from "./api";
import type { DeclaredJourney } from "./workloadTypes";
import type { TrafficPlayback } from "./useTrafficPlayback";
import { trafficStepStopped, trafficStepUnchecked } from "./trafficPlayback";
import { DESIGN_CHANGED, flowLabel, namesIn, sentence, stopText } from "./simulationLabels";

interface Props {
  journeys: DeclaredJourney[];
  selectedJourneyID: string | null;
  onSelectJourney: (id: string) => void;
  flow: JourneyFlowResult | null;
  playback: TrafficPlayback;
  labelForNode: (id: string) => string;
  onClose: () => void;
  onFocus: () => void;
  busy: boolean;
  // There is a result for this journey, but the design has changed since.
  stale?: boolean;
}

export function TrafficPlayer({ journeys, selectedJourneyID, onSelectJourney, flow, playback: p, labelForNode, onClose, onFocus, busy, stale }: Props) {
  const stopped = trafficStepStopped(p.active);
  const unchecked = trafficStepUnchecked(p.active);
  const dns = p.active?.dns;
  // The server's answer for the whole journey, whenever the step on screen does not already give it: the replay
  // is over, no step could be shown, or every step passed and something they rely on is in doubt.
  const shownOnHop = p.steps.some(flow?.NotAssessable ? trafficStepUnchecked : trafficStepStopped);
  const answer = flow && !flow.Flows && (p.complete || !shownOnHop) ? flowLabel(flow, labelForNode) : null;
  return (
    <section className="traffic-player" aria-label="Traffic playback" data-testid="traffic-player">
      <div className="traffic-player-controls">
        <label>Traffic path
          <select aria-label="Traffic path" value={selectedJourneyID ?? ""} onChange={(e) => onSelectJourney(e.target.value)}>
            <option value="" disabled>Choose a traffic path</option>
            {journeys.map((j) => <option key={j.id} value={j.id}>{j.name}</option>)}
          </select>
        </label>
        <button data-testid="traffic-play" disabled={!flow || !p.steps.length || busy || p.reducedMotion || !!stopped} onClick={() => p.playing ? p.pause() : p.start()}>
          {p.playing ? "Pause" : p.complete ? "Play again" : "Play"}
        </button>
        <button className="icon-action" aria-label="Previous step" disabled={p.index === 0 || busy} onClick={() => p.goTo(p.index - 1)}>←</button>
        <button aria-label="Next step" disabled={!flow || !p.steps.length || p.complete || busy} onClick={() => p.goTo(p.index + 1)}>Next step →</button>
        <button disabled={!flow || !p.steps.length || busy} onClick={() => p.start(flow, true)}>Replay</button>
        <button disabled={!flow || !p.steps.length || busy} onClick={onFocus}>Focus path</button>
        <label className="traffic-speed">Speed
          <select aria-label="Playback speed" value={p.speed} onChange={(e) => p.changeSpeed(Number(e.target.value))} disabled={p.reducedMotion}>
            <option value={0.5}>0.5×</option><option value={1}>1×</option><option value={2}>2×</option>
          </select>
        </label>
        <span className="traffic-playback-note">{p.reducedMotion ? "Reduced motion · use Next step" : "Visual replay · not network timing"}</span>
        <button className="traffic-close icon-action quiet-action" aria-label="Close traffic playback" onClick={onClose}>×</button>
      </div>
      <div className={`traffic-player-progress${unchecked ? " traffic-unchecked" : stopped ? " traffic-stopped" : ""}`} data-testid="traffic-progress" aria-live="polite">
        <strong>{busy ? "Checking traffic…" : !flow ? (stale ? DESIGN_CHANGED : "Test the design to check this traffic path.") : !p.steps.length ? "The server returned no steps for it." : p.complete ? "Replay complete" : `${dns ? "DNS lookup" : unchecked ? "Couldn't check step" : stopped ? "Stopped at step" : "Step"} ${p.index + 1} of ${p.steps.length}`}</strong>
        {p.active && <span className="traffic-current-hop">{dns ? `${labelForNode(dns.From)} → ${labelForNode(dns.To)}` : p.active.hops.map((h) => `${labelForNode(h.From)} → ${labelForNode(h.To)}`).join(" · ")}</span>}
        <div className="traffic-step-buttons" aria-label="Playback steps">
          {p.steps.map((s, i) => <button key={i} aria-label={`Show step ${i + 1}`} title={s.dns ? "DNS lookup · declared architecture" : "Traffic check · simulation result"} aria-current={p.index === i ? "step" : undefined} className={`icon-action${trafficStepUnchecked(s) ? " unchecked" : trafficStepStopped(s) ? " stopped" : ""}`} onClick={() => p.goTo(i)} disabled={busy}>{i + 1}</button>)}
        </div>
      </div>
      {dns && <p className="traffic-dns-note">DNS lookup via the client's resolver returns the load balancer's address. This step illustrates the declared architecture; DNS resolution is not assessed. The HTTPS request follows separately.</p>}
      {p.active?.hops.filter((h) => !h.Allowed).map((h, i) => <p className={`traffic-hop-reason${h.NotAssessable ? " unchecked" : ""}`} key={i}>{h.NotAssessable ? `Couldn't check: ${stopText(h.Reason, h.To, true, labelForNode)}` : sentence(stopText(h.Reason, h.To, false, labelForNode))}</p>)}
      {answer && <p className={`traffic-hop-reason${answer.tone === "unknown" ? " unchecked" : ""}`} data-testid="traffic-answer">{answer.text}{flow?.Degraded ? ` The declared fallback flows: ${namesIn(flow.DegradedVia ?? "", labelForNode)}.` : ""}</p>}
    </section>
  );
}
