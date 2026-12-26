import { describe, expect, it } from "vitest";
import { changeWords, findingName, narrativeWords, statusWords } from "./findingWords";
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
  it("has a word for each status, and never reads an unknown one as met", () => {
    const words = (s: string) => statusWords(s, names);
    expect(["satisfied", "partial", "unsatisfied", "not_assessable", "no_documented_path", "not_supported"].map((s) => words(s).text)).toEqual(["Met", "Partly met", "Not met", "Couldn't check", "No documented way", "Not supported"]);
    expect(words("accepted")).toEqual({ text: "Warning accepted", tone: "warn" });
    expect(words("brand_new")).toEqual({ text: "Couldn't check", tone: "unknown" });
    expect(words("5 component(s) affected")).toEqual({ text: "5 components affected", tone: "neutral" });
    expect(words("1 component(s) affected").text).toBe("1 component affected");
  });
  it("names what a language model wrote about, findings and components alike", () => {
    expect(narrativeWords("finding.connection.write: aws_db_instance.db sends to aws_lb.web.", names, (id) => findingName(id, findings, names)))
      .toBe("No documented way: Orders database to Web balancer: Orders database sends to Web balancer.");
  });
  it("does not call a finding the server could not rank a change", () => {
    expect(["improvement", "regression", "new_risk", "resolved_risk", "unchanged", "not_assessable", "brand_new"].map((k) => changeWords(k).text))
      .toEqual(["Better", "Worse", "New risk", "Risk gone", "No change", "Can't be compared", "Can't be compared"]);
  });
  it("leaves out what only the authors of the server need", () => {
    expect(plainWords("no sizing declared for this component (PC-115) — cost_unknown, never a default")).toBe("no sizing declared for this component");
    expect(plainWords("no price row (ADR-006 amendment: the snapshot stores this only when it was fetched)")).toBe("no price row");
    expect(plainWords("rules along this journey's path would break it")).toBe("rules along this traffic path would break it");
  });
});
