import { expect, it } from "vitest";
import { keeper, steady } from "./steady";

const card = (id: string, x = 0, more: object = {}) => ({ id, position: { x, y: 0 }, data: { label: id, parts: ["one"], ...more } });

it("keeps the objects of what looks the same, and takes the new one of what changed", () => {
  const was = [card("a"), card("b"), card("c")];
  const now = [card("a"), card("b", 5), card("c", 0, { parts: ["two"] }), card("d")];
  const kept = steady(was, now);
  expect(kept).toEqual(now);
  expect(kept[0]).toBe(was[0]);
  expect(kept[1]).toBe(now[1]);
  expect(kept[2]).toBe(now[2]);
});

it("sees a field that came or went, also one without a value", () => {
  const was = [{ id: "a", mark: undefined as string | undefined }, { id: "b" }];
  const now = [{ id: "a" }, { id: "b", mark: "refused" }];
  expect(steady(was, now)).toEqual(now);
  expect("mark" in steady(was, now)[0]).toBe(false);
  expect(steady(was, now)[1]).toBe(now[1]);
});

it("keeps the list as well when nothing in it changed, and not when only the order did", () => {
  const was = [card("a"), card("b")];
  expect(steady(was, [card("a"), card("b")])).toBe(was);
  expect(steady(was, [card("b"), card("a")]).map((c) => c.id)).toEqual(["b", "a"]);
  expect(steady(was, [card("a")])).toHaveLength(1);
});

it("remembers the last list of each keeper", () => {
  const cards = keeper<ReturnType<typeof card>>(), others = keeper<ReturnType<typeof card>>(), first = cards([card("a")]);
  expect(cards([card("a")])).toBe(first);
  expect(others([card("a")])).not.toBe(first);
  expect(cards([card("a", 1)])[0].position.x).toBe(1);
});
