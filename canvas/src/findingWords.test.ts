import { describe, expect, it } from "vitest";
import { changeWords, earlierFindings, findingName, narrativeWords, nothingToSay, statusWords, whyNotMet } from "./findingWords";
import { plainWords } from "./simulationLabels";

const names = (id: string) => ({ "aws_db_instance.db": "Orders database", "aws_lb.web": "Web balancer", '"web"': '"Checkout"' })[id] ?? id;

describe("what the server found, in words", () => {
  const findings = [
    { id: "finding.compliance.rds-storage-encryption.aws_db_instance.db", title: "RDS storage encryption at rest", dimensions: { affected_components: ["aws_db_instance.db"] } },
    { id: "finding.connection.write", title: "No documented way: aws_db_instance.db to aws_lb.web", dimensions: { affected_components: ["aws_db_instance.db"] } },
    { id: "finding.resilience.configuration-blast-surface.web", title: 'Journey "web": configuration blast surface', dimensions: { affected_components: ["aws_lb.web", "aws_db_instance.db"] } },
  ];
  it("names a finding by its title and the service it is about, never by its id", () => {
    expect(findingName(findings[0].id, findings, names)).toBe("RDS storage encryption at rest: Orders database");
    expect(findingName(findings[1].id, findings, names)).toBe("No documented way: Orders database to Web balancer");
    expect(findingName(findings[2].id, findings, names)).toBe('Traffic path "Checkout": configuration blast surface');
    expect(findingName("finding.cost.budget-compliance", findings, names)).toBe("Cost budget compliance");
  });
  it("names a check that is gone by its title in the version before", () => {
    const versions = [{ version_number: 1, findings: [{ id: findings[1].id, title: "an older title" }] }, { version_number: 3, findings: [{ id: findings[1].id, title: "a later title" }] }, { version_number: 2, findings }];
    expect(findingName(findings[1].id, earlierFindings(versions, 3), names)).toBe("No documented way: Orders database to Web balancer");
    expect(earlierFindings(versions, 1)).toEqual([]);
    expect(earlierFindings([{ version_number: 1 }], 2)).toEqual([]);
  });
  it("has a word for each status, and never reads an unknown one as met", () => {
    const words = (s: string) => statusWords(s, names);
    expect(["satisfied", "partial", "unsatisfied", "not_assessable", "no_documented_path", "not_supported"].map((s) => words(s).text)).toEqual(["Met", "Partly met", "Not met", "Couldn't check", "No documented way", "Not supported"]);
    expect(words("accepted")).toEqual({ text: "Warning accepted", tone: "warn" });
    expect(words("brand_new")).toEqual({ text: "Couldn't check", tone: "unknown" });
    expect(words("5 component(s) affected")).toEqual({ text: "5 services affected", tone: "neutral" });
    expect(words("1 component(s) affected").text).toBe("1 service affected");
  });
  it("gives the server's reason for an answer that asks for work, in the drawing's names, and none for one that does not", () => {
    const with_ = (value: string) => ({ outcome: { state: "assessed", value }, dimensions: {}, evidence: [{ description: "losing one zone cuts off aws_db_instance.db. Put a gateway in each zone" }] });
    expect(whyNotMet(with_("unsatisfied"), names)).toBe("losing one zone cuts off Orders database. Put a gateway in each zone");
    expect(whyNotMet({ ...with_("no_documented_path"), dimensions: { gap: "aws_db_instance.db cannot write to it" } }, names)).toBe("Orders database cannot write to it");
    expect(whyNotMet(with_("satisfied"), names)).toBe("");
    expect(whyNotMet(with_("5 component(s) affected"), names)).toBe("");
    expect(whyNotMet({ ...with_("unsatisfied"), evidence: undefined }, names)).toBe("");
  });
  it("names what a language model wrote about, findings and components alike", () => {
    expect(narrativeWords("finding.connection.write: aws_db_instance.db sends to aws_lb.web.", names, (id) => findingName(id, findings, names)))
      .toBe("No documented way: Orders database to Web balancer: Orders database sends to Web balancer.");
  });
  it("does not call a finding the server could not rank a change", () => {
    expect(["improvement", "regression", "new_risk", "resolved_risk", "unchanged", "not_assessable", "brand_new"].map((k) => changeWords(k).text))
      .toEqual(["Better", "Worse", "New risk", "Risk gone", "No change", "Can't be compared", "Can't be compared"]);
  });
  it("has nothing to say about two answers that read the same and that the server did not rank", () => {
    const same = { kind: "not_assessable", old_status: "not_assessable", new_status: "not_assessable" };
    expect(nothingToSay(same)).toBe(true);
    expect(nothingToSay({ ...same, new_status: "satisfied" })).toBe(false);
    expect(nothingToSay({ kind: "not_assessable", new_status: "not_assessable" })).toBe(false);
    // What the server did rank is always shown.
    expect(nothingToSay({ kind: "regression", old_status: "partial", new_status: "partial" })).toBe(false);
  });
  it("leaves out what only the authors of the server need", () => {
    expect(plainWords("no sizing declared for this component (PC-115) — cost_unknown, never a default")).toBe("no sizing declared for this service");
    expect(plainWords("no price row (ADR-006 amendment: the snapshot stores this only when it was fetched)")).toBe("no price row");
    expect(plainWords("rules along this journey's path would break it")).toBe("rules along this traffic path would break it");
  });
});
