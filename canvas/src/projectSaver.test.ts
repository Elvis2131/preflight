import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NoSuchProject, ProjectChanged, type Project, type ProjectContent } from "./projects";
import { dropCopy, hasCopy, lastCopy, openingOf, ProjectSaver, type SaveState } from "./projectSaver";

// Saving must never lose work. The server here is a real one in small: it counts revisions, refuses an old one and
// gives back the project as it is. "away" is a server that does not answer; "deaf" one whose answer gets lost.

const named = (name: string, more: object = {}): ProjectContent =>
  ({ workload: { schema_version: "1.0.0", name, regions: ["eu-west-1"] }, canvas: { nodes: [], edges: [] }, layout: {}, ...more });

class Server {
  project: Project = { id: "p", revision: 1, created_at: "", changed_at: "", latest_version: 0, content: named("start") };
  mode: "up" | "away" | "deaf" | "slow" = "up";
  asked = 0;
  gone = false;
  release: () => void = () => {};
  send = async (revision: number, content: ProjectContent) => {
    this.asked++;
    if (this.mode === "slow") await new Promise<void>((resolve) => { this.release = resolve; });
    if (this.mode === "away") throw new Error("The server did not answer.");
    if (this.gone) throw new NoSuchProject();
    if (JSON.stringify(content) !== JSON.stringify(this.project.content)) {
      if (revision !== this.project.revision) throw new ProjectChanged(structuredClone(this.project));
      this.project = { ...this.project, revision: revision + 1, content: structuredClone(content) };
    }
    if (this.mode === "deaf") throw new Error("The answer got lost.");
    return structuredClone(this.project);
  };
  get name() { return this.project.content.workload.name; }
}

class Browser {
  kept = new Map<string, string>();
  full = false;
  get length() { return this.kept.size; }
  key = (i: number) => [...this.kept.keys()][i] ?? null;
  getItem = (key: string) => this.kept.get(key) ?? null;
  setItem = (key: string, value: string) => { if (this.full) throw new DOMException("full", "QuotaExceededError"); this.kept.set(key, value); };
  clear = () => this.kept.clear();
  removeItem = (key: string) => { this.kept.delete(key); };
}

let server: Server, browser: Browser;
beforeEach(() => { vi.useFakeTimers(); server = new Server(); browser = new Browser(); });
afterEach(() => { vi.useRealTimers(); });

// A page that has the project open. Its design is one word, for short.
function page(on = server, at = browser) {
  const opening = openingOf(at, structuredClone(on.project));
  let now = opening.content;
  const states: SaveState[] = [];
  const saver = new ProjectSaver({ id: "p", revision: opening.revision, saved: opening.saved ? opening.content : null, send: on.send, storage: at, copy: opening.copy, onState: (s) => states.push(s) });
  if (!opening.saved) saver.change(() => now);
  return {
    saver, states, opening,
    get shows() { return now.workload.name; },
    edit(name: string, more?: object) { now = named(name, more); saver.change(() => now); },
    get says() { return saver.state.is; },
  };
}
const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms);

describe("saving by itself", () => {
  it("sends a pause in the work once, and says so", async () => {
    const p = page();
    for (const word of ["a", "ab", "abc"]) { p.edit(word); await pass(100); }
    expect(server.asked).toBe(0);
    expect(p.says).toBe("saving");
    await pass(2000);
    expect(server.asked).toBe(1);
    expect(server.name).toBe("abc");
    expect(p.says).toBe("saved");
    expect(browser.kept.size).toBe(0);
  });

  it("does not wait for a pause that never comes", async () => {
    const p = page();
    for (let i = 0; i < 100; i++) { p.edit(`word ${i}`); await pass(100); }
    expect(server.asked).toBeGreaterThan(1);
    expect(server.asked).toBeLessThan(8);
  });

  it("sends nothing when nothing changed, or when it was undone", async () => {
    const p = page();
    p.edit("start");
    await pass(5000);
    p.edit("other");
    await pass(100);
    p.edit("start");
    await pass(5000);
    expect(server.asked).toBe(0);
    expect(p.says).toBe("saved");
    expect(browser.kept.size).toBe(0);
  });

  it("sends what changed while it was sending", async () => {
    const p = page();
    server.mode = "slow";
    p.edit("one");
    await pass(1000);
    p.edit("two");
    await pass(3000);
    expect(server.asked).toBe(1);
    server.mode = "up";
    server.release();
    await pass(2000);
    expect(server.name).toBe("two");
    expect(p.says).toBe("saved");
  });
});

describe("work is never lost", () => {
  it("when the server is away for a minute", async () => {
    const p = page();
    server.mode = "away";
    p.edit("one");
    await pass(3000);
    expect(p.says).toBe("waiting");
    p.edit("two");
    await pass(60_000);
    expect(p.says).toBe("waiting");
    expect(server.asked).toBeLessThan(15); // it does not knock all the time
    server.mode = "up";
    await pass(16_000);
    expect(server.name).toBe("two");
    expect(p.says).toBe("saved");
    expect(browser.kept.size).toBe(0);
  });

  it("when the server comes back, it is asked at once", async () => {
    const p = page();
    server.mode = "away";
    p.edit("one");
    await pass(60_000);
    server.mode = "up";
    p.saver.tryNow();
    await pass(1);
    expect(server.name).toBe("one");
  });

  it("when the page crashes between two saves", async () => {
    const p = page();
    p.edit("one");
    await pass(2000);
    p.edit("two");
    await pass(300); // not sent yet. The page is gone now, without a word
    const again = page();
    expect(again.shows).toBe("two");
    await pass(2000);
    expect(server.name).toBe("two");
    expect(again.says).toBe("saved");
    p.saver.close();
  });

  it("when the page crashes while the server is away, and is opened days later", async () => {
    server.mode = "away";
    page().edit("one");
    await pass(3000);
    vi.clearAllTimers();
    server.mode = "up";
    const again = page();
    expect(again.shows).toBe("one");
    await pass(2000);
    expect(server.name).toBe("one");
    expect(browser.kept.size).toBe(0);
  });

  it("when the page is left right after a change", async () => {
    const p = page();
    p.edit("one");
    void p.saver.leave(true);
    await pass(0);
    expect(server.name).toBe("one");
    expect(page().shows).toBe("one");
    expect(browser.kept.size).toBe(0); // the copy says nothing the server does not have
  });

  it("when the project is closed while a save is on its way: the rest follows, and closing waits for it", async () => {
    const p = page();
    server.mode = "slow";
    p.edit("one");
    await pass(1000);
    p.edit("two");
    let closed = false;
    void p.saver.leave().then(() => { closed = true; });
    p.saver.close();
    await pass(100);
    expect(closed).toBe(false);
    server.mode = "up";
    server.release();
    await pass(1);
    expect(closed).toBe(true);
    expect(server.name).toBe("two");
    expect(browser.kept.size).toBe(0);
  });

  it("when an answer got lost and the work went on", async () => {
    const p = page();
    server.mode = "deaf";
    p.edit("one");
    await pass(1000);
    expect(server.name).toBe("one");
    p.edit("two");
    server.mode = "up";
    await pass(10_000);
    expect(server.name).toBe("two");
    expect(p.says).toBe("saved"); // its own save is not somebody else's
  });

  it("when an answer got lost and the page crashed", async () => {
    const p = page();
    server.mode = "deaf";
    p.edit("one");
    await pass(1000);
    p.edit("two");
    await pass(300);
    vi.clearAllTimers();
    server.mode = "up";
    const again = page();
    expect(again.shows).toBe("two");
    await pass(2000);
    expect(server.name).toBe("two");
    expect(again.says).toBe("saved");
  });

  it("when this browser has no room for a copy: then leaving asks first", async () => {
    browser.full = true;
    const p = page();
    expect(p.saver.unsafe).toBe(false);
    server.mode = "away";
    p.edit("a very large design");
    await pass(3000);
    expect(p.saver.unsafe).toBe(true);
    server.mode = "up";
    await pass(16_000);
    expect(server.name).toBe("a very large design");
    expect(p.saver.unsafe).toBe(false);
  });

  it("when the server refuses it: it stays in this browser, and the reason is said", async () => {
    const p = page();
    const send = server.send;
    server.send = async () => { throw Object.assign(new Error("Give the project a name."), { status: 422 }); };
    const refused = page();
    refused.edit("");
    await pass(60_000);
    expect(refused.saver.state).toEqual({ is: "refused", why: "Give the project a name." });
    expect(browser.kept.size).toBe(1);
    server.send = send;
    p.saver.close();
  });
});

describe("two windows", () => {
  it("the second does not write over the first, and says so", async () => {
    const first = page(), second = page();
    first.edit("first");
    await pass(2000);
    second.edit("second");
    await pass(10_000);
    expect(server.name).toBe("first");
    expect(second.says).toBe("elsewhere");
    expect(second.saver.newer?.content.workload.name).toBe("first");
    expect(browser.kept.size).toBe(1); // what the second has is kept while nobody decided
    const asked = server.asked;
    second.edit("second again");
    await pass(60_000);
    expect(server.asked).toBe(asked);
    expect(server.name).toBe("first");
  });

  it("the second takes over the newer one and goes on from there", async () => {
    const first = page(), second = page();
    first.edit("first");
    await pass(2000);
    second.edit("second");
    await pass(2000);
    const newer = second.saver.newer!;
    second.saver.take(newer.revision, newer.content);
    expect(second.says).toBe("saved");
    expect(browser.kept.size).toBe(0);
    second.edit("second, on top");
    await pass(2000);
    expect(server.name).toBe("second, on top");
    expect(server.project.revision).toBe(3);
  });

  it("hears of a save before it has changed anything", async () => {
    const first = page(), second = page();
    first.edit("first");
    await pass(2000);
    second.saver.heard(server.project.revision);
    expect(second.says).toBe("elsewhere");
    first.saver.heard(server.project.revision);
    expect(first.says).toBe("saved"); // its own
  });

  it("its own save, whose answer got lost, is not taken for one of another window", async () => {
    const p = page();
    server.mode = "deaf";
    p.edit("one");
    await pass(1500);
    server.mode = "up";
    p.saver.heard(server.project.revision);
    await pass(1);
    expect(p.says).toBe("saved");
  });

  // Work that a crash left is opened twice in a row, and the first one already saved it.
  it("a newer revision that holds the very same is not taken for one of another window", async () => {
    const crashed = page();
    server.mode = "away";
    crashed.edit("one");
    await pass(300);
    crashed.saver.close();
    server.mode = "up";
    const first = page(), second = page();
    await first.saver.leave();
    second.saver.heard(server.project.revision);
    await pass(2000);
    expect([server.name, second.says, server.project.revision]).toEqual(["one", "saved", 2]);
  });

  it("with work of its own it asks the server, which never writes over the other one", async () => {
    const first = page(), second = page();
    second.edit("second");
    first.edit("first");
    await first.saver.leave();
    second.saver.heard(server.project.revision);
    await pass(2000);
    expect([server.name, second.says, second.saver.unsaved, second.saver.newer?.content.workload.name]).toEqual(["first", "elsewhere", true, "first"]);
  });

  it("a save on top of what was just sent leaves no copy behind", async () => {
    const p = page();
    server.mode = "slow";
    p.edit("one");
    await pass(1000);
    p.saver.heard(3);
    server.mode = "up";
    server.release();
    await pass(1000);
    expect(p.says).toBe("elsewhere");
    expect(browser.kept.size).toBe(0);
  });

  it("each keeps its own copy", async () => {
    server.mode = "away";
    page().edit("first");
    page().edit("second");
    await pass(300);
    expect([...browser.kept.values()].map((v) => JSON.parse(v).content.workload.name).sort()).toEqual(["first", "second"]);
  });

  it("a project that was deleted meanwhile is not lost for the one who has it open", async () => {
    const p = page();
    server.gone = true;
    p.edit("one");
    await pass(60_000);
    expect(p.says).toBe("gone");
    expect(server.asked).toBe(1);
    expect(browser.kept.size).toBe(1);
  });

  it("changes nobody saved are offered when the project has moved on since", async () => {
    server.mode = "away";
    page().edit("lost here");
    await pass(3000);
    vi.clearAllTimers();
    server.mode = "up";
    server.project = { ...server.project, revision: 5, content: named("moved on") };
    const again = page();
    expect(again.shows).toBe("moved on");
    expect(again.opening.found?.content.workload.name).toBe("lost here");
    await pass(3000);
    expect(server.name).toBe("moved on");
    dropCopy(browser, again.opening.found!);
    expect(page().opening.found).toBeUndefined();
  });
});

// A page can put something right when it opens a project, such as a card that stood outside its subnets. Every page does
// the same with the same project.
describe("what the page put right by itself", () => {
  const neat = named("start", { layout: { a: { x: 1, y: 1 } } });
  const opened = () => {
    const states: SaveState[] = [];
    let now = neat;
    const saver = new ProjectSaver({ id: "p", revision: server.project.revision, saved: structuredClone(server.project.content), neat, send: server.send, storage: browser, onState: (s) => states.push(s) });
    saver.change(() => now);
    return { saver, states, edit(name: string) { now = named(name, { layout: neat.layout }); saver.change(() => now); }, back() { now = neat; saver.change(() => now); }, get says() { return saver.state.is; } };
  };

  it("is saved like any other change, on the revision it was made from", async () => {
    const p = opened();
    await pass(2000);
    expect([server.project.revision, server.project.content, p.says]).toEqual([2, neat, "saved"]);
    p.edit("one");
    await pass(2000);
    expect([server.project.revision, server.name, p.says]).toEqual([3, "one", "saved"]);
  });

  it("in two windows at once is one change, and both can go on", async () => {
    const first = opened(), second = opened();
    await pass(300);
    second.saver.heard(2);
    await pass(2000);
    expect([server.project.revision, first.says, second.says]).toEqual([2, "saved", "saved"]);
    second.edit("two");
    await pass(2000);
    expect([server.project.revision, server.name, second.says]).toEqual([3, "two", "saved"]);
  });

  it("in two windows does not stand in the way of the one where somebody drew at once", async () => {
    const first = opened(), second = opened();
    first.edit("drawn at once");
    await second.saver.leave();
    expect(server.project.revision).toBe(2);
    first.saver.heard(2);
    await pass(3000);
    expect([server.name, server.project.revision, first.says]).toEqual(["drawn at once", 3, "saved"]);
  });

  it("gives way to what another window saved, which nobody is asked about as if it were work", async () => {
    const p = opened(), other = page();
    server.mode = "away";
    await pass(1500);
    expect([p.saver.unsaved, p.saver.unsafe, browser.kept.size]).toEqual([false, false, 0]);
    server.mode = "up";
    other.edit("other");
    await other.saver.leave();
    await pass(20_000);
    expect([server.name, server.project.revision, p.says, p.saver.unsaved, browser.kept.size]).toEqual(["other", 2, "elsewhere", false, 0]);
    // The page looks at its drawing again when a card is measured. That is no change either.
    p.back();
    await pass(2000);
    expect([p.saver.unsaved, browser.kept.size]).toEqual([false, 0]);
  });

  it("is work from the moment somebody goes on from it, also when that is undone", async () => {
    const p = opened();
    await pass(100);
    p.edit("one");
    await pass(1000);
    server.mode = "away";
    p.back();
    await pass(1000);
    expect([server.name, p.saver.unsaved, browser.kept.size]).toEqual(["one", true, 1]);
    server.mode = "up";
    await pass(20_000);
    expect([server.project.content, p.says, browser.kept.size]).toEqual([neat, "saved", 0]);
  });

  it("is dropped without a word when the server does not take it", async () => {
    server.send = async () => { throw Object.assign(new Error("Give the project a name."), { status: 422 }); };
    const p = opened();
    await pass(5000);
    expect(p.saver.state).toEqual({ is: "saved" });
  });

  it("comes again with the version of another window", async () => {
    const p = page();
    server.project = { ...server.project, revision: 7 };
    p.saver.take(7, server.project.content, neat);
    p.saver.change(() => neat);
    await pass(2000);
    expect([server.project.revision, server.project.content, p.says]).toEqual([8, neat, "saved"]);
  });
});

it("a copy that cannot be read is no reason not to open a project", () => {
  browser.kept.set("preflight-unsaved:p:x", "{ half a co");
  browser.kept.set("preflight-unsaved:p:y", '{"revision":1}');
  browser.kept.set("preflight-unsaved:other:y", JSON.stringify({ revision: 1, at: 1, content: named("another project") }));
  expect(page().shows).toBe("start");
});

it("a browser without storage saves all the same", async () => {
  const saver = new ProjectSaver({ id: "p", revision: 1, saved: server.project.content, send: server.send, storage: null, onState: () => {} });
  saver.change(() => named("one"));
  await pass(2000);
  expect(server.name).toBe("one");
});

it("a password in the link to an app is not kept in this browser either", async () => {
  server.mode = "away";
  const link = (repo: string) => ({ source: { kind: "github", repo }, dockerfile: "Dockerfile" });
  page().edit("one", { canvas: { edges: [], nodes: [
    { id: "a", type: "compute", app_link: link("https://x:ghp_abcdefghijklmnop@github.com/a/b") }, { id: "b", type: "compute", app_link: link("a/b") },
  ] } });
  await pass(3000);
  const [kept] = [...browser.kept.values()];
  expect(kept).not.toContain("ghp_");
  expect(JSON.parse(kept).content.canvas.nodes[1].app_link).toEqual(link("a/b"));
});

it("finds the last work on a project that is deleted, after a reload", async () => {
  const p = page();
  server.gone = true;
  p.edit("after the deletion");
  await pass(2000);
  expect(p.says).toBe("gone");
  p.edit("and more");
  await pass(2000);
  p.saver.close();
  expect(lastCopy(browser, "p")?.content.workload.name).toBe("and more");
  expect(hasCopy(browser, "another")).toBe(false);
  dropCopy(browser, lastCopy(browser, "p")!);
  expect(lastCopy(browser, "p")).toBeUndefined();
});
