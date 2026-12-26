import { useCallback, useRef, useState } from "react";
import { APIError, simulateBaseline, testDesign, type DesignTestResponse, type SimulateResponse } from "./api";
import { serverText } from "./designTest";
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
}

const unanswered = (err: unknown): Unanswered => ({
  message: err instanceof APIError ? "The server could not finish this check." : "The server did not answer. See that it is running, then try again.",
  details: err instanceof Error ? err.message : String(err),
});
// inWords says a refused workload value by the name of its field.
export function failure(inputKey: string, err: unknown, inWords: (message: string) => string = (message) => message): TestFailure {
  if (!(err instanceof APIError) || err.status < 400 || err.status >= 500) return { inputKey, ...unanswered(err) };
  if (err.code === "invalid_workload") {
    const reason = inWords(err.message).replace(/^.*?frozen workload schema: /, ""), field = refusedField(err.message);
    // This one is about the fields of a file, which the page has no names for.
    if (/^Key: /.test(reason)) return { inputKey, refused: "workload", field, message: "Something is missing in Workload, or has a value that can't be used.", details: err.message };
    return { inputKey, refused: "workload", field, message: serverText(reason, (id) => id) };
  }
  return { inputKey, refused: "drawing", message: err.message };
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

  const run = useCallback(async (canvas: CanvasDocument, workload: Workload, inputKey: string, inWords?: (message: string) => string) => {
    const mine = ++latest.current;
    const wanted = () => latest.current === mine;
    setBusy(true);
    setFailed(null);
    setTest(null);
    try {
      return await runDesignTest(server, sessionID, canvas, workload, inputKey, wanted, setTest);
    } catch (err) {
      if (wanted()) setFailed(failure(inputKey, err, inWords));
      return null;
    } finally {
      if (wanted()) setBusy(false);
    }
  }, [sessionID]);

  // The design was replaced: its results go, and an answer still on its way is dropped.
  const drop = useCallback(() => { latest.current += 1; setBusy(false); setTest(null); setFailed(null); }, []);

  return { test, failed, busy, run, drop };
}
