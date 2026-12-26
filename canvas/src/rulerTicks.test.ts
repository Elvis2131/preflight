import { describe, expect, it } from "vitest";
import { fits, ticks } from "./rulerTicks";

describe("the marks of a ruler", () => {
  it("stand where the numbers are on the drawing", () => {
    const { numbers, marks } = ticks(120, 1, 400);
    expect(numbers).toEqual([{ at: 20, says: "-100" }, { at: 120, says: "0" }, { at: 220, says: "100" }, { at: 320, says: "200" }]);
    expect(marks.slice(0, 5)).toEqual([0, 40, 60, 80, 100]);
  });

  it.each([0.25, 0.4, 0.63, 0.9, 1, 1.3, 2])("at a zoom of %d are whole numbers, far enough apart to be read and close enough to be of use", (zoom) => {
    const { numbers } = ticks(33.4, zoom, 1200), apart = numbers.slice(1).map((n, i) => n.at - numbers[i].at);
    expect(numbers.every((n) => /^-?\d+$/.test(n.says) && Math.abs(Number(n.says) * zoom + 33.4 - n.at) < 0.001)).toBe(true);
    expect(Math.min(...apart)).toBeGreaterThanOrEqual(56 - 0.001);
    expect(Math.max(...apart)).toBeLessThanOrEqual(140.001);
  });

  it("no number is cut off at an end", () => {
    const { numbers } = ticks(0, 1, 1015), read = (level: boolean) => numbers.filter((n) => fits(n, 1015, level)).map((n) => n.says);
    expect([read(true)[0], read(true).at(-1)]).toEqual(["100", "900"]); // to the right of its mark
    expect([read(false)[0], read(false).at(-1)]).toEqual(["100", "1000"]); // upwards from its mark
  });

  it("are none outside of the ruler", () => {
    const { numbers, marks } = ticks(-1234.5, 0.7, 300);
    expect([...numbers.map((n) => n.at), ...marks].every((at) => at >= 0 && at <= 300)).toBe(true);
  });
});
