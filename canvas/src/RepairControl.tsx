import { useId, useState } from "react";
import type { CheckedConnection, DesignFix, MissingSetting } from "./api";
import { parsePort } from "./flowTrace";
import type { Repair, ToFix } from "./toFix";

export interface RepairActions {
  // Puts the server's repair into the design. Each of the first three tests the design again.
  onFix: (fix: DesignFix) => void;
  onStatePort: (connections: CheckedConnection[], port: number) => void;
  onStateSetting: (nodeID: string, setting: MissingSetting, value: string) => void;
  // The settings of one part, the arrow itself, and the described traffic.
  onOpenSettings: (nodeID: string) => void;
  onOpenConnection: (edgeID: string) => void;
  onOpenTraffic: () => void;
}

// The one button of a line under "To fix". Where only a person knows the answer, its field stands in front of it.
export function RepairControl({ row, main, ...on }: { row: ToFix; main?: boolean } & RepairActions) {
  const { repair } = row;
  const button = { className: main ? "primary-action" : undefined, "data-main": main || undefined, title: repair.kind === "fix" ? repair.fix.says : undefined };
  switch (repair.kind) {
    case "port": return <PortForm repair={repair} button={button} says={row.button} onStatePort={on.onStatePort} />;
    case "setting": return <SettingForm repair={repair} button={button} says={row.button} onStateSetting={on.onStateSetting} />;
    case "fix": return <button {...button} onClick={() => on.onFix(repair.fix)}>{row.button}</button>;
    case "part": return <button {...button} onClick={() => on.onOpenSettings(repair.id)}>{row.button}</button>;
    case "arrow": return <button {...button} onClick={() => on.onOpenConnection(repair.id)}>{row.button}</button>;
    case "traffic": return <button {...button} onClick={on.onOpenTraffic}>{row.button}</button>;
  }
}

// What else puts the same thing right, for somebody who wants it another way than the button above it.
export const OtherWays = ({ fixes, onFix }: { fixes: DesignFix[]; onFix: (fix: DesignFix) => void }) => fixes.length === 0 ? null
  : <div className="button-row">{fixes.map((fix) => <button key={fix.label} className="quiet-action" title={fix.says} onClick={() => onFix(fix)}>{fix.label}</button>)}</div>;

type Button = { className?: string; "data-main"?: true; title?: string };

function PortForm({ repair, button, says, onStatePort }: { repair: Extract<Repair, { kind: "port" }>; button: Button; says: string } & Pick<RepairActions, "onStatePort">) {
  const [text, setText] = useState(String(repair.suggested ?? ""));
  const [wrong, setWrong] = useState(false);
  const id = useId();
  return <form className="repair-form" onSubmit={(e) => {
    e.preventDefault();
    const port = parsePort(text);
    if (port === null) setWrong(true); else onStatePort(repair.connections, port);
  }}>
    <label htmlFor={id}>Port</label>
    <input id={id} inputMode="numeric" size={6} value={text} aria-invalid={wrong} aria-describedby={wrong ? `${id}-wrong` : undefined} data-testid="ask-port" onChange={(e) => { setText(e.target.value); setWrong(false); }} />
    <button type="submit" {...button} data-testid="ask-port-check">{says}</button>
    {wrong && <p id={`${id}-wrong`} role="alert">Enter a whole number from 1 to 65535.</p>}
  </form>;
}

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

function SettingForm({ repair: { node, setting }, button, says, onStateSetting }: { repair: Extract<Repair, { kind: "setting" }>; button: Button; says: string } & Pick<RepairActions, "onStateSetting">) {
  const [value, setValue] = useState("");
  const [none, setNone] = useState(false);
  const id = useId();
  return <form className="repair-form" onSubmit={(e) => { e.preventDefault(); if (value) onStateSetting(node, setting, value); else setNone(true); }}>
    <label htmlFor={id}>{capital(setting.label)}</label>
    <select id={id} value={value} aria-invalid={none} aria-describedby={none ? `${id}-none` : undefined} onChange={(e) => { setValue(e.target.value); setNone(false); }}>
      <option value="">Choose…</option>
      {setting.values.map((v) => <option key={v.value} value={v.value}>{capital(v.label)}</option>)}
    </select>
    <button type="submit" {...button}>{says}</button>
    {none && <p id={`${id}-none`} role="alert">Choose one first.</p>}
  </form>;
}
