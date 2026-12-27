import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { LocalNeed, StepFailure, Timeline } from "./api";
import { LocalProblem, LocalRunPanel } from "./LocalRunPanel";
import type { LocalRun } from "./useLocalRun";

const nothing = () => undefined;
const timeline = (over: Partial<Timeline>): Timeline => ({ generation: 1, status: "idle", pendingChanges: false, steps: [], nodes: {}, notices: [], hasEnvironment: false, ...over });
const failure = (over: Partial<StepFailure>): StepFailure => ({ code: "inputs_missing", raw: "", ...over });
const failed = (...failures: StepFailure[]) => timeline({ status: "failed", steps: [{ id: "prepare_infra", label: "Preparing infrastructure", status: "failed", detail: [], failures }] });
const names: Record<string, string> = { "aws_security_group.web": "Web security group", "aws_s3_bucket.a": "Files", "aws_s3_bucket.b": "Photos" };
const panel = (t: Timeline | undefined, over: Partial<LocalRun> = {}, sample?: { parts: number; onUse: () => void }) => {
  const run: LocalRun = { open: true, shown: true, view: t ? { runnerAvailable: true, active: false, timeline: t } : null, needs: [], error: null, active: false, finished: null, starting: false, stopping: false, changed: false,
    show: nothing, close: nothing, dismiss: nothing, build: nothing, cancel: nothing, stop: nothing, ...over };
  return renderToStaticMarkup(<LocalRunPanel run={run} nameOf={(id) => names[id]} inNames={(id) => names[id] ?? id} sample={sample} onShow={nothing} onOpenSettings={nothing} onClose={nothing} />);
};
const buttons = (html: string) => [...html.matchAll(/<button([^>]*)>(.*?)<\/button>/g)].map(([, attrs, text]) => ({ text, main: attrs.includes("primary-action") }));
const need: LocalNeed = { code: "docker_stopped", what: "Docker is not running on this computer.", todo: "Open Docker Desktop, wait until it says it is running, then press Build locally.", next: "retry", details: "failed to connect to the docker API" };

describe("LocalRunPanel", () => {
  it("says what this computer lacks before anything else, with the button to try again", () => {
    const html = panel(timeline({}), { needs: [need] });
    expect(html).toContain(need.what);
    expect(html).toContain(need.todo);
    expect(html).not.toContain("local-failure");
    expect(html).not.toContain("local-run-status\" data-status");
    expect(buttons(html).filter((b) => b.main).map((b) => b.text)).toEqual(["Build locally"]);
    expect(html).toMatch(/<details><summary>Details<\/summary>.*failed to connect/);
  });
  it("calls the button what the message calls it, also while an environment is there", () => {
    const up = timeline({ status: "ready", hasEnvironment: true });
    expect(buttons(panel(up)).map((b) => b.text)).toContain("Build again");
    expect(buttons(panel(up, { needs: [need] })).map((b) => b.text)).toContain("Build locally");
  });
  it("offers Cancel and Stop only when there is something to stop", () => {
    const offered = (t: Timeline) => buttons(panel(t)).map((b) => b.text);
    expect(offered(timeline({}))).not.toContain("Cancel");
    expect(offered(timeline({}))).not.toContain("Stop environment");
    expect(offered(timeline({ status: "running" }))).toContain("Cancel");
    expect(offered(timeline({ status: "running" }))).not.toContain("Stop environment");
    expect(offered(timeline({ status: "ready", hasEnvironment: true }))).toContain("Stop environment");
    expect(offered(timeline({ status: "ready", hasEnvironment: true }))).not.toContain("Cancel");
    expect(offered(timeline({ status: "cancelling", hasEnvironment: true }))).toEqual(["×"]);
  });
  it("names the service, says what is missing and what to do, and keeps variable names under Details", () => {
    const html = panel(failed(failure({ nodeId: "aws_security_group.web", explanation: "Preflight could not tell which VPC it belongs to.", fix: "Open its settings and choose one.", next: "design", raw: "security_group_web_vpc_id" })));
    expect(html).toContain("<strong>Web security group</strong>");
    expect(html).toContain("could not tell which VPC");
    expect(html).toMatch(/<details><summary>Details<\/summary><pre[^>]*>security_group_web_vpc_id/);
    expect(html).not.toMatch(/raw error/i);
    expect(html).not.toContain("aws_security_group.web");
    expect(buttons(html).filter((b) => b.main).map((b) => b.text)).toEqual(["Show"]);
  });
  it("has no Details without a tool's text, and nothing to show for a service that is gone", () => {
    const html = panel(failed(failure({ nodeId: "aws_vpc.gone", explanation: "It is not there.", next: "design" })));
    expect(html).not.toContain("Details");
    expect(html).not.toContain("local-failure-jump");
    expect(html).not.toContain("aws_vpc.gone");
  });
  it("says which services are not part of it, and why", () => {
    const both = ["aws_s3_bucket.a", "aws_s3_bucket.b"];
    const said = (why?: Record<string, string>) => panel(timeline({ status: "ready", hasEnvironment: true, notBuilt: both, notBuiltWhy: why })).replace(/<[^>]*>/g, "");
    expect(said({ [both[0]]: "it stands in no subnet", [both[1]]: "it stands in no subnet" })).toContain("2 services are not built locally. The rest is built without them.Files: it stands in no subnet.Photos: it stands in no subnet.");
    expect(said({ [both[0]]: "it stands in no subnet", [both[1]]: "not available in the local AWS (Floci)" })).toContain("Files: it stands in no subnet.Photos: not available in the local AWS (Floci).");
    expect(said()).toContain("Files: Preflight cannot build this locally yet.Photos: Preflight cannot build this locally yet."); // a build from before the reasons were kept
  });
  it("says of what the local AWS did not create what is missing, once, with Show", () => {
    const parts = { "aws_s3_bucket.a": { state: "left_out" as const, message: "Files is not in the local environment. The local AWS did not create it." }, "aws_s3_bucket.b": { state: "ready" as const, message: "Created" } };
    const html = panel(timeline({ status: "ready", hasEnvironment: true, notices: ["The local AWS did not create everything."], nodes: parts }));
    expect(html.split(parts["aws_s3_bucket.a"].message)).toHaveLength(2);
    expect(html).toContain('aria-label="Show Files"');
    expect(html).not.toContain("Photos");
    expect(buttons(html).some((b) => b.main)).toBe(false);
  });
  it("opens an app at its address, names its other ports, and links to nothing that is not on this computer", () => {
    const html = panel(timeline({ status: "ready", hasEnvironment: true, open: [
      { nodeId: "aws_s3_bucket.a", url: "http://127.0.0.1:55001", others: [{ port: 9090, url: "http://127.0.0.1:55002" }] },
      { nodeId: "aws_s3_bucket.b", url: "http://example.com:80" }, { nodeId: "aws_vpc.gone", url: "http://127.0.0.1:55003" }] }));
    expect([...html.matchAll(/<a [^>]*href="([^"]*)"[^>]*>([^<]*)/g)].map(([, href, text]) => [href, text])).toEqual([["http://127.0.0.1:55001", "Open Files"]]);
    expect(html).toContain("Port 9090 of Files is at 127.0.0.1:55002.");
    expect(html).not.toContain("example.com");
    expect(panel(timeline({ status: "ready", hasEnvironment: true }))).not.toContain("local-open");
  });
  it("puts what can be opened first, and folds the notices when there are more than one", () => {
    const open = [{ nodeId: "aws_s3_bucket.a", url: "http://127.0.0.1:55001" }];
    const html = (notices: string[]) => panel(timeline({ status: "ready", hasEnvironment: true, open, notices }));
    const two = html(["Every rule takes all messages.", "Worker runs as a container."]);
    expect(two).toContain("<summary>2 things to know about this environment</summary>");
    expect(two.indexOf("Open Files")).toBeLessThan(two.indexOf("Every rule takes all messages."));
    expect(html(["Every rule takes all messages."])).not.toContain("things to know");
  });
  it("offers the sample code while there is some to use and nothing is being built", () => {
    const offer = (parts: number, t = timeline({})) => panel(t, {}, { parts, onUse: nothing });
    expect(offer(5)).toContain("There is sample code for 5 parts of this design.");
    expect(offer(1)).toContain("There is sample code for 1 part of this design.");
    expect(buttons(offer(5)).map((b) => b.text)).toContain("Use the sample code");
    expect(offer(0)).not.toContain("sample code");
    expect(offer(5, timeline({ status: "running" }))).not.toContain("sample code");
    expect(panel(timeline({}), { needs: [need] }, { parts: 5, onUse: nothing })).not.toContain("sample code"); // first what this computer lacks
    expect(panel(timeline({}))).not.toContain("sample code");
  });
  it("says which code runs as a function and what starts it, once the environment is there", () => {
    const nodes = Object.fromEntries(["a", "b", "c", "d"].map((id) => [id, { state: "ready" as const, function: true, message: `${id} runs as a function and is started by Orders.` }]));
    const one = { a: nodes.a, api: { state: "ready" as const, message: "Orders API is running" } };
    const said = (t: Partial<Timeline>) => panel(timeline({ hasEnvironment: true, ...t }));
    expect(said({ status: "ready", nodes: one })).toContain('data-testid="local-run-function">a runs as a function and is started by Orders.</p>');
    expect(said({ status: "ready", nodes: one })).not.toContain("Orders API is running");
    expect(said({ status: "running", nodes: one })).not.toContain("runs as a function");
    expect(said({ status: "ready", nodes })).toContain("<summary>4 functions run your code</summary>");
  });
  it("folds a long list of them", () => {
    const nodes = Object.fromEntries(["a", "b", "c", "d"].map((id) => [id, { state: "left_out" as const, message: `${id} is not there.` }]));
    expect(panel(timeline({ status: "ready", hasEnvironment: true, nodes }))).toContain("<summary>4 services are missing or not complete</summary>");
  });
  it("says the same in the settings of the service, with the way back", () => {
    const at = (changed: boolean) => renderToStaticMarkup(<LocalProblem failure={failure({ explanation: "No VPC.", fix: "Choose one.", raw: "x" })} changed={changed} text={(s) => s} onBuild={nothing} onBack={nothing} />);
    expect(at(false)).toContain("No VPC. Choose one.");
    expect(buttons(at(false)).map((b) => b.text)).toEqual(["Local environment"]);
    expect(buttons(at(true)).map((b) => b.text)).toEqual(["Build locally", "Local environment"]);
  });
});
