import { labelForService } from "./awsIcons";
import type { ServiceCatalogEntry } from "./api";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";

type LibraryEntry = ServiceCatalogEntry & { display_name?: string; category?: string };

// By name, so the list never depends on the server's order. What AWS has ended stands after everything else.
export function libraryOrder<T extends LibraryEntry>(services: T[]): T[] {
  const ended = (s: T) => Number(!!s.availability?.ended_on);
  return [...services].sort((a, b) => ended(a) - ended(b) || labelForService(a.resource_type).localeCompare(labelForService(b.resource_type)));
}

// A service is found by what it is called now or was called before, by its kind and by its Terraform name.
export function matchesSearch(service: LibraryEntry, query: string): boolean {
  const kind = NODE_TYPE_LABELS[service.node_type as keyof typeof NODE_TYPE_LABELS];
  return [labelForService(service.resource_type), service.display_name, service.category, service.resource_type, kind, ...service.also_called ?? []]
    .some((text) => text?.toLowerCase().includes(query));
}

// How well a service fits what was typed, the best first: it is called that, its name begins with it or has it, or only
// its kind or its Terraform name does.
export function fitOf(service: LibraryEntry, query: string): number {
  if (!query) return 0;
  const names = [labelForService(service.resource_type), service.display_name, ...service.also_called ?? []].flatMap((n) => n ? [n.toLowerCase().replace(/^(amazon|aws) /, "")] : []);
  const typed = query.replace(/^(amazon|aws) /, "");
  return names.includes(typed) ? 0 : names.some((n) => n.startsWith(typed)) ? 1 : names.some((n) => n.includes(typed)) ? 2 : 3;
}

export function bestFirst<T extends LibraryEntry>(services: T[], query: string): T[] {
  return [...services].sort((a, b) => fitOf(a, query) - fitOf(b, query));
}
