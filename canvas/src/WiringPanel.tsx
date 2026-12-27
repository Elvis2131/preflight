import { useEffect, useState } from "react";
import { planWiring, type AppWiring } from "./api";
import { serialize } from "./serialize";
import type { Edge, Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import { validateAppName, withRename, type AppLink } from "./appLink";
import { displayValue, isRenamable, otherAppNames } from "./wiring";

// WiringPanel (PC-169) shows exactly which environment variables Preflight will give this app's
// container, what each currently holds, and lets the user say what their app calls each one.
// Every name and value is the server's answer for the current design; the panel computes nothing.
export function WiringPanel({
  nodeID, nodes, edges, link, editable, onLinkChange,
}: {
  nodeID: string;
  nodes: Node<CanvasNodeData>[];
  edges: Edge<CanvasEdgeData>[];
  link: AppLink;
  editable: boolean;
  onLinkChange: (l: AppLink) => void;
}) {
  const [plan, setPlan] = useState<AppWiring | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({});

  // Re-ask whenever the design that matters changes. The document is the serialized canvas, so
  // what is asked is exactly what would be saved.
  const doc = JSON.stringify(serialize(nodes, edges));
  useEffect(() => {
    let cancelled = false;
    planWiring(JSON.parse(doc))
      .then((all) => { if (!cancelled) { setPlan(all.find((w) => w.nodeId === nodeID) ?? null); setError(null); } })
      .catch((e) => { if (!cancelled) setError(e instanceof Error ? e.message : String(e)); });
    return () => { cancelled = true; };
  }, [doc, nodeID]);

  const rename = (preflightName: string, appName: string, vars: AppWiring["vars"]) => {
    const trimmed = appName.trim();
    const err = trimmed === "" ? "" : validateAppName(trimmed, otherAppNames(vars, preflightName));
    setRowErrors((r) => ({ ...r, [preflightName]: err }));
    if (!err) onLinkChange(withRename(link, preflightName, trimmed));
  };

  return (
    <section data-testid="wiring-panel" aria-labelledby="wiring-heading" style={{ marginTop: 12, paddingTop: 8, borderTop: "1px solid var(--line)" }}>
      <h3 id="wiring-heading" style={{ fontSize: 12, margin: "0 0 4px" }}>Injected variables</h3>
      <p style={{ fontSize: 11, color: "var(--subtle)", margin: "0 0 6px" }}>
        These are given to this app when it runs against the local environment. Only the services this box has a connection to appear here. The credentials are dummy values for the local emulator, never real ones.
      </p>
      {error && <p role="alert" data-testid="wiring-error" style={{ fontSize: 11, color: "var(--danger-ink)" }}>{error}</p>}
      {plan && (
        <table style={{ width: "100%", fontSize: 11, borderCollapse: "collapse" }}>
          <thead><tr><th align="left">Variable</th><th align="left">Value</th>{editable && <th align="left">Your app calls it</th>}</tr></thead>
          <tbody>
            {plan.vars.map((v) => (
              <tr key={v.name} data-testid="wired-var" data-name={v.name} data-pending={v.pending ? "true" : "false"} data-secret={v.secret ? "true" : "false"} style={{ borderTop: "1px solid var(--line)" }}>
                <td style={{ overflowWrap: "anywhere", paddingRight: 6 }}><code>{v.name}</code></td>
                <td style={{ overflowWrap: "anywhere", paddingRight: 6, color: v.pending || v.secret ? "var(--subtle)" : "var(--ink)" }}>{displayValue(v)}</td>
                {editable && (
                  <td>
                    {isRenamable(v) ? (
                      <>
                        <input aria-label={`Name your app uses for ${v.name}`} style={{ width: "100%", fontSize: 11 }} placeholder="same name" defaultValue={link.envMap?.[v.name] ?? ""} spellCheck={false} autoComplete="off"
                          aria-invalid={!!rowErrors[v.name]} onBlur={(e) => rename(v.name, e.target.value, plan.vars)} />
                        {rowErrors[v.name] && <div role="alert" style={{ fontSize: 11, color: "var(--danger-ink)" }}>{rowErrors[v.name]}</div>}
                      </>
                    ) : <span style={{ color: "var(--subtle)" }}>fixed</span>}
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {plan && !editable && (link.envMap && Object.keys(link.envMap).length > 0) && <p style={{ fontSize: 11, color: "var(--subtle)" }}>Switch to Design to change the names.</p>}
      {plan?.warnings?.map((w) => <p key={w} data-testid="wiring-warning" style={{ fontSize: 11, color: "var(--warning-ink)", margin: "4px 0 0" }}>{w}</p>)}
      {plan?.unreachable?.map((u) => <p key={u} data-testid="wiring-unreachable" style={{ fontSize: 11, color: "var(--muted)", margin: "4px 0 0" }}>{u}</p>)}
      {plan?.unusedMappings && plan.unusedMappings.length > 0 && (
        <p data-testid="wiring-unused" style={{ fontSize: 11, color: "var(--muted)", margin: "4px 0 0" }}>
          Not used: {plan.unusedMappings.join(", ")} (this box has no connection to that service).
        </p>
      )}
    </section>
  );
}
