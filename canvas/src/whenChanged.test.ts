import { expect, it } from "vitest";
import { sinceThen } from "./whenChanged";

it("says when, the way people do", () => {
  const now = new Date(2026, 2, 10, 15, 30), at = (...d: [number, number, number, number, number]) => sinceThen(new Date(...d).toISOString(), now);
  expect(at(2026, 2, 10, 15, 30)).toBe("Changed just now");
  expect(sinceThen(new Date(now.getTime() + 5000).toISOString(), now)).toBe("Changed just now"); // a clock that runs ahead
  expect(at(2026, 2, 10, 15, 29)).toBe("Changed 1 minute ago");
  expect(at(2026, 2, 10, 15, 1)).toBe("Changed 29 minutes ago");
  expect(at(2026, 2, 10, 9, 5)).toMatch(/^Changed today at .*0?9[:.]05/);
  expect(at(2026, 2, 9, 23, 59)).toMatch(/^Changed yesterday at /);
  expect(at(2026, 0, 3, 9, 5)).toMatch(/^Changed on .*3/);
  expect(at(2025, 0, 3, 9, 5)).toContain("2025");
  expect(sinceThen("no time", now)).toBe("");
});
