import type { TestOffer, TestSend } from "./liveTraffic";
import { METHODS } from "./journeyLive";
import { jsonSlip, openPlaces, portOf, sampleFor, sendHint } from "./testSend";

// What a test sends, filled in by the server: a request, or one or more messages. Where it goes in is said above the fields.
export function SendFields({ offer, send, nameOf, edited, onChange }: {
  offer?: TestOffer;
  send: TestSend;
  nameOf: (id: string) => string;
  edited?: boolean;
  onChange: (change: Partial<TestSend>) => void;
}) {
  const kind = offer?.kind ?? "request", into = offer?.node_name || offer?.node_id && nameOf(offer.node_id), hint = sendHint(send, kind);
  const sample = offer && sampleFor(offer, send);
  const places = openPlaces([send.body, send.topic, ...(send.messages ?? [])]);
  return <div className="send-fields">
    {into && <p data-testid="live-send-into">Goes into {into}.</p>}
    {offer?.note && <p data-testid="live-send-note">{offer.note}</p>}
    {offer?.from === "default" && !edited && <p className="send-guess" data-testid="live-send-guess">This is only a guess. Look at it before you send it.</p>}
    {kind === "message" ? <Messages offer={offer!} send={send} onChange={onChange} /> : <>
      <span className="send-row">
        <label>Method<select data-testid="live-request-method" value={send.method} onChange={(e) => onChange({ method: e.target.value })}>{METHODS.map((m) => <option key={m}>{m}</option>)}</select></label>
        <label className="send-wide">Path<input data-testid="live-request-path" value={send.path} spellCheck={false} onChange={(e) => onChange({ path: e.target.value })} /></label>
        <label className="send-port">Port<input data-testid="live-request-port" inputMode="numeric" value={send.port || ""} placeholder="Find it" title="The port your app listens on inside its container. Left empty, it is found." onChange={(e) => onChange({ port: portOf(e.target.value) })} /></label>
      </span>
      <Text label="Body" testID="live-request-body" value={send.body ?? ""} rows={3} onChange={(body) => onChange({ body: body || undefined })} />
    </>}
    {places && <p className="send-places" data-testid="live-send-places">When it is sent, {places}</p>}
    {hint && <p className="send-hint" data-testid="live-request-hint">{hint}</p>}
    {sample && <button type="button" data-testid="live-send-sample" onClick={() => onChange(sample)}>Use the sample again</button>}
  </div>;
}

function Messages({ offer, send, onChange }: { offer: TestOffer; send: TestSend; onChange: (change: Partial<TestSend>) => void }) {
  const messages = send.messages?.length ? send.messages : [""], many = messages.length > 1;
  return <>
    {offer.topic_label && <label>{offer.topic_label}<input data-testid="live-send-topic" value={send.topic ?? ""} spellCheck={false} onChange={(e) => onChange({ topic: e.target.value })} /></label>}
    {messages.map((text, i) => <div key={i} className="send-message">
      <Text label={many ? `Message ${i + 1}` : "Message"} testID="live-send-message" value={text} rows={many ? 5 : 8} onChange={(now) => onChange({ messages: messages.map((m, at) => at === i ? now : m) })} />
      {many && <button type="button" className="quiet-action" aria-label={`Remove message ${i + 1}`} onClick={() => onChange({ messages: messages.filter((_, at) => at !== i) })}>Remove</button>}
    </div>)}
    <button type="button" className="quiet-action" onClick={() => onChange({ messages: [...messages, messages.at(-1)!] })}>Add a message</button>
  </>;
}

function Text({ label, testID, value, rows, onChange }: { label: string; testID: string; value: string; rows: number; onChange: (text: string) => void }) {
  const slip = jsonSlip(value);
  return <>
    <label>{label}<textarea data-testid={testID} rows={rows} value={value} spellCheck={false} aria-invalid={!!slip || undefined} onChange={(e) => onChange(e.target.value)} /></label>
    {slip && <p className="send-slip" role="status" data-testid="live-send-slip">{slip}</p>}
  </>;
}
