import { useState } from "react";
import { useDialog } from "./useDialog";

// Choose the file of a saved design, which opens it, or paste its text. The text goes to onOpen, which opens it or throws
// an Error that says why not. The text of a file that can't be opened stays in the field, to be corrected.
export function OpenDesignDialog({ onOpen, onClose }: { onOpen: (text: string) => Promise<void>; onClose: () => void }) {
  const dialog = useDialog();
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const open = async (design: string) => {
    setBusy(true);
    setError(null);
    try {
      await onOpen(design);
      onClose();
    } catch (e) {
      setText(design);
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return <dialog ref={dialog} className="template-confirmation open-design" aria-labelledby="open-design-title" onCancel={onClose}>
    <h2 id="open-design-title">Open a file</h2>
    <p>Choose a file you saved, or paste its text. It opens as a project of its own.</p>
    <form onSubmit={(e) => { e.preventDefault(); void open(text); }}>
      <label htmlFor="open-design-file">File</label>
      <input id="open-design-file" type="file" disabled={busy} accept=".json,application/json" onChange={(e) => {
        const file = e.target.files?.[0];
        e.target.value = ""; // the same file can be chosen again after it was corrected
        if (file) void file.text().then(open);
      }} />
      <label htmlFor="open-design-text">Text</label>
      <textarea id="open-design-text" rows={9} spellCheck={false} value={text} aria-invalid={!!error} aria-describedby={error ? "open-design-error" : undefined}
        onChange={(e) => { setText(e.target.value); setError(null); }} />
      {error && <div id="open-design-error" role="alert" className="mode-error">{error}</div>}
      <div className="template-confirmation-actions">
        <button type="button" onClick={onClose}>Cancel</button>
        <button type="submit" className="primary-action" disabled={busy}>{busy ? "Opening…" : "Open"}</button>
      </div>
    </form>
  </dialog>;
}
