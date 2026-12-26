import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { JourneyFlowResult, JourneyHopFlow } from "./api";
import { TrafficPlayer } from "./TrafficPlayer";
import { trafficSteps } from "./trafficPlayback";
import type { TrafficPlayback } from "./useTrafficPlayback";

const names: Record<string, string> = { lb: "Load balancer", app: "App", subnet_a: "Private A" };
const hop = (over: Partial<JourneyHopFlow> = {}): JourneyHopFlow => ({ From: "lb", To: "app", Allowed: true, Reason: "Allowed", GroupIndex: 1, ...over });
const flow = (over: Partial<JourneyFlowResult> = {}): JourneyFlowResult => ({ JourneyID: "web", Flows: true, Hops: [hop()], ReachedByGroup: [], BlockedAt: "", BlockedReason: "", ...over });
const show = (f: JourneyFlowResult | null, index = 0) => {
  const steps = trafficSteps(f);
  const playback: TrafficPlayback = { steps, active: steps[index] ?? null, index, playing: false, reducedMotion: false, speed: 1, complete: steps.length > 0 && index >= steps.length, duration: 1, packetKey: "0", start: () => {}, pause: () => {}, goTo: () => {}, changeSpeed: () => {} };
  return renderToStaticMarkup(<TrafficPlayer journeys={[]} selectedJourneyID="web" onSelectJourney={() => {}} flow={f} playback={playback} labelForNode={(id) => names[id] ?? id} onClose={() => {}} onFocus={() => {}} busy={false} />);
};
const lost = flow({ Flows: false, NotAssessable: true, BlockedAt: "subnet_a", BlockedReason: "subnet_a is lost and app relies on it; how much of this traffic still gets through is not worked out" });

describe("the replay of a journey", () => {
  it("says a journey could not be checked even when every hop it can show was allowed", () => {
    for (const index of [0, 1]) expect(show(lost, index)).toContain("Could not check: subnet_a is lost and app relies on it");
    expect(show(lost, 1)).toContain("Replay complete");
  });
  it("does not end a stopped journey on 'Replay complete' alone", () => {
    const denied = flow({ Flows: false, BlockedAt: "app", BlockedReason: "Blocked at app (security_group): no rule matched", Hops: [hop({ Allowed: false, Reason: "Blocked at app (security_group): no rule matched" })] });
    expect(show(denied, 1)).toContain("Does not flow: Blocked at app (security_group): no rule matched");
    expect(show(denied).match(/no rule matched/g)).toHaveLength(1); // on the hop itself, the reason is given once
    expect(show({ ...denied, Degraded: true, DegradedVia: "read replica" }, 1)).toContain("The declared fallback flows: read replica");
  });
  it("adds nothing to a journey that flows", () => {
    for (const index of [0, 1]) expect(show(flow(), index)).not.toMatch(/Could not check|Does not flow/);
  });
  it("says why there is nothing to replay", () => {
    const m = show(flow({ Flows: false, BlockedAt: "lb", BlockedReason: "component lb is unreachable under the declared fault", Hops: null }));
    expect(m).toContain("No traffic hops returned.");
    expect(m).toContain("Does not flow: component lb is unreachable under the declared fault");
    expect(show(flow({ Flows: false, NotAssessable: true, BlockedReason: "unknown zone", Hops: null }))).toContain("Could not check: unknown zone");
  });
  it("calls a step undecided when one branch was and the rest were denied, and still shows the deny", () => {
    const m = show(flow({ Flows: false, NotAssessable: true, BlockedAt: "fn", BlockedReason: "no traffic model", Hops: [hop({ Allowed: false, Reason: "no rule matched" }), hop({ To: "fn", Allowed: false, NotAssessable: true, Reason: "no traffic model" })] }));
    expect(m).toContain("Could not check hop 1 of 1");
    expect(m).toContain("no rule matched");
    expect(m).toContain("Could not check: no traffic model");
  });
});
