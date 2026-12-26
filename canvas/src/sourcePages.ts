import type { ConnectionEvidence } from "./api";

// Whose page an answer rests on, read from its address. It only words the link: the server decided the answer.
const SITES: [host: string, provider: string][] = [["amazon.com", "AWS"], ["microsoft.com", "Azure"]];

export function providerOf(url: string): string | undefined {
  const host = URL.canParse(url) ? new URL(url).hostname : "";
  return SITES.find(([site]) => host === site || host.endsWith(`.${site}`))?.[1];
}

export const pageWords = (url: string) => `${providerOf(url) ?? "Source"} page`;

// "AWS pages (3)", or "Pages (3)" when they are not all from one provider.
export function pagesWords(pages: Pick<ConnectionEvidence, "url">[]): string {
  const providers = new Set(pages.map((p) => providerOf(p.url)));
  const [only] = providers;
  return `${providers.size === 1 && only ? `${only} pages` : "Pages"} (${pages.length})`;
}
