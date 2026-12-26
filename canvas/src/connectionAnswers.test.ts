import { describe, expect, it } from "vitest";
import type { ConnectionVerdict, DerivedConnection } from "./api";
import { answersKey, arrowMark, countMarks, hasAnswers } from "./connectionAnswers";
import type { CanvasDocument } from "./types";

const answer = (verdict: ConnectionVerdict | string, accepted_by?: string) => ({ edge_id: "e", from: "a", to: "b", finding_id: "f", check: { verdict, reason: "r" },
  ...(accepted_by ? { accepted: { accepted_by } } : {}) }) as unknown as DerivedConnection;

describe("what an arrow shows while drawing", () => {
  it("shows a warning, a refusal and a missing answer, and nothing else", () => {
    expect(arrowMark(answer("no_documented_path"), "ready")).toMatchObject({ kind: "warning", text: "Undocumented", name: "No documented way" });
    expect(arrowMark(answer("not_supported"), "ready")).toMatchObject({ kind: "refused", text: "Not supported" });
    expect(arrowMark(answer("not_assessable"), "ready")).toEqual({ kind: "unchecked", text: "?", name: "Couldn't check" });
    expect(arrowMark(answer("possible"), "ready")).toBeUndefined();
    expect(arrowMark(answer("not_traffic"), "ready")).toBeUndefined();
  });

  it("keeps an accepted warning visible, with who accepted it", () => {
    expect(arrowMark(answer("no_documented_path", "Ada"), "ready")).toEqual({ kind: "accepted", text: "Accepted", name: "No documented way (accepted by Ada)" });
  });

  it("never leaves an arrow clean when there is no answer for it", () => {
    expect(arrowMark(undefined, "ready")).toMatchObject({ kind: "unchecked", name: "Couldn't check just now" });
    expect(arrowMark(answer("possible"), "failed")).toMatchObject({ kind: "unchecked", name: "Couldn't check just now" });
    expect(arrowMark(answer("possible"), "checking")).toMatchObject({ kind: "checking" });
    expect(arrowMark(answer("something new"), "ready")).toMatchObject({ kind: "unchecked", name: "Couldn't check" });
  });

  it("counts them, problems first", () => {
    const mark = (v: string, by?: string) => arrowMark(answer(v, by), "ready");
    const counts = countMarks([{ id: "1", mark: mark("not_assessable") }, { id: "2", mark: mark("no_documented_path") }, { id: "3", mark: mark("possible") },
      { id: "4", mark: mark("no_documented_path") }, { id: "5", mark: mark("not_supported") }, { id: "6", mark: mark("no_documented_path", "Ada") }]);
    expect(counts.map((c) => [c.text, c.ids])).toEqual([["1 not supported", ["5"]], ["2 warnings", ["2", "4"]], ["1 not checked", ["1"]], ["1 accepted", ["6"]]]);
    expect(countMarks([{ id: "1", mark: mark("no_documented_path") }])[0].text).toBe("1 warning");
    expect(countMarks([{ id: "1" }])).toEqual([]);
  });
});

describe("a reply without answers", () => {
  it("counts as no reply, so that every arrow says it was not checked", () => {
    expect(hasAnswers({ subnets: [] })).toBe(false);
    expect(hasAnswers({ subnets: [], connections: null })).toBe(false);
    expect(hasAnswers({ subnets: [], connections: [] })).toBe(true);
  });
});

describe("which drawing the answers belong to", () => {
  const doc = (label: string, engine?: string): CanvasDocument => ({ nodes: [{ id: "a", type: "managed_database", label, capability: {}, ...(engine ? { service_settings: { engine } } : {}) }], edges: [] });
  it("is the same after a rename and another one after anything else", () => {
    expect(answersKey(doc("Orders"))).toBe(answersKey(doc("Customers")));
    expect(answersKey(doc("Orders"))).not.toBe(answersKey(doc("Orders", "oracle")));
  });
});
