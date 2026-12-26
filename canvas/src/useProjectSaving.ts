import { useEffect, useRef, useState } from "react";
import { contentOf, storedOf, type OpenDesign } from "./projectContent";
import { getProject, NoSuchProject, saveProject } from "./projects";
import { ProjectSaver, type FoundCopy, type SaveState } from "./projectSaver";

export interface OpenedProject {
  id: string;
  revision: number;
  design: OpenDesign;
  saved: boolean; // false: the design is work from this browser that the server does not have yet
  copy?: string;
  found?: FoundCopy;
  latestVersion: number;
}

// browserStorage is this browser's, or null where it is turned off.
export function browserStorage(): Storage | null {
  try { return window.localStorage; } catch { return null; }
}

// The last save of a project that was closed. A page that reads projects waits for it, but not for ever.
let closing: Promise<unknown> = Promise.resolve();
export const lastSave = () => Promise.race([closing, new Promise((done) => setTimeout(done, 3000))]);

// useProjectSaving saves the design on the screen by itself (projectSaver.ts) and says how that goes.
export function useProjectSaving(opened: OpenedProject, { nodes, edges, form, network, kept }: OpenDesign) {
  const [state, setState] = useState<SaveState>({ is: opened.saved ? "saved" : "saving" });
  const saver = useRef<ProjectSaver>(null);
  const now = useRef<OpenDesign>(opened.design);

  useEffect(() => {
    const windows = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel("preflight-projects");
    const s = saver.current = new ProjectSaver({
      id: opened.id, revision: opened.revision, copy: opened.copy, storage: browserStorage(), onState: setState,
      saved: opened.saved ? storedOf(opened.design) : null, neat: opened.saved && opened.design.stored ? contentOf(opened.design) : undefined,
      send: (revision, content, leaving) => saveProject(opened.id, revision, content, leaving),
      onSaved: (revision) => { try { windows?.postMessage({ id: opened.id, revision }); } catch { /* closed already */ } },
    });
    s.change(() => contentOf(now.current));
    if (windows) windows.onmessage = ({ data }) => { if (data?.id === opened.id) s.heard(data.revision); };
    // A window that was out of sight may have missed something, and the server may be back.
    const look = () => {
      s.tryNow();
      getProject(opened.id).then((p) => s.heard(p.revision), (e) => { if (e instanceof NoSuchProject) s.deleted(); });
    };
    const onPageHide = () => void s.leave(true);
    const onBeforeUnload = (e: BeforeUnloadEvent) => { void s.leave(true); if (s.unsafe) e.preventDefault(); };
    window.addEventListener("focus", look);
    window.addEventListener("online", look);
    window.addEventListener("pagehide", onPageHide);
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => {
      window.removeEventListener("focus", look);
      window.removeEventListener("online", look);
      window.removeEventListener("pagehide", onPageHide);
      window.removeEventListener("beforeunload", onBeforeUnload);
      closing = s.leave().finally(() => windows?.close());
      s.close();
    };
  }, [opened]);

  useEffect(() => {
    now.current = { nodes, edges, form, network, kept };
    saver.current?.change(() => contentOf(now.current));
  }, [nodes, edges, form, network, kept]);

  return { state, saver };
}
