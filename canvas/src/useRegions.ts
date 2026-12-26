import { useEffect, useSyncExternalStore } from "react";
import { listRegions, type Region } from "./api";

// The regions to choose from are the server's, asked for once. Without them a region can still be typed.
interface Regions { list: Region[]; status: "loading" | "ready" | "failed" }

let regions: Regions = { list: [], status: "loading" };
let asked = false;
const listeners = new Set<() => void>();
const set = (next: Regions) => { regions = next; listeners.forEach((l) => l()); };
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l); }; };

function load() {
  asked = true;
  listRegions().then((r) => set({ list: r.regions, status: "ready" }), () => { asked = false; set({ list: [], status: "failed" }); });
}

export function useRegions(): Regions {
  const current = useSyncExternalStore(subscribe, () => regions, () => regions);
  useEffect(() => { if (!asked) load(); }, []);
  return current;
}

// regionName is what a person calls a region: Europe (Ireland).
export const regionName = (list: Region[], id: string) => list.find((r) => r.id === id)?.name ?? id;

const KEY = "preflight-region";
export function lastRegion(): string { try { return localStorage.getItem(KEY) ?? ""; } catch { return ""; } }
export function rememberRegion(id: string) { try { localStorage.setItem(KEY, id); } catch { /* it is chosen again next time */ } }
