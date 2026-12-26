import { useContext } from "react";
import type { RuleHint } from "./api";
import { NetworkHelpContext, hintAt } from "./networkHelp";
import { PageLink } from "./PageLink";
import { pageWords } from "./sourcePages";

// A question the server has about a field of a rule, right under it: "Did you mean 65535?". What is typed stays unless
// somebody presses the button.
export function RuleHintNote({ id, rule, field, value }: { id: string; rule: number; field: RuleHint["field"]; value: string | number | undefined }) {
  const { hints = [], onHint } = useContext(NetworkHelpContext);
  const hint = hintAt(hints, id, rule, field, value);
  return <div role="status">{hint && <div className="rule-hint" data-testid="rule-hint">
    <span>{hint.says}</span>
    {hint.fix && <button type="button" onClick={() => onHint?.(hint.fix!)}>{hint.fix.label}</button>}
    {hint.source && <PageLink href={hint.source.url} title={hint.source.quote} about={`on: ${hint.says}`}>{pageWords(hint.source.url)}</PageLink>}
  </div>}</div>;
}
