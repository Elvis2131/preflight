// steady.ts: the page makes the list of cards and arrows again at every step of a drag. One that looks the same as
// before keeps its object, so that the browser only draws what changed, also when a design has hundreds of services.

export function alike(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== "object" || typeof b !== "object" || !a || !b || Array.isArray(a) !== Array.isArray(b)) return false;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((k) => k in b && alike(a[k as never], b[k as never]));
}

export function steady<T extends { id: string }>(was: T[], now: T[]): T[] {
  const old = new Map(was.map((item) => [item.id, item]));
  const kept = now.map((item) => { const before = old.get(item.id); return before && alike(before, item) ? before : item; });
  return kept.length === was.length && kept.every((item, i) => item === was[i]) ? was : kept;
}

// One for each list. It remembers the last list only to compare with.
export function keeper<T extends { id: string }>(): (now: T[]) => T[] {
  let last: T[] = [];
  return (now) => (last = steady(last, now));
}
