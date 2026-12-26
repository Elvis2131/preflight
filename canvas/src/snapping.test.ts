import { describe, expect, it } from "vitest";
import type { Rect } from "./containment";
import { snapTo, type Line, type Near, type Other } from "./snapping";

const card = (x: number, y: number, w = 220, h = 100): Rect => ({ x, y, w, h });
const cards = (...rects: Rect[]): Other[] => rects.map((r) => ({ r, kind: "card" }));
const near = (lines: Line[] = [], within = 6): Near => ({ within, area: { x: -5000, y: -5000, w: 10000, h: 10000 }, lines });
const always = () => true;
const snap = (part: Rect, others: Other[], at = near(), keeps: Parameters<typeof snapTo>[4] = always) => snapTo(part, "card", others, at, keeps);

describe("level with another part", () => {
  it.each([
    ["its left edge", card(4, 300), card(0, 0, 300), { x: -4, y: 0 }],
    ["its middle", card(37, 300), card(0, 0, 300), { x: 3, y: 0 }],
    ["its right edge", card(83, 300), card(0, 0, 300), { x: -3, y: 0 }],
    ["its top", card(600, 5), card(0, 0, 220, 200), { x: 0, y: -5 }],
    ["its bottom", card(600, 98), card(0, 0, 220, 200), { x: 0, y: 2 }],
    ["both at once", card(3, 305), card(0, 300, 220, 100), { x: -3, y: -5 }],
  ])("%s", (_, part, other, by) => expect(snap(part, cards(other)).by).toEqual(by));

  it("from 6 px on the screen away, whatever the zoom", () => {
    expect(snap(card(6, 300), cards(card(0, 0))).by.x).toBe(-6);
    expect(snap(card(7, 300), cards(card(0, 0))).by.x).toBe(0);
    expect(snap(card(11, 300), cards(card(0, 0)), near([], 12)).by.x).toBe(-11);
  });
  it("the nearest wins", () => expect(snap(card(4, 300), cards(card(0, 0), card(5, 800))).by.x).toBe(1));
  it("not with what is out of view", () => expect(snap(card(4, 300), cards(card(0, 0)), { ...near(), area: { x: -100, y: 200, w: 1000, h: 500 } }).by.x).toBe(0));
  it("in the middle of the box it is in, and not on its edges", () => {
    const box = [{ r: card(0, 0, 400, 300), kind: "box" }];
    expect(snap(card(3, 40), box).by).toEqual({ x: 0, y: 0 });
    expect(snap(card(87, 104), box).by).toEqual({ x: 3, y: -4 });
  });
  it("not on them either because another part has an edge there", () => {
    const boxes = [{ r: card(0, 400, 400, 300), kind: "box" }, { r: card(0, 0, 400, 300), kind: "box" }];
    expect(snap(card(4, 440), boxes).by.x).toBe(0);
    expect(snap(card(4, 440), [...boxes, ...cards(card(6, 800))]).by.x).toBe(2);
    expect(snap(card(-4, 440), boxes).by.x).toBe(0); // on its way in, a little of it is still outside
  });
});

describe("what is drawn", () => {
  it("one line through everything that is level, with the distance to the nearest", () => {
    const { levels, gaps } = snap(card(2, 400), cards(card(0, 0), card(0, 160), card(900, 700)));
    expect(levels).toEqual([{ axis: "x", at: 0, from: 0, to: 500, gap: [260, 400] }]);
    expect(gaps).toEqual([]);
  });
  it("two lines for two parts of which it is level with different sides", () => {
    const { levels } = snap(card(0, 400), cards(card(0, 0, 300), card(-80, 200, 300)));
    expect(levels.map((l) => l.at)).toEqual([0, 220]);
  });
  it("the middle of the box around it only when it is level with nothing else", () => {
    const box = { r: card(-100, -100, 420, 800), kind: "box" };
    expect(snap(card(0, 400), [box, ...cards(card(0, 0))]).levels.map((l) => l.at)).toEqual([0]);
    expect(snap(card(0, 400), [box]).levels.map((l) => l.at)).toEqual([110]);
  });
  it("nothing when nothing is near", () => expect(snap(card(40, 400), cards(card(0, 0, 230)))).toEqual({ by: { x: 0, y: 0 }, levels: [], gaps: [] }));
  it("a line that is level without snapping is drawn as well", () => expect(snap(card(0, 400), cards(card(0, 0))).levels).toHaveLength(1));
});

describe("the same gaps", () => {
  const row = cards(card(0, 0), card(260, 0)); // 40 apart
  it("after two, before two, and between two", () => {
    expect(snap(card(524, 20), row).by.x).toBe(-4);
    expect(snap(card(-257, 20), row).by.x).toBe(-3);
    expect(snap(card(263, 220), cards(card(0, 200), card(520, 200))).by.x).toBe(-3);
  });
  it("both gaps are shown with their size, and the number stands nowhere else", () => {
    const { by, levels, gaps } = snap(card(523, 2), row);
    expect(by).toEqual({ x: -3, y: -2 });
    expect(gaps).toEqual([{ axis: "x", from: 220, to: 260, at: 50 }, { axis: "x", from: 480, to: 520, at: 50 }]);
    expect(levels).toEqual([{ axis: "y", at: 0, from: 0, to: 740, gap: undefined }]);
  });
  it("down as well", () => {
    const { by, gaps } = snap(card(500, 285), cards(card(400, 0), card(400, 140)));
    expect(by.y).toBe(-5);
    expect(gaps.map((g) => g.to - g.from)).toEqual([40, 40]);
  });
  it("cards are compared with cards, and boxes with boxes", () => {
    const boxes: Other[] = [{ r: card(0, 0), kind: "box" }, { r: card(260, 0), kind: "card" }];
    expect(snap(card(524, 20), boxes).by.x).toBe(0);
  });
  it("only parts that lie in one row", () => expect(snap(card(524, 420), row).by.x).toBe(0));
});

describe("lines from the rulers", () => {
  it("a part snaps to them with its edges and its middle", () => {
    const at = near([{ id: "1", axis: "x", at: 100 }, { id: "2", axis: "y", at: 400 }]);
    expect(snap(card(103, 296), [], at).by).toEqual({ x: -3, y: 4 });
    expect(snap(card(-14, 100), [], at).by).toEqual({ x: 4, y: 0 });
  });
  it("and they win against a part that is as near", () => expect(snap(card(3, 300), cards(card(0, 0)), near([{ id: "1", axis: "x", at: 6 }])).by.x).toBe(3));
});

describe("never into another box", () => {
  it("the next best place is taken, on both axes, on one, or on none", () => {
    const other = cards(card(4, 304, 220, 100));
    const tried: string[] = [];
    const only = (ok: (by: { x: number; y: number }) => boolean) => snap(card(0, 300), other, near(), (by) => { tried.push(`${by.x},${by.y}`); return ok(by); }).by;
    expect(only(() => true)).toEqual({ x: 4, y: 4 });
    expect(only((by) => by.x === 0)).toEqual({ x: 0, y: 4 });
    expect(only((by) => by.y === 0)).toEqual({ x: 4, y: 0 });
    expect(only(() => false)).toEqual({ x: 0, y: 0 });
    expect(tried).toContain("4,4");
  });
});
