import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ScenarioResult } from "./api";
import { ScenarioOutcome } from "./FailureLab";

const result: ScenarioResult = { name: "lose db", faults: [], verdict: { state: "assessed", value: "unaffected" }, severed_paths: [], cascade: [], failed_journeys: [], degraded_journeys: [] };
const show = (over: Partial<ScenarioResult>) => renderToStaticMarkup(<ScenarioOutcome result={{ ...result, ...over }} />);

describe("a scenario's outcome in the Failure Lab", () => {
  it("puts traffic first and names the structural answer as connections only", () => {
    const m = show({ traffic: { state: "assessed", value: "all_journeys_broken" }, failed_journeys: ["web"] });
    expect(m.indexOf("The fault breaks every journey.")).toBeGreaterThan(-1);
    expect(m.indexOf("The fault breaks every journey.")).toBeLessThan(m.indexOf("Connections only: No data store loses its connection."));
  });
  it("says there is no traffic result when an older server sends none and lists no journey", () => {
    const m = show({});
    expect(m).toContain("No traffic result");
    expect(m).toContain('data-tone="unknown"');
    expect(m).not.toContain('data-tone="ok"');
  });
  it("leaves an older server's own journey lists to speak for themselves", () => {
    expect(show({ failed_journeys: ["web"] })).not.toContain("No traffic result");
  });
  it("gives a shared not-assessable reason once", () => {
    const na = { state: "not_assessable" as const, reason: "fn is not in this design" };
    const m = show({ verdict: na, traffic: na });
    expect(m).toContain("Connections only: Could not be checked. fn is not in this design");
    expect(m.split("fn is not in this design")).toHaveLength(2);
  });
});
