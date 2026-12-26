import type { ConnectionCheck, JourneyFlowResult } from "./api";
import { connectionWords, type ConnectionTone, type ConnectionWords } from "./connectionWords";
import { networkWords, serverText } from "./designTest";
import { StatusIcon } from "./StatusMark";

// The mark that goes with an answer. The words next to it carry the meaning. A warning somebody accepted has a mark of
// its own, never the one of a pass.
export function AnswerMark({ tone, accepted }: { tone: ConnectionTone; accepted?: boolean }) {
  return <span className="answer-mark"><StatusIcon shape={accepted ? "accepted" : tone} /></span>;
}

export function Answer({ words, accepted }: { words: ConnectionWords; accepted?: boolean }) {
  return <span className="answer" data-tone={words.tone}><AnswerMark tone={words.tone} accepted={accepted} />{words.text}</span>;
}

// More than one documented way is a list, not one long sentence.
function Ways({ ways }: { ways: NonNullable<ConnectionCheck["ways"]> }) {
  const said = [...new Set(ways.map((way) => serverText(way.summary, (id) => id)))];
  return <details className="documented-ways"><summary>{ways.length} documented ways</summary><ul>{said.map((way) => <li key={way}>{way}</li>)}</ul></details>;
}

interface TwoAnswersProps {
  check?: ConnectionCheck;
  // One end is the internet, which is not a service AWS documents connections for.
  fromInternet?: boolean;
  network?: string;
  networkReason?: string;
  names: (id: string) => string;
  // The sentence that stands right above, which is not repeated.
  said?: string;
}

// The two questions about one connection, side by side. Neither answer stands in for the other.
export function TwoAnswers({ check, fromInternet, network, networkReason, names, said }: TwoAnswersProps) {
  const why = (text: string) => text === said ? null : <p>{text}</p>;
  return <dl className="two-answers">
    <div><dt>Does it make sense?</dt>
      <dd>{check || !fromInternet ? <Answer words={connectionWords(check?.verdict)} /> : <Answer words={{ text: "Not asked", tone: "neutral" }} />}
        {check?.ways && check.ways.length > 1 && serverText(check.reason, (id) => id) !== said ? <Ways ways={check.ways} />
          : why(check ? serverText(check.reason, (id) => id) : fromInternet ? "One end is the internet." : "The server gave no answer.")}</dd></div>
    <div><dt>Is the network open?</dt>
      <dd><Answer words={networkWords(network)} />{why(networkReason ? serverText(networkReason, names) : "The server gave no answer.")}</dd></div>
  </dl>;
}

// Both answers for each step of a checked path. rest names the steps the server did not get to, because the check
// stopped before them.
export function StepAnswers({ flow, names, rest = [] }: { flow: JourneyFlowResult; names: (id: string) => string; rest?: string[] }) {
  if (!flow.Hops?.length) return null;
  return <ol className="step-answers" data-testid="step-answers">
    {flow.Hops.map((h, i) => <li key={i}>
      <strong>{names(h.From)} → {names(h.To)}</strong>
      <TwoAnswers check={h.Connection} fromInternet={h.From === "internet" || h.To === "internet"} network={h.Network} networkReason={h.NetworkReason} names={names} />
    </li>)}
    {rest.map((step) => <li key={step} data-reached="false"><strong>{step}</strong><p className="test-note">Not checked, because the check stopped before this step.</p></li>)}
  </ol>;
}
