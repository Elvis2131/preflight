import { useId } from "react";
import type { ConnectionVerdict } from "./api";
import { connectionWords } from "./connectionWords";
import { NOT_STATED, offeredValue } from "./statedSettings";

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

// One setting of a service as a choice. A stated value the list does not have stays visible until somebody changes it.
export function SettingSelect({ label, stated, values, onChange }: {
  label: string;
  stated: string;
  // With an answer, each value says what the connection would then be.
  values: { value: string; label: string; verdict?: ConnectionVerdict }[];
  onChange: (value: string) => void;
}) {
  const id = useId();
  const value = offeredValue(stated, values);
  return <div className="setting-select">
    <label htmlFor={id}>{capital(label)}</label>
    <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">{NOT_STATED}</option>
      {values.map((v) => <option key={v.value} value={v.value}>{capital(v.label)}{v.verdict ? ` · ${connectionWords(v.verdict).text}` : ""}</option>)}
      {value && !values.some((v) => v.value === value) && <option value={value}>{value} (set in this design)</option>}
    </select>
  </div>;
}
