import { useLayoutEffect, useRef } from "react";

// A button that is off while something runs loses the keyboard. This gives it back when the run ends, unless the person
// has gone somewhere else in the meantime.
export function useFocusAfter(busy: boolean) {
  const before = useRef<Element | null>(null);
  useLayoutEffect(() => {
    if (busy) { before.current = document.activeElement; return; }
    if (document.activeElement === document.body) (before.current as HTMLElement | null)?.focus({ preventScroll: true });
    before.current = null;
  }, [busy]);
}
