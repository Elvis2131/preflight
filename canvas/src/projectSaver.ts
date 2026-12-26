import { looksLikeSecret } from "./appLink";
import { NoSuchProject, ProjectChanged, type Project, type ProjectContent } from "./projects";

// A project saves by itself. What is not on the server yet is also kept in this browser, so a reload, a crash or a server
// that is away loses nothing. A save says which revision it was made from. When the project has another one, nothing is
// written over: the state is "elsewhere" until a person decides.

export interface SaveState {
  is: "saved" | "saving" | "waiting" | "elsewhere" | "gone" | "refused";
  why?: string; // refused: what the server says is wrong
  leftOut?: Project["left_out"]; // saved, but for these links
}

const PAUSE = 800; // after the last change
const LONGEST = 4000; // while the changes do not stop
const COPY = 250;
const AGAIN = [1000, 2000, 4000, 8000, 15_000];

const keysOf = (projectID: string) => `preflight-unsaved:${projectID}:`;

interface Copy {
  revision: number; // the one it was made from
  at: number;
  content: ProjectContent;
  sent?: string; // the last thing that was sent and not answered, as markOf
}

export interface FoundCopy { key: string; at: number; content: ProjectContent }

// Short enough to keep beside a copy, and long enough to know one's own words by.
function markOf(text: string): string {
  let a = 0xdeadbeef, b = 0x41c6ce57;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    a = Math.imul(a ^ c, 2654435761);
    b = Math.imul(b ^ c, 1597334677);
  }
  a = Math.imul(a ^ (a >>> 16), 2246822507) ^ Math.imul(b ^ (b >>> 13), 3266489909);
  b = Math.imul(b ^ (b >>> 16), 2246822507) ^ Math.imul(a ^ (a >>> 13), 3266489909);
  return `${text.length}:${(b >>> 0).toString(16)}${(a >>> 0).toString(16)}`;
}

function copyIn(storage: Storage, key: string): Copy | null {
  try {
    const copy = JSON.parse(storage.getItem(key) ?? "") as Copy;
    return typeof copy.revision === "number" && Array.isArray(copy.content?.canvas?.nodes) && copy.content.workload ? copy : null;
  } catch { return null; }
}

function copiesOf(storage: Storage | null, projectID: string): string[] {
  if (!storage) return [];
  return Array.from({ length: storage.length }, (_, i) => storage.key(i)).filter((key) => key?.startsWith(keysOf(projectID))) as string[];
}

// hasCopy says whether this browser holds work on a project that is not on the server.
export const hasCopy = (storage: Storage | null, projectID: string) => !!lastCopy(storage, projectID);

// lastCopy is the newest of that work. For a project that is deleted it is all there is.
export const lastCopy = (storage: Storage | null, projectID: string): FoundCopy | undefined =>
  copiesOf(storage, projectID).flatMap((key) => { const copy = copyIn(storage!, key); return copy ? [{ key, at: copy.at, content: copy.content }] : []; }).sort((a, b) => b.at - a.at)[0];

export interface Opening {
  content: ProjectContent;
  revision: number;
  saved: boolean; // false: content is work from this browser that the server does not have yet
  copy?: string; // where that work is kept
  found?: FoundCopy; // other work, made from an older revision. A person has to look at it
}

// openingOf is what to show when a project is opened: the server's, or the work this browser kept that was made from it.
export function openingOf(storage: Storage | null, project: Project): Opening {
  const onServer = JSON.stringify(project.content);
  const kept = copiesOf(storage, project.id).flatMap((key) => {
    const copy = copyIn(storage!, key);
    if (copy && JSON.stringify(copy.content) !== onServer) return [{ key, ...copy }];
    if (copy) storage!.removeItem(key);
    return [];
  }).sort((a, b) => b.at - a.at);
  const next = kept.find((c) => c.revision === project.revision || c.sent === markOf(onServer));
  const other = kept.find((c) => c !== next);
  return {
    revision: project.revision,
    ...(next ? { content: next.content, saved: false, copy: next.key } : { content: project.content, saved: true }),
    ...(other ? { found: { key: other.key, at: other.at, content: other.content } } : {}),
  };
}

export function dropCopy(storage: Storage | null, copy: { key: string }) {
  storage?.removeItem(copy.key);
}

// dropCopies is for a project that is deleted.
export function dropCopies(storage: Storage | null, projectID: string) {
  for (const key of copiesOf(storage, projectID)) storage?.removeItem(key);
}

// A link to an app that looks as if it held a password is kept nowhere, so not here either.
function withoutPasswords(content: ProjectContent): ProjectContent {
  const bad = ({ app_link }: ProjectContent["canvas"]["nodes"][number]) => !!app_link && looksLikeSecret(JSON.stringify(app_link));
  if (!content.canvas.nodes.some(bad)) return content;
  return { ...content, canvas: { ...content.canvas, nodes: content.canvas.nodes.map((n) => bad(n) ? { ...n, app_link: undefined } : n) } };
}

interface Saving {
  id: string;
  revision: number;
  saved: ProjectContent | null; // what the page opened, or null when that is not on the server yet
  neat?: ProjectContent; // what it shows instead, when it put something right by itself
  send: (revision: number, content: ProjectContent, leaving: boolean) => Promise<Project>;
  storage: Storage | null;
  copy?: string; // Opening.copy
  onState: (state: SaveState) => void;
  onSaved?: (revision: number) => void; // for the other windows
}

export class ProjectSaver {
  state: SaveState = { is: "saved" };
  newer: Project | null = null; // elsewhere: the project as it is now, when it is known
  private with: Saving;
  private revision: number;
  private saved: string | null;
  // What the page put right by itself is saved like any other change. But it is nobody's work, and every window that opens
  // the project does the same again: no copy of it is kept, nobody is asked about it, and it gives way to anything else.
  private neat: string | null;
  private began: string | null; // the same while nothing is saved yet: another window can have saved it first
  private key: string;
  private read: (() => ProjectContent) | null = null; // null: nothing changed since the last look
  private text: string | null = null; // the last look that is not on the server
  private kept: string | null = null; // the text the copy in this browser holds
  private tried: string[] = []; // sent, and nobody said whether it arrived
  private sending = false;
  private flight: Promise<unknown> = Promise.resolve();
  private failures = 0;
  private since = 0; // when the work that is not sent began
  private higher = 0; // the revision another window told
  private pause: ReturnType<typeof setTimeout> | undefined;
  private look: ReturnType<typeof setTimeout> | undefined;
  private closed = false;

  constructor(saving: Saving) {
    this.with = saving;
    this.revision = saving.revision;
    this.saved = saving.saved && JSON.stringify(saving.saved);
    this.neat = this.began = saving.neat ? JSON.stringify(saving.neat) : null;
    this.key = saving.copy ?? keysOf(saving.id) + crypto.randomUUID();
  }

  // change says that the project may have changed. read is asked later, and only once for many changes.
  change(read: () => ProjectContent) {
    this.read = read;
    this.look ??= setTimeout(() => this.keep(), COPY);
  }

  // leave is for when the project is closed. What is not saved is kept here and sent once more. When the whole page
  // closes, the browser has to finish that without it. Otherwise this ends when the server has it all, or did not answer.
  async leave(pageCloses = false) {
    this.keep();
    if (this.sending && !pageCloses) await this.flight;
    if (this.text !== null && !this.sending && !this.stuck) await this.send(pageCloses);
  }

  // tryNow does not wait for the next try, because the server may be back.
  tryNow() {
    if (this.state.is === "waiting" && !this.sending) void this.send();
  }

  // heard says which revision the server has, from another window or from asking.
  heard(revision: number) {
    this.higher = Math.max(this.higher, revision);
    if (this.higher <= this.revision || this.stuck) return;
    this.keep();
    // With work that is not on the server the answer to a save tells: the newer one may be its own, or the very same.
    if (this.text !== null) void this.send();
    else this.say({ is: "elsewhere" });
  }

  // deleted says that another window deleted the project.
  deleted() {
    if (!this.stuck) this.say({ is: "gone" });
  }

  // abandon is for work that has another place now, or none: the copy goes, and nothing more is sent.
  abandon() {
    this.close();
    this.read = this.text = null;
    this.with.storage?.removeItem(this.key);
  }

  // take goes on from this revision, which the page opened now. neat is what it shows, as for a new page.
  take(revision: number, content: ProjectContent, neat?: ProjectContent) {
    this.revision = revision;
    this.newer = null;
    this.read = null;
    this.done(JSON.stringify(content));
    this.neat = this.began = neat ? JSON.stringify(neat) : null;
    this.say({ is: "saved" });
  }

  close() {
    this.closed = true;
    clearTimeout(this.pause);
    clearTimeout(this.look);
  }

  private get ownWork() { return this.text !== null && this.text !== this.neat; }

  // unsaved says that work of a person here is not on the server.
  get unsaved() { return this.ownWork; }

  // unsafe says that closing the page would lose something: it is not on the server, and this browser has no room for it.
  get unsafe() { return this.ownWork && this.kept !== this.text; }

  private get stuck() { return this.state.is === "elsewhere" || this.state.is === "gone"; }

  private say(state: SaveState) {
    const same = JSON.stringify(state) === JSON.stringify(this.state);
    this.state = state;
    if (!this.closed && !same) this.with.onState(state);
  }

  // keep looks at the project, keeps a copy of what is not on the server, and sees to it that it is sent.
  private keep() {
    clearTimeout(this.look);
    this.look = undefined;
    if (!this.read) return;
    const content = this.read();
    this.read = null;
    const text = JSON.stringify(content);
    if (text === this.saved && !this.sending) {
      this.done(text);
      if (!this.stuck) this.say({ is: "saved" });
      return;
    }
    if (text === this.text) return;
    this.text = text;
    if (text !== this.neat) this.neat = null; // somebody goes on from here, and coming back to it is a decision
    this.store(content);
    if (this.stuck || this.closed) return;
    if (this.state.is !== "waiting") this.say({ is: "saving" });
    if (this.failures > 0) return; // the next try is already set
    this.since ||= Date.now();
    this.after(Math.max(0, Math.min(PAUSE - COPY, this.since + LONGEST - Date.now())));
  }

  private store(content: ProjectContent) {
    if (!this.ownWork) return;
    const copy: Copy = { revision: this.revision, at: Date.now(), content: withoutPasswords(content), ...(this.tried.length > 0 ? { sent: markOf(this.tried.at(-1)!) } : {}) };
    try {
      if (!this.with.storage) return;
      this.with.storage.setItem(this.key, JSON.stringify(copy));
      this.kept = this.text;
    } catch { /* no room. The copy from before stays, and unsafe says so */ }
  }

  private after(ms: number) {
    clearTimeout(this.pause);
    if (!this.sending) this.pause = setTimeout(() => void this.send(), ms);
  }

  // done: this text is on the server, and nothing newer is here.
  private done(text: string) {
    clearTimeout(this.pause);
    this.saved = text;
    this.text = this.kept = this.began = null;
    this.tried = [];
    this.failures = this.since = 0;
    this.with.storage?.removeItem(this.key);
  }

  private async send(leaving = false): Promise<void> {
    this.keep();
    const text = this.text;
    if (text === null || this.sending || this.stuck) return;
    clearTimeout(this.pause);
    this.sending = true;
    this.since = 0;
    const content = JSON.parse(text) as ProjectContent;
    this.tried = [...this.tried.filter((t) => t !== text).slice(-9), text];
    this.store(content);
    let answer: Project | null = null, error: unknown;
    let landed = () => {};
    this.flight = new Promise<void>((done) => { landed = done; });
    try { answer = await this.with.send(this.revision, content, leaving); } catch (e) { error = e; }
    this.sending = false;
    landed();
    if (error instanceof ProjectChanged && [...this.tried, this.began].includes(JSON.stringify(error.now.content))) {
      // It is one of its own: the answer to it got lost, or it is what this work began from. What came after is sent on top
      // of it.
      this.revision = error.now.revision;
      this.saved = JSON.stringify(error.now.content);
      this.tried = [];
      this.began = null;
      return this.send(leaving);
    }
    if (answer) this.arrived(answer, text);
    else this.failed(error);
  }

  private arrived(answer: Project, text: string) {
    this.revision = answer.revision;
    this.with.onSaved?.(answer.revision);
    this.keep();
    const all = this.text === text || this.text === null;
    if (all) this.done(text);
    else {
      this.saved = text;
      this.tried = [];
      this.began = null;
      this.failures = 0;
      this.store(JSON.parse(this.text!));
    }
    if (this.higher > this.revision) return this.say({ is: "elsewhere" });
    if (all) return this.say({ is: "saved", ...(answer.left_out ? { leftOut: answer.left_out } : {}) });
    this.say({ is: "saving" });
    this.after(PAUSE);
  }

  private failed(error: unknown) {
    const status = (error as { status?: number }).status ?? 0;
    if (!this.ownWork && this.text !== null && (error instanceof ProjectChanged || status >= 400 && status < 500)) {
      this.done(this.text); // given up: nobody has to be told
      if (!(error instanceof ProjectChanged || error instanceof NoSuchProject)) return this.say({ is: "saved" });
    }
    if (error instanceof ProjectChanged) {
      this.newer = error.now;
      this.say({ is: "elsewhere" });
    } else if (error instanceof NoSuchProject) {
      this.say({ is: "gone" });
    } else if (status >= 400 && status < 500) {
      this.say({ is: "refused", why: (error as Error).message }); // the same again would be refused again
    } else {
      this.say({ is: "waiting" });
      if (!this.closed) this.after(AGAIN[Math.min(this.failures, AGAIN.length - 1)]);
      this.failures++;
    }
  }
}
