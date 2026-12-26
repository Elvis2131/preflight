import { labelForService } from "./awsIcons";
import type { ServiceCatalogEntry } from "./api";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";

type LibraryEntry = ServiceCatalogEntry & { display_name?: string; category?: string };

// By name, so the list never depends on the server's order. What AWS has ended stands after everything else.
export function libraryOrder<T extends LibraryEntry>(services: T[]): T[] {
  const ended = (s: T) => Number(!!s.availability?.ended_on);
  return [...services].sort((a, b) => ended(a) - ended(b) || labelForService(a.resource_type).localeCompare(labelForService(b.resource_type)));
}

// How well a service fits the words of a search, best first: they are what it is called or searched as, they are words of
// a name, a word of a name starts with them, or they only stand somewhere in its texts. -1 is no match.
function searchRank(service: LibraryEntry, query: string): number {
  // Nobody has to type whose service it is.
  const names = [labelForService(service.resource_type), service.display_name, ...service.also_called ?? [], ...service.searched_as ?? []].flatMap((n) => n ? [n.toLowerCase(), n.toLowerCase().replace(/^(amazon|aws) /, "")] : []);
  const kind = NODE_TYPE_LABELS[service.node_type as keyof typeof NODE_TYPE_LABELS];
  if (names.includes(query)) return 0;
  if (names.some((n) => ` ${n} `.includes(` ${query} `))) return 1;
  if (names.some((n) => ` ${n}`.includes(` ${query}`))) return 2;
  return [...names, service.category, service.resource_type, kind].some((text) => text?.toLowerCase().includes(query)) ? 3 : -1;
}

// What a search finds, best first: by what a service is called now or was called before, by the words people use for it,
// by its kind and by its Terraform name. Without words it is the whole library by name.
export function searchOrder<T extends LibraryEntry>(services: T[], query: string): T[] {
  const words = query.trim().toLowerCase();
  if (!words) return libraryOrder(services);
  const ranked = libraryOrder(services).map((s) => ({ s, rank: searchRank(s, words) })).filter((r) => r.rank >= 0);
  return ranked.length || !words.includes(" ") ? ranked.sort((a, b) => a.rank - b.rank).map((r) => r.s) : byWord(services, words.split(/\s+/));
}

// Nothing is called all of it, such as "sqs endpoint": then it is what the most of the words are about, best first.
function byWord<T extends LibraryEntry>(services: T[], words: string[]): T[] {
  const ranked = libraryOrder(services).map((s) => ({ s, ranks: words.map((w) => searchRank(s, w)).filter((rank) => rank >= 0 && rank < 3) }));
  const most = Math.max(1, ...ranked.map((r) => r.ranks.length)), sum = (ranks: number[]) => ranks.reduce((a, b) => a + b, 0);
  return ranked.filter((r) => r.ranks.length === most).sort((a, b) => sum(a.ranks) - sum(b.ranks)).map((r) => r.s);
}
