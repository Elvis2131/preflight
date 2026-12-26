import { expect, it } from "vitest";
// @ts-expect-error a plain script beside the browser specs
import { shard } from "../e2e/shard.mjs";

const specs = Object.keys(import.meta.glob("../e2e/[0-9][0-9]-*.mjs")).map((f) => f.slice("../e2e/".length)).sort();

it("runs every browser spec in exactly one part", () => {
  expect(specs.length).toBeGreaterThan(50);
  for (const of of [1, 2, 6, 80]) {
    const parts = Array.from({ length: of }, (_, i) => shard(specs, `${i + 1}/${of}`) as string[]);
    expect(parts.flat().sort()).toEqual(specs);
  }
});

it("refuses a part that does not exist, so that nothing is left out in silence", () => {
  for (const which of ["0/6", "7/6", "6", "a/b", ""]) expect(() => shard(specs, which)).toThrow(/E2E_SHARD/);
});
