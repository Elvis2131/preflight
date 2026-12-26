import { useSyncExternalStore } from "react";

// The app has three places. The address says which one is open, so a link or a reload comes back to it.
export type Route = { page: "projects" } | { page: "new" } | { page: "project"; id: string };

// routeOf reads the part of the address after #. null: it is none of ours, such as a link within the page.
export function routeOf(hash: string): Route | null {
  const path = hash.replace(/^#/, "");
  if (path === "" || path === "/") return { page: "projects" };
  if (path === "/new") return { page: "new" };
  const id = /^\/project\/([^/]+)$/.exec(path)?.[1];
  if (!id) return null;
  try { return { page: "project", id: decodeURIComponent(id) }; } catch { return null; }
}

export const hashOf = (r: Route) => r.page === "project" ? `#/project/${encodeURIComponent(r.id)}` : r.page === "new" ? "#/new" : "#/";

export const go = (r: Route) => { window.location.hash = hashOf(r); };

let shown = "#/";
function current(): string {
  if (routeOf(window.location.hash)) shown = window.location.hash;
  return shown;
}
const subscribe = (changed: () => void) => {
  window.addEventListener("hashchange", changed);
  return () => window.removeEventListener("hashchange", changed);
};

export const useRoute = (): Route => routeOf(useSyncExternalStore(subscribe, current)) ?? { page: "projects" };
