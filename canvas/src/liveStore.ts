import type { TrafficFrame, TrafficMove, TrafficTest } from "./liveTraffic";
import { arrowLooks, NOTHING, partLook, readFrame, settled, settledSteps, shownTest, type ArrowLook, type LiveState, type PartLook } from "./liveFeed";
import { alike } from "./steady";
import { trafficHopKey } from "./trafficPlayback";

// The traffic of the local environment as it is drawn. A frame comes several times a second, so each arrow, each part and the bar
// ask for their own piece and are only drawn again when that changed. The page around them is not.

export const TRAVEL_MS = 1100; // how long a dot is on its way, only for the eye: it is no measured time
export const BETWEEN_MS = 600; // no two dots closer than this on one arrow
export const AT_ONCE = 3;
const STEP_MS = 750, CATCH_UP_MS = 420, LIT_MS = 900;
const MANY = 10; // calls in one move that make its dot bigger

export interface Dot { id: number; big: boolean; failed: boolean; ms: number }
// waits: the dot of a test stands at the start and goes on when the step has passed. lit: what shows a call without a moving dot.
export interface ArrowView { look?: ArrowLook; dots: readonly Dot[]; waits?: boolean; lit?: boolean }
export interface LiveView { state: LiveState; test?: TrafficTest }

const PLAIN: ArrowView = { dots: [] }, NO_PART: PartLook = {};

export interface Surroundings { now: () => number; later: (act: () => void, ms: number) => unknown; stop: (timer: never) => void; hidden: () => boolean; still: () => boolean }
const BROWSER: Surroundings = {
  now: () => performance.now(), later: (act, ms) => setTimeout(act, ms), stop: (timer) => clearTimeout(timer),
  hidden: () => document.hidden, still: () => window.matchMedia("(prefers-reduced-motion: reduce)").matches,
};

export class LiveTraffic {
  private state = NOTHING;
  private played = 0;
  private said = "";
  private path?: string;
  private view: LiveView = { state: NOTHING };
  private readonly arrows = new Map<string, ArrowView>();
  private readonly parts = new Map<string, PartLook>();
  private readonly drawn = new Map<string, number>(); // the arrows of the drawing that ask
  private readonly listeners = new Set<() => void>();
  private readonly timers = new Set<unknown>();
  private readonly launched = new Map<string, number>();
  private travels = false; // the dot of a step is on its way
  private nextDot = 1;
  private readonly around: Surroundings;
  constructor(around: Surroundings = BROWSER) { this.around = around; }

  // ---- for the parts of the page
  readonly subscribe = (changed: () => void) => { this.listeners.add(changed); return () => { this.listeners.delete(changed); }; };
  readonly now = () => this.view;
  readonly arrow = (key: string) => this.arrows.get(key) ?? PLAIN;
  readonly part = (id: string) => {
    const was = this.parts.get(id) ?? NO_PART, look = partLook(this.state, this.view.test, id);
    if (!alike(was, look)) this.parts.set(id, look);
    return this.parts.get(id) ?? NO_PART;
  };
  watchArrow(key: string, changed: () => void) {
    this.drawn.set(key, (this.drawn.get(key) ?? 0) + 1);
    this.lookAt([key]);
    const stop = this.subscribe(changed);
    return () => {
      stop();
      const left = this.drawn.get(key)! - 1;
      if (left > 0) this.drawn.set(key, left); else { this.drawn.delete(key); this.arrows.delete(key); this.launched.delete(key); }
    };
  }

  // ---- what happens
  receive(frame: TrafficFrame) {
    const next = readFrame(this.state, frame);
    if (next !== this.state) this.take(next, frame.moves, frame.reset);
  }
  // A test whose end came with the answer and not over the feed.
  receiveTest(test: TrafficTest) { this.take({ ...this.state, test, testOver: undefined }); }

  private take(next: LiveState, moves: TrafficMove[] = [], reset = false) {
    const before = this.state.test, test = next.test;
    this.state = next;
    if (reset) { this.stopTimers(); this.clearDots(); }
    if (test?.id !== before?.id) { this.clearDots(); this.travels = false; this.said = ""; this.played = 0; }
    // What happened before this page looked is not played again.
    if (test && reset) this.played = settledSteps(test);
    if (test?.outcome === "running") this.said = test.says;
    this.play();
    const path = test && this.played < test.steps.length ? new Set(test.steps.map((s) => trafficHopKey(s.from, s.to))) : undefined;
    for (const move of moves) if (!path?.has(trafficHopKey(move.from, move.to))) this.move(move);
    this.changed();
  }
  // Somebody who chose another path is not asking about the test before: neither the bar nor the drawing shows it any more.
  about(path?: string) { this.path = path; this.changed(); }
  clear() {
    this.stopTimers();
    this.state = NOTHING;
    this.played = 0;
    this.arrows.clear();
    this.launched.clear();
    this.changed();
  }
  // The page went out of sight: nothing moves, and when it is back everything stands where it is by then.
  hide() {
    this.stopTimers();
    this.clearDots();
    this.play();
    this.changed();
  }

  // ---- how it is played
  private play() {
    const test = this.state.test;
    if (!test || this.travels) return;
    for (; this.played < test.steps.length; this.played++) {
      const step = test.steps[this.played];
      if (!settled(test, step)) return;
      const key = trafficHopKey(step.from, step.to);
      if (step.state !== "passed" || !this.drawn.has(key) || this.around.hidden()) continue;
      if (this.around.still()) { this.light(key); continue; }
      const ms = settledSteps(test) - this.played > 2 ? CATCH_UP_MS : STEP_MS;
      this.travels = true;
      this.launch(key, { big: false, failed: false, ms });
      this.later(() => {
        if (this.state.test?.id !== test.id) return;
        this.travels = false;
        this.played++;
        this.play();
        this.changed();
      }, ms);
      return;
    }
  }

  private move({ from, to, calls, failed = 0 }: TrafficMove) {
    const key = trafficHopKey(from, to), now = this.around.now();
    if (!this.drawn.has(key) || calls < 1 || this.around.hidden()) return;
    if (this.around.still()) return this.light(key);
    if (this.arrow(key).dots.length >= AT_ONCE || now - (this.launched.get(key) ?? -Infinity) < BETWEEN_MS) return;
    this.launch(key, { big: calls >= MANY, failed: failed >= calls, ms: TRAVEL_MS });
  }

  private launch(key: string, dot: Omit<Dot, "id">) {
    const id = this.nextDot++;
    this.launched.set(key, this.around.now());
    this.arrows.set(key, { ...this.arrow(key), dots: [...this.arrow(key).dots, { id, ...dot }] });
    this.later(() => { this.arrows.set(key, { ...this.arrow(key), dots: this.arrow(key).dots.filter((d) => d.id !== id) }); this.tell(); }, dot.ms);
  }

  private light(key: string) {
    if (this.arrow(key).lit) return;
    this.arrows.set(key, { ...this.arrow(key), lit: true });
    this.later(() => { this.arrows.set(key, { ...this.arrow(key), lit: undefined }); this.tell(); }, LIT_MS);
  }

  private clearDots() {
    for (const [key, view] of this.arrows) if (view.dots.length || view.lit) this.arrows.set(key, { look: view.look, waits: view.waits, dots: [] });
  }

  private later(act: () => void, ms: number) {
    const timer = this.around.later(() => { this.timers.delete(timer); act(); }, ms);
    this.timers.add(timer);
  }
  private stopTimers() {
    for (const timer of this.timers) this.around.stop(timer as never);
    this.timers.clear();
    this.travels = false;
  }

  // ---- telling it
  private changed() {
    const all = this.state.test && shownTest(this.state.test, this.played, this.said);
    const test = all && (all.outcome === "running" || !this.path || this.path === all.journeyId) ? all : undefined;
    this.view = { state: this.state, test: alike(test, this.view.test) ? this.view.test : test };
    this.lookAt([...this.drawn.keys()]);
    this.tell();
  }
  private lookAt(keys: string[]) {
    const looks = arrowLooks(this.state, this.view.test, keys);
    for (const key of keys) {
      const was = this.arrow(key), look = looks.get(key), waits = look?.is === "running" && was.dots.length === 0 || undefined;
      if (!alike(was.look, look) || was.waits !== waits) this.arrows.set(key, { ...was, look, waits });
    }
  }
  private tell() { for (const changed of [...this.listeners]) changed(); }
}
