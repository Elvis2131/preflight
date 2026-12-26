import { useCallback, useRef, useState } from "react";
import { APIError, NO_ANSWER, simulateBaseline, testDesign, type DesignTestResponse, type SimulateResponse } from "./api";
import { serverText } from "./designTest";
import { drawingProblems, type DrawingProblem } from "./refusedDrawing";
import type { CanvasDocument } from "./types";
import { refusedField, type WorkloadField } from "./workloadModel";
import type { Workload } from "./workloadTypes";

// One test of the design on screen: the server's answers for every connection and path, and then, when the workload
// describes traffic, a run with nothing broken for load and response time. The page keeps the answers and decides none.
export interface DesignTest {
  // The design and workload it was run on. For any other design it is out of date.
  inputKey: string;
  result: DesignTestResponse;
  // null: not asked for (no traffic is described, or nothing was stored), not back yet, or it failed (loadError).
  simulation: SimulateResponse | null;
  loadError?: Unanswered;
}

// Why there is no answer, for a person to read, and what the browser or the server said.
export interface Unanswered { message: string; details?: string }

export interface TestFailure extends Unanswered {
  inputKey: string;
  // The server read the design and refused it, and where the person can put that right. Otherwise it could not be
  // asked, and trying again may help.
  refused?: "workload" | "drawing";
  // The field of the Workload form to put right.
  field?: WorkloadField;
  // What is wrong with the drawing, and the service that has it.
  problems?: DrawingProblem[];
}

const unanswered = (err: unknown): Unanswered => ({
  message: err instanceof APIError ? "The server could not finish this check." : NO_ANSWER,
  details: err instanceof Error ? (err.cause instanceof Error ? err.cause : err).message : String(err),
});
// How this page says what the server refused: a workload value by its field, and a service by its name on the drawing.
export interface RefusalWords { inWords: (message: string) => string; names: (id: string) => string }
const AS_WRITTEN: RefusalWords = { inWords: (message) => message, names: (id) => id };
export function failure(inputKey: string, err: unknown, { inWords, names }: RefusalWords = AS_WRITTEN): TestFailure {
  if (!(err instanceof APIError) || err.status < 400 || err.status >= 500) return { inputKey, ...unanswered(err) };
  if (err.code === "invalid_workload") {
    const reason = inWords(err.message).replace(/^.*?frozen workload schema: /, ""), field = refusedField(err.message);
    // This one is about the fields of a file, which the page has no names for.
    if (/^Key: /.test(reason)) return { inputKey, refused: "workload", field, message: "Something is missing in Traffic and limits, or has a value that can't be used.", details: err.message };
    return { inputKey, refused: "workload", field, message: serverText(reason, (id) => id) };
  }
  const problems = drawingProblems(err.message, names);
  if (problems.length > 0) return { inputKey, refused: "drawing", message: "Put this right in the drawing, then test again.", problems, details: err.message };
  return { inputKey, refused: "drawing", message: serverText(err.message, names) };
}

interface Calls {
  test: (sessionID: string, canvas: CanvasDocument, workload: Workload) => Promise<DesignTestResponse>;
  simulate: (sessionID: string, version: number) => Promise<SimulateResponse>;
}

// runDesignTest reports the connections as soon as they are back, and again with the load. wanted says whether anybody
// still waits for the answer: once the design was replaced, or another test started, nothing more is reported.
export async function runDesignTest(calls: Calls, sessionID: string, canvas: CanvasDocument, workload: Workload, inputKey: string,
  wanted: () => boolean, report: (t: DesignTest) => void): Promise<DesignTest | null> {
  const result = await calls.test(sessionID, canvas, workload);
  if (!wanted()) return null;
  const answered: DesignTest = { inputKey, result, simulation: null };
  report(answered);
  if (!workload.journeys?.length || result.version_number < 1) return answered;
  let full: DesignTest;
  try {
    full = { ...answered, simulation: await calls.simulate(sessionID, result.version_number) };
  } catch (err) {
    full = { ...answered, loadError: unanswered(err) };
  }
  if (!wanted()) return null;
  report(full);
  return full;
}

const server: Calls = { test: testDesign, simulate: simulateBaseline };

export function useDesignTest(sessionID: string) {
  const [test, setTest] = useState<DesignTest | null>(null);
  const [failed, setFailed] = useState<TestFailure | null>(null);
  const [busy, setBusy] = useState(false);
  const latest = useRef(0);

  const run = useCallback(async (canvas: CanvasDocument, workload: Workload, inputKey: string, words?: RefusalWords) => {
    const mine = ++latest.current;
    const wanted = () => latest.current === mine;
    setBusy(true);
    setFailed(null);
    setTest(null);
    try {
      return await runDesignTest(server, sessionID, canvas, workload, inputKey, wanted, setTest);
    } catch (err) {
      if (wanted()) setFailed(failure(inputKey, err, words));
      return null;
    } finally {
      if (wanted()) setBusy(false);
    }
  }, [sessionID]);

  // The design was replaced: its results go, and an answer still on its way is dropped.
  const drop = useCallback(() => { latest.current += 1; setBusy(false); setTest(null); setFailed(null); }, []);

  return { test, failed, busy, run, drop };
}
