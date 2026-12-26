import type { SaveState } from "./projectSaver";
import { MoreMenu, type MoreAction } from "./MoreMenu";

// ProjectBar is the name of the project, with its menu, and whether everything is saved.
const WORDS: Record<SaveState["is"], string> = {
  saved: "Saved", saving: "Saving…", waiting: "Not saved, trying again", elsewhere: "Changed in another window", gone: "Deleted", refused: "Not saved",
};

export function ProjectBar({ name, state, actions }: { name: string; state: SaveState; actions: MoreAction[] }) {
  const calm = state.is === "saved" || state.is === "saving";
  return <div className="project-bar">
    <MoreMenu actions={actions} testID="project-menu" name="Project" className="project-menu"><span className="project-name" title={name}>{name}</span></MoreMenu>
    <span className="save-state" data-testid="save-state" data-state={state.is}>
      {/* "Saved" after every change would be read out all day. What needs a person is read out. */}
      {calm ? WORDS[state.is] : <span role="status">{WORDS[state.is]}</span>}
    </span>
  </div>;
}
