import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { DesignFix, RuleHint } from "./api";
import { NetworkHelpContext, hintAt, hintFixes } from "./networkHelp";
import { RuleHintNote } from "./RuleHintNote";

const fix: DesignFix = { label: "Use 65535", says: "Rule 100 goes to port 65535.", change: { replace_nodes: [], add_nodes: [], add_edges: [], remove_edges: [] } };
const hint = (more: Partial<RuleHint> = {}): RuleHint => ({ node_id: "acl", rule: 1, field: "to_port", typed: "65353", says: "Did you mean 65535?", fix, source: null, provenance: { kind: "derived", source: "core" }, ...more });
const shown = (hints: RuleHint[], value: number | undefined) => renderToStaticMarkup(<NetworkHelpContext value={{ problems: [], hints, ranges: new Map(), regions: [], onFix: () => {}, onAddSubnet: () => {}, onAddZone: () => {} }}><RuleHintNote id="acl" rule={1} field="to_port" value={value} /></NetworkHelpContext>)
  .replace(/<[^>]+>/g, "|").replace(/\|+/g, "|");

describe("a question about a field of a rule", () => {
  it("stands at its field, with the button that puts the answer in", () => {
    expect(shown([hint()], 65353)).toBe("|Did you mean 65535?|Use 65535|");
  });

  it("has no button when nobody can tell what is meant", () => {
    expect(shown([hint({ says: "Each number goes from 0 to 255.", fix: null })], 65353)).toBe("|Each number goes from 0 to 255.|");
  });

  it("is gone as soon as the field says something else", () => {
    expect(shown([hint()], 6535)).toBe("|");
    expect(shown([hint()], undefined)).toBe("|");
  });

  it("is only for its own part, rule and field", () => {
    expect(hintAt([hint()], "other", 1, "to_port", 65353)).toBeUndefined();
    expect(hintAt([hint()], "acl", 0, "to_port", 65353)).toBeUndefined();
    expect(hintAt([hint()], "acl", 1, "cidr_block", "65353")).toBeUndefined();
    expect(hintAt([hint({ field: "cidr_block", typed: "0.0.0/0" })], "acl", 1, "cidr_block", " 0.0.0/0 ")?.typed).toBe("0.0.0/0");
  });

  it("gives each repair a name of its own", () => {
    expect(hintFixes([hint(), hint({ rule: 2, fix: null })])).toEqual([{ id: "acl 1 to_port", fixes: [fix] }, { id: "acl 2 to_port", fixes: [] }]);
  });
});
