import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { DesignFix, DesignProblem } from "./api";
import { NetworkHelpContext } from "./networkHelp";
import { PartProblems } from "./PartProblems";

const fix = (label: string): DesignFix => ({ label, says: `What ${label} does.`, change: { replace_nodes: [], add_nodes: [], add_edges: [], remove_edges: [] } });
const problem = (more: Partial<DesignProblem>): DesignProblem => ({ id: "p", code: "x", level: "must_fix", about: ["entry"], arrows: [], title: "Title", why: "Why.", source: null, fixes: [fix("A"), fix("B"), fix("C")], provenance: { kind: "derived", source: "core" }, ...more });
const shown = (p: DesignProblem) => renderToStaticMarkup(<NetworkHelpContext value={{ problems: [p], ranges: new Map(), regions: [], onFix: () => {}, onAddSubnet: () => {}, onAddZone: () => {} }}><PartProblems id="entry" at="top" /></NetworkHelpContext>)
  .replace(/<[^>]+>/g, "|").replace(/\|+/g, "|");

describe("a problem in the settings of a part", () => {
  it("says what the best repair does, and offers one more", () => {
    expect(shown(problem({}))).toBe("|Title|Why.|What A does.|A|B|");
  });

  it("offers every way when only a person can choose, and says what each does", () => {
    expect(shown(problem({ choose: true }))).toBe("|Title|Why.|A: What A does.|B: What B does.|C: What C does.|A|B|C|");
  });
});
