import { useEffect, useState } from "react";
import { getFaultCatalog, runLocalFault, type CodeHypothesis, type FaultCatalog, type LocalFaultReport } from "./api";
import { FAULT_DEFAULTS, faultHint, obsText, OUTCOME_COPY, PARAM_LABEL, toFault } from "./faultTest";
import { METHODS, requestHint, toRequest } from "./journeyLive";

// Which faults can test a hypothesis, by the local test the server named for it. The server
// refuses any other pairing; this only keeps the list short.
const FAULTS_FOR: Record<string, string[]> = {
  "fault:slow_dependency": ["latency", "jitter", "bandwidth", "slow_then_dead"],
  "fault:dependency_down": ["cut", "drop"],
};

// FaultTester (PC-174): inject a fault between a running app and the local AWS, send a request, and
// read what the app did. With a hypothesis, the outcome is recorded against it by the server.
// Nothing here decides an outcome.
export function FaultTester({ sessionID, apps, hypothesis, onDone }: {
  sessionID: string;
  apps: { id: string; label: string }[];
  hypothesis?: CodeHypothesis;
  onDone?: (r: LocalFaultReport) => void;
}) {
  const [catalog, setCatalog] = useState<FaultCatalog | null>(null);
  const kinds = hypothesis ? FAULTS_FOR[hypothesis.checkKind] ?? [] : null;
  const [kind, setKind] = useState(kinds?.[0] ?? "latency");
  const [values, setValues] = useState<Record<string, string>>(FAULT_DEFAULTS[kind] ?? {});
  const [node, setNode] = useState(hypothesis?.nodeId ?? apps[0]?.id ?? "");
  const [form, setForm] = useState({ method: "POST", path: "/orders", port: "8080", body: '{"item":"book","qty":1}' });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<LocalFaultReport | null>(null);
  useEffect(() => { void getFaultCatalog().then(setCatalog).catch(() => undefined); }, []);

  const pick = (k: string) => { setKind(k); setValues(FAULT_DEFAULTS[k] ?? {}); };
  const hint = faultHint(kind, values) || requestHint(form);
  const run = async () => {
    setBusy(true); setError(null); setReport(null);
    try {
      const r = await runLocalFault(sessionID, { nodeId: node, fault: toFault(kind, values), request: toRequest(form), ...(hypothesis ? { hypothesisId: hypothesis.id } : {}) });
      setReport(r); onDone?.(r);
    } catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally { setBusy(false); }
  };

  if (hypothesis && kinds && kinds.length === 0) {
    return <p data-testid="fault-not-a-fault" style={{ fontSize: 12 }}>This one is checked by a different kind of test ({hypothesis.checkKind}), not a fault.</p>;
  }
  const entries = (catalog?.faults ?? []).filter((f) => !kinds || kinds.includes(f.kind));
  const res = report?.result;
  return (
    <div data-testid="fault-tester" style={{ fontSize: 12, display: "grid", gap: 8, marginTop: 6 }}>
      <span style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
        {!hypothesis && (
          <select aria-label="App" data-testid="fault-app" value={node} onChange={(e) => setNode(e.target.value)}>
            {apps.map((a) => <option key={a.id} value={a.id}>{a.label || a.id}</option>)}
          </select>
        )}
        <select aria-label="Fault" data-testid="fault-kind" value={kind} onChange={(e) => pick(e.target.value)}>
          {(entries.length ? entries : (kinds ?? Object.keys(FAULT_DEFAULTS)).map((k) => ({ kind: k, name: k }))).map((f) => <option key={f.kind} value={f.kind}>{f.name}</option>)}
        </select>
        {Object.keys(FAULT_DEFAULTS[kind] ?? {}).map((p) => (
          <label key={p}>{PARAM_LABEL[p]} <input data-testid={`fault-param-${p}`} style={{ width: 70 }} value={values[p] ?? ""} onChange={(e) => setValues({ ...values, [p]: e.target.value })} /></label>
        ))}
      </span>
      <span style={{ display: "flex", gap: 8 }}>
        <select aria-label="Method" data-testid="fault-request-method" value={form.method} onChange={(e) => setForm({ ...form, method: e.target.value })}>{METHODS.map((m) => <option key={m}>{m}</option>)}</select>
        <input aria-label="Path" data-testid="fault-request-path" value={form.path} onChange={(e) => setForm({ ...form, path: e.target.value })} style={{ flex: 1 }} />
        <input aria-label="Port inside the container" data-testid="fault-request-port" value={form.port} onChange={(e) => setForm({ ...form, port: e.target.value })} style={{ width: 60 }} />
      </span>
      <textarea aria-label="Request body (JSON, optional)" data-testid="fault-request-body" rows={1} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} />
      <span style={{ color: "var(--muted)" }}>The request should make your app use AWS, or the fault has nothing to break. It applies to all of the app's traffic to the local AWS, not one service.</span>
      {hint && <span data-testid="fault-hint" style={{ color: "var(--muted)" }}>{hint}</span>}
      <button data-testid="fault-run" disabled={busy || hint !== "" || !node} onClick={() => void run()}>{busy ? "Testing… (this can take a while)" : "Test with this fault"}</button>
      {error && <p role="alert" data-testid="fault-error" className="toolbar-error">{error}</p>}
      {res && (
        <div data-testid="fault-result" data-outcome={res.outcome} style={{ borderTop: "1px solid var(--line)", paddingTop: 4 }}>
          <strong data-testid="fault-outcome">{OUTCOME_COPY[res.outcome]}</strong>
          <div data-testid="fault-observed">Without the fault: {obsText(res.baseline)}. With it: {obsText(res.during)}. After: {obsText(res.after)}. <em>({res.label})</em></div>
          <div data-testid="fault-evidence" style={{ color: "var(--muted)" }}>{res.evidence}</div>
          {hypothesis && <div data-testid="fault-recorded">{report?.recorded ? "Recorded against this hypothesis." : "Not recorded against the hypothesis."}{report?.notes?.length ? ` ${report.notes.join(" ")}` : ""}</div>}
        </div>
      )}
      {!hypothesis && catalog && (
        <ul data-testid="fault-unsupported" style={{ margin: "4px 0 0", paddingLeft: 16, color: "var(--muted)" }}>
          {catalog.unsupported.map((u) => <li key={u.id}><strong>{u.name}:</strong> {u.reason}</li>)}
        </ul>
      )}
    </div>
  );
}
