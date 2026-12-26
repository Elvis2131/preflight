import { useCallback, useEffect, useState } from "react";
import { deleteScenario, listScenarios, saveScenario, type Fault, type SavedScenario, type ScenarioResult } from "./api";
import { Details } from "./Details";
import { serverText } from "./designTest";
import { describeFault, type Failure } from "./faultBuilder";
import { Fold } from "./Fold";
import { connectionLabel, DESIGN_CHANGED, SCENARIO_CHANGED, SCENARIO_DELETED, trafficLabel } from "./simulationLabels";

// Several failures at the same time, kept under a name, and tried again later on the design as it is then. A saved one
// is only its failures: every result shown here was just worked out by the server, never stored or replayed.
interface Props {
  sessionID: string;
  // Everything that can fail in this design.
  all: Failure[];
  busy: boolean;
  onRun: (faults: Fault[]) => void;
  onRerunAll: () => void;
  results: ScenarioResult[] | null;
  resultsVersion: number | null;
  // The design has changed since the results were computed, so they are not shown.
  resultsStale?: boolean;
  labelForNode: (id: string) => string;
  journeyLabel: (id: string) => string;
}

export function SeveralFailures({ sessionID, all, busy, onRun, onRerunAll, results, resultsVersion, resultsStale = false, labelForNode, journeyLabel }: Props) {
  const [faults, setFaults] = useState<Fault[]>([]);
  const [name, setName] = useState("");
  // null until the list has been read, and when it could not be.
  const [savedList, setSaved] = useState<SavedScenario[] | null>(null);
  const saved = savedList ?? [];
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(() => {
    listScenarios(sessionID)
      .then(setSaved)
      .catch(() => setSaved(null)); // no backend yet, or an empty session
  }, [sessionID]);
  // Read again with every run, so a scenario another window has saved is not called changed for ever.
  useEffect(refresh, [refresh, results]);

  const said = (f: Fault) => all.find((x) => JSON.stringify(x.fault) === JSON.stringify(f))?.label ?? describeFault(f, labelForNode);
  const kept = (what: Promise<unknown>) => { setError(null); return what.then(refresh).catch((e) => setError(e instanceof Error ? e.message : String(e))); };
  const save = () => void kept(saveScenario(sessionID, { name: name.trim(), faults }).then(() => setName("")));

  return <Fold title={saved.length > 0 ? `Several at once, and saved (${saved.length})` : "Several at once"} says="Put failures together to see what happens when they come at the same time." testID="several-failures">
    <select value="" onChange={(e) => { const f = all[Number(e.target.value)]; if (f) setFaults((now) => [...now, f.fault]); }} aria-label="Add a failure" data-testid="add-failure" className="failure-add">
      <option value="">Add a failure…</option>
      {all.map((f, i) => <option key={i} value={i}>{f.label}</option>)}
    </select>
    {faults.length > 0 && <>
      <ul className="lab-list lab-faults" data-testid="scenario-faults">
        {faults.map((f, i) => <li key={i}><span>{said(f)}</span>
          <button className="icon-action quiet-action" onClick={() => setFaults((now) => now.filter((_, j) => j !== i))} aria-label={`Remove: ${said(f)}`}>×</button></li>)}
      </ul>
      <button onClick={() => onRun(faults)} disabled={busy} data-testid="run-scenario">{faults.length === 1 ? "Try it" : `Try these ${faults.length} together`}</button>
      <div className="lab-save">
        <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Name, to keep it" aria-label="Name for these failures" data-testid="scenario-name" />
        <button onClick={save} disabled={!name.trim()} data-testid="save-scenario">Save</button>
      </div>
    </>}
    {error && <p className="test-note" role="alert" data-tone="bad">{error}</p>}
    {saved.length > 0 && <>
      <h3>Saved</h3>
      <ul className="lab-list" data-testid="saved-scenarios">
        {saved.map((sc) => <li key={sc.name}>
          <strong>{sc.name}</strong>
          <div className="lab-note">{sc.faults.map(said).join(", and ")}</div>
          <div className="button-row">
            <button className="quiet-action" aria-label={`Try ${sc.name}`} disabled={busy} onClick={() => onRun(sc.faults)}>Try</button>
            <button className="quiet-action" aria-label={`Change ${sc.name}`} onClick={() => { setFaults(sc.faults); setName(sc.name); }}>Change</button>
            <button className="quiet-action danger-action" aria-label={`Delete ${sc.name}`} onClick={() => void kept(deleteScenario(sessionID, sc.name))}>Delete</button>
          </div>
        </li>)}
      </ul>
      <button onClick={onRerunAll} disabled={busy} data-testid="rerun-all">Try all saved ones</button>
    </>}
    {results && resultsStale && <p className="test-note" data-testid="scenario-results-stale" role="status">{DESIGN_CHANGED}</p>}
    {results && !resultsStale && <div data-testid="scenario-results">
      <h3>On version {resultsVersion}, the design as it is now</h3>
      <ScenarioResults results={results} saved={savedList} labelForNode={labelForNode} journeyLabel={journeyLabel} />
    </div>}
  </Fold>;
}

// One entry per scenario that was run. A result belongs to the faults it was run with: once the scenario is saved
// again with others, or deleted, the entry says so instead of showing it. With no saved list to compare with
// (null) nothing is called changed.
export function ScenarioResults({ results, saved, labelForNode, journeyLabel }: {
  results: ScenarioResult[]; saved: SavedScenario[] | null; labelForNode: (id: string) => string; journeyLabel: (id: string) => string;
}) {
  const outdated = (r: ScenarioResult) => {
    if (!saved) return null;
    const now = saved.find((s) => s.name === r.name);
    if (!now) return SCENARIO_DELETED;
    return JSON.stringify(now.faults) === JSON.stringify(r.faults) ? null : SCENARIO_CHANGED;
  };
  const names = (ids: string[]) => ids.map(journeyLabel).join(", ");
  return <ul className="lab-list">
    {results.map((r) => {
      const old = outdated(r);
      return <li key={r.name}>
        <strong>{r.name}</strong>
        {old ? <div data-tone="warn" role="status" data-testid="scenario-outdated">{old}</div> : <>
          <div className="lab-note">{r.faults.map((f) => describeFault(f, labelForNode)).join(", and ")}</div>
          <ScenarioOutcome result={r} labelForNode={labelForNode} />
          {r.failed_journeys.length > 0 && <div data-tone="bad">Broken by the fault: {names(r.failed_journeys)}</div>}
          {r.degraded_journeys.length > 0 && <div data-tone="warn">Now gets through only on its fallback path: {names(r.degraded_journeys)}</div>}
          {(r.already_blocked_journeys?.length ?? 0) > 0 && <div data-tone="warn" data-testid="scenario-already-blocked">Did not get through even before the fault: {names(r.already_blocked_journeys!)}</div>}
          {(r.unchecked_journeys?.length ?? 0) > 0 && <div>Couldn't check: {names(r.unchecked_journeys!)}</div>}
          <Details value={r} />
        </>}
      </li>;
    })}
  </ul>;
}

// Traffic first, then the structural answer under its own name. Both are the server's words for this scenario.
export function ScenarioOutcome({ result: r, labelForNode }: { result: ScenarioResult; labelForNode: (id: string) => string }) {
  const connections = connectionLabel(r.verdict);
  const traffic = trafficLabel(r.traffic);
  // An older server sends no traffic answer but still lists what happened to each journey below.
  const journeysListed = [r.failed_journeys, r.degraded_journeys, r.already_blocked_journeys, r.unchecked_journeys].some((l) => l?.length);
  return <>
    {(r.traffic || !journeysListed) && <div data-testid="scenario-traffic" data-tone={traffic.tone}>
      {traffic.text}{traffic.reason && traffic.reason !== connections.reason ? ` ${serverText(traffic.reason, labelForNode)}` : ""}
    </div>}
    <div className="lab-note" data-testid="scenario-connections">Connections only: {connections.text}{connections.reason ? ` ${serverText(connections.reason, labelForNode)}` : ""}</div>
  </>;
}
