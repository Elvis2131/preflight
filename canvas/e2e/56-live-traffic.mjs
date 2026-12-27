import { check, done, fit, loadTemplate, open, tool } from "./lib.mjs";
import { liveEnvironment } from "./liveFeed.mjs";

// Traffic on the local environment, on the drawing: a test is sent with one press and is seen to move, the part that is the cause
// is named with its log one press away, and traffic that nobody tested shows too. Needs no Docker: the server's answers about the
// environment are made here (liveFeed.mjs), so this is about what a person sees and does.
const shot = async (page, name) => { if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${name}.png` }); };
const GATEWAY = "aws_service:iot-core.gateway", STREAM = "aws_kinesis_stream.telemetry", WRITER = "aws_lambda_function.position_writer", POSITIONS = "aws_dynamodb_table.positions", ALERTS = "aws_lambda_function.alert_handler";
const PATH = [GATEWAY, STREAM, WRITER, POSITIONS];
const POSITION = '{\n  "vehicle_id": "van-7",\n  "lat": 52.37,\n  "lon": 4.9,\n  "speed_kmh": 48\n}';
const offers = [
  { id: "position", name: "A vehicle reports where it is", path: ["internet", ...PATH], kind: "message", node_id: GATEWAY, node_name: "Vehicle gateway (IoT Core)", topic_label: "MQTT topic", from: "sample", send: { method: "", path: "", port: 0, messages: [POSITION], topic: "fleet/van-7/position" } },
  { id: "open_map", name: "A dispatcher opens the live map", path: [], kind: "request", node_id: "aws_eks_cluster.services", node_name: "Fleet services (EKS)", from: "default", send: { method: "GET", path: "/", port: 0 } },
  { id: "plan_trip", name: "A dispatcher plans a trip", path: [], kind: "request", node_id: "aws_eks_cluster.services", node_name: "Fleet services (EKS)", from: "sample", send: { method: "POST", path: "/trips", port: 8080, body: '{"vehicle_id":"van-7"}' } },
  { id: "history", name: "Every position is kept for reports", path: [], kind: "none", why_not: "Lake delivery (Firehose) is not in the local environment, so nothing on this path can take a test.", from: "default", send: { method: "", path: "", port: 0 } },
];
const step = (i, state, more = {}) => ({ from: PATH[i], to: PATH[i + 1], state, ...more });
const run = (id, outcome, says, states, more = {}) => ({ id, journeyId: "position", startedAt: "2026-01-01T00:00:10Z", outcome, says, steps: states.map((s, i) => step(i, s, { cant_test_locally: { reason: "The local AWS has no log of what this rule passes on." }, failed: { reason: "It answered with an error." } }[s])), ...more });
const LOG = ["START RequestId: 41f2 Version: $LATEST", "reading 1 record from telemetry", "[ERROR] KeyError: 'lat'", "Traceback (most recent call last):", '  File "/var/task/app.py", line 31, in handler', '    lat = position["lat"]', "KeyError: 'lat'", "END RequestId: 41f2"];
const culprit = { nodeId: WRITER, kind: "error", says: "Position writer (Lambda) failed: KeyError: 'lat'", detail: "KeyError: 'lat'", log: LOG, at: "2026-01-01T00:00:12Z" };
const answerOf = (test) => ({ journeys: [{ journeyId: "position", name: offers[0].name, mismatches: 0, requestSent: true, outcome: test.outcome, says: test.says, culprit: test.culprit, timingLabel: "measured on your machine", evidenceTier: "functional", startedAt: test.startedAt,
  hops: test.steps.map((s) => ({ from: s.from, to: s.to, static: { evaluated: true, allowed: true }, live: { from: s.from, to: s.to, status: { not_reached: "cant_test_locally" }[s.state] ?? s.state, notReached: s.state === "not_reached", reason: s.reason ?? "" }, verdict: "not_compared", explanation: "" })) }] });

const { page, close } = await open();
await page.setViewportSize({ width: 1440, height: 900 });
await loadTemplate(page, "fleet-tracking");
const env = await liveEnvironment(page, { nodes: [...PATH, ALERTS, "aws_sqs_queue.alerts", "aws_dynamodb_table.alerts", "aws_eks_cluster.services"], offers });
await page.reload();
await page.locator(`.react-flow__node[data-id="${WRITER}"]`).waitFor();

const bar = page.getByTestId("live-bar"), says = page.getByTestId("live-says"), send = page.getByTestId("live-send");
const barIs = (is, more = "") => bar.and(page.locator(`[data-is="${is}"]${more}`)).waitFor({ timeout: 8000 }).then(() => true, () => false);
const edge = (i) => page.locator(".react-flow__edge").filter({ has: page.locator(`[id="${["t1", "t4", "t5"][i]}"]`) });
const look = (i) => edge(i).locator("g[data-live]").getAttribute("data-live", { timeout: 300 }).catch(() => null);
const looks = async () => (await Promise.all([0, 1, 2].map(look))).join(", ");
const until = async (what, wanted, ms = 6000) => { for (const end = Date.now() + ms; Date.now() < end; await page.waitForTimeout(30)) if (await what() === wanted) return true; return false; };
const boxOf = (locator) => locator.boundingBox();
const view = () => page.locator(".react-flow__viewport").getAttribute("style");
const focused = () => page.evaluate(() => document.activeElement?.dataset.testid ?? document.activeElement?.tagName);
const sendIsOff = () => send.evaluate((b) => b.disabled || b.getAttribute("aria-disabled") === "true");

// ---- nothing happened yet
check("a page that opens on a running environment shows the bar by itself", await barIs("idle"));
await until(() => send.isEnabled(), true);
check("it says what to do", (await says.innerText()) === "Running on this computer. Send a test to see it move.");
check("the first path that can be tested is chosen", (await page.getByTestId("live-path").inputValue()) === "position");
check("one button is the main one", (await bar.locator(".primary-action").allInnerTexts()).join() === "Send test traffic");
check("nothing on the drawing has another colour", await page.locator("g[data-live]").count() === 0);
await shot(page, "1-idle");

// ---- what is sent
await page.getByTestId("live-edit").click();
const popover = page.getByTestId("live-popover");
check("the message says where it goes in", (await popover.innerText()).includes("Goes into Vehicle gateway (IoT Core)."));
check("the topic has the name it has for this part", await popover.getByLabel("MQTT topic").inputValue() === "fleet/van-7/position");
await shot(page, "2-edit-message");
await popover.getByTestId("live-send-message").fill("{lat: 1}");
check("text that is not JSON is pointed out", (await popover.getByTestId("live-send-slip").innerText()).startsWith("This cannot be read as JSON"));
check("and can still be sent", await send.isEnabled());
await shot(page, "2-edit-not-json");
await popover.getByTestId("live-send-sample").click();
check("the sample can be put back", await popover.getByTestId("live-send-message").inputValue() === POSITION && await popover.getByTestId("live-send-sample").count() === 0);
await popover.getByTestId("live-send-message").fill('{"vehicle_id": "van-8"}');
await popover.getByRole("button", { name: "Add a message" }).click();
check("another message has a field of its own", await popover.getByTestId("live-send-message").count() === 2);
await popover.getByRole("button", { name: "Remove message 2" }).click();
await page.keyboard.press("Escape");
check("Escape closes it and goes back to the button", await popover.count() === 0 && await focused() === "live-edit");
await page.getByTestId("live-path").selectOption("open_map");
await page.getByTestId("live-edit").click();
check("a guess is called one", (await popover.getByTestId("live-send-guess").innerText()).includes("only a guess"));
check("a request has an empty port that is found", await popover.getByTestId("live-request-port").inputValue() === "");
await shot(page, "2-edit-request");
await page.keyboard.press("Escape");
await page.getByTestId("live-path").selectOption("history");
check("a path that cannot be tested says why and has no button", await barIs("none") && (await says.innerText()).includes("Lake delivery (Firehose)") && await send.isDisabled());
await shot(page, "2-not-testable");
await page.getByTestId("live-path").selectOption("position");

// ---- a build and the test of another page begin while somebody writes
const message = popover.getByTestId("live-send-message"), drawn = page.locator(`.react-flow__node[data-id="${WRITER}"]`);
const build = async (offered) => { env.feed.offers = offered; Object.assign(env.timeline, { status: "ready", generation: env.timeline.generation + 1, steps: [] }); await barIs("idle"); };
await drawn.click();
await page.getByTestId("live-edit").click();
await message.fill('{"vehicle_id": "van-81"');
const stands = await boxOf(popover);
Object.assign(env.timeline, { status: "running", steps: [{ id: "check_design", label: "Check the design", status: "done" }, { id: "create_resources", label: "Create the parts", status: "running", progress: { done: 3, total: 14 } }] });
check("a build that begins leaves the open message, the words and the focus alone", await barIs("building") && await message.count() === 1 && await focused() === "live-send-message");
check("only Send waits for it", await sendIsOff() && await page.getByTestId("live-edit").count() === 1);
check("and the message stands where it stood", JSON.stringify(await boxOf(popover)) === JSON.stringify(stands), JSON.stringify([stands, await boxOf(popover)]));
await shot(page, "2-edit-while-building");
await page.keyboard.press("Backspace");
await page.keyboard.press("Backspace");
await page.keyboard.type('"}');
check("the next key goes into the message, and the picked service stays", await message.inputValue() === '{"vehicle_id": "van-8"}' && await drawn.count() === 1, await message.inputValue());
await build(offers);
check("after the build it still stands there and can be sent", await until(async () => !await sendIsOff(), true) && await focused() === "live-send-message");
env.say({ test: { ...run("t0", "running", "Another page tests this.", ["running", "waiting", "waiting"]), journeyId: "open_map" } });
check("a test that begins on another page changes nothing in it either", await barIs("running") && await sendIsOff() && await message.inputValue() === '{"vehicle_id": "van-8"}' && await focused() === "live-send-message");
env.say({ reset: true });
await barIs("idle");
// Code was linked to the first part, so that the path takes a request now.
const linked = offers.map((o) => o.id === "position" ? { ...o, kind: "request", topic_label: undefined, send: { method: "POST", path: "/positions", port: 8080, body: "{}" } } : o);
await build(linked);
check("the focus stays in the box when its fields are others, where no key changes anything", await until(focused, "live-popover") && await message.count() === 0);
await page.keyboard.press("Backspace");
await page.keyboard.type("d");
check("a path that takes something else now has the server's new request, and not the old message", await popover.getByTestId("live-request-path").inputValue() === "/positions" && await popover.getByTestId("live-request-method").inputValue() === "POST" && await until(sendIsOff, false));
check("and the picked service is still there", await drawn.count() === 1);
await build(offers);
await message.fill('{"vehicle_id": "van-8"}');
// Somebody goes on to the drawing with the keys, and deletes a part there.
const undo = page.getByTestId("undo-offer"), queue = page.locator('.react-flow__node[data-id="aws_sqs_queue.alerts"]');
const deleteQueue = async () => { await queue.focus(); await page.keyboard.press("Enter"); await page.keyboard.press("Backspace"); await until(() => queue.count(), 0); await page.waitForTimeout(200); };
await deleteQueue();
const line = await boxOf(undo), box = await boxOf(popover);
check("what was deleted beside an open box is said, with Undo, and the box stands above that", await undo.getByRole("button", { name: "Undo" }).isVisible() && box.y + box.height <= line.y && box.y >= (await boxOf(page.locator(".canvas-stage"))).y, JSON.stringify([line, box]));
await shot(page, "2-edit-and-undo");
await undo.getByRole("button", { name: "Undo" }).click();
check("and Undo brings it back", await until(() => queue.count(), 1));
await drawn.click();
await page.getByTestId("live-edit").focus();
await page.keyboard.press("Backspace");
check("a key that is pressed in the bar deletes nothing on the drawing", await drawn.count() === 1);
await page.getByLabel("Close service settings").click();
await fit(page);

// ---- a test that works, step by step
let finish;
env.feed.answer = new Promise((r) => { finish = r; });
const before = await view();
await send.press("Enter");
check("the button is busy at once, and keeps the focus", await barIs("running") && await sendIsOff() && (await send.innerText()) === "Sending…" && await focused() === "live-send");
env.say({ test: run("t1", "running", "Sent to Vehicle gateway (IoT Core). Waiting for Telemetry stream (Kinesis).", ["running", "waiting", "waiting"]) });
check("the dot waits at the start of the first arrow", await until(() => edge(0).getByTestId("live-dot-waits").count(), 1));
check("what is not on the path steps back", await page.locator(`.react-flow__node[data-id="${ALERTS}"] .service-node`).evaluate((e) => +e.style.opacity) < 1 && await page.locator(`.react-flow__node[data-id="${WRITER}"] .service-node`).evaluate((e) => e.style.opacity) === "");
await page.waitForTimeout(400);
await shot(page, "3-running-first");
check("a path that is in view does not move the drawing", await view() === before);
env.say({ test: run("t1", "running", "Telemetry stream (Kinesis) has it. Waiting for Position writer (Lambda).", ["passed", "running", "waiting"]) });
check("the dot goes when the step has passed", await until(() => edge(0).getByTestId("live-dot").count(), 1));
await page.waitForTimeout(350);
await shot(page, "3-running-moves");
check("and the next arrow has the next one", await until(looks, "passed, running, "));
// The rest comes in one frame.
const good = run("t1", "passed", "It works: the message reached Positions and trips (DynamoDB).", ["passed", "passed", "passed"]);
env.say({ test: good, arrows: PATH.slice(1).map((to, i) => ({ from: PATH[i], to, calls: 1 })), moves: [{ from: WRITER, to: POSITIONS, calls: 1 }] });
finish(answerOf(good));
const order = [];
for (const end = Date.now() + 5000; Date.now() < end && order.at(-1) !== "passed, passed, passed"; await page.waitForTimeout(40)) { const now = await looks(); if (now !== order.at(-1)) order.push(now); }
check("steps that passed in one frame are still shown one after the other", order.join(" | ").endsWith("passed, passed, running | passed, passed, passed"), order.join(" | "));
check("then it says that it works, in the server's words", await barIs("passed") && (await says.innerText()) === good.says);
check("somebody who works by keyboard is still at the button, to send it again", await focused() === "live-send" && await until(sendIsOff, false));
check("every step has its mark, not only a colour", await page.locator('[data-testid="live-mark"][data-kind="passed"]').count() === 3);
check("the edited message was sent", env.sent[0].journeys[0].id === "position" && env.sent[0].journeys[0].request.messages.join() === '{"vehicle_id": "van-8"}' && env.sent[0].version_number > 0, JSON.stringify(env.sent[0]));
await page.waitForTimeout(300);
await shot(page, "4-passed");

// ---- another service fails all the time, beside the tested path
const other = (s, more = {}) => ({ parts: [{ nodeId: ALERTS, problem: { ...culprit, nodeId: ALERTS, says: "Alert handler (Lambda) failed: TimeoutError", detail: "TimeoutError", at: env.at(s), ...more } }] });
const heights = [(await boxOf(bar)).height];
env.say(other(13));
const elsewhere = page.getByTestId("live-problem-says");
check("a service that fails beside the path does not take the place of the result", await until(() => elsewhere.count(), 1) && await barIs("passed") && (await says.innerText()) === good.says && await page.getByTestId("live-steps").locator("li").count() === 3);
check("it is told next to it, with the way to it", (await elsewhere.innerText()) === "Alert handler (Lambda) failed: TimeoutError" && (await page.locator(".live-beside button").allInnerTexts()).join() === "Show,Its log" && await bar.locator(".primary-action").count() === 0);
heights.push((await boxOf(bar)).height);
check("and the bar is as high as before", Math.abs(heights[1] - heights[0]) <= 4, heights.join(" and "));
await page.waitForTimeout(300);
await shot(page, "4-passed-beside");
env.say({ test: { ...good, id: "t1b", outcome: "unclear", says: "No step failed, but not all of them can be seen on this computer.", steps: [step(0, "cant_test_locally"), step(1, "passed"), step(2, "passed")] } });
check("the same when it stays unclear", await barIs("unclear") && await elsewhere.count() === 1);
await page.waitForTimeout(300);
await shot(page, "4-unclear-beside");
env.say({ parts: [{ nodeId: WRITER, problem: { ...culprit, at: env.at(3600) } }] });
check("a part of the path that fails after the test does take its place", await barIs("problem") && (await says.innerText()) === "2 services have a problem" && (await elsewhere.innerText()) === culprit.says);
env.say({ parts: [{ nodeId: WRITER }, { nodeId: ALERTS }] });
await barIs("unclear");

// ---- one that stops at a function
const bad = run("t2", "stopped", culprit.says, ["cant_test_locally", "failed", "not_reached"], { culprit });
env.feed.answer = Promise.resolve(answerOf(bad));
await send.click();
env.say({ test: run("t2", "running", "Sent to Vehicle gateway (IoT Core).", ["running", "waiting", "waiting"]) });
env.say({ test: bad, parts: [{ nodeId: WRITER, requests: 1, failed: 1, problem: culprit }] });
check("it stops, and the sentence names the part", await barIs("stopped") && (await says.innerText()) === culprit.says);
check("the arrows say where it failed, what is not seen and what was not reached", await until(looks, "unseen, failing, not_reached"), await looks());
check("with the reason to read", (await edge(0).getByTestId("live-mark").getAttribute("aria-label")).includes("no log of what this rule passes on"));
const chip = page.getByTestId("live-problem-chip");
check("only the part that is the cause has the error under its name", await chip.count() === 1 && (await chip.innerText()) === "Failed: KeyError: 'lat'" && await page.locator(`.react-flow__node[data-id="${WRITER}"]`).getByTestId("live-problem-chip").count() === 1);
await page.waitForTimeout(300);
await shot(page, "5-stopped");
await page.getByTestId("live-log").click();
check("its log is one press away", (await page.getByTestId("live-log-lines").innerText()).includes('File "/var/task/app.py", line 31') && await page.locator(".live-log [data-cause]").count() === 2);
await shot(page, "6-log");
await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
await page.getByTestId("live-log-copy").click();
check("and can be copied", await until(() => page.evaluate(() => navigator.clipboard.readText()), LOG.join("\n"), 2000));
await page.keyboard.press("Escape");
await page.getByTestId("live-show").click();
const note = page.locator(".inspector-panel").getByTestId("live-part-problem");
check("Show opens the settings of the part, with the sentence and the log on top", (await note.innerText()).includes(culprit.says) && (await note.innerText()).includes("Traceback"));
await page.waitForTimeout(900);
const stage = await boxOf(page.locator(".canvas-stage")), card = await boxOf(page.locator(`.react-flow__node[data-id="${WRITER}"]`));
const off = [Math.abs(card.x + card.width / 2 - stage.x - stage.width / 2), Math.abs(card.y + card.height / 2 - stage.y - stage.height / 2)];
check("and brings it to the middle", off[0] < 60 && off[1] < 60, off.map(Math.round).join(" by "));
await shot(page, "7-shown");
await page.getByLabel("Close service settings").click();
await fit(page);

// ---- the same in the panel
await tool(page, "open-local-run");
const panel = page.getByTestId("live-journeys");
check("the panel has the same path, the sentence and the cause", await panel.getByTestId("live-journey-pick-position").isChecked() && (await panel.getByTestId("live-journey-says").innerText()) === culprit.says && (await panel.getByTestId("live-journey-culprit").innerText()).includes("Show"));
await panel.getByTestId("live-journey-pick-position").uncheck();
await panel.getByTestId("live-journey-pick-open_map").check();
await panel.getByTestId("live-journey-pick-plan_trip").check();
await panel.getByTestId("live-message").locator("> summary").click();
await panel.getByTestId("live-request-path").fill("/health");
await shot(page, "8-panel");
env.feed.answer = Promise.resolve({ journeys: [] });
env.sent.length = 0;
await panel.getByTestId("live-journeys-run").click();
await until(() => env.sent.length, 1);
check("a field that is changed there goes to every picked request, and the rest stays its own", env.sent[0].journeys.map((j) => `${j.id} ${j.request.method} ${j.request.path}`).join() === "open_map GET /health,plan_trip POST /health", JSON.stringify(env.sent[0]));
await page.getByTestId("local-run-close").click();
check("the marks of a test go when another path is tested", await until(() => page.getByTestId("live-mark").count(), 0));

// ---- a test that is not taken
env.feed.refuses = "Another test runs. Wait until it is over.";
await send.click();
check("why a test could not be sent is said", await barIs("error") && (await says.innerText()).includes("Another test runs"));
await shot(page, "8-refused");
env.feed.refuses = "";
env.say({ test: { ...bad, id: "t2b", journeyId: await page.getByTestId("live-path").inputValue() } });
check("until something newer is known, as the end of that other test", await barIs("stopped") && (await says.innerText()) === culprit.says);

// ---- traffic that nobody tested
const flows = [["aws_sqs_queue.alerts", ALERTS, 120], [ALERTS, "aws_dynamodb_table.alerts", 4]];
env.say({ reset: true, arrows: flows.map(([from, to, calls]) => ({ from, to, calls, last: "PutItem" })) });
check("without a test it counts what is there", await barIs("live") && (await says.innerText()) === "Live: 124 calls");
check("the count is not read out again and again", await says.getAttribute("aria-live") === "off");
await page.evaluate(() => {
  window.most = 0; window.seen = new Set();
  new MutationObserver(() => { const dots = document.querySelectorAll('[data-testid="live-dot"]'); window.most = Math.max(window.most, dots.length); dots.forEach((d) => window.seen.add(d)); }).observe(document.querySelector(".react-flow__edges"), { childList: true, subtree: true });
});
const from = Date.now();
for (let i = 0; i < 24; i++) { env.say({ moves: [{ from: flows[0][0], to: flows[0][1], calls: i % 2 ? 1 : 60 }] }); await page.waitForTimeout(120); if (i === 12) await shot(page, "9-live"); }
const dots = await page.evaluate(() => ({ most: window.most, seen: window.seen.size })), seconds = (Date.now() - from) / 1000;
check("dots run along the arrow, never more than three at a time and one in 600 ms", dots.seen >= 3 && dots.most <= 3 && dots.seen <= seconds / .6 + 2, `${JSON.stringify(dots)} in ${seconds} s`);
env.say({ parts: [{ nodeId: WRITER, problem: culprit }] });
check("a problem is said, with the way to it", await barIs("problem") && (await bar.locator(".button-row button").allInnerTexts()).slice(0, 2).join() === "Show,Its log");
env.say({ parts: [{ nodeId: ALERTS, problem: { ...culprit, nodeId: ALERTS, kind: "refused", says: "Alert handler (Lambda) made the call PutItem, and Alert history (DynamoDB) refused it: ValidationException: One or more parameter values were invalid: Missing the key alert_id in the item", detail: "ValidationException: One or more parameter values were invalid", at: "2026-01-01T00:01:00Z", log: undefined } }],
  arrows: [{ from: ALERTS, to: "aws_dynamodb_table.alerts", calls: 5, failed: 1, failing: true, last: "PutItem: ValidationException" }] });
check("two are counted, and the one that is shown stays", await until(() => says.innerText(), "2 services have a problem") && (await elsewhere.innerText()) === culprit.says);
await page.getByRole("button", { name: "Next problem" }).click();
check("Next goes to the other one", (await elsewhere.innerText()).startsWith("Alert handler"));
await page.waitForTimeout(300);
await shot(page, "10-two-problems");
env.say({ parts: [{ nodeId: ALERTS, problem: { ...culprit, nodeId: ALERTS, says: "Alert handler (Lambda) failed: TimeoutError", log: ["TimeoutError"], at: env.at(100) } }] });
await page.getByTestId("live-log").click();
const title = popover.getByRole("heading"), read = new Set();
for (let i = 0; i < 6; i++) {
  env.say({ parts: [i % 2 ? { nodeId: ALERTS, problem: { ...culprit, nodeId: ALERTS, says: "Alert handler (Lambda) failed: TimeoutError", log: ["TimeoutError"], at: env.at(110 + i) } } : { nodeId: WRITER, problem: { ...culprit, at: env.at(110 + i) } }] });
  await page.waitForTimeout(150);
  read.add([await title.innerText(), await page.getByTestId("live-show").getAttribute("aria-label"), await elsewhere.innerText()].join(" | "));
}
check("while both go on failing, the open log, the sentence and Show stay with one service", [...read].join(" ; ") === "Log of Alert handler (Lambda) | Show Alert handler (Lambda) | Alert handler (Lambda) failed: TimeoutError", [...read].join(" ; "));
env.say({ parts: [{ nodeId: ALERTS, requests: 3 }] });
check("a log whose problem is gone closes, and does not become the log of the other", await until(() => popover.count(), 0) && (await says.innerText()) === culprit.says);
env.say({ parts: [{ nodeId: WRITER, requests: 2 }, { nodeId: ALERTS, requests: 3 }] });
check("a problem that is gone is said no more", await barIs("live"));

// ---- the runner is gone, and comes back
env.say({ seq: 0, reset: true, ready: false });
check("an environment that does not answer is said, and nothing can be sent", await barIs("away") && (await says.innerText()).startsWith("The local environment does not answer.") && await send.isDisabled());
await shot(page, "10-no-answer");
env.say({ reset: true });
check("until it answers again", await barIs("idle") && await until(() => send.isEnabled(), true));

// ---- it is folded, and stays so
await page.getByTestId("live-bar-fold").press("Enter");
check("the bar folds to a small pill, which has the focus", (await boxOf(bar)).width < 140 && await focused() === "live-bar-unfold");
await shot(page, "11-folded");
await page.reload();
await page.locator(`.react-flow__node[data-id="${WRITER}"]`).waitFor();
env.say({ reset: true });
check("and is still folded after a reload", await page.getByTestId("live-bar-unfold").waitFor({ timeout: 5000 }).then(() => true, () => false));
await page.getByTestId("live-bar-unfold").press("Enter");
check("the button that folds it again has the focus then", await focused() === "live-bar-fold");

// ---- without movement
await page.emulateMedia({ reducedMotion: "reduce" });
await until(() => send.isEnabled(), true);
env.feed.answer = Promise.resolve(answerOf(good));
await send.click();
env.say({ test: { ...good, id: "t3" } });
check("with reduced motion nothing travels: the arrows light up", await until(() => page.getByTestId("live-lit").count(), 3, 2000) && await page.getByTestId("live-dot").count() === 0);
check("and the result is there at once", await barIs("passed"));
env.say({ test: run("t3b", "running", "Waiting.", ["running", "waiting", "waiting"]) });
await page.getByTestId("live-dot-waits").waitFor();
const shown = await page.evaluate(async () => {
  const seen = new Set();
  for (let i = 0; i < 30; i++) {
    await new Promise(requestAnimationFrame);
    seen.add([getComputedStyle(document.querySelector(".live-bar-light"), "::before").opacity, getComputedStyle(document.querySelector('.live-steps [data-state="running"]')).opacity, getComputedStyle(document.querySelector(".live-dot-waits")).opacity].join());
  }
  return [...seen];
});
check("what waits stands still, and does not flicker", shown.join() === "1,1,1", shown.join(" | "));

// ---- in small windows it lies on no button and in no panel
const over = () => page.evaluate(() => {
  const bar = document.querySelector(".live-bar").getBoundingClientRect(), stage = document.querySelector(".canvas-stage").getBoundingClientRect();
  const hit = [...document.querySelectorAll(".react-flow__controls button, .canvas-view-hint, .undo-offer[data-shown=true], .toolbar-context-row, .workspace-panel, .react-flow__attribution a")].filter((e) => { const r = e.getBoundingClientRect(); return r.width && r.left < bar.right - 1 && r.right > bar.left + 1 && r.top < bar.bottom - 1 && r.bottom > bar.top + 1; }).map((e) => e.className);
  const cut = [...document.querySelectorAll(".live-bar button, .live-bar select")].filter((e) => { const r = e.getBoundingClientRect(); return r.left < bar.left || r.right > bar.right || r.bottom > bar.bottom; }).length;
  return JSON.stringify({ hit, cut, inside: bar.left >= stage.left && bar.right <= stage.right && bar.bottom <= stage.bottom, rows: Math.round(document.querySelector('[data-testid="live-says"]').offsetHeight / 17.4) });
});
const long = { ...bad, id: "t4", says: "Position writer (Lambda) made the call PutItem, and Positions and trips (DynamoDB) refused it: ValidationException: One or more parameter values were invalid: Missing the key vehicle_id in the item. The table has the key vehicle_id, and the item that was sent has vehicle, lat, lon and speed_kmh." };
const wide = { ...good, id: "t5" }, refused = (nodeId, s) => ({ nodeId, problem: { ...culprit, nodeId, says: long.says.replace("Position writer", nodeId === ALERTS ? "Alert handler" : "Fleet services"), at: env.at(s) } });
for (const [width, height] of [[1440, 900], [1280, 800], [900, 760], [600, 800]]) {
  await page.setViewportSize({ width, height });
  // In the smallest window the library lies over the drawing while it is open, and a page that opens there has it closed.
  if (width <= 640) await page.getByRole("button", { name: "Library", exact: true }).click();
  env.say({ test: long, parts: [{ nodeId: ALERTS }, { nodeId: "aws_eks_cluster.services" }] });
  await barIs("stopped");
  await page.waitForTimeout(700);
  const found = JSON.parse(await over()), high = (await boxOf(bar)).height;
  check(`at ${width} px the bar lies on nothing and is whole`, found.hit.length === 0 && found.cut === 0 && found.inside, JSON.stringify(found));
  check(`at ${width} px the cause takes three lines at most, and all of it can be read`, found.rows <= 3 && await says.getAttribute("title") === long.says, String(found.rows));
  await shot(page, `12-window-${width}`);
  env.say({ test: wide, parts: [refused(ALERTS, 200), refused("aws_eks_cluster.services", 201)] });
  await barIs("passed");
  await until(() => page.locator(".live-beside").count(), 1);
  const two = JSON.parse(await over()), now = (await boxOf(bar)).height;
  check(`at ${width} px so is a result with two failing services beside it, and it is as high`, two.hit.length === 0 && two.cut === 0 && two.inside && now <= high + 4, `${JSON.stringify(two)} ${now} and ${high}`);
  await shot(page, `12-window-${width}-beside`);
}
env.say({ test: { ...long, id: "t6" }, parts: [{ nodeId: ALERTS }, { nodeId: "aws_eks_cluster.services" }] });
await barIs("stopped");
await page.setViewportSize({ width: 1280, height: 800 });
await page.getByRole("button", { name: "Library", exact: true }).click();
// In a low window, as with a page that was made bigger, all of the message can be reached.
for (const [width, height] of [[960, 600], [720, 450]]) {
  await page.setViewportSize({ width, height });
  await page.waitForTimeout(400);
  await page.getByTestId("live-edit").click();
  const cut = await popover.evaluate((box) => {
    const stage = box.closest(".canvas-stage").getBoundingClientRect(), b = box.getBoundingClientRect(), c = box.querySelector("header button").getBoundingClientRect();
    return JSON.stringify({ above: Math.max(0, Math.round(stage.top - b.top)), below: Math.max(0, Math.round(b.bottom - stage.bottom)), high: b.height >= 180, close: !!document.elementFromPoint(c.left + c.width / 2, c.top + c.height / 2)?.closest(".live-popover") });
  });
  check(`at ${width} by ${height} the message is not cut off`, cut === '{"above":0,"below":0,"high":true,"close":true}', cut);
  await shot(page, `13-low-window-${width}`);
  await deleteQueue();
  const lies = await page.evaluate(() => {
    const [line, box, stage] = [".undo-offer", ".live-popover", ".canvas-stage"].map((s) => document.querySelector(s).getBoundingClientRect());
    return JSON.stringify({ box: Math.round(box.height), apart: box.bottom <= line.top, inside: box.top >= stage.top && line.bottom <= stage.bottom });
  });
  check("nor does it hide the line with Undo", /"box":1[5-9]\d|"box":[2-9]\d\d/.test(lies) && lies.endsWith('"apart":true,"inside":true}'), lies);
  await shot(page, `13-low-window-${width}-undo`);
  await undo.getByRole("button", { name: "Undo" }).click();
  check("and Undo works", await until(() => queue.count(), 1));
}
await page.setViewportSize({ width: 1280, height: 800 });
await tool(page, "open-local-run");
await page.waitForTimeout(700);
const beside = JSON.parse(await over());
check("beside the open panel too", beside.hit.length === 0 && beside.cut === 0 && beside.inside, JSON.stringify(beside));
await shot(page, "12-window-1280-panel");
await page.getByTestId("local-run-close").click();

// ---- the design is replaced by the same one, and nothing is built
env.say({ reset: true });
await loadTemplate(page, "fleet-tracking");
check("the paths are asked for again, so that a test can be sent", await until(() => send.isEnabled(), true) && await page.getByTestId("live-path").count() === 1);

await close();
done("56-live-traffic");
