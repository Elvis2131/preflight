import { useState } from "react";
import { describeSimError, type FlowCheckResponse, type FlowPath, type FlowPathsResponse } from "./api";
import { collectPorts, INTERNET_ID, suggestedPorts, type FlowNodeOption } from "./flowTrace";
import { Details } from "./Details";
import { DESIGN_CHANGED, flowLabel, namesIn } from "./simulationLabels";

// "Trace a flow": pick where traffic starts and where it should end, with no journey declared first.
// The server finds the connections the design draws between the two and gives the verdict; this panel only
// collects the two ends, the ports (never assumed) and shows what comes back.
interface Props {
  options: FlowNodeOption[];
  busy: boolean;
  // Identifies the design on screen. A path or verdict found for a different one is out of date.
  designKey: string;
  onFindPaths: (start: string, end: string) => Promise<FlowPathsResponse>;
  onCheck: (path: FlowPath, protocol: string, ports: Record<string, number>) => Promise<FlowCheckResponse>;
  onClose: () => void;
}

export function FlowTracePanel({ options, busy, designKey, onFindPaths, onCheck, onClose }: Props) {
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [result, setResult] = useState<{ designKey: string; found: FlowPathsResponse } | null>(null);
  const [pathIndex, setPathIndex] = useState(0);
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [protocol, setProtocol] = useState("tcp");
  const [verdict, setVerdict] = useState<FlowCheckResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [working, setWorking] = useState(false);

  const label = (id: string) => (id === INTERNET_ID ? "Internet clients" : options.find((o) => o.id === id)?.label ?? id);
  const stale = result !== null && result.designKey !== designKey;
  const found = result && !stale ? result.found : null;
  const path = found?.paths[pathIndex] ?? null;
  const { ports, missing } = path ? collectPorts(path.hops, typed) : { ports: {}, missing: null };
  const idle = busy || working;
  const answer = found && verdict ? flowLabel(verdict.flow, label) : null;

  const choosePath = (p: FlowPath, index: number) => { setPathIndex(index); setTyped(suggestedPorts(p.hops)); setVerdict(null); };
  const reset = () => { setResult(null); setVerdict(null); setError(null); };

  const find = async () => {
    setWorking(true); reset();
    try {
      const res = await onFindPaths(start, end);
      setResult({ designKey, found: res });
      choosePath(res.paths[0] ?? { nodes: [], hops: [] }, 0);
    } catch (err) {
      setError(describeSimError(err));
    } finally {
      setWorking(false);
    }
  };

  const check = async () => {
    if (!path) return;
    setWorking(true); setError(null);
    try {
      setVerdict(await onCheck(path, protocol, ports));
    } catch (err) {
      setError(describeSimError(err));
    } finally {
      setWorking(false);
    }
  };

  return (
    <section className="flow-trace" aria-label="Trace a flow" data-testid="flow-trace-panel">
      <div className="flow-trace-row">
        <strong>Trace a flow</strong>
        <label>From
          <select aria-label="Flow start" data-testid="flow-start" value={start} onChange={(e) => { setStart(e.target.value); reset(); }}>
            <option value="" disabled>Choose where traffic starts</option>
            <option value={INTERNET_ID}>Internet clients</option>
            {options.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
          </select>
        </label>
        <label>To
          <select aria-label="Flow end" data-testid="flow-end" value={end} onChange={(e) => { setEnd(e.target.value); reset(); }}>
            <option value="" disabled>Choose where it should end</option>
            {options.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
          </select>
        </label>
        <label>Protocol
          <select aria-label="Flow protocol" value={protocol} onChange={(e) => { setProtocol(e.target.value); setVerdict(null); }}>
            <option value="tcp">TCP</option><option value="udp">UDP</option>
          </select>
        </label>
        <button className="primary-action" data-testid="flow-find" disabled={idle || !start || !end || start === end} onClick={() => void find()}>Find path</button>
        <button className="traffic-close" aria-label="Close trace a flow" onClick={onClose}>×</button>
      </div>

      {error && <p className="flow-trace-error" role="alert">{error}</p>}
      {stale && <p className="flow-trace-none" data-testid="flow-stale" role="status">{DESIGN_CHANGED}</p>}
      {found && found.paths.length === 0 && <p className="flow-trace-none" data-testid="flow-no-path" role="status">{namesIn(found.reason ?? "", label)}</p>}

      {found && found.paths.length > 1 && (
        <fieldset className="flow-trace-paths">
          <legend>The design draws {found.paths.length} paths. Choose one to check.</legend>
          {found.paths.map((p, i) => (
            <label key={i}><input type="radio" name="flow-path" data-testid={`flow-path-${i}`} checked={i === pathIndex} onChange={() => choosePath(p, i)} />
              {p.nodes.map(label).join(" → ")}</label>
          ))}
        </fieldset>
      )}

      {path && path.hops.length > 0 && (
        <div className="flow-trace-hops">
          <p className="flow-trace-route" data-testid="flow-route">{path.nodes.map(label).join(" → ")}</p>
          {path.hops.map((h) => h.needs_port ? (
            <label key={h.to} className="flow-trace-port">{label(h.from)} → {label(h.to)} port
              <input aria-label={`Port into ${label(h.to)}`} data-testid={`flow-port-${h.to}`} inputMode="numeric" size={6} value={typed[h.to] ?? ""}
                onChange={(e) => { setTyped({ ...typed, [h.to]: e.target.value }); setVerdict(null); }} />
              {h.suggested_from && typed[h.to] === String(h.suggested_port) && <span className="flow-trace-hint">from "{h.suggested_from}"</span>}
            </label>
          ) : (
            <span key={h.to} className="flow-trace-lookup">{label(h.from)} looks up {label(h.to)} (a name lookup, no port)</span>
          ))}
          <button className="primary-action" data-testid="flow-check" disabled={idle || !!missing} onClick={() => void check()}
            title={missing ? `Enter a port for the hop into ${label(missing.to)}. Ports are never assumed.` : "Check this flow"}>Check flow</button>
          {missing && <span className="flow-trace-hint">Enter a port for the hop into {label(missing.to)}; ports are never assumed.</span>}
        </div>
      )}

      {answer && <p className="flow-trace-verdict" data-tone={answer.tone} data-testid="flow-verdict" role="status">{answer.text}</p>}
      {answer && !verdict!.flow.Flows && <Details value={verdict!.flow} />}
    </section>
  );
}
