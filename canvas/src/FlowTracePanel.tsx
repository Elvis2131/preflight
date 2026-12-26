import { useEffect, useRef, useState } from "react";
import { describeSimError, type FlowCheckResponse, type FlowHop, type FlowPath, type FlowPathsResponse } from "./api";
import { collectPorts, INTERNET_ID, isUntouchedDefault, portsForProtocol, suggestedPorts, type FlowNodeOption, type FlowProtocol } from "./flowTrace";
import { Answer, StepAnswers } from "./AnswerMark";
import { Details } from "./Details";
import { connectionWords } from "./connectionWords";
import { journeyReason, journeyWords, serverText } from "./designTest";
import { PageLink } from "./PageLink";
import { DESIGN_CHANGED, namesIn } from "./simulationLabels";
import { pageWords } from "./sourcePages";

// "Check one path": pick where traffic starts and where it should end, with no journey declared first.
// The server finds the connections the design draws between the two and gives the verdict; this panel only
// collects the two ends and the ports, and shows what comes back. A documented default port is offered as such.
interface Props {
  options: FlowNodeOption[];
  // The name of any part. An answer also speaks of parts traffic cannot start or end at, such as a VPC endpoint.
  names: (id: string) => string;
  busy: boolean;
  // Identifies the design on screen. A path or verdict found for a different one is out of date.
  designKey: string;
  onFindPaths: (start: string, end: string) => Promise<FlowPathsResponse>;
  onCheck: (path: FlowPath, protocol: string, ports: Record<string, number>) => Promise<FlowCheckResponse>;
  onClose: () => void;
  // A refused workload value, by the name of its field.
  inWords: (message: string) => string;
}

export function FlowTracePanel({ options, names, busy, designKey, onFindPaths, onCheck, onClose, inWords }: Props) {
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [result, setResult] = useState<{ designKey: string; found: FlowPathsResponse } | null>(null);
  const [pathIndex, setPathIndex] = useState(0);
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [protocol, setProtocol] = useState<FlowProtocol>("tcp");
  const [verdict, setVerdict] = useState<FlowCheckResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [working, setWorking] = useState(false);

  const label = (id: string) => (id === INTERNET_ID ? "Internet clients" : options.find((o) => o.id === id)?.label ?? names(id));
  const stale = result !== null && result.designKey !== designKey;
  const found = result && !stale ? result.found : null;
  const path = found?.paths[pathIndex] ?? null;
  const { ports, missing } = path ? collectPorts(path.hops, typed, protocol) : { ports: {}, missing: null };
  const idle = busy || working;
  const answer = found && verdict ? verdict.flow : null;
  // The path ends at a name. Looking one up is not sending traffic to it, so nothing there was checked.
  const onlyLookedUp = path?.hops.at(-1)?.name_lookup ? path.hops.at(-1)! : null;
  const words = answer && (answer.Flows && onlyLookedUp ? connectionWords("could_not_check") : journeyWords(answer));

  // The answer is below the ports, so it is brought into view.
  const answerRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (verdict) answerRef.current?.scrollIntoView({ block: "start" }); }, [verdict]);

  const choosePath = (p: FlowPath, index: number) => { setPathIndex(index); setTyped(suggestedPorts(p.hops, protocol)); setVerdict(null); };
  const chooseProtocol = (next: FlowProtocol) => { setTyped(portsForProtocol(path?.hops ?? [], typed, protocol, next)); setProtocol(next); setVerdict(null); };
  const reset = () => { setResult(null); setVerdict(null); setError(null); };

  const find = async () => {
    setWorking(true); reset();
    try {
      const res = await onFindPaths(start, end);
      setResult({ designKey, found: res });
      choosePath(res.paths[0] ?? { nodes: [], hops: [] }, 0);
    } catch (err) {
      setError(inWords(describeSimError(err)));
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
      setError(inWords(describeSimError(err)));
    } finally {
      setWorking(false);
    }
  };

  return (
    <section className="flow-trace" aria-label="Check one path" data-testid="flow-trace-panel">
      <div className="flow-trace-head">
        <h2>Check one path</h2>
        <button className="icon-action quiet-action" aria-label="Close check one path" title="Back to the test results" onClick={onClose}>×</button>
      </div>
      <p className="test-note">Pick where traffic starts and ends. Preflight finds the way your drawing gives it and checks each step.</p>
      <div className="flow-trace-ends">
        <label>From
          <select autoFocus data-testid="flow-start" value={start} onChange={(e) => { setStart(e.target.value); reset(); }}>
            <option value="" disabled>Choose where traffic starts</option>
            <option value={INTERNET_ID}>Internet clients</option>
            {options.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
          </select>
        </label>
        <label>To
          <select data-testid="flow-end" value={end} onChange={(e) => { setEnd(e.target.value); reset(); }}>
            <option value="" disabled>Choose where it should end</option>
            {options.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
          </select>
        </label>
        <label>Protocol
          <select value={protocol} onChange={(e) => chooseProtocol(e.target.value as FlowProtocol)}>
            <option value="tcp">TCP</option><option value="udp">UDP</option>
          </select>
        </label>
        <button data-testid="flow-find" disabled={idle || !start || !end || start === end} onClick={() => void find()}>{working && !found ? "Looking…" : "Find path"}</button>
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

      {found?.paths_truncated && found.paths.length > 0 && (
        <p className="flow-trace-none" data-testid="flow-paths-truncated" role="status">Only the {found.paths_truncated.shown === 1 ? "shortest path is" : `${found.paths_truncated.shown} shortest paths are`} listed. Your design may draw more.</p>
      )}

      {path && path.hops.length > 0 && (
        <div className="flow-trace-hops">
          <p className="flow-trace-route" data-testid="flow-route">{path.nodes.map(label).join(" → ")}</p>
          {path.hops.map((h) => h.needs_port ? (
            <label key={h.to} className="flow-trace-port"><span>{label(h.from)} → {label(h.to)} port</span>
              <input aria-label={`Port into ${label(h.to)}`} data-testid={`flow-port-${h.to}`} inputMode="numeric" size={6} value={typed[h.to] ?? ""}
                onChange={(e) => { setTyped({ ...typed, [h.to]: e.target.value }); setVerdict(null); }} />
              {h.suggested_from && typed[h.to] === String(h.suggested_port) && <span className="flow-trace-hint">from "{h.suggested_from}"</span>}
              {isUntouchedDefault(h, typed, protocol) && <DefaultPortNote hop={h} />}
            </label>
          ) : h.name_lookup ? (
            <span key={h.to} className="flow-trace-lookup">{label(h.from)} looks up {label(h.to)} (a name lookup, no port)</span>
          ) : (
            <span key={h.to} className="flow-trace-lookup">{label(h.from)} → {label(h.to)}: no port needed; {namesIn(h.no_port_reason ?? "", label)}</span>
          ))}
          <button data-testid="flow-check" disabled={idle || !!missing} onClick={() => void check()}>{working ? "Checking…" : "Check path"}</button>
          {missing && <span className="flow-trace-hint" data-testid="flow-question">{missing.port_question ? serverText(missing.port_question, label) : `Enter the port for ${label(missing.from)} → ${label(missing.to)}: your design does not say which one it uses.`}</span>}
        </div>
      )}

      {answer && words && <div ref={answerRef} className="flow-trace-verdict" data-tone={words.tone} data-testid="flow-verdict" role="status">
        <Answer words={words} />{!answer.Flows ? <p>{journeyReason(answer, label)}</p>
          : onlyLookedUp && <p>At {label(onlyLookedUp.to)}: {namesIn(onlyLookedUp.no_port_reason ?? "only the name is looked up", label)}. Choose the service the name leads to.</p>}
      </div>}
      {answer && verdict!.assumptions?.map((a) => <p key={a} className="flow-trace-none" data-testid="flow-assumption">{serverText(a, label)}</p>)}
      {answer && <StepAnswers flow={answer} names={label} rest={path!.hops.filter((h) => !h.name_lookup && !answer.Hops?.some((a) => a.To === h.to)).map((h) => `${label(h.from)} → ${label(h.to)}`)} />}
      {answer && !answer.Flows && <Details value={answer} />}
    </section>
  );
}

// Says that the port in the box is the provider's documented default, and where that is written.
function DefaultPortNote({ hop }: { hop: FlowHop }) {
  const source = hop.default_ports?.find((p) => p.number === hop.suggested_port)?.evidence[0];
  return <span className="flow-trace-hint" data-testid={`flow-default-${hop.to}`}>documented default, change it if yours differs
    {source && <> <PageLink href={source.url} title={source.quote}>{pageWords(source.url)}</PageLink></>}</span>;
}
