import { useEffect, useReducer, useRef, useState } from "react";
import { fromStored, getStoredNarratives, initialNarrativeState, LLM_NOTICE, narrativeReducer, streamNarratives, type NarrativeState } from "./narratives";
import { Details } from "../Details";
import { narrativeWords } from "../findingWords";
import { plainNames } from "../simulationLabels";

// NarrativesPanel (PC-154) shows the LLM-written explanations of ONE version's findings, visibly
// separate from them and labelled as model-written. Stored narratives show automatically;
// generating new ones is an explicit click because a run costs minutes and tokens. It computes
// nothing: a degraded narrative layer is a banner, never an error, and the findings above are
// complete either way.

interface Names { nameOf: (id: string) => string; nameOfFinding: (id: string) => string }

export function NarrativesPanel({ sessionID, version, ...names }: { sessionID: string; version: number } & Names) {
  const [state, dispatch] = useReducer(narrativeReducer, initialNarrativeState);
  const [loaded, setLoaded] = useState(false);
  const closeRef = useRef<null | (() => void)>(null);

  // Stored narratives for this version show without any action; a different version starts clean.
  useEffect(() => {
    let cancelled = false;
    closeRef.current?.();
    dispatch({ type: "reset" });
    setLoaded(false);
    getStoredNarratives(sessionID, version)
      .then((set) => {
        if (!cancelled && set) dispatch({ type: "load", state: fromStored(set) });
      })
      .catch(() => undefined) // not being able to read stored narratives is not an error state
      .finally(() => !cancelled && setLoaded(true));
    return () => {
      cancelled = true;
      closeRef.current?.();
    };
  }, [sessionID, version]);

  const generate = () => {
    closeRef.current?.();
    closeRef.current = streamNarratives(sessionID, version, dispatch);
  };

  return <PanelBody state={state} loaded={loaded} onGenerate={generate} version={version} {...names} />;
}

function PanelBody({ state, loaded, onGenerate, version, nameOf, nameOfFinding }: { state: NarrativeState; loaded: boolean; onGenerate: () => void; version: number } & Names) {
  const has = state.annotations.length > 0;
  return (
    <section className="report-card report-ai" data-testid="narratives-panel" aria-label="Explanations written by AI">
      <h2>Explanations of version {version} (written by AI)</h2>
      <p data-testid="narratives-notice">
        {LLM_NOTICE}
      </p>

      {state.phase === "degraded" && (
        <div className="report-limit" role="status" data-testid="narratives-degraded">
          {has ? "Some explanations are missing" : "No explanations"}: {state.degradedReason ?? "the AI service gave none"}. The answers above do not depend on them.
        </div>
      )}
      {state.phase === "streaming" && (
        <div role="status" data-testid="narratives-streaming">
          Writing… {state.annotations.length} so far
        </div>
      )}

      {(state.phase === "idle" || state.phase === "degraded") && loaded && (
        <button onClick={onGenerate} data-testid="generate-narratives">
          {has || state.phase === "degraded" ? "Try again" : "Explain with AI"}
        </button>
      )}

      {has && (
        <ul className="lab-list" data-testid="narratives-list">
          {state.annotations.map((a) => (
            <li key={a.finding_id} data-testid="narrative">
              <strong>{nameOfFinding(a.finding_id)}</strong>
              <div>{narrativeWords(a.narrative, nameOf, nameOfFinding)}</div>
              <div className="report-note">
                Based on: {a.cited_evidence.map((e) => plainNames(e, nameOf)).join(", ")} · written by a language model
              </div>
              <Details value={a} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
