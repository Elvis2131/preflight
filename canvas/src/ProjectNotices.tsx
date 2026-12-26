import { useState } from "react";
import type { FoundCopy, SaveState } from "./projectSaver";
import { whyNot } from "./projectStart";

const whenKept = ({ at }: FoundCopy) => new Date(at).toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

// DeletedWithChanges is for a project that is not there any more, while this browser has work on it nobody else has.
export function DeletedWithChanges({ kept, onKeep, onDrop }: { kept: FoundCopy; onKeep: () => Promise<void>; onDrop: () => void }) {
  const [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null);
  const keep = () => { setBusy(true); setError(null); onKeep().catch((e) => { setError(whyNot(e)); setBusy(false); }); };
  return <div className="page-problem" role="alert" data-testid="deleted-with-changes">
    <h1>This project was deleted</h1>
    <p>This browser still has it, with changes from {whenKept(kept)} that were never saved.</p>
    <div className="button-row">
      <button className="primary-action" disabled={busy} onClick={keep}>Save it as a new project</button>
      <button className="quiet-action" disabled={busy} onClick={onDrop}>Throw it away</button>
    </div>
    {error && <p className="notice-error">{error}</p>}
  </div>;
}

// When a project cannot simply be saved, a person decides. Nothing is lost while the notice stands: what is on the screen
// is also kept in this browser.
export function ProjectNotices({ state, unsaved, found, onLoad, onKeep, onOpenFound, onDropFound }: {
  state: SaveState;
  unsaved: () => boolean; // something on the screen is not on the server
  found?: FoundCopy;
  onLoad: () => Promise<void>;
  onKeep: () => Promise<void>; // as a project of its own
  onOpenFound: () => void;
  onDropFound: () => void;
}) {
  const [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null);
  const run = (what: () => Promise<void>) => () => {
    setBusy(true);
    setError(null);
    what().catch((e) => setError(whyNot(e))).finally(() => setBusy(false));
  };
  const problem = error && <span className="notice-error" role="alert">{error}</span>;
  if (state.is === "elsewhere") {
    const mine = unsaved();
    return <Notice testID="notice-elsewhere" text={mine
      ? "This project was changed in another window. What you changed here since is kept in this browser and not saved."
      : "This project was changed in another window."}>
      <button className="primary-action" disabled={busy} onClick={run(onLoad)}>Load that version</button>
      {mine && <button disabled={busy} onClick={run(onKeep)}>Keep mine as a new project</button>}
      {problem}
    </Notice>;
  }
  if (state.is === "gone") {
    return <Notice testID="notice-gone" text="This project was deleted. The drawing on this screen is all that is left of it.">
      <button className="primary-action" disabled={busy} onClick={run(onKeep)}>Save it as a new project</button>
      {problem}
    </Notice>;
  }
  if (state.is === "refused") return <Notice testID="notice-refused" text={`This project can't be saved: ${state.why ?? ""} It is kept in this browser until that is put right.`} />;
  if (state.leftOut?.length) return <Notice testID="notice-left-out" text={state.leftOut.map((l) => `${l.name}: ${l.why}`).join(" ")} />;
  if (found) {
    return <Notice testID="notice-found" text={`This browser has changes to this project from ${whenKept(found)} that were never saved.`}>
      <button onClick={onOpenFound}>Open them</button>
      <button className="quiet-action" onClick={onDropFound}>Throw them away</button>
    </Notice>;
  }
  return null;
}

function Notice({ testID, text, children }: { testID: string; text: string; children?: React.ReactNode }) {
  return <div className="project-notice" role="status" data-testid={testID}><p>{text}</p><div className="button-row">{children}</div></div>;
}
