import { useEffect, useState, useCallback } from "react";
import type { Edge, Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import {
  listScenarios,
  saveScenario,
  deleteScenario,
  type Fault,
  type SavedScenario,
  type ScenarioResult,
} from "./api";
import { Details } from "./Details";
import { serverText } from "./designTest";
import { connectionLabel, DESIGN_CHANGED, SCENARIO_CHANGED, SCENARIO_DELETED, trafficLabel } from "./simulationLabels";
import { FAULT_KINDS, targetsFor, registeredTargets, buildFault, describeFault, ruleLabel, type FaultKind } from "./faultBuilder";

// Why there is nothing to pick for a kind of fault.
const NOTHING_TO_BREAK: Record<FaultKind, string> = {
  node_loss: "Nothing is drawn yet.",
  external_dependency_outage: "This design has no external service.",
  nat_gateway_loss: "This design has no NAT gateway.",
  zone_loss: "No subnet states its availability zone. Choose one in the subnet's settings.",
  region_loss: "Workload names no region. Add one there.",
  sg_rule_removal: "This design has no security group with rules.",
  target_deregistration: "No load balancer has an arrow to a target.",
};

// FailureLab (PC-131) is the Failure Lab mode's scenario panel: pick faults from the
// architecture, build a scenario of one or more, run it, save it by name, and re-run
// every saved scenario against the CURRENT design. It names faults and displays what the
// server returned — which journeys fail or degrade, the verdict, what is severed — and
// computes none of it. Saved scenarios are definitions only; every result shown here was
// just computed by the server against the current design, never stored or replayed.

export function FailureLab({
  sessionID,
  nodes,
  edges = [],
  regions,
  busy,
  onRun,
  onRerunAll,
  results,
  resultsVersion,
  resultsStale = false,
  labelForNode,
  journeyLabel,
}: {
  sessionID: string;
  nodes: Node<CanvasNodeData>[];
  edges?: Edge<CanvasEdgeData>[];
  regions: string[];
  busy: boolean;
  onRun: (faults: Fault[]) => void;
  onRerunAll: () => void;
  results: ScenarioResult[] | null;
  resultsVersion: number | null;
  // The design has changed since the results were computed, so they are not shown.
  resultsStale?: boolean;
  labelForNode: (id: string) => string;
  journeyLabel: (id: string) => string;
}) {
  const [kind, setKind] = useState<FaultKind>("node_loss");
  const [target, setTarget] = useState("");
  const [ruleIndex, setRuleIndex] = useState(0);
  const [deregister, setDeregister] = useState("");
  const [faults, setFaults] = useState<Fault[]>([]);
  const [name, setName] = useState("");
  // null until the list has been read, and when it could not be.
  const [savedList, setSaved] = useState<SavedScenario[] | null>(null);
  const saved = savedList ?? [];
  const [error, setError] = useState<string | null>(null);

  const targets = targetsFor(kind, nodes, regions, edges, labelForNode);
  const lbTargets = kind === "target_deregistration" ? registeredTargets(target, nodes, edges, labelForNode) : [];
  const targetNode = nodes.find((n) => n.id === target);
  const rules = targetNode?.data.securityGroupRules ?? [];

  const refresh = useCallback(() => {
    listScenarios(sessionID)
      .then(setSaved)
      .catch(() => setSaved(null)); // no backend yet, or an empty session
  }, [sessionID]);
  // Read again with every run, so a scenario another window has saved is not called changed for ever.
  useEffect(refresh, [refresh, results]);

  // Keep the target valid when the kind (or the design) changes.
  useEffect(() => {
    if (!targets.some((t) => t.value === target)) setTarget(targets[0]?.value ?? "");
    setRuleIndex(0);
  }, [kind, targets.map((t) => t.value).join("|")]); // eslint-disable-line react-hooks/exhaustive-deps

  // Keep the picked registered target valid for the chosen load balancer.
  useEffect(() => {
    if (!lbTargets.some((t) => t.value === deregister)) setDeregister(lbTargets[0]?.value ?? "");
  }, [kind, target, nodes.length, edges.length]); // eslint-disable-line react-hooks/exhaustive-deps

  const addFault = () => {
    setError(null);
    if (!target) return;
    try {
      setFaults((fs) => [...fs, buildFault(kind, target, kind === "sg_rule_removal" ? rules[ruleIndex] : undefined, kind === "target_deregistration" ? deregister : undefined)]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const save = async () => {
    setError(null);
    try {
      await saveScenario(sessionID, { name: name.trim(), faults });
      setName("");
      refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="result-panel failure-lab" data-testid="failure-lab">
      <h3>What should break?</h3>

      <div className="lab-card">
        <p className="lab-note">Pick what fails, add it, then run. A scenario can combine several faults.</p>
        <select value={kind} onChange={(e) => setKind(e.target.value as FaultKind)} aria-label="Kind of fault" data-testid="fault-kind">
          {FAULT_KINDS.map((k) => (
            <option key={k.id} value={k.id}>
              {k.label}
            </option>
          ))}
        </select>
        {targets.length === 0 ? (
          <p className="lab-note" data-tone="warn">{NOTHING_TO_BREAK[kind]}</p>
        ) : (
          <select value={target} onChange={(e) => setTarget(e.target.value)} aria-label="What fails" data-testid="fault-target">
            {targets.map((t) => (
              <option key={t.value} value={t.value}>
                {t.label}
              </option>
            ))}
          </select>
        )}
        {kind === "sg_rule_removal" && rules.length > 0 && (
          <select value={ruleIndex} onChange={(e) => setRuleIndex(Number(e.target.value))} aria-label="Rule to remove" data-testid="fault-rule">
            {rules.map((r, i) => (
              <option key={i} value={i}>
                {ruleLabel(r, labelForNode)}
              </option>
            ))}
          </select>
        )}
        {kind === "target_deregistration" && lbTargets.length > 0 && (
          <select value={deregister} onChange={(e) => setDeregister(e.target.value)} aria-label="Target to remove" data-testid="fault-deregister-target">
            {lbTargets.map((t) => (
              <option key={t.value} value={t.value}>
                {t.label}
              </option>
            ))}
          </select>
        )}
        <button onClick={addFault} disabled={!target || (kind === "target_deregistration" && !deregister)} data-testid="add-fault">
          Add fault
        </button>
      </div>

      <div className="lab-card">
        <strong>Scenario ({faults.length} fault{faults.length === 1 ? "" : "s"})</strong>
        {faults.length === 0 && <p className="lab-note">No faults yet.</p>}
        <ul className="lab-list lab-faults" data-testid="scenario-faults">
          {faults.map((f, i) => (
            <li key={i}>
              <span>{describeFault(f, labelForNode)}</span>
              <button className="icon-action quiet-action" onClick={() => setFaults((fs) => fs.filter((_, j) => j !== i))} aria-label={`Remove: ${describeFault(f, labelForNode)}`}>
                ×
              </button>
            </li>
          ))}
        </ul>
        <button className="primary-action" onClick={() => onRun(faults)} disabled={busy || faults.length === 0} data-testid="run-scenario">
          {busy ? "Running…" : "Run scenario"}
        </button>
        <div className="lab-save">
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Name this scenario" aria-label="Scenario name" data-testid="scenario-name" />
          <button onClick={save} disabled={!name.trim() || faults.length === 0} data-testid="save-scenario">
            Save
          </button>
        </div>
        {error && <p className="lab-note" role="alert" data-tone="bad">{error}</p>}
      </div>

      <div className="lab-card">
        <strong>Saved scenarios ({saved.length})</strong>
        {saved.length === 0 && <p className="lab-note">None yet. Name a scenario above to save it.</p>}
        <ul className="lab-list" data-testid="saved-scenarios">
          {saved.map((sc) => (
            <li key={sc.name}>
              <strong>{sc.name}</strong>
              <div className="lab-note">{sc.faults.map((f) => describeFault(f, labelForNode)).join(" + ")}</div>
              <div className="button-row">
              <button className="quiet-action" aria-label={`Run ${sc.name}`} disabled={busy} onClick={() => onRun(sc.faults)}>
                Run
              </button>
              <button className="quiet-action" aria-label={`Edit ${sc.name}`} onClick={() => setFaults(sc.faults)}>
                Edit
              </button>
              <button className="quiet-action danger-action"
                aria-label={`Delete ${sc.name}`}
                onClick={() => {
                  deleteScenario(sessionID, sc.name).then(refresh).catch((e) => setError(e instanceof Error ? e.message : String(e)));
                }}
              >
                Delete
              </button>
              </div>
            </li>
          ))}
        </ul>
        <button onClick={onRerunAll} disabled={busy || saved.length === 0} data-testid="rerun-all">
          Run all on the design as it is now
        </button>
      </div>

      {results && resultsStale && (
        <div className="lab-card result-card" data-testid="scenario-results-stale" role="status">
          <strong>Results for version {resultsVersion}</strong>
          <div>{DESIGN_CHANGED}</div>
        </div>
      )}
      {results && !resultsStale && (
        <div className="lab-card result-card" data-testid="scenario-results">
          <strong>Results for version {resultsVersion}, the design as it is now</strong>
          <ScenarioResults results={results} saved={savedList} labelForNode={labelForNode} journeyLabel={journeyLabel} />
        </div>
      )}
    </div>
  );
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
          <div className="lab-note">{r.faults.map((f) => describeFault(f, labelForNode)).join(" + ")}</div>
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
