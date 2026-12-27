// What a running local environment shows of its own traffic. The types are those of validate/traffic (Go), passed on as they are by
// GET /sessions/{id}/local/traffic. Every status, sentence and culprit is the server's: the canvas only draws them.

export interface TrafficMove { from: string; to: string; calls: number; failed?: number; items?: number }
export interface TrafficArrow { from: string; to: string; calls: number; failed?: number; items?: number; failing?: boolean; last?: string }
export interface TrafficProblem {
  nodeId: string;
  kind: "stopped" | "no_answer" | "error" | "refused" | "service" | "no_call" | "not_taken";
  says: string;
  detail?: string;
  seenBy?: string;
  log?: string[];
  at: string;
}
export interface TrafficPart { nodeId: string; requests?: number; failed?: number; elsewhere?: string[]; problem?: TrafficProblem }
export type StepState = "waiting" | "running" | "passed" | "failed" | "cant_test_locally" | "not_reached";
export interface TrafficStep { from: string; to: string; state: StepState; says?: string; reason?: string; ms?: number }
export interface TrafficTest {
  id: string;
  journeyId: string;
  startedAt: string;
  outcome: "running" | "passed" | "stopped" | "unclear";
  says: string;
  steps: TrafficStep[];
  culprit?: TrafficProblem;
}
export interface TrafficFrame {
  seq: number;
  at: string;
  reset?: boolean;
  ready: boolean;
  moves?: TrafficMove[];
  arrows?: TrafficArrow[];
  parts?: TrafficPart[];
  test?: TrafficTest;
  unseen?: { nodeId: string; reason: string }[];
}

// TestSend is what a test of one path sends, as GET /sessions/{id}/journeys/live offers it, filled in.
export interface TestSend {
  method: string;
  path: string;
  body?: string;
  port: number;
  messages?: string[];
  topic?: string;
  source?: string;
}
export interface TestOffer {
  id: string;
  name: string;
  path: string[];
  // Where it goes in. "none" means that this path cannot be tested, and why_not says why.
  kind: "request" | "message" | "none";
  node_id?: string;
  node_name?: string;
  why_not?: string;
  // topic_label names what `topic` is for this part ("MQTT topic", "Object key", "Detail type"), or is absent when it has none.
  topic_label?: string;
  // What a person has to know or do before, in one sentence. Shown beside the offer.
  note?: string;
  send: TestSend;
  // "last": what was sent the last time. "sample": what the sample code comes with. "default": a plain guess, to be looked at first.
  from: "last" | "sample" | "default";
  // What the sample code comes with, when send is something else.
  sample?: TestSend;
}
