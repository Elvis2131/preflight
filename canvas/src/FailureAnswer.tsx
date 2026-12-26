import type { ReactNode } from "react";
import { Fold } from "./Fold";
import type { Because, FaultAnswer } from "./whatBreaks";

// What stops, each reason once. The sentence with what still works stands above it, and the rest is under one fold.
export function FailureAnswer({ answer, traffic, more, names, onClear, onOpenSettings }: { answer: FaultAnswer; traffic: ReactNode; more: ReactNode; names: (id: string) => string; onClear: () => void; onOpenSettings: (id: string) => void }) {
  const { stops, keeps, before, unknown } = answer, unsure = unknown.flatMap((g) => g.arrows).length;
  return <>
    {stops.length > 0 && <section aria-labelledby="failure-stops" data-testid="failure-stops"><h3 id="failure-stops">Stops</h3><Reasons groups={stops} /></section>}
    <section className="test-folds">
      {unknown.length > 0 && <div data-testid="failure-cannot">
        <p>Preflight couldn't check {unsure === 0 ? "this failure" : `${connections(unsure)} under this failure`}.</p>
        <Fold title="Which, and why"><Reasons groups={unknown} settings={(id) => <button key={id} className="quiet-action" onClick={() => onOpenSettings(id)}>Settings of {names(id)}</button>} /></Fold>
      </div>}
      {before.length > 0 && <p data-testid="failure-before">{before.length} did not work before either: {before.join(", ")}. Test says what is wrong.</p>}
      <div className="button-row">
        <Fold title="More about this" testID="failure-more">
          {keeps.length > 0 && <><h3>Still works</h3><Names of={keeps} /></>}
          <h3>Traffic and load</h3>{traffic}
          <h3>What the check says</h3>{more}
        </Fold>
        <button className="quiet-action" onClick={onClear} data-testid="clear-result">Clear</button>
      </div>
    </section>
  </>;
}

const connections = (n: number) => n === 1 ? "1 connection" : `${n} connections`;
const Names = ({ of }: { of: string[] }) => <ul className="failure-arrows">{of.map((name) => <li key={name}>{name}</li>)}</ul>;
const Reasons = ({ groups, settings }: { groups: Because[]; settings?: (id: string) => ReactNode }) => <>{groups.map(({ why, arrows, about }) => <div className="failure-reason" key={why}>
  {why && <p>{why}</p>}{arrows.length > 0 && <Names of={arrows} />}{settings && about.length > 0 && <div className="button-row">{about.map(settings)}</div>}</div>)}</>;
