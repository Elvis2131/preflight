import { useState } from "react";
import { AWS_REGIONS } from "./awsRegions";
import { Field, TierSelect, type ControlProps } from "./workloadFields";
import type { RequirementPriority } from "./workloadTypes";
import {
  amountProblem, AVAILABILITY, BUDGET, COMPLIANCE_FRAMEWORK_OPTIONS, DURATION_UNITS, durationParts, listIn, otherRequirements, percentProblem, RPO, RTO, secondsIn, target, TARGET_LABELS,
  withTarget, type DurationUnit, type FrameworkOption, type WorkloadFormValue,
} from "./workloadModel";

interface Props {
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
}

export function WorkloadTargets({ value, onChange }: Props) {
  const update = (patch: Partial<WorkloadFormValue>) => onChange({ ...value, ...patch });
  const others = otherRequirements(value);
  const regions = listIn(value.regionsText);
  return (
    <>
      <section>
        <h3>Basics</h3>
        <Field label="Name" id="workload-name">
          {(control) => <input {...control} value={value.name} placeholder="For example, payments API" onChange={(e) => update({ name: e.target.value })} />}
        </Field>
        <RegionField regions={regions} onChange={(next) => update({ regionsText: next.join(", ") })} />
        <Field label="Business importance" hint="Used to rate how bad a failure is.">
          {(control) => <TierSelect control={control} value={value.criticality} onChange={(criticality) => update({ criticality })} />}
        </Field>
      </section>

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

// ---- Regions ---------------------------------------------------------------------------------------------------

const OTHER = "other";
const LISTED = new Set(AWS_REGIONS.flatMap((g) => g.regions.map((r) => r.code)));

function RegionField({ regions, onChange }: { regions: string[]; onChange: (regions: string[]) => void }) {
  const [adding, setAdding] = useState(false);
  const [typing, setTyping] = useState<{ at: number; text: string } | null>(null);
  const rows = regions.length === 0 || adding ? [...regions, ""] : regions;
  const set = (at: number, region: string) => {
    setAdding(false);
    const next = regions.slice();
    next[at] = region;
    onChange([...new Set(next.filter((r) => r !== ""))]);
  };
  const finishTyping = () => {
    if (typing && typing.text.trim() !== "") set(typing.at, typing.text.replaceAll(",", " ").trim());
    setTyping(null);
  };
  return (
    <Field label="Region" id="workload-region" hint={regions.length > 1
      ? "With several, the region-loss test can't run and each service needs its own region for prices."
      : "Used for prices and the region-loss test."}>
      {(control) => <>
        {rows.map((region, i) => {
          const own = i === 0 ? control : { "aria-label": `Region ${i + 1}` };
          return <div className="workload-row" key={i}>
            {typing?.at === i
              ? <input {...own} autoFocus value={typing.text} placeholder="For example, us-gov-west-1" onBlur={finishTyping}
                  onChange={(e) => setTyping({ at: i, text: e.target.value })}
                  onKeyDown={(e) => { if (e.key === "Enter") finishTyping(); if (e.key === "Escape") { e.stopPropagation(); setTyping(null); } }} />
              : <select {...own} value={region} onChange={(e) => (e.target.value === OTHER ? setTyping({ at: i, text: LISTED.has(region) ? "" : region }) : set(i, e.target.value))}>
                  <option value="">{i === 0 ? "Choose a region" : "Choose another region"}</option>
                  {region !== "" && !LISTED.has(region) && <option value={region}>{region}</option>}
                  {AWS_REGIONS.map((g) => <optgroup key={g.group} label={g.group}>
                    {g.regions.map((r) => <option key={r.code} value={r.code} disabled={r.code !== region && regions.includes(r.code)}>{r.code} · {r.name}</option>)}
                  </optgroup>)}
                  <option value={OTHER}>Type another region…</option>
                </select>}
            {rows.length > 1 && <button className="icon-action quiet-action" aria-label={region ? `Remove region ${region}` : "Cancel adding a region"} onClick={() => (region ? set(i, "") : setAdding(false))}>×</button>}
          </div>;
        })}
        {regions.length > 0 && !adding && <button className="quiet-action" onClick={() => setAdding(true)}>+ Another region</button>}
      </>}
    </Field>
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
