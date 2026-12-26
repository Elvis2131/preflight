import { useEffect, useRef, useState } from "react";
import { DeleteProjectDialog } from "./DeleteProjectDialog";
import { ProjectFields } from "./ProjectFields";
import { checkForm, detailsOf, projectFormOf, useFormAnswer } from "./projectForm";
import { moveRegion, type RegionMove } from "./projects";
import { whyNot } from "./projectStart";
import type { CanvasDocument } from "./types";
import { useDialog } from "./useDialog";
import type { WorkloadFormValue } from "./workloadModel";

export type ProjectField = "name" | "region";
type Details = ReturnType<typeof detailsOf>;
interface Moving { from: string; to: string; move: RegionMove }

// Project details: what was filled in when the project was made, to change. Another region says what is drawn in the old
// one, and moves it along unless the person leaves it. One press does all of it, and it can be undone.
export function ProjectDetails({ id, value, drawing, field = "name", onSave, onDeleted, onClose }: {
  id: string;
  value: WorkloadFormValue;
  drawing: () => CanvasDocument;
  field?: ProjectField;
  onSave: (details: Details, move: RegionMove["change"]["replace_nodes"]) => void;
  onDeleted: () => void;
  onClose: () => void;
}) {
  const dialog = useDialog();
  const [form, setForm] = useState(() => projectFormOf(value));
  const [before] = useState(() => projectFormOf(value).regions[0].region);
  const [answer, setAnswer] = useFormAnswer(form);
  const [asked, setAsked] = useState(false), [busy, setBusy] = useState(false), [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [moving, setMoving] = useState<Moving | null>(null);
  const [take, setTake] = useState(true);
  const to = form.regions[0].region.trim();
  useEffect(() => { dialog.current?.querySelector<HTMLElement>(field === "region" ? "#project-region-0" : "#project-name")?.focus(); }, [dialog, field]);

  // The drawing does not change while the dialog is open.
  const draws = useRef(drawing);
  useEffect(() => {
    if (!before || !to || before === to) return;
    let old = false;
    const wait = setTimeout(() => void moveRegion(draws.current(), before, to).then((move) => { if (!old) setMoving({ from: before, to, move }); }, () => undefined), 200);
    return () => { old = true; clearTimeout(wait); };
  }, [before, to]);
  const touched = moving?.to === to && before !== to && moving.move.says ? moving.move : null;

  const save = async () => {
    setAsked(true);
    setBusy(true);
    setError(null);
    try {
      const said = await checkForm(form);
      setAnswer(said);
      if (said.problems.size > 0) { requestAnimationFrame(() => dialog.current?.querySelector<HTMLElement>("[aria-invalid]")?.focus()); return; }
      // Asked again, so that what is done is what this region means and not the one before it.
      const move = before && before !== to && take ? (await moveRegion(draws.current(), before, to)).change.replace_nodes : [];
      onSave(detailsOf(form, value.networkRanges), move);
      onClose();
    } catch (e) {
      setError(whyNot(e));
    } finally {
      setBusy(false);
    }
  };

  return <dialog ref={dialog} className="template-confirmation project-details" aria-labelledby="project-details-title" onCancel={(e) => { if (e.target === dialog.current) onClose(); }}>
    <h2 id="project-details-title">Project details</h2>
    <form noValidate onSubmit={(e) => { e.preventDefault(); if (!busy) void save(); }}>
      <div className="project-details-fields"><ProjectFields form={form} onChange={setForm} answer={answer} asked={asked} more={!!(form.owner || form.criticality || form.regions.length > 1)}
        afterRegion={touched && <fieldset className="region-move" data-testid="region-move">
          <legend>{touched.says}</legend>
          {touched.change.replace_nodes.length > 0 && <>
            <label><input type="radio" name="move" checked={take} onChange={() => setTake(true)} /><span>Move them to {to}</span></label>
            <label><input type="radio" name="move" checked={!take} onChange={() => setTake(false)} /><span>Leave them where they are</span></label>
          </>}
          {(take || touched.change.replace_nodes.length === 0) && touched.stays.map((s) => <p key={s}>{s}</p>)}
        </fieldset>} />
        {error && <p className="notice-error" role="alert">{error}</p>}
      </div>
      <div className="template-confirmation-actions">
        <button type="button" className="danger-action quiet-action" onClick={() => setDeleting(true)}>Delete project</button>
        <button type="button" onClick={onClose}>Cancel</button>
        <button type="submit" className="primary-action" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
      </div>
    </form>
    {deleting && <DeleteProjectDialog id={id} name={value.name} onDeleted={onDeleted} onClose={() => setDeleting(false)} />}
  </dialog>;
}
