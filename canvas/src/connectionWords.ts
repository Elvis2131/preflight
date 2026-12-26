// The words for the server's answer about a connection, in one place. "possible" and the like come from drawing
// (POST /canvas/derive), "works" and the like from testing the design (POST /sessions/{id}/test). An answer that is
// missing or that this page does not know reads as not checked, never as fine.
export type ConnectionTone = "ok" | "warn" | "bad" | "unknown" | "neutral";

export interface ConnectionWords {
  text: string;
  tone: ConnectionTone;
}

const NO_DOCUMENTED_WAY: ConnectionWords = { text: "No documented way", tone: "warn" };
const NOT_SUPPORTED: ConnectionWords = { text: "Not supported", tone: "bad" };
const COULD_NOT_CHECK: ConnectionWords = { text: "Couldn't check", tone: "unknown" };
const NOT_TRAFFIC: ConnectionWords = { text: "Not traffic", tone: "neutral" };

const WORDS = new Map<string | undefined, ConnectionWords>([
  ["works", { text: "Works", tone: "ok" }],
  // The two services go together. Whether traffic gets through is the question, so there is no answer.
  ["makes_sense_network_not_checked", COULD_NOT_CHECK],
  ["blocked", { text: "Blocked", tone: "bad" }],
  ["no_documented_way", NO_DOCUMENTED_WAY],
  ["could_not_check", COULD_NOT_CHECK],
  ["not_supported", NOT_SUPPORTED],
  ["not_traffic", NOT_TRAFFIC],
  // While drawing, only the two services are looked at. The network is checked by testing the design.
  ["possible", { text: "Makes sense", tone: "ok" }],
  ["no_documented_path", NO_DOCUMENTED_WAY],
  ["not_assessable", COULD_NOT_CHECK],
]);

// The server gave no answer at all: it could not be reached, or it failed.
export const NOT_CHECKED_NOW = "Couldn't check just now";

// An accepted warning stays a warning, with the name of who accepted it.
export function connectionWords(status: string | undefined, acceptedBy?: string): ConnectionWords {
  const words = WORDS.get(status) ?? COULD_NOT_CHECK;
  return acceptedBy && words === NO_DOCUMENTED_WAY ? { ...words, text: `${words.text} (accepted by ${acceptedBy})` } : words;
}
