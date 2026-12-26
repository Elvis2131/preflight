import { useEffect, useSyncExternalStore } from "react";
import type { CloudCoverage } from "./api";
import { awsOnlyCatalog, loadCatalog, type AWSServiceCatalogEntry } from "./awsCatalog";

// The service catalogue, fetched once for the library, the service settings and the connection card. Without the
// server the names still come from the AWS directory, so a design can be drawn; what the server knows about them is
// then missing, and status says so.
interface Catalog {
  entries: AWSServiceCatalogEntry[];
  coverage?: CloudCoverage;
  status: "loading" | "ready" | "failed";
}

let catalog: Catalog = { entries: awsOnlyCatalog([]), status: "loading" };
let asked = false;
const listeners = new Set<() => void>();

function set(next: Catalog) {
  catalog = next;
  listeners.forEach((listener) => listener());
}

function load() {
  asked = true;
  set({ ...catalog, status: "loading" });
  void loadCatalog().then(({ entries, coverage }) => set({ entries: entries ?? catalog.entries, coverage, status: entries ? "ready" : "failed" }));
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

export function useServiceCatalog(): Catalog & { retry: () => void } {
  const current = useSyncExternalStore(subscribe, () => catalog);
  useEffect(() => { if (!asked) load(); }, []);
  return { ...current, retry: load };
}
