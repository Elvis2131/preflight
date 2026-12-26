import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { open, check, done, loadTemplate, select, mode, baseline, tool } from "./lib.mjs";

// PC-174 against the REAL stack: a Toxiproxy container between the app and the local AWS, a real
// latency fault, and a real app. The control (samples/orders-api) gives up after 5 seconds; the
// seeded copy (samples/orders-api-no-timeout) waits for as long as the delay. The language model is
// a stand-in that suspects "no timeout"; the fault test, not the model, decides. Needs Docker; the
// first run pulls Floci, python:3.12-alpine, curlimages/curl and Toxiproxy.
const CONTROL = fileURLToPath(new URL("../../samples/orders-api", import.meta.url));
const SEEDED = fileURLToPath(new URL("../../samples/orders-api-no-timeout", import.meta.url));
const API_NODE = "aws_lambda_function.api";
const control = process.env.STUB_CONTROL;
if (!control) throw new Error("STUB_CONTROL is not set — run this spec through e2e/run.mjs");
writeFileSync(control, "ok");

const { page, close } = await open({ id: "e2e-fault-injection" });
await loadTemplate(page, "local-orders-api");

const linkTo = async (dir) => {
  if (await page.getByTestId("local-run-close").count()) await page.getByTestId("local-run-close").click();
  await select(page, API_NODE);
  const panel = page.getByTestId("app-link-panel");
  await panel.getByRole("button", { name: /Link local folder|Edit link/ }).click();
  await page.getByLabel("Folder path").fill(dir);
  await panel.getByRole("button", { name: "Link app" }).click();
  await page.waitForTimeout(600);
};
const waitReady = async (timeout = 600000) => {
  await page.waitForFunction(() => ["ready", "failed", "cancelled"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") ?? ""), null, { timeout });
  if ((await page.getByTestId("local-run-status").getAttribute("data-status")) !== "ready") console.log("NOT READY:\n" + (await page.getByTestId("local-run-panel").innerText()));
};
const analyseAndOpenTest = async () => {
  // The floating environment panel would sit over the Analyze content; closing it stops nothing.
  if (await page.getByTestId("local-run-close").count()) await page.getByTestId("local-run-close").click();
  await mode(page, "analyze");
  await page.getByTestId("code-analysis-run").click();
  await page.getByTestId("code-hypothesis").first().waitFor({ timeout: 60000 });
  await page.getByTestId("code-hypothesis-test").first().locator("summary").click();
};
const runFault = async () => {
  const tester = page.getByTestId("code-hypothesis-test").first().getByTestId("fault-tester");
  await tester.getByTestId("fault-run").click();
  await tester.getByTestId("fault-result").waitFor({ timeout: 300000 });
  return tester;
};

// ---- the control: a timeout is configured, so the hypothesis must NOT be confirmed -----------
await linkTo(CONTROL);
await mode(page, "analyze");
await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
await mode(page, "design");
await tool(page, "open-local-run");
await page.getByTestId("local-run-build").click();
await waitReady();
check("the control app is built and running behind the fault proxy", (await page.getByTestId("local-step-connect_apps").getAttribute("data-status")) === "done");

const faults = page.getByTestId("local-faults");
await faults.locator("summary").click();
check("the AZ and region faults say they cannot be reproduced locally", (await faults.getByTestId("fault-unsupported").innerText()).includes("Use the sandbox"));
check("a fault is offered for each running app", (await faults.getByTestId("fault-app").count()) === 1);

await analyseAndOpenTest();
check("the model's suspicion is shown as unconfirmed before any test", (await page.getByTestId("code-hypothesis").first().getAttribute("data-status")) === "not_yet_confirmed");
check("only faults that can test a missing timeout are offered", (await page.getByTestId("code-hypothesis-test").first().getByTestId("fault-kind").locator("option").allInnerTexts()).join("|").includes("Add latency"));
let tester = await runFault();
check("the control handles the delay, so the hypothesis is not confirmed", (await tester.getByTestId("fault-result").getAttribute("data-outcome")) === "not_confirmed");
check("the evidence says what was injected and what was seen, measured on this machine", (await tester.getByTestId("fault-evidence").innerText()).includes("delayed by 8000 ms") && (await tester.getByTestId("fault-observed").innerText()).includes("measured on your machine"));
check("the outcome is recorded against the hypothesis", (await tester.getByTestId("fault-recorded").innerText()).includes("Recorded"));
check("the hypothesis now shows the test, not the model's word", (await page.getByTestId("code-hypothesis").first().getAttribute("data-status")) === "not_confirmed");

// ---- the seeded defect: no timeout, so the hypothesis must be confirmed ---------------------
await mode(page, "design");
await linkTo(SEEDED);
await tool(page, "open-local-run").catch(() => undefined);
await page.waitForFunction(() => ["running"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") ?? "") || true);
await page.waitForTimeout(2500); // the edit is sent on after a pause
await waitReady();
await analyseAndOpenTest();
tester = await runFault();
check("the seeded app waits out the whole delay, so the hypothesis is confirmed", (await tester.getByTestId("fault-result").getAttribute("data-outcome")) === "confirmed");
check("the confirmation is recorded with its evidence", (await page.getByTestId("code-hypothesis").first().getAttribute("data-status")) === "confirmed" && (await page.getByTestId("code-hypothesis-result").first().innerText()).includes("delayed by 8000 ms"));
check("the status label no longer says 'AI suspected'", (await page.getByTestId("code-hypothesis-status").first().innerText()) === "Confirmed by a local test");

// ---- a fault is removed afterwards: the app works again ------------------------------------
check("after the test the same request works again", (await tester.getByTestId("fault-observed").innerText()).includes("After: answered 201"));

// ---- PC-176: the report carries the local run, labelled, with the evidence record ------------
if (await page.getByTestId("local-run-close").count()) await page.getByTestId("local-run-close").click();
await mode(page, "simulate");
await baseline(page); // assesses the design, so there is a version to report on
await mode(page, "report");
await page.getByTestId("report-local-run").waitFor({ timeout: 30000 });
const section = page.getByTestId("report-local-run");
check("the report has a Local run section headed by the measured-on-your-machine disclaimer", (await section.getByTestId("report-local-run-disclaimer").innerText()).includes("not an AWS performance figure"));
const hypInReport = section.getByTestId("report-local-hypothesis").first();
check("the confirmed hypothesis is in the report with its evidence", (await hypInReport.getAttribute("data-status")) === "confirmed" && (await hypInReport.innerText()).includes("delayed by 8000 ms"));
check("the fault test is listed with what was seen", (await section.getByTestId("report-local-fault").first().innerText()).includes("delayed by 8000 ms"));
check("what could not be tested locally is listed, with the sandbox pointer", (await section.getByTestId("report-local-not-tested").innerText()).includes("Use the sandbox"));
const href = await page.locator('a:has-text("Export PDF")').getAttribute("href");
const reportURL = href.replace(/\?format=pdf$/, "");
const json = await (await fetch(reportURL)).json();
check("the JSON report carries the disclaimer and the functional tier", json.local_run?.disclaimer.includes("not an AWS performance figure") && json.local_run.tier === "functional");
check("the confirmed hypothesis names its evidence record in the JSON", json.local_run.hypotheses.some((h) => h.status === "confirmed" && /^ft\d+$/.test(h.evidence_record_id)));
check("every item in the JSON traces to a stored record", (() => {
  const ids = new Set(json.local_run.records.map((r) => r.id));
  const cited = [...json.local_run.faults.map((f) => f.record_id), ...json.local_run.hypotheses.map((h) => h.evidence_record_id).filter(Boolean), ...json.local_run.hypotheses.map((h) => h.sent_run_id)];
  return cited.length > 0 && cited.every((id) => ids.has(id));
})());
const html = await (await fetch(href.replace("format=pdf", "format=html"))).text();
check("the HTML export carries the same disclaimer", html.includes("not an AWS performance figure") && html.includes("Local run"));
const pdf = Buffer.from(await (await fetch(href)).arrayBuffer());
const label = "includes local-run results: measured on your machine, not AWS performance figures";
const utf16 = Buffer.from(label, "utf16le").swap16();
check("the PDF carries the local-measurement label in its title", pdf.includes(label) || pdf.includes(utf16) || pdf.toString("latin1").includes([...label].map((c) => c.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0")).join("")));

await mode(page, "design");
await tool(page, "open-local-run").catch(() => undefined);
await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 180000 });
await close();
done("25-fault-injection");
