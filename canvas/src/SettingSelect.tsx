import { useId } from "react";
import type { ConnectionVerdict } from "./api";
import { connectionWords } from "./connectionWords";
import { NOT_STATED, offeredValue } from "./statedSettings";

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

const twice = "stated twice";

// One setting of a service as a choice. A stated value the list does not have stays visible until somebody changes it.
// So does a design that gives two different answers: neither is picked for the user.
export function SettingSelect({ label, stated, values, onChange }: {
  label: string;
  stated: string[]; // each different answer the design gives
  // With an answer, each value says what the connection would then be.
  values: { value: string; label: string; verdict?: ConnectionVerdict }[];
  onChange: (value: string) => void;
}) {
  const id = useId();
  const said = stated.map((v) => offeredValue(v, values)), contradicts = said.length > 1;
  const value = contradicts ? twice : said[0] ?? "";
  const inWords = said.map((v) => capital(values.find((o) => o.value === v)?.label ?? v)).join(" and ");
  return <div className="setting-select">
    <label htmlFor={id}>{capital(label)}</label>
    <select id={id} value={value} aria-describedby={contradicts ? `${id}-twice` : undefined} onChange={(e) => onChange(e.target.value)}>
      <option value="">{NOT_STATED}</option>
      {values.map((v) => <option key={v.value} value={v.value}>{capital(v.label)}{v.verdict ? ` · ${connectionWords(v.verdict).text}` : ""}</option>)}
      {contradicts && <option value={twice} disabled>{inWords}</option>}
      {value && !contradicts && !values.some((v) => v.value === value) && <option value={value}>{value} (set in this design)</option>}
    </select>
    {contradicts && <p id={`${id}-twice`} className="setting-help setting-twice">This design says both {inWords}. Choose one.</p>}
  </div>;
}
