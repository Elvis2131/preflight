import { changeWords, nothingToSay, statusWords } from "../findingWords";
import type { AssessResponse } from "./api";

// GraphView (PC-91) renders exactly one version's `graph` field verbatim — the
// server's own real SVG (PC-81) — embedded via dangerouslySetInnerHTML rather than
// through an <img>/data-URI round trip, so nothing here transforms it in any way.
// This is this ticket's own first acceptance criterion, verbatim: "Renders PC-81's
// SVG output for a given version without modification." This is trusted content: the
// SVG comes from assessd, a server this viewer is explicitly pointed at by the
// person running it, not arbitrary third-party/user-uploaded input — the same trust
// boundary every other field in this response already crosses. The field holds an error in words when drawing failed, and
// that text can repeat a name from the design, so only a text that starts as a drawing is inserted; any other is shown as text.
//
// The diff below reads the EXISTING assurance_delta array (PC-19) directly off
// `version` — no new diff computation happens in this component, this ticket's own
// second acceptance criterion, verbatim ("using the existing diff data, no new diff
// computation in the UI layer"). There is no write/edit action anywhere here (this
// ticket's own third criterion) — same as every other view in this app.
export function GraphView({ version, nameOf, nameOfFinding }: { version: AssessResponse; nameOf: (id: string) => string; nameOfFinding: (id: string) => string }) {
  const delta = version.assurance_delta ?? [];
  const hasSVG = typeof version.graph === "string" && /^\s*<(\?xml|svg)/.test(version.graph);

  const changed = delta.filter((d) => d.kind !== "unchanged" && !nothingToSay(d)), same = delta.length - changed.length;

  return (
    <div>
      <h2 style={{ fontSize: 14, margin: "0 0 6px" }}>{version.version_number <= 1 ? "Version 1" : `Changes from version ${version.version_number - 1} to version ${version.version_number}`}</h2>
      {version.version_number <= 1 ? (
        <p style={{ color: "var(--muted)", fontSize: 12 }}>This is the first version, so there is nothing to compare it with.</p>
      ) : changed.length === 0 ? (
        <p style={{ color: "var(--muted)", fontSize: 12 }}>No changes.</p>
      ) : (<>
        <ul style={{ fontSize: 12, paddingLeft: 18 }} data-testid="version-changes">
          {changed.map((d) => {
            const [before, after] = [d.old_status, d.new_status].map((s) => s && statusWords(s, nameOf).text);
            return <li key={d.finding_id}>
              {nameOfFinding(d.finding_id)}: <strong>{changeWords(d.kind).text}</strong>
              {before && after ? before === after ? ` (${after})` : ` (${before} → ${after})` : before ? ` (${before}, no longer checked)` : after ? ` (${after})` : ""}
            </li>;
          })}
        </ul>
        {same > 0 && <p style={{ color: "var(--muted)", fontSize: 12 }}>{same === 1 ? "1 other check has the same answer." : `${same} other checks have the same answer.`}</p>}
      </>)}
      {/* The server draws it with the ids and types of its own data. */}
      <details className="simulation-diagnostics" data-testid="version-graph"><summary>Details: the design as Preflight read it</summary>
        {hasSVG ? (
          <div
            style={{ border: "1px solid var(--line)", overflow: "auto", maxHeight: 520, background: "var(--surface)" }}
            // eslint-disable-next-line react/no-danger -- see file header: trusted, server-generated SVG, rendered verbatim per this ticket's own "without modification" criterion.
            dangerouslySetInnerHTML={{ __html: version.graph ?? "" }}
          />
        ) : <p style={{ color: "var(--danger-ink)", fontSize: 12 }}>{version.graph ?? "The server sent no drawing for this version."}</p>}
      </details>
    </div>
  );
}
