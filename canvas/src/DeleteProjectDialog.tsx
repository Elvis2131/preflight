import { useState } from "react";
import { dropCopies } from "./projectSaver";
import { deleteProject, NoSuchProject } from "./projects";
import { whyNot } from "./projectStart";
import { useDialog } from "./useDialog";
import { browserStorage } from "./useProjectSaving";

// Asked once, with the project's name.
export function DeleteProjectDialog({ id, name, onDeleted, onClose }: { id: string; name: string; onDeleted: () => void; onClose: () => void }) {
  const dialog = useDialog();
  const [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null);
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await deleteProject(id).catch((e) => { if (!(e instanceof NoSuchProject)) throw e; });
      dropCopies(browserStorage(), id);
      onDeleted();
    } catch (e) {
      setError(whyNot(e));
      setBusy(false);
    }
  };
  return <dialog ref={dialog} className="template-confirmation" aria-labelledby="delete-project-title" onCancel={(e) => { e.preventDefault(); if (!busy) onClose(); }}>
    <h2 id="delete-project-title">Delete “{name}”?</h2>
    <p>The drawing goes, with its tests, reports and saved scenarios. This can't be undone. To keep the drawing, save it as a file first.</p>
    {error && <p role="alert" className="notice-error">{error}</p>}
    <div className="template-confirmation-actions">
      <button autoFocus disabled={busy} onClick={onClose}>Keep it</button>
      <button className="danger-action" disabled={busy} onClick={() => void remove()}>{busy ? "Deleting…" : "Delete project"}</button>
    </div>
  </dialog>;
}
