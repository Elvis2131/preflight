import { expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LiveJourneysSection } from "./LiveJourneysSection";
import type { LiveJourney } from "./api";

const nothing = () => undefined;
const names: Record<string, string> = { "load_balancer-23": "Front door", "compute-25": "Server A" };
const report = [{ journeyId: "j", name: "Checkout", mismatches: 0, requestSent: true, timingLabel: "measured here", evidenceTier: "functional",
  hops: [{ from: "load_balancer-23", to: "compute-25", verdict: "agree", live: { status: "passed", reason: "It answered." }, static: {} }] }] as unknown as LiveJourney[];
const section = (ready: boolean) => renderToStaticMarkup(<LiveJourneysSection journeys={[{ id: "j", name: "Checkout" }]} ready={ready} nameOf={(id) => names[id] ?? id} busy={false} report={report} error={null} onRun={nothing} onJumpToNode={nothing} />);

it("names the services of a step by their labels", () => {
  expect(section(true)).toContain("Front door → Server A");
  expect(section(true)).toContain('aria-label="Show Server A on the drawing"');
});
it("asks to wait only while a build is running", () => {
  expect(section(true)).not.toContain("Wait until the build is done.");
  expect(section(false)).toContain("Wait until the build is done.");
});
