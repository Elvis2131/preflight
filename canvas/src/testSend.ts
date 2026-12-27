// What a test sends: the server's offer for each path, and what a person changed of it. Pure functions; the server decides what
// can be sent and what came of it.
import type { TestOffer, TestSend } from "./liveTraffic";
import { METHODS } from "./journeyLive";

export type Drafts = Record<string, TestSend>; // by path

// For a path that the server has made no offer for. Port 0 lets it find the port.
const PLAIN: TestSend = { method: "GET", path: "/", port: 0 };

export const sendOf = (id: string, offers: TestOffer[], drafts: Drafts): TestSend => drafts[id] ?? offers.find((o) => o.id === id)?.send ?? PLAIN;

// The path a test is for when nobody chose one: the first that can be tested.
export const offerFor = (offers: TestOffer[], chosen?: string | null): TestOffer | undefined =>
  offers.find((o) => o.id === chosen) ?? offers.find((o) => o.kind !== "none") ?? offers[0];

// Of the paths that are picked, those that a request goes into. A path without an offer counts, so that the fields are never away.
export const requestsAmong = (ids: Iterable<string>, offers: TestOffer[]) => [...ids].filter((id) => (offers.find((o) => o.id === id)?.kind ?? "request") === "request");

// One change of a field, for every one of these paths. What else each of them sends stays its own.
export const changed = (ids: string[], change: Partial<TestSend>, offers: TestOffer[], drafts: Drafts): Drafts =>
  ({ ...drafts, ...Object.fromEntries(ids.map((id) => [id, { ...sendOf(id, offers, drafts), ...change }])) });

// The drafts that still fit. A path can take something else by now, as after code was linked to its first part. Then the server's
// offer is a new one, filled in, and does not hide behind what was written for the one before.
const takes = (id: string, offers: TestOffer[]) => { const o = offers.find((o) => o.id === id); return `${o?.kind ?? "request"} ${o?.topic_label ?? ""}`; };
export const stillFit = (drafts: Drafts, before: TestOffer[], now: TestOffer[]): Drafts =>
  Object.fromEntries(Object.entries(drafts).filter(([id]) => takes(id, before) === takes(id, now)));

// What puts the sample back, or undefined when there is none or it stands there already.
export function sampleFor(offer: TestOffer, send: TestSend): TestSend | undefined {
  const sample = offer.sample ?? (offer.from === "sample" ? offer.send : undefined);
  if (!sample) return undefined;
  const whole = { body: undefined, messages: undefined, topic: undefined, source: undefined, ...sample };
  const words = (s: TestSend) => JSON.stringify([s.method, s.path, s.port, s.body || "", s.messages ?? [], s.topic || "", s.source || ""]);
  return words(whole) === words(send) ? undefined : whole;
}

export const portOf = (typed: string) => Number(typed.replace(/\D/g, "").slice(0, 5));

// What keeps a request from being sent.
export function sendHint(s: TestSend, kind: TestOffer["kind"]): string {
  if (kind === "message") return s.messages?.some((m) => m.trim()) ? "" : "Write a message to send.";
  if (!METHODS.includes(s.method)) return "Pick a method.";
  if (!s.path.startsWith("/")) return "The path starts with /, like /orders.";
  if (/\s/.test(s.path)) return "The path cannot contain spaces.";
  return s.port > 65535 ? "A port is at most 65535." : "";
}

// What the server puts in the place of these when it sends the text (validate/journeyrun, Request).
export const openPlaces = (texts: (string | undefined)[]): string => {
  const has = (place: string) => texts.some((t) => t?.includes(place));
  return [has("{{now_ms}}") && "{{now_ms}} becomes the time in milliseconds.", has("{{uuid}}") && "{{uuid}} becomes a new ID."].filter(Boolean).join(" ");
};

// Text that is not JSON can be sent as it is. This only points it out.
export function jsonSlip(text: string | undefined): string {
  if (!text?.trim()) return "";
  try { JSON.parse(text.replaceAll("{{now_ms}}", "1").replaceAll("{{uuid}}", "id")); return ""; } catch (e) { return `This cannot be read as JSON: ${(e as Error).message.replace(/\.$/, "")}. It can still be sent as it is.`; }
}
