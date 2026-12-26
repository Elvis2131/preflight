import type { Lining } from "./lineUp";

// The signs for lining up: a line, and what stands at it. The last two are three parts with the same gaps.
const SIGNS: [Lining, string, string][] = [
  ["left", "Align left", "M3 2v14 M6 5h9v3H6z M6 11h5v3H6z"],
  ["middle", "Align middle", "M9 2v14 M4 5h10v3H4z M6 11h6v3H6z"],
  ["right", "Align right", "M15 2v14 M3 5h9v3H3z M7 11h5v3H7z"],
  ["top", "Align top", "M2 3h14 M5 6h3v9H5z M11 6h3v5h-3z"],
  ["centre", "Align centre", "M2 9h14 M5 4h3v10H5z M11 6h3v6h-3z"],
  ["bottom", "Align bottom", "M2 15h14 M5 3h3v9H5z M11 7h3v5h-3z"],
  ["across", "Same gaps across", "M2 5h3v8H2z M7.5 5h3v8h-3z M13 5h3v8h-3z"],
  ["down", "Same gaps down", "M5 2h8v3H5z M5 7.5h8v3H5z M5 13h8v3H5z"],
];

// role: in a menu each is an item of it.
export function LineUpButtons({ count, onLine, role }: { count: number; onLine: (how: Lining) => void; role?: "menuitem" }) {
  return SIGNS.map(([how, name, path]) => {
    const few = (how === "across" || how === "down") && count < 3;
    return <button key={how} role={role} tabIndex={role ? -1 : undefined} className="icon-action quiet-action" aria-label={name} title={few ? `${name}: pick three parts or more` : name}
      aria-disabled={few || undefined} onClick={() => { if (!few) onLine(how); }}>
      <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinejoin="round" aria-hidden><path d={path} /></svg>
    </button>;
  });
}
