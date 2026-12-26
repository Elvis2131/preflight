import { useId, type ReactNode } from "react";

// What a control needs so that its label, help and problem are read out with it.
export interface ControlProps {
  id: string;
  "aria-describedby"?: string;
  "aria-invalid"?: true;
}

export function Field({ label, hint, problem, id, children }: {
  label: ReactNode;
  hint?: ReactNode;
  problem?: string | null;
  id?: string;
  children: (control: ControlProps) => ReactNode;
}) {
  const made = useId();
  const control = id ?? made;
  const described = [hint && `${control}-hint`, problem && `${control}-problem`].filter(Boolean).join(" ");
  return (
    <div className="workload-field">
      <label htmlFor={control}>{label}</label>
      {children({ id: control, ...(described ? { "aria-describedby": described } : {}), ...(problem ? { "aria-invalid": true } : {}) })}
      {problem && <p className="workload-problem" id={`${control}-problem`} role="alert">{problem}</p>}
      {hint && <p className="workload-hint" id={`${control}-hint`}>{hint}</p>}
    </div>
  );
}

// TierSelect offers the usual tiers. A stored value that is not one of them stays visible and chosen.
const TIERS = [
  { value: "tier1", label: "Tier 1, critical" },
  { value: "tier2", label: "Tier 2" },
  { value: "tier3", label: "Tier 3" },
];

export function TierSelect({ value, onChange, control }: { value: string; onChange: (v: string) => void; control: ControlProps }) {
  return (
    <select {...control} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">Not stated</option>
      {TIERS.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
      {value !== "" && !TIERS.some((t) => t.value === value) && <option value={value}>{value}</option>}
    </select>
  );
}
