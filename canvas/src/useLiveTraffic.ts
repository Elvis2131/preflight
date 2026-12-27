import { createContext, useCallback, useContext, useEffect, useState, useSyncExternalStore } from "react";
import { streamLocalTraffic } from "./api";
import { LiveTraffic } from "./liveStore";
import { trafficHopKey } from "./trafficPlayback";

// useLiveTraffic follows the traffic of the local environment while it is active. Nothing is followed while the page is out of
// sight: the first frame after that says how everything stands. A stream that breaks is opened again and says nothing about it.
export function useLiveTraffic(sessionID: string, active: boolean): LiveTraffic {
  const [live] = useState(() => new LiveTraffic());
  useEffect(() => {
    if (!active) return;
    let close: (() => void) | undefined;
    const look = () => {
      close?.();
      close = undefined;
      if (document.hidden) live.hide(); else close = streamLocalTraffic(sessionID, (frame) => live.receive(frame));
    };
    look();
    document.addEventListener("visibilitychange", look);
    return () => { document.removeEventListener("visibilitychange", look); close?.(); live.clear(); };
  }, [sessionID, active, live]);
  return live;
}

// Where nothing runs, nothing is shown.
export const NO_TRAFFIC = new LiveTraffic();
export const LiveTrafficContext = createContext<LiveTraffic>(NO_TRAFFIC);

export function useLiveArrow(from: string, to: string) {
  const live = useContext(LiveTrafficContext), key = trafficHopKey(from, to);
  return useSyncExternalStore(useCallback((changed) => live.watchArrow(key, changed), [live, key]), () => live.arrow(key), () => live.arrow(key));
}
export function useLivePart(id: string) {
  const live = useContext(LiveTrafficContext);
  return useSyncExternalStore(live.subscribe, () => live.part(id), () => live.part(id));
}
export const useLiveView = (live: LiveTraffic) => useSyncExternalStore(live.subscribe, live.now, live.now);
