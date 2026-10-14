import { describe, expect, it } from "vitest";
import type { ReportLocalRun } from "./api";
import { hypothesisStatusText, locations, untestedCount } from "./reportLocalRun";

const h = (over: Partial<ReportLocalRun["hypotheses"][number]>) => ({ id: "h", node_id: "n", pattern: "p", title: "t", citations: [{ path: "a.py", start_line: 3, end_line: 3 }], status: "not_yet_confirmed", check_kind: "x", sent_run_id: "r", ...over });

describe("hypothesisStatusText", () => {
  it("never calls an untested or inconclusive hypothesis confirmed", () => {
    expect(hypothesisStatusText(h({}))).toBe("AI suspected — not yet confirmed (untested)");
    expect(hypothesisStatusText(h({ evidence: "the dependency never slowed" }))).toContain("inconclusive");
    expect(hypothesisStatusText(h({ status: "confirmed", evidence: "e" }))).toBe("Confirmed by a local test");
    expect(hypothesisStatusText(h({ status: "not_confirmed", evidence: "e" }))).toBe("Tested locally — not confirmed");
  });
});

describe("locations and untestedCount", () => {
  it("formats citations and counts what nobody tested", () => {
    expect(locations(h({ citations: [{ path: "a.py", start_line: 3, end_line: 3 }, { path: "b.py", start_line: 1, end_line: 9 }] }))).toBe("a.py:3, b.py:1-9");
    expect(untestedCount({ hypotheses: [h({}), h({ status: "confirmed" }), h({})] } as unknown as ReportLocalRun)).toBe(2);
  });
});
