import { useState } from "react";
import type { FormAnswer, ProjectForm } from "./projectForm";
import { useRegions } from "./useRegions";
import { Field, TierSelect, type ControlProps } from "./workloadFields";

// The fields of a project, the same on the New project page and in Project details. All that is needed is a name and a
// region. What is folded says what it is good for, and nothing is asked that changes nothing.
export function ProjectFields({ form, onChange, answer, asked, more, afterRegion }: {
  form: ProjectForm;
  onChange: (form: ProjectForm) => void;
  answer: FormAnswer;
  asked: boolean; // somebody pressed the button, so everything that is missing is said
  more: boolean; // the fold is open from the start
  afterRegion?: React.ReactNode; // what a change of region means
}) {
  // A field that nobody has left yet is not wrong yet, and an empty one only when the button was pressed: a line that
  // appears while something else is being pressed would move that away from under the pointer.
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set());
  const leave = (field: string, value: string) => { if (value && !left.has(field)) setLeft(new Set(left).add(field)); };
  const problem = (field: string) => asked || left.has(field) ? answer.problems.get(field) : undefined;
  const set = (patch: Partial<ProjectForm>) => onChange({ ...form, ...patch });
  const setRow = (i: number, patch: Partial<ProjectForm["regions"][number]>) => set({ regions: form.regions.map((r, k) => k === i ? { ...r, ...patch } : r) });
  const region = (i: number, label: string, hint?: string) => {
    const wrong = problem(`region ${i}`);
    return <Field label={label} hint={wrong ? undefined : hint} problem={wrong} id={`project-region-${i}`}>
      {(control) => <RegionSelect control={control} value={form.regions[i].region} taken={form.regions.map((r) => r.region)} onLeave={() => leave(`region ${i}`, form.regions[i].region)} onChange={(r) => setRow(i, { region: r })} />}
    </Field>;
  };
  const range = (i: number, label: string, example: string, why: string) => {
    const wrong = problem(`range ${i}`);
    return <Field label={label} hint={wrong ? undefined : <span aria-live="polite">{answer.room.get(i) ?? why}</span>} problem={wrong} id={`project-range-${i}`}>
      {(control) => <input {...control} className="project-range" autoComplete="off" spellCheck={false} value={form.regions[i].cidr} placeholder={example} onBlur={() => leave(`range ${i}`, form.regions[i].cidr)} onChange={(e) => setRow(i, { cidr: e.target.value })} />}
    </Field>;
  };

  return <div className="project-fields">
    <Field label="Name" problem={problem("name")} id="project-name">
      {(control) => <input {...control} autoComplete="off" value={form.name} placeholder="For example, payments API" onChange={(e) => set({ name: e.target.value })} />}
    </Field>
    {region(0, "Region", "Its zones are the ones your subnets go in.")}
    {afterRegion}
    {range(0, "Address range", "Not stated", "New VPCs take their addresses from it.")}
    <Field label="Description" id="project-description">
      {(control) => <textarea {...control} rows={2} value={form.description} placeholder="What is it for? It is shown in the report. You can leave it empty." onChange={(e) => set({ description: e.target.value })} />}
    </Field>
    <details className="project-more" open={more || undefined}>
      <summary>More details</summary>
      <Field label="How important it is" hint="Used to say how bad a failure is." id="project-importance">
        {(control) => <TierSelect control={control} value={form.criticality} onChange={(criticality) => set({ criticality })} />}
      </Field>
      <Field label="Team or owner" hint="Shown in the report." id="project-owner">
        {(control) => <input {...control} autoComplete="off" value={form.owner} placeholder="Not stated" onChange={(e) => set({ owner: e.target.value })} />}
      </Field>
      {form.regions.slice(1).map((_, k) => <fieldset className="project-region" key={k}>
        <legend className="visually-hidden">{`Region ${k + 2}`}</legend>
        {region(k + 1, `Region ${k + 2}`)}
        {range(k + 1, "Address range", "For example, 10.16.0.0/12", "Leave it empty if it is not decided.")}
        <button type="button" className="quiet-action" onClick={() => set({ regions: form.regions.filter((_r, i) => i !== k + 1) })}>Remove<span className="visually-hidden"> region {form.regions[k + 1].region || k + 2}</span></button>
      </fieldset>)}
      <button type="button" className="quiet-action" onClick={() => set({ regions: [...form.regions, { region: "", cidr: "" }] })}>Add another region</button>
      <p className="workload-hint">{form.regions.length > 1
        ? "With more than one region, the test for losing a region can't run, and each service needs its own region for prices."
        : "Only if the design runs in more than one."}</p>
    </details>
  </div>;
}

const OTHER = "\u0000other";

function RegionSelect({ value, taken, onChange, onLeave, control }: { value: string; taken: string[]; onChange: (region: string) => void; onLeave: () => void; control: ControlProps }) {
  const { list, status } = useRegions();
  const listed = list.some((r) => r.id === value);
  const [typing, setTyping] = useState(false);
  // A region that is not in the list is typed, and so is every one when there is no list.
  const typed = typing || status === "failed" || (status === "ready" && value !== "" && !listed);
  return <>
    {status !== "failed" && <select {...control} value={typed ? OTHER : value} onBlur={onLeave} onChange={(e) => { const other = e.target.value === OTHER; setTyping(other); onChange(other ? "" : e.target.value); }}>
      <option value="">{status === "loading" ? value || "Loading the regions…" : "Choose a region"}</option>
      {list.map((r) => <option key={r.id} value={r.id} disabled={r.id !== value && taken.includes(r.id)}>{`${r.name}, ${r.id}`}</option>)}
      <option value={OTHER}>Another region…</option>
    </select>}
    {typed && <input {...(status === "failed" ? control : {})} aria-label="Region code" className="project-range" autoComplete="off" spellCheck={false} autoFocus={typing} value={value} placeholder="For example, us-gov-west-1"
      onBlur={onLeave} onChange={(e) => onChange(e.target.value.trim())} />}
  </>;
}
