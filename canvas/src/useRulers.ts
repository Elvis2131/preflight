import { useState } from "react";
import type { Axis, Line } from "./snapping";

// The rulers and the lines that were pulled out of them. They are a way to look at the drawing: nothing here is in the
// design or in a file. Whether the rulers are shown is remembered in this browser, the lines last as long as the page.

const CHOICE = "preflight-rulers";
let nextLine = 1;

// With and without the network the parts lie elsewhere, so each of the two drawings has lines of its own, and a new
// design begins with none.
interface Kept extends Line { network: boolean; design: number }

export function useRulers(network: boolean, design: number) {
  const [shown, setShown] = useState(() => { try { return localStorage.getItem(CHOICE) !== "off"; } catch { return true; } });
  const [all, setAll] = useState<Kept[]>([]);
  // The line that is held or has the keys. The ruler says where it is. out: it goes when it is let go here.
  const [active, setActive] = useState<{ id: string; out: boolean } | null>(null);
  const toggle = () => {
    try { localStorage.setItem(CHOICE, shown ? "off" : "on"); } catch { /* the choice then lasts as long as the page */ }
    setShown(!shown);
  };
  return {
    shown, toggle, active, setActive,
    // A line that cannot be seen holds nothing.
    lines: shown ? all.filter((l) => l.network === network && l.design === design) : [],
    add: (axis: Axis, at: number): string => {
      const id = `line-${nextLine++}`;
      setAll((now) => [...now.filter((l) => l.design === design), { id, axis, at, network, design }]);
      return id;
    },
    move: (id: string, at: number) => setAll((now) => now.map((l) => l.id === id ? { ...l, at } : l)),
    remove: (id: string) => setAll((now) => now.filter((l) => l.id !== id)),
  };
}
export type RulersState = ReturnType<typeof useRulers>;
