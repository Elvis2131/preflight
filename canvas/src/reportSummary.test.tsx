import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { Report } from "./api";
import { ReportSummary } from "./ReportView";

const price = (Decision: string, NodeID: string) => ({ NodeID, Decision, Reason: Decision === "priced" ? "" : "No price", Currency: "USD", MonthlyAmount: 30, Region: "", RegionSource: "", SourceURL: null });
const report = (over: object = {}, components = [price("priced", "web")], unpriced = 1) => ({
  session_id: "s", version_number: 2,
  executive_summary: { nfr_evaluated_count: 0, nfr_not_evaluated_count: 0, compliance_catalog_counts: { pci_dss: { Assessable: 1, Partial: 6, NotAssessable: 12 } } },
  failure_modes: { available: true, findings: [{ id: "finding.az_loss.eu-west-1a", title: "AZ loss: eu-west-1a", outcome: { state: "assessed", value: "satisfied" } }] },
  traffic: { available: false, unavailable_reason: "No traffic path is declared." },
  cost: { available: true, disclaimer: "not a bill", report: { SnapshotID: "", Currency: "USD", PricedTotal: components.reduce((sum, c) => sum + (c.Decision === "priced" ? c.MonthlyAmount : 0), 0), UnpricedCount: unpriced, Components: components } },
  delta: [], assumptions: [], ...over,
}) as unknown as Report;
const shown = (r: Report) => renderToStaticMarkup(<ReportSummary report={r} nameOf={(id) => id} journeyName={(id) => id} earlier={() => []} />);

describe("one version of the report", () => {
  it("starts with what was checked in this design, and folds away what is the same for every design", () => {
    const page = shown(report());
    expect(page.indexOf("What was checked")).toBeGreaterThan(-1);
    expect(page.indexOf("What was checked")).toBeLessThan(page.indexOf("How much of each standard can be checked from a drawing"));
    expect(page).toMatch(/<details[^>]*><summary>How much of each standard can be checked from a drawing<\/summary>/);
  });
  it("counts the targets only when there are any", () => {
    expect(shown(report())).not.toContain("Targets you set");
    const some = report();
    some.executive_summary.nfr_not_evaluated_count = 2;
    expect(shown(some)).toContain("Targets you set: 0 checked, 2 not checked");
  });
  it("gives no total when nothing in it has a price, because 0.00 reads as free", () => {
    const none = shown(report({}, [price("unpriced", "web"), price("no_charge", "vpc")], 1));
    expect(none).toContain("There is no total: no part that costs something has a price here.");
    expect(none).not.toContain("0.00");
    expect(shown(report())).toContain("Priced total: USD 30.00 a month");
    expect(shown(report({}, [price("no_charge", "vpc")], 0))).toContain("Priced total: USD 0.00 a month");
  });
  it("compares with the version before only when there is one", () => {
    expect(shown(report())).toContain("Every check has the same answer as before.");
    expect(shown(report({ version_number: 1 }))).not.toContain("Changes since the version before");
  });
});
