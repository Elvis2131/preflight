import { useState } from "react";
import { Field, type ControlProps } from "./workloadFields";
import type { RequirementPriority } from "./workloadTypes";
import {
  amountProblem, AVAILABILITY, BUDGET, COMPLIANCE_FRAMEWORK_OPTIONS, DURATION_UNITS, durationParts, otherRequirements, percentProblem, RPO, RTO, secondsIn, target, TARGET_LABELS,
  withTarget, type DurationUnit, type FrameworkOption, type WorkloadFormValue,
} from "./workloadModel";

interface Props {
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
}

export function WorkloadTargets({ value, onChange, onProjectDetails }: Props & { onProjectDetails?: () => void }) {
  const update = (patch: Partial<WorkloadFormValue>) => onChange({ ...value, ...patch });
  const others = otherRequirements(value);
  return (
    <>
      <div className="workload-elsewhere"><span>Name, region and importance are set for the whole project.</span><button className="quiet-action" onClick={onProjectDetails}>Project details</button></div>

      <section id="workload-limits" tabIndex={-1}>
        <h3>Checked by the test</h3>
        <Target id={RPO} value={value} onChange={onChange} hint="Compared with how each database copies its data.">
          {(control, text, set) => <DurationInput control={control} seconds={text} onChange={set} />}
        </Target>
        <Target id={BUDGET} value={value} onChange={onChange} hint="Compared with the estimated cost." problem={amountProblem}>
          {(control, text, set) => <Unit unit="US dollars"><input {...control} inputMode="decimal" value={text} placeholder="Not stated" onChange={(e) => set(e.target.value)} /></Unit>}
        </Target>
      </section>

      <section>
        <h3>Recorded, not checked yet</h3>
        <p className="workload-note">No test checks these yet. The report lists them as you state them.</p>
        <Target id={RTO} value={value} onChange={onChange} recordedOnly>
          {(control, text, set) => <DurationInput control={control} seconds={text} onChange={set} />}
        </Target>
        <Target id={AVAILABILITY} value={value} onChange={onChange} problem={percentProblem} recordedOnly>
          {(control, text, set) => <Unit unit="%"><input {...control} inputMode="decimal" value={text} placeholder="Not stated" onChange={(e) => set(e.target.value)} /></Unit>}
        </Target>
      </section>

      {others.length > 0 && <section data-testid="other-requirements">
        <h3>Other requirements in this workload</h3>
        <p className="workload-note">No test checks these. The report lists them as stated.</p>
        <ul className="workload-list">
          {others.map(({ row, index }) => <li key={index}>
            <span><strong>{row.id}</strong>{row.value} · {row.priority === "hard" ? "must have" : "nice to have"}</span>
            <button className="quiet-action" aria-label={`Remove ${row.id}`} onClick={() => update({ requirementRows: value.requirementRows.filter((_, i) => i !== index) })}>Remove</button>
          </li>)}
        </ul>
      </section>}

      <section>
        <h3>For your records</h3>
        <p className="workload-note">These change no result. The report always covers CIS AWS, PCI DSS and SOC 2.</p>
        <Frameworks chosen={value.complianceProfiles} loaded={value.loaded?.compliance_profiles ?? []} onChange={(complianceProfiles) => update({ complianceProfiles })} />
        <Field label="Data classification">
          {(control) => <input {...control} value={value.dataClassification} placeholder="Not stated" onChange={(e) => update({ dataClassification: e.target.value })} />}
        </Field>
      </section>
    </>
  );
}

function Unit({ unit, children }: { unit: string; children: React.ReactNode }) {
  return <div className="workload-unit">{children}<span>{unit}</span></div>;
}

// ---- One target ------------------------------------------------------------------------------------------------

function Target({ id, value, onChange, hint, problem = amountProblem, recordedOnly = false, children }: Props & {
  id: string;
  hint?: string;
  problem?: (text: string) => string | null;
  recordedOnly?: boolean; // nothing acts on the priority, so there is nothing to choose
  children: (control: ControlProps, text: string, set: (text: string) => void) => React.ReactNode;
}) {
  const label = TARGET_LABELS[id];
  const row = target(value, id);
  // Remembered while the value is blank. A target nobody ranked is a must, the reading that hides nothing.
  const [chosen, setChosen] = useState<RequirementPriority>("hard");
  const priority = row?.priority ?? chosen;
  const text = row?.value ?? "";
  return (
    <div className="workload-target">
      <Field label={label} hint={hint} problem={problem(text)}>
        {(control) => children(control, text, (next) => { setChosen(priority); onChange(withTarget(value, id, next, priority)); })}
      </Field>
      {!recordedOnly && text !== "" && <label className="workload-inline">If missed
        <select aria-label={`If missed: ${label}`} value={priority} onChange={(e) => {
          const next = e.target.value as RequirementPriority;
          setChosen(next);
          onChange(withTarget(value, id, text, next));
        }}>
          <option value="hard">Fail the design</option>
          <option value="preference">Just tell me</option>
        </select>
      </label>}
    </div>
  );
}

// DurationInput keeps what was typed ("90 minutes") while the workload holds seconds. A value that changes from
// outside, such as a loaded template, is shown afresh.
function DurationInput({ control, seconds, onChange }: { control: ControlProps; seconds: string; onChange: (seconds: string) => void }) {
  const [typed, setTyped] = useState({ ...durationParts(seconds), seconds });
  const shown = typed.seconds === seconds ? typed : { ...durationParts(seconds), seconds };
  const set = (text: string, unit: DurationUnit) => {
    const next = secondsIn(text, unit);
    setTyped({ text, unit, seconds: next });
    onChange(next);
  };
  return (
    <div className="workload-unit">
      <input {...control} inputMode="decimal" value={shown.text} placeholder="Not stated" onChange={(e) => set(e.target.value, shown.unit)} />
      <select aria-label="Unit" value={shown.unit} onChange={(e) => set(shown.text, e.target.value as DurationUnit)}>
        {DURATION_UNITS.map((u) => <option key={u} value={u}>{u}</option>)}
      </select>
    </div>
  );
}

// ---- Compliance frameworks --------------------------------------------------------------------------------------

function Frameworks({ chosen, loaded, onChange }: { chosen: string[]; loaded: string[]; onChange: (ids: string[]) => void }) {
  const known = new Set(COMPLIANCE_FRAMEWORK_OPTIONS.map((f) => f.id));
  // A loaded one this product has no checks for stays on the list, also after it is unticked.
  const options: FrameworkOption[] = [...COMPLIANCE_FRAMEWORK_OPTIONS, ...[...new Set([...loaded, ...chosen])].filter((id) => !known.has(id)).map((id) => ({ id, label: `${id} (as stated)` }))];
  return (
    <fieldset className="workload-checks">
      <legend>Compliance frameworks</legend>
      {options.map((f) => <label key={f.id} data-disabled={f.comingSoon ? true : undefined}>
        <input type="checkbox" disabled={!!f.comingSoon && !chosen.includes(f.id)} checked={chosen.includes(f.id)}
          onChange={(e) => onChange(e.target.checked ? [...chosen, f.id] : chosen.filter((id) => id !== f.id))} />
        <span>{f.label}{f.comingSoon && ` (${f.comingSoon})`}</span>
      </label>)}
    </fieldset>
  );
}
