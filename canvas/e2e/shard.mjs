// Deals the browser specs to parts that run at the same time and take about as long as each other. Every spec is in
// exactly one part, and the same specs always give the same parts.

// Minutes on GitHub's runner (run 51955611636, 2026-12-26). A spec that is not here took less than a minute. A wrong or
// missing number only makes the parts uneven.
const MINUTES = { "23": 4.3, "24": 4.6, "25": 9.2, "26": 9.8, "27": 4.7, "28": 2, "41": 2.5, "42": 1, "43": 1.6, "44-canvas": 1.9, "45-drawing": 1 };
const OTHER = 0.5;

const minutes = (spec) => Object.entries(MINUTES).find(([p]) => spec.startsWith(p))?.[1] ?? OTHER;

// These build in the local AWS or start containers.
export const needsDocker = (spec) => /^(2[3-689]|27|52)-/.test(spec);

export const longestFirst = (specs) => [...specs].sort((a, b) => minutes(b) - minutes(a) || (a < b ? -1 : 1));

export function shard(specs, which) {
  const [, part, of] = /^(\d+)\/(\d+)$/.exec(which) ?? [];
  if (!(+part >= 1 && +part <= +of)) throw new Error(`E2E_SHARD is "${which}". Write it as 2/6: the second of six parts.`);
  const parts = Array.from({ length: +of }, () => ({ specs: [], time: 0 }));
  // Each to the part with the least to do so far.
  for (const spec of longestFirst(specs)) {
    const least = parts.reduce((a, b) => (b.time < a.time ? b : a));
    least.specs.push(spec);
    least.time += minutes(spec);
  }
  return parts[+part - 1].specs.sort();
}
