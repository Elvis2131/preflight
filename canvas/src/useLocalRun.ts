import { useEffect, useRef, useState } from "react";
import { APIError, cancelLocalRun, checkLocalNeeds, getLocalView, NotReadyError, stopLocalRun, streamLocalView, submitLocalDesign, type LocalNeed, type LocalView } from "./api";
import { finishedTransition, isBusy } from "./localRun";
import type { CanvasDocument } from "./types";

const LOOK_AGAIN_MS = 4000;
const said = (e: unknown) => e instanceof Error ? e.message : String(e);

// useLocalRun follows the local environment and passes on what a person asks for. It holds the latest copy of the
// server's view and of what this computer lacks, and nothing it worked out itself.
//
// docKey stands for the whole design; design() gives it when it is sent. covered: something else has the panel's place.
export function useLocalRun({ sessionID, docKey, design, empty, covered }: { sessionID: string; docKey: string; design: () => CanvasDocument; empty: boolean; covered: boolean }) {
  const [open, setOpen] = useState(false);
  const [view, setView] = useState<LocalView | null>(null);
  const [needs, setNeeds] = useState<LocalNeed[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [finished, setFinished] = useState<"ready" | "failed" | null>(null);
  // What was pressed and is not in the view yet, with the start of the run the view had then.
  const [asked, setAsked] = useState<{ is: "build" | "stop"; since?: string } | null>(null);
  const [sentKey, setSentKey] = useState<string | null>(null);
  const latestDesign = useRef(design);
  useEffect(() => { latestDesign.current = design; });

  const shown = open && !covered;
  // How a run ended is only news where the panel does not say it.
  useEffect(() => { if (shown) setFinished(null); }, [shown, finished]);

  const active = view?.active ?? false, status = view?.timeline.status;
  const busy = status !== undefined && isBusy(status);
  const begun = busy || view?.timeline.startedAt !== asked?.since;
  const starting = asked?.is === "build" && !begun && !view?.timeline.pendingChanges;
  // Once the build is seen, what was pressed is done with. An environment that is gone has no start again, as before that press.
  useEffect(() => { if (asked?.is === "build" && begun) setAsked(null); }, [asked, begun]);

  useEffect(() => {
    if (!open && !active) return;
    let closed = false;
    void getLocalView(sessionID).then((v) => { if (!closed) setView(v); }).catch(() => undefined);
    const close = streamLocalView(sessionID, (v) => { if (!closed) setView(v); });
    return () => { closed = true; close(); };
  }, [open, active, sessionID]);

  // An environment that was running before this page was opened is followed at once.
  useEffect(() => {
    let closed = false;
    void getLocalView(sessionID).then((v) => { if (!closed && v.active) setView((was) => was ?? v); }).catch(() => undefined);
    return () => { closed = true; };
  }, [sessionID]);

  // What this computer lacks is asked when the panel opens, and again as long as something is missing: the message goes
  // away by itself when Docker has started, at the latest when the person comes back to this page.
  const missing = needs.length > 0;
  useEffect(() => {
    if (!open || busy) return;
    let closed = false;
    const look = () => {
      if (document.hidden) return;
      checkLocalNeeds(sessionID, latestDesign.current()).then((found) => { if (!closed) setNeeds((was) => JSON.stringify(was) === JSON.stringify(found) ? was : found); }).catch(() => undefined); // the build says it then
    };
    look();
    if (!missing) return () => { closed = true; };
    const timer = setInterval(look, LOOK_AGAIN_MS);
    document.addEventListener("visibilitychange", look);
    window.addEventListener("focus", look);
    return () => { closed = true; clearInterval(timer); document.removeEventListener("visibilitychange", look); window.removeEventListener("focus", look); };
  }, [open, busy, missing, sessionID]);

  const before = useRef<LocalView["timeline"]["status"] | undefined>(undefined);
  useEffect(() => {
    if (!status) return;
    const done = finishedTransition(before.current, status);
    before.current = status;
    if (!done) return;
    setFinished(done);
    try { if (typeof Notification !== "undefined" && Notification.permission === "granted" && document.hidden) new Notification("Preflight", { body: FINISHED[done] }); } catch { /* notifications are a convenience */ }
  }, [status]);

  const send = () => {
    const before = sentKey;
    setSentKey(docKey);
    return submitLocalDesign(sessionID, design()).then(() => { setError(null); setNeeds([]); }).catch((e: unknown) => {
      setAsked(null);
      setNeeds(e instanceof NotReadyError ? e.needs : []);
      if (e instanceof NotReadyError) setSentKey(before); // it did not arrive, and goes again when nothing is missing any more
      // A design that did not pass its checks is in the view, with a line for each reason.
      setError(e instanceof NotReadyError || e instanceof APIError && e.code === "invalid_local_design" ? null : said(e));
    });
  };

  // While the environment is up, every edit is sent on. The server builds when the person pauses, and says so until then.
  useEffect(() => {
    if (!active || empty || sentKey === null || sentKey === docKey) return;
    const timer = setTimeout(() => void send(), 600);
    return () => clearTimeout(timer);
    // docKey is the whole design; send only reads it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, docKey, missing]);

  return {
    open, shown, view, needs, error, active, finished: shown ? null : finished,
    starting, stopping: asked?.is === "stop",
    changed: sentKey !== null && sentKey !== docKey,
    show: () => setOpen(true),
    close: () => setOpen(false),
    dismiss: () => setFinished(null),
    build: () => {
      setError(null);
      setFinished(null);
      try { if (typeof Notification !== "undefined" && Notification.permission === "default") void Notification.requestPermission(); } catch { /* optional */ }
      setAsked({ is: "build", since: view?.timeline.startedAt });
      void send();
    },
    cancel: () => { setError(null); cancelLocalRun(sessionID).catch((e) => setError(said(e))); },
    stop: () => {
      setError(null);
      setAsked({ is: "stop" });
      // A runner that is not there is something this computer lacks. That message goes away by itself.
      stopLocalRun(sessionID).then(() => setSentKey(null)).catch(async (e) => {
        const found = await checkLocalNeeds(sessionID, latestDesign.current()).catch(() => []);
        setNeeds(found);
        if (found.length === 0) setError(said(e));
      }).finally(() => setAsked(null));
    },
  };
}

export type LocalRun = ReturnType<typeof useLocalRun>;

export const FINISHED = { ready: "Your local environment is running.", failed: "The local build stopped before it was done." } as const;
