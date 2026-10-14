// Hints for the k6 image and language-model endpoint settings. They catch the obvious slips before
// a request is made; the server (and, for the endpoint, the reason worker) decide what is allowed.
import type { LLMSettings } from "./api";

const IMAGE_RE = /^[a-z0-9][a-z0-9._-]*(:[0-9]{1,5})?(\/[a-z0-9][a-z0-9._-]*)*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[a-f0-9]{64})?$/;

export function imageHint(raw: string): string {
  const img = raw.trim();
  if (img === "") return "";
  if (img.length > 300 || img.startsWith("-") || /[\s\\'"`$;&|<>()]/.test(img) || img.includes("..") || !IMAGE_RE.test(img)) return "That is not an image reference. Use something like registry.example.com/team/k6:1.2.3.";
  const last = img.slice(img.lastIndexOf("/") + 1);
  if (last.endsWith(":latest")) return "Give a fixed tag or a digest, not latest.";
  if (!last.includes(":") && !img.includes("@sha256:")) return "Give a tag or a digest, like :2.3.0.";
  return "";
}

export const KEY_ENV_PREFIX = "PREFLIGHT_LLM_KEY_";
const KEY_ENV_RE = /^PREFLIGHT_LLM_KEY_[A-Z0-9_]{1,40}$/;
const NVIDIA_HOST = "integrate.api.nvidia.com";

export type EndpointKind = "nvidia" | "local" | "custom" | "invalid";

export function endpointKind(baseUrl: string): EndpointKind {
  const v = baseUrl.trim();
  if (v === "") return "nvidia";
  let u: URL;
  try { u = new URL(v); } catch { return "invalid"; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "invalid";
  const host = u.hostname.toLowerCase();
  if (host === NVIDIA_HOST) return "nvidia";
  if (host === "localhost" || host === "[::1]" || /^127\./.test(host)) return "local";
  return "custom";
}

// llmHint says what is wrong with a choice, in words, or "".
export function llmHint(s: LLMSettings): string {
  const v = (s.baseUrl ?? "").trim();
  const key = (s.keyEnv ?? "").trim();
  const model = (s.model ?? "").trim();
  if (model !== "" && !/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,100}$/.test(model)) return "The model name may use letters, digits and . _ : / - only.";
  if (v === "") return key !== "" ? "A key variable only applies to an address you name." : "";
  let u: URL;
  try { u = new URL(v); } catch { return "Use an address like https://host/v1."; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "Use an address like https://host/v1.";
  if (u.username || u.password) return "Remove the username and password. Keys are set by variable name, never typed here.";
  if (u.search || u.hash) return "The address cannot carry a query or fragment.";
  if (/^169\.254\./.test(u.hostname) || u.hostname === "0.0.0.0") return "That is not an address a language model runs at.";
  switch (endpointKind(v)) {
    case "nvidia": return u.protocol !== "https:" ? "NVIDIA's endpoint is https only." : key !== "" ? "NVIDIA's endpoint always uses the worker's own key. Leave the key variable empty." : "";
    case "local": return key !== "" && !KEY_ENV_RE.test(key) ? `A key variable is named ${KEY_ENV_PREFIX}... in capitals.` : "";
    default:
      if (u.protocol !== "https:") return "A remote endpoint must use https. Plain http is only allowed on this machine.";
      if (key === "") return `A remote endpoint needs its own key: give the name of the variable that holds it, starting with ${KEY_ENV_PREFIX}.`;
      if (key === "NVIDIA_API_KEY") return "The default provider's key is only ever sent to that provider. Use a variable of its own.";
      if (!KEY_ENV_RE.test(key)) return `The key variable is named ${KEY_ENV_PREFIX}... in capitals.`;
      return "";
  }
}

export const KIND_LABEL: Record<"nvidia" | "local" | "custom", string> = {
  nvidia: "NVIDIA's hosted API (the default)",
  local: "On this machine",
  custom: "A remote endpoint you named",
};
