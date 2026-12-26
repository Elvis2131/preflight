import { useEffect, useRef, useState } from "react";

// Paste a saved design, or choose its file. The text goes to onOpen, which opens it or throws an Error that says why not.
export function OpenDesignDialog({ replaces, onOpen, onClose }: { replaces: boolean; onOpen: (text: string) => Promise<void>; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const element = dialog.current!, before = document.activeElement;
    element.showModal();
    return () => { element.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);

  const open = async () => {
    setBusy(true);
    setError(null);
    try {
      await onOpen(text);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return <dialog ref={dialog} className="template-confirmation open-design" aria-labelledby="open-design-title" onCancel={onClose}>
    <h2 id="open-design-title">Open a saved design</h2>
    <p>Choose a file you saved, or paste its text.{replaces && " It replaces what is on the canvas. You can undo that."}</p>
    <form onSubmit={(e) => { e.preventDefault(); void open(); }}>
      <label htmlFor="open-design-file">File</label>
      <input id="open-design-file" type="file" accept=".json,application/json" onChange={(e) => {
        const file = e.target.files?.[0];
        if (file) void file.text().then((t) => { setText(t); setError(null); });
      }} />
      <label htmlFor="open-design-text">Text</label>
      <textarea id="open-design-text" rows={9} spellCheck={false} value={text} aria-invalid={!!error} aria-describedby={error ? "open-design-error" : undefined}
        onChange={(e) => { setText(e.target.value); setError(null); }} />
      {error && <div id="open-design-error" role="alert" className="mode-error">{error}</div>}
      <div className="template-confirmation-actions">
        <button type="button" onClick={onClose}>Cancel</button>
        <button type="submit" className="primary-action" disabled={busy}>{busy ? "Opening…" : "Open design"}</button>
      </div>
    </form>
  </dialog>;
}
