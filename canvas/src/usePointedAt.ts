import { useEffect, useRef, useState } from "react";

// True while the mouse is on the arrow or the keyboard has reached it. React Flow owns the element that both go to.
export function usePointedAt() {
  const line = useRef<SVGGElement>(null);
  const [pointed, setPointed] = useState(false);
  useEffect(() => {
    const arrow = line.current?.closest(".react-flow__edge");
    if (!arrow) return;
    const on = () => setPointed(true), off = () => setPointed(false);
    const reached = () => setPointed(arrow.matches(":focus-visible"));
    const left = () => setPointed(arrow.matches(":focus-visible")); // the mouse goes, the keyboard stays
    arrow.addEventListener("pointerenter", on);
    arrow.addEventListener("pointerleave", left);
    arrow.addEventListener("focus", reached);
    arrow.addEventListener("blur", off);
    return () => {
      arrow.removeEventListener("pointerenter", on);
      arrow.removeEventListener("pointerleave", left);
      arrow.removeEventListener("focus", reached);
      arrow.removeEventListener("blur", off);
    };
  }, []);
  return { line, pointed };
}
