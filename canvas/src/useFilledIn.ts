import { useEffect, useRef } from "react";
import { addZone, placeParts, type DesignChange, type PlaceQuestion } from "./api";
import { applyChange, changesNothing } from "./canvasChange";
import { placeOf, type Design } from "./placement";
import { serialize } from "./serialize";
import type { ServiceNode } from "./serviceConfiguration";
import type { More } from "./useParts";
import type { Workload } from "./workloadTypes";

// useFilledIn asks the server for what a new part of the drawing needs, such as its range, its zone and its subnets, and
// puts the answer into the drawing. The part and what it got are one step: one line says it, and one Undo takes it back.

type Drawing = Design;

interface Options {
  drawing: Drawing;
  workload: Partial<Workload>;
  // Puts a drawing on the canvas, with room for what is new, and returns it with its new places. before is the drawing
  // without what is new, when that may be arranged again.
  put: (next: Drawing, before?: Drawing) => Drawing;
  say: (what: string, after: Drawing, before?: Drawing, more?: More) => void;
  // Moves the view when one of these parts, which are new in this drawing, is out of sight.
  show: (parts: ServiceNode[], drawing: Drawing) => void;
}

interface Asked {
  before?: Drawing; // what Undo goes back to
  neat?: Drawing; // what is arranged again if nobody moved anything on it
  said?: string; // stands in front of what the server says
  summary?: string; // instead of it, when it would be too long
  more?: More;
}

const TRIES = 4;
const keyOf = (d: Drawing) => JSON.stringify(serialize(d.nodes, d.edges));
const placesOf = (ids: string[], d: Drawing) => JSON.stringify(ids.map((id) => placeOf(id, d)));
// The boxes made room where the part was let go. When it belongs somewhere else, they go back to where they were.
const laidAsBefore = (next: Drawing, before: Drawing): Drawing => {
  const was = new Map(before.nodes.map((n) => [n.id, n]));
  return { ...next, nodes: next.nodes.map((n) => { const old = was.get(n.id); return old ? { ...n, position: old.position, style: old.style, width: old.width, height: old.height } : n; }) };
};

export function useFilledIn(options: Options) {
  const now = useRef(options);
  useEffect(() => { now.current = options; });

  // One question at a time. A subnet that is drawn right after its VPC gets a range only once the VPC has one.
  const last = useRef<Promise<void>>(Promise.resolve());
  const inTurn = (work: () => Promise<void>): Promise<void> => {
    const mine = last.current.then(work);
    last.current = mine.catch(() => {});
    return mine;
  };

  // The answer is for the drawing that was sent. When somebody drew on meanwhile, it is asked for again.
  const askNow = async (question: (doc: ReturnType<typeof serialize>, workload: Partial<Workload>) => Promise<DesignChange>, ids: string[], sent: Drawing, { before, neat, said, summary, more }: Asked): Promise<void> => {
    for (let attempt = 0; attempt < TRIES; attempt++) {
      const { says, change } = await question(serialize(sent.nodes, sent.edges), now.current.workload);
      const { drawing, put, say, show } = now.current;
      if (keyOf(drawing) === keyOf(sent)) {
        const name = ids.length === 1 && drawing.nodes.find((n) => n.id === ids[0])?.data.label; // a sentence before it names it already
        const line = [said, summary && !changesNothing(change) ? summary : said && name && says.startsWith(`${name} `) ? `It${says.slice(name.length)}` : says].filter(Boolean).join(" ");
        if (changesNothing(change)) {
          if (line) say(line, drawing, before, more);
          return;
        }
        const next = applyChange(drawing, change);
        const laid = before && placesOf(ids, drawing) !== placesOf(ids, next) ? laidAsBefore(next, before) : next;
        const after = put(laid, neat);
        now.current = { ...now.current, drawing: after }; // for a question that waits: the screen follows a moment later
        say(line, after, before ?? drawing, more);
        show(after.nodes.filter((n) => ids.includes(n.id)), after);
        return;
      }
      if (!ids.every((id) => drawing.nodes.some((n) => n.id === id))) return;
      sent = drawing;
      before = neat = more = undefined; // what came between is not taken back with it
    }
  };
  const ask = (...asked: Parameters<typeof askNow>) => inTurn(() => askNow(...asked));

  return {
    // sent is the drawing with the new parts, and before the one without them. A server that does not answer leaves
    // the part as it is: its settings say what is missing. stays is for a box: it stays where somebody put it.
    fillIn: (sent: Drawing, before: Drawing, where: PlaceQuestion, stays = false) =>
      void ask((doc, workload) => placeParts(doc, workload, where), where.ids, sent, { before, neat: stays ? undefined : before }).catch(() => {}),
    // Copied boxes come without a range. said is what else there is to say about the copies, and else what it is without
    // an answer.
    fillCopies: (ids: string[], sent: Drawing, before: Drawing, { said, without, more }: { said: string; without: string; more?: More }) =>
      void ask((doc, workload) => placeParts(doc, workload, { ids }), ids, sent, { before, neat: before, said, more, summary: ids.length > 2 ? `The ${ids.length} copied boxes have address ranges of their own.` : undefined })
        .catch(() => now.current.say(`${said} ${without}`, sent, before, more)),
    addZone: (vpcID: string) => {
      const { drawing, say } = now.current;
      void ask((doc, workload) => addZone(doc, workload, vpcID), [vpcID], drawing, { neat: drawing }).catch(() => say("The server did not answer, so nothing was added.", now.current.drawing));
    },
  };
}
