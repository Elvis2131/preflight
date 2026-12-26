import { useEffect, useRef, useState } from "react";
import { acceptLocalCosts, cancelLocalLoad, getLocalLoad, startLocalLoad, type CodeHypothesis, type LoadResult } from "./api";
import { METHODS, requestHint, toRequest } from "./journeyLive";
import { LOAD_LABEL, linePoints, OUTCOME_COPY, planHint, SHAPE_HELP, seriesOf, timingStatement, type Series } from "./loadTest";

const CHARTS: { id: Series; title: string; unit: string }[] = [
  { id: "vus", title: "Simultaneous users", unit: "" },
  { id: "rps", title: "Requests per second", unit: "/s" },
  { id: "errors", title: "Errors per second", unit: "/s" },
  { id: "avgMs", title: "Average response time", unit: " ms" },
  { id: "cpu", title: "App CPU", unit: "%" },
  { id: "mem", title: "App memory", unit: " MiB" },
  { id: "conns", title: "App connections to the local AWS", unit: "" },
];

function Chart({ r, s, title, unit }: { r: LoadResult; s: Series; title: string; unit: string }) {
  const values = seriesOf(r.samples, s);
  const line = linePoints(values, 240, 50);
  return (
    <figure data-testid={`load-chart-${s}`} style={{ margin: 0 }}>
      <figcaption style={{ fontSize: 11 }}>{title} <span style={{ color: "var(--muted)" }}>· max {Math.round(line.max * 10) / 10}{unit} · {LOAD_LABEL}</span></figcaption>
      <svg width={240} height={54} viewBox="0 0 240 54" role="img" aria-label={`${title}, ${LOAD_LABEL}`} style={{ border: "1px solid var(--line)", borderRadius: 4 }}>
        <polyline points={line.points} fill="none" stroke="var(--accent)" strokeWidth={1.5} transform="translate(0 2)" />
      </svg>
    </figure>
  );
}

// LoadTester (PC-175): run a ramp, spike or soak against a running app and watch it live. With a
// hypothesis, the server records the verdict against it. Every figure says it was measured on this
// machine, and nothing here is a performance claim about AWS. Nothing here decides a verdict.
export function LoadTester({ sessionID, apps, hypothesis, onDone }: {
  sessionID: string;
  apps: { id: string; label: string }[];
  hypothesis?: CodeHypothesis;
  onDone?: (r: LoadResult) => void;
}) {
  const [shape, setShape] = useState<"ramp" | "spike" | "soak">("ramp");
  const [conc, setConc] = useState("40");
  const [secs, setSecs] = useState("20");
  const [node, setNode] = useState(hypothesis?.nodeId ?? apps[0]?.id ?? "");
  const [form, setForm] = useState({ method: "POST", path: "/orders", port: "8080", body: '{"item":"book","qty":1}' });
  const [limit, setLimit] = useState("20");
  const [runID, setRunID] = useState<string | null>(null);
  const [res, setRes] = useState<LoadResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [accepted, setAccepted] = useState(false);
  const stopPolling = useRef(false);
  const wantsLimit = !hypothesis || hypothesis.pattern === "oversized_pool";

  useEffect(() => {
    if (!runID) return;
    stopPolling.current = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        const r = await getLocalLoad(sessionID, runID);
        setRes(r);
        if (r.status !== "running") { onDone?.(r); return; }
      } catch (e) { setError(e instanceof Error ? e.message : String(e)); return; }
      if (!stopPolling.current) timer = setTimeout(() => void tick(), 1000);
    };
    void tick();
    return () => { stopPolling.current = true; clearTimeout(timer); };
    // onDone is a callback the parent may recreate each render; polling must not restart for it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runID, sessionID]);

  const hint = planHint({ concurrency: conc, seconds: secs }) || requestHint(form);
  const running = res?.status === "running" || (!!runID && !res);
  const start = async () => {
    setError(null); setRes(null); setAccepted(false);
    try {
      const id = await startLocalLoad(sessionID, {
        nodeId: node, hypothesisId: hypothesis?.id,
        plan: { shape, concurrency: Number(conc), seconds: Number(secs), request: toRequest(form) },
        ...(wantsLimit && limit.trim() ? { declaredConnectionLimit: Number(limit) } : {}),
      });
      setRunID(id);
    } catch (e) { setError(e instanceof Error ? e.message : String(e)); }
  };

  return (
    <div data-testid="load-tester" style={{ fontSize: 12, display: "grid", gap: 8, marginTop: 6 }}>
      <span style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
        {!hypothesis && (
          <select aria-label="App" data-testid="load-app" value={node} onChange={(e) => setNode(e.target.value)}>
            {apps.map((a) => <option key={a.id} value={a.id}>{a.label || a.id}</option>)}
          </select>
        )}
        <select aria-label="Load shape" data-testid="load-shape" value={shape} onChange={(e) => setShape(e.target.value as typeof shape)}>
          <option value="ramp">Ramp</option><option value="spike">Spike</option><option value="soak">Soak</option>
        </select>
        <label>Users <input data-testid="load-concurrency" style={{ width: 54 }} value={conc} onChange={(e) => setConc(e.target.value)} /></label>
        <label>Seconds <input data-testid="load-seconds" style={{ width: 54 }} value={secs} onChange={(e) => setSecs(e.target.value)} /></label>
      </span>
      <span style={{ color: "var(--muted)" }}>{SHAPE_HELP[shape]} The test sets how many users are in flight at once, not a request rate.</span>
      <span style={{ display: "flex", gap: 8 }}>
        <select aria-label="Method" data-testid="load-request-method" value={form.method} onChange={(e) => setForm({ ...form, method: e.target.value })}>{METHODS.map((m) => <option key={m}>{m}</option>)}</select>
        <input aria-label="Path" data-testid="load-request-path" value={form.path} onChange={(e) => setForm({ ...form, path: e.target.value })} style={{ flex: 1 }} />
        <input aria-label="Port inside the container" data-testid="load-request-port" value={form.port} onChange={(e) => setForm({ ...form, port: e.target.value })} style={{ width: 60 }} />
      </span>
      <textarea aria-label="Request body (JSON, optional)" data-testid="load-request-body" rows={1} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} />
      {wantsLimit && (
        <label>Connections your database allows (you know this; the lab cannot)
          <input data-testid="load-conn-limit" style={{ width: 60, marginLeft: 6 }} value={limit} onChange={(e) => setLimit(e.target.value)} />
        </label>
      )}
      {hint && <span data-testid="load-hint" style={{ color: "var(--muted)" }}>{hint}</span>}
      <span style={{ display: "flex", gap: 8 }}>
        <button data-testid="load-run" disabled={running || hint !== "" || !node} onClick={() => void start()}>{running ? "Running…" : "Run load test"}</button>
        {running && runID && <button data-testid="load-cancel" onClick={() => void cancelLocalLoad(sessionID, runID).catch(() => undefined)}>Cancel</button>}
      </span>
      {error && <p role="alert" data-testid="load-error" className="toolbar-error">{error}</p>}
      {res && (
        <div data-testid="load-result" data-status={res.status} style={{ display: "grid", gap: 6 }}>
          <strong>{res.status === "running" ? "Running" : res.status === "done" ? "Finished" : res.status === "cancelled" ? "Cancelled" : "Failed"} <span style={{ fontWeight: 400, color: "var(--muted)" }}>({LOAD_LABEL})</span></strong>
          {res.error && <span>{res.error}</span>}
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>{CHARTS.map((c) => <Chart key={c.id} r={res} s={c.id} title={c.title} unit={c.unit} />)}</div>
          <div data-testid="load-totals">{res.totals.requests} requests, {Math.round(res.totals.errorRate * 1000) / 10}% errors, median {res.totals.medianMs} ms, up to {res.totals.peakVus} users, at most {res.totals.peakConnections} connections to the local AWS ({LOAD_LABEL}).</div>
          {res.status !== "running" && (
            <>
              <div data-testid="load-selfcheck" data-claim={String(res.generatorCheck.claimTiming)}>
                <strong>Is the load generator distorting this?</strong> {timingStatement(res)}
              </div>
              {res.verdict && (
                <div data-testid="load-verdict" data-outcome={res.verdict.outcome}>
                  <strong>{OUTCOME_COPY[res.verdict.outcome]}</strong>
                  <div style={{ color: "var(--muted)" }}>{res.verdict.evidence}</div>
                  {hypothesis && <div data-testid="load-recorded">{res.recorded ? "Recorded against this hypothesis." : "Not recorded against the hypothesis."}</div>}
                </div>
              )}
              <div data-testid="load-costs" data-available={String(res.costs.available)}>
                {res.costs.available ? (
                  <>
                    <strong>Measured per-request costs:</strong> {res.costs.cpuMsPerRequest} ms of CPU per request, up to {res.costs.peakMemMiB} MiB of memory, {res.costs.connectionsPerUser} connection{res.costs.connectionsPerUser === 1 ? "" : "s"} per user. Tagged "{res.costs.tag}".
                    {res.acceptedCosts || accepted
                      ? <span data-testid="load-costs-accepted"> Accepted as a suggested input, tagged "{res.costs.tag}".</span>
                      : <button data-testid="load-costs-accept" onClick={() => void acceptLocalCosts(sessionID, res.runId).then(() => setAccepted(true)).catch((e) => setError(e instanceof Error ? e.message : String(e)))}>Accept as a suggested input</button>}
                  </>
                ) : <span>{res.costs.why}</span>}
              </div>
            </>
          )}
        </div>
      )}
    </div>
  );
}
