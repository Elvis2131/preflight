import { useContext } from "react";
import { NetworkHelpContext, fixesAt, partProblems, type Place } from "./networkHelp";
import { PageLink } from "./PageLink";
import { pageWords } from "./sourcePages";

// What is wrong with a part, at the place in its settings where it is set, with the button that puts it right.
export function PartProblems({ id, at }: { id: string; at: Place }) {
  const { problems, onFix } = useContext(NetworkHelpContext);
  const mine = partProblems(problems, id, at);
  if (mine.length === 0) return null;
  return <ul className="part-problems" aria-label="To fix">
    {mine.map(({ problem: { id: key, level, why, source, fixes, choose }, says }) => { const offered = choose ? fixes : fixesAt(id, fixes).slice(0, 2); return <li key={key} data-level={level} data-testid="part-problem">
      <strong>{says}</strong>
      <p>{why}</p>
      {choose ? fixes.map((fix) => <p key={fix.label}>{fix.label}: {fix.says}</p>) : offered[0] && <p>{offered[0].says}</p>}
      <div className="button-row">
        {offered.map((fix, i) => <button key={fix.label} type="button" title={!choose && i > 0 ? fix.says : undefined} onClick={() => onFix(fix)}>{fix.label}</button>)}
        {source && <PageLink href={source.url} title={source.quote} about={`on: ${says}`}>{pageWords(source.url)}</PageLink>}
      </div>
    </li>; })}
  </ul>;
}
