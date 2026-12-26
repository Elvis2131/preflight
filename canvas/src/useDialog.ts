import { useEffect, useRef } from "react";

// useDialog opens a <dialog> over the page while the component is there, and gives the focus back when it goes.
export function useDialog() {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current!, before = document.activeElement;
    element.showModal();
    return () => { element.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);
  return dialog;
}
