import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ScenarioResult } from "./api";
import { ScenarioOutcome, ScenarioResults } from "./SeveralFailures";

const result: ScenarioResult = { name: "lose db", faults: [], verdict: { state: "assessed", value: "unaffected" }, severed_paths: [], cascade: [], failed_journeys: [], degraded_journeys: [] };
const show = (over: Partial<ScenarioResult>) => renderToStaticMarkup(<ScenarioOutcome result={{ ...result, ...over }} labelForNode={(id) => id} />);

describe("a scenario's outcome in the Failure Lab", () => {
  it("puts traffic first and names the structural answer as connections only", () => {
    const m = show({ traffic: { state: "assessed", value: "all_journeys_broken" }, failed_journeys: ["web"] });
    expect(m.indexOf("The fault breaks every traffic path.")).toBeGreaterThan(-1);
    expect(m.indexOf("The fault breaks every traffic path.")).toBeLessThan(m.indexOf("Connections only: No data store loses its connection."));
  });
  it("says there is no traffic result when an older server sends none and lists no journey", () => {
    const m = show({});
    expect(m).toContain("No answer: the server did not say");
    expect(m).toContain('data-tone="unknown"');
    expect(m).not.toContain('data-tone="ok"');
  });
  it("leaves an older server's own journey lists to speak for themselves", () => {
    expect(show({ failed_journeys: ["web"] })).not.toContain("No answer: the server did not say");
  });
  it("gives a shared not-assessable reason once", () => {
    const na = { state: "not_assessable" as const, reason: "aws_lambda_function.fn is not in this design" };
    const m = show({ verdict: na, traffic: na });
    expect(m).toContain("Connections only: Couldn&#x27;t check. aws_lambda_function.fn is not in this design.");
    expect(m.split("fn is not in this design")).toHaveLength(2);
  });
});

describe("the results of the saved scenarios", () => {
  const names: Record<string, string> = { "aws_db_instance.main": "Orders database", "aws_lb.web": "Web balancer" };
  const journeys: Record<string, string> = { checkout: "Checkout" };
  const loseDB = [{ type: "node_loss", target: "aws_db_instance.main" }];
  const ran: ScenarioResult = { ...result, name: "bad day", faults: loseDB, traffic: { state: "assessed", value: "all_journeys_broken" }, failed_journeys: ["checkout"] };
  const list = (saved: { name: string; faults: typeof loseDB }[] | null, over: Partial<ScenarioResult> = {}) =>
    renderToStaticMarkup(<ScenarioResults results={[{ ...ran, ...over }]} saved={saved} labelForNode={(id) => names[id] ?? id} journeyLabel={(id) => journeys[id] ?? id} />);
  const main = (m: string) => m.replace(/<details[\s\S]*?<\/details>/g, "");

  it("shows a result while the scenario is still what was run", () => {
    const m = list([{ name: "bad day", faults: loseDB }]);
    expect(m).toContain("The fault breaks every traffic path.");
    expect(m).not.toContain("scenario-outdated");
  });
  it("marks a result out of date when the scenario was saved again with other faults", () => {
    const m = list([{ name: "bad day", faults: [{ type: "node_loss", target: "aws_lb.web" }] }]);
    expect(m).toContain('data-testid="scenario-outdated"');
    expect(m).toContain("This scenario has changed since it was run. Run it again.");
    expect(m).not.toContain("The fault breaks every traffic path.");
    expect(m).not.toContain("Broken by the fault");
  });
  it("marks a result whose scenario was deleted", () => {
    const m = list([]);
    expect(m).toContain("This scenario has been deleted.");
    expect(m).not.toContain("The fault breaks every traffic path.");
  });
  it("does not call anything changed or deleted when the saved list could not be read", () => {
    expect(list(null)).toContain("The fault breaks every traffic path.");
  });
  it("names what was run, the journeys and the components as the drawing does, with ids under Details", () => {
    const m = list([{ name: "bad day", faults: loseDB }], { verdict: { state: "not_assessable", reason: "no drawn path leads from an entry point to aws_db_instance.main" } });
    expect(main(m)).toContain("Orders database stops");
    expect(main(m)).toContain("Broken by the fault: Checkout");
    expect(main(m)).toContain("Couldn&#x27;t check. No drawn path leads from an entry point to Orders database.");
    expect(main(m)).not.toMatch(/aws_|not_assessable/);
    expect(m).toContain("<details");
    expect(m).toContain("aws_db_instance.main");
  });
});
