import { useEffect, useId, useRef, useState } from "react";

export interface MoreAction {
  testID: string;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  // For something that is shown or hidden.
  on?: boolean;
  // It begins a new group.
  apart?: boolean;
}

// The tools that are not needed all the time. Arrow keys move, Escape closes and goes back to the button. The menu of the
// project (ProjectBar.tsx) is another one of these.
export function MoreMenu({ actions, testID = "more-tools", name = "More tools", className = "", children = "More" }: {
  actions: MoreAction[]; testID?: string; name?: string; className?: string; children?: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const id = useId();
  const items = () => [...root.current?.querySelectorAll<HTMLButtonElement>("[role^=menuitem]") ?? []];
  const move = (to: number) => { const all = items(); all.at(to % all.length)?.focus(); };

  useEffect(() => {
    if (!open) return;
    items()[0]?.focus();
    const outside = (e: PointerEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);

  return <div className={`more-menu ${className}`} ref={root} onBlur={(e) => { if (e.relatedTarget && !root.current?.contains(e.relatedTarget)) setOpen(false); }}
    onKeyDown={(e) => {
      if (!open) return;
      const at = items().indexOf(document.activeElement as HTMLButtonElement);
      const keys: Record<string, () => void> = { ArrowDown: () => move(at + 1), ArrowUp: () => move(at - 1), Home: () => move(0), End: () => move(-1), Escape: () => { setOpen(false); button.current?.focus(); } };
      const act = keys[e.key];
      if (act) { e.preventDefault(); act(); }
    }}>
    <button ref={button} data-testid={testID} aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen((v) => !v)}>{children} <span aria-hidden>▾</span></button>
    {open && <div role="menu" id={id} aria-label={name} className="more-menu-items">
      {actions.map((a) => <button key={a.testID} data-testid={a.testID} tabIndex={-1} aria-disabled={a.disabled || undefined} data-apart={a.apart}
        {...(a.on === undefined ? { role: "menuitem" } : { role: "menuitemcheckbox", "aria-checked": a.on })}
        onClick={() => { if (a.disabled) return; setOpen(false); button.current?.focus(); a.onSelect(); }}>{a.label}{a.on && <span aria-hidden>✓</span>}</button>)}
    </div>}
  </div>;
}
