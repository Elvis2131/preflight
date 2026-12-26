import { MODES, type Mode } from "./modes";

// The three steps of the work. Analyze and Report read what they leave behind.
const STEPS = MODES.slice(0, 3);

export function WorkspaceSteps({ mode, onGo }: { mode: Mode; onGo: (mode: Mode) => void }) {
  return <nav className="workspace-steps" aria-label="Steps"><ol>
    {STEPS.map((s, i) => <li key={s.id}><button aria-current={mode === s.id ? "step" : undefined} onClick={() => onGo(s.id)}><span>{i + 1}</span> {s.label}</button></li>)}
  </ol></nav>;
}
