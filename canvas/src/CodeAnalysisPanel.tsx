import { useCallback, useEffect, useState } from "react";
import { getCodeAnalysis, runCodeAnalysis, type CodeAnalysisState } from "./api";
import type { CanvasDocument } from "./types";
import { FaultTester } from "./FaultTester";
import { LoadTester } from "./LoadTester";
import { CODE_PRIVACY_CHANGED } from "./codePrivacy";
import { APP_STATUS_COPY, citationText, STATUS_COPY } from "./codeAnalysis";

// CodeAnalysisPanel (PC-171): where the AI thinks the user's own code may fail under load or when a
// dependency breaks. Every item is a hypothesis with citations and a named test; it stays "not yet
// confirmed" until a real local test decides it. The panel decides nothing.
export function CodeAnalysisPanel({ sessionID, canvas }: { sessionID: string; canvas: CanvasDocument }) {
  const [state, setState] = useState<CodeAnalysisState | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const linked = canvas.nodes.filter((n) => n.app_link).length;
  const label = (id: string) => canvas.nodes.find((n) => n.id === id)?.label || id;

  const refresh = useCallback(() => getCodeAnalysis(sessionID).then(setState).catch(() => undefined), [sessionID]);
  useEffect(() => { void refresh(); }, [refresh]);

  const run = async () => {
    setBusy(true);
    setError(null);
    try { setState(await runCodeAnalysis(sessionID, canvas)); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally {
      setBusy(false);
      window.dispatchEvent(new Event(CODE_PRIVACY_CHANGED)); // consent may have been refused; the sent log may have grown
    }
  };

  return (
    <section data-testid="code-analysis-panel" aria-labelledby="code-analysis-heading">
      <h2 id="code-analysis-heading" style={{ fontSize: 15, margin: "0 0 4px" }}>Code analysis</h2>
      <p style={{ fontSize: 12, margin: "0 0 8px", color: "var(--muted)" }}>
        Looks at your own app code for things a diagram cannot show, like calls with no timeout or retries without backoff.
        What it finds are suspicions, not facts: each one says how to test it, and only a local test can confirm it.
      </p>
      <button data-testid="code-analysis-run" disabled={busy || linked === 0} onClick={() => void run()}
        title={linked === 0 ? "Link an app to a service first" : "Send short snippets of your code for analysis (needs your opt-in above)"}>
        {busy ? "Analyzing…" : "Analyze my code"}
      </button>
      {linked === 0 && <p data-testid="code-analysis-nolink" style={{ fontSize: 12, color: "var(--muted)" }}>No service has an app linked yet, so there is no code to look at. Link one in the settings of the service, on Draw.</p>}
      {error && <p role="alert" data-testid="code-analysis-error" className="toolbar-error">{error}</p>}
      {state && state.apps.map((a) => (
        <p key={a.nodeId} data-testid="code-analysis-app" data-status={a.status} style={{ fontSize: 12, margin: "6px 0 0" }}>
          <strong>{a.label || label(a.nodeId)}</strong>: {APP_STATUS_COPY[a.status]}{a.detail ? ` — ${a.detail}` : ""}
          {a.status === "analysed" ? ` (${a.snippetsSent} snippets sent; see the log above)` : ""}
        </p>
      ))}
      {state && state.hypotheses.length > 0 && (
        <ul style={{ listStyle: "none", padding: 0, margin: "10px 0 0", display: "grid", gap: 8 }}>
          {state.hypotheses.map((h) => (
            <li key={h.id} data-testid="code-hypothesis" data-status={h.status} data-pattern={h.pattern}
              style={{ border: "1px solid var(--line)", borderRadius: 8, padding: "8px 10px", fontSize: 12 }}>
              <div data-testid="code-hypothesis-status" style={{ fontWeight: 600, color: h.status === "confirmed" ? "var(--danger-ink)" : "var(--warning-ink)" }}>{STATUS_COPY[h.status]}</div>
              <div style={{ fontWeight: 600, marginTop: 2 }}>{h.title} <span style={{ fontWeight: 400, color: "var(--muted)" }}>· {label(h.nodeId)}</span></div>
              <p style={{ margin: "4px 0" }}>{h.explanation}</p>
              <div data-testid="code-hypothesis-cites">Where: {h.citations.map(citationText).join(", ")}</div>
              <div data-testid="code-hypothesis-check"><strong>How to check:</strong> {h.checkDetail}</div>
              {h.result && <div data-testid="code-hypothesis-result"><strong>Local test:</strong> {h.result.detail}</div>}
              <details data-testid="code-hypothesis-test" style={{ marginTop: 6 }}>
                <summary>Test it on my machine</summary>
                {h.checkKind.startsWith("fault:") && <FaultTester sessionID={sessionID} apps={[]} hypothesis={h} onDone={() => void refresh()} />}
                {h.checkKind.startsWith("load_test:") && <LoadTester sessionID={sessionID} apps={[]} hypothesis={h} onDone={() => void refresh()} />}
                {!h.checkKind.startsWith("fault:") && !h.checkKind.startsWith("load_test:") && <p data-testid="test-not-available" style={{ fontSize: 12 }}>This one needs a kind of test that Preflight can't run on your machine yet.</p>}
              </details>
            </li>
          ))}
        </ul>
      )}
      {state && state.apps.some((a) => a.status === "analysed") && state.hypotheses.length === 0 && (
        <p data-testid="code-analysis-none" style={{ fontSize: 12 }}>No suspected problems were found in the code that was sent. That is not proof there are none: only the code that matched what this analysis looks for was read.</p>
      )}
      {state && state.rejected.length > 0 && (
        <details style={{ fontSize: 12, marginTop: 8 }}>
          <summary>{state.rejected.length} finding{state.rejected.length === 1 ? "" : "s"} discarded</summary>
          <ul>{state.rejected.map((r, i) => <li key={i}>{r.pattern ? `${r.pattern}: ` : ""}{r.reason}</li>)}</ul>
        </details>
      )}
    </section>
  );
}
