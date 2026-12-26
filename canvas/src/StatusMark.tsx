import { connectionWords, type ConnectionTone } from "./connectionWords";

// A status always has a shape as well as a colour, so that it reads without the colour.
export type StatusShape = ConnectionTone | "accepted";

const SHAPES: Record<StatusShape, React.ReactNode> = {
  ok: <><circle cx="8" cy="8" r="6.5" /><path d="M5 8.2l2.1 2.1L11 6" /></>,
  warn: <><path d="M8 1.8l6.6 11.9H1.4z" /><path d="M8 6v3.6M8 11.6v.1" /></>,
  accepted: <><path d="M8 1.8l6.6 11.9H1.4z" strokeDasharray="2.6 1.6" /><path d="M5.7 10l1.7 1.6 3-3.3" /></>,
  bad: <><path d="M5.3 1.6h5.4l3.8 3.8v5.4l-3.8 3.8H5.3l-3.8-3.8V5.4z" /><path d="M4.8 8h6.4" /></>,
  unknown: <><circle cx="8" cy="8" r="6.5" /><path d="M6.2 6.3a1.8 1.8 0 113 1.5c-.8.5-1.2.8-1.2 1.5M8 11.4v.1" /></>,
  neutral: <><circle cx="8" cy="8" r="6.5" /><path d="M5 8h6" /></>,
};

export function StatusIcon({ shape }: { shape: StatusShape }) {
  return <svg className="status-icon" viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>{SHAPES[shape]}</svg>;
}

// The server's answer about one connection, as an icon and words.
export function StatusPill({ status, acceptedBy, text }: { status?: string; acceptedBy?: string; text?: string }) {
  const words = connectionWords(status, acceptedBy);
  return <span className="status-pill" data-tone={text ? "unknown" : words.tone} data-accepted={!!acceptedBy || undefined}>
    <StatusIcon shape={text ? "unknown" : acceptedBy ? "accepted" : words.tone} />{text ?? words.text}
  </span>;
}
