import { useEffect, useLayoutEffect, useRef } from "react";
import { LineUpButtons } from "./LineUpButtons";
import type { Lining } from "./lineUp";
import { KEY } from "./useParts";
import "./canvasTools.css";

interface Props {
  at: { x: number; y: number };
  count: number;
  name: string; // of the one part, or how many there are
  onDuplicate: () => void;
  onSettings: () => void;
  onDelete: () => void;
  onLine: (how: Lining) => void;
  onClose: (goBack?: boolean) => void;
}

// The menu of a part, or of several. The arrow keys move through it, Escape closes it and goes back to the part.
export function PartsMenu({ at, count, name, onDuplicate, onSettings, onDelete, onLine, onClose }: Props) {
  const root = useRef<HTMLDivElement>(null);
  const items = () => [...root.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? []];
  const close = useRef(onClose);
  useEffect(() => { close.current = onClose; });
  // It opens at the pointer, and further in when the window ends there.
  useLayoutEffect(() => {
    const menu = root.current!, r = menu.getBoundingClientRect();
    menu.style.left = `${Math.max(8, Math.min(at.x, innerWidth - r.width - 8))}px`;
    menu.style.top = `${Math.max(8, Math.min(at.y, innerHeight - r.height - 8))}px`;
    items()[0]?.focus({ preventScroll: true });
  }, [at.x, at.y]);
  useEffect(() => {
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node)) close.current(); };
    const gone = () => close.current();
    document.addEventListener("pointerdown", away, true);
    document.addEventListener("wheel", away, true);
    window.addEventListener("blur", gone);
    return () => { document.removeEventListener("pointerdown", away, true); document.removeEventListener("wheel", away, true); window.removeEventListener("blur", gone); };
  }, []);

  const go = (to: number) => { const all = items(); all.at(to % all.length)?.focus(); };
  const act = (what: () => void, goBack = false) => () => { onClose(goBack); what(); };
  return <div ref={root} role="menu" aria-label={name} className="more-menu-items parts-menu" data-testid="parts-menu"
    onContextMenu={(e) => e.preventDefault()}
    onKeyDown={(e) => {
      const here = items().indexOf(document.activeElement as HTMLElement);
      const keys: Record<string, () => void> = { ArrowDown: () => go(here + 1), ArrowRight: () => go(here + 1), ArrowUp: () => go(here - 1), ArrowLeft: () => go(here - 1), Home: () => go(0), End: () => go(-1),
        Escape: () => onClose(true), Tab: () => onClose(true), Delete: act(onDelete), Backspace: act(onDelete) };
      const does = (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "d" ? act(onDuplicate) : keys[e.key];
      e.stopPropagation(); // the keys of the drawing rest while the menu is open
      if (does) { e.preventDefault(); does(); }
    }}>
    <button role="menuitem" tabIndex={-1} onClick={act(onDuplicate)}>Duplicate <kbd aria-hidden>{KEY.command}D</kbd></button>
    {count === 1 && <button role="menuitem" tabIndex={-1} onClick={act(onSettings)}>Settings</button>}
    <button role="menuitem" tabIndex={-1} className="danger-action" onClick={act(onDelete)}>Delete <kbd aria-hidden>{KEY.remove}</kbd></button>
    {count > 1 && <div role="group" aria-label="Align" className="parts-menu-align"><LineUpButtons count={count} role="menuitem" onLine={(how) => act(() => onLine(how), true)()} /></div>}
  </div>;
}
