import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { open, check, done, loadTemplate, select, mode } from "./lib.mjs";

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

const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-fault-injection"; } });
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
await page.getByTestId("open-local-run").click();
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
await page.getByTestId("open-local-run").click().catch(() => undefined);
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

await mode(page, "design");
await page.getByTestId("open-local-run").click().catch(() => undefined);
await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 180000 });
await close();
done("25-fault-injection");
