import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { open, check, done, loadTemplate, select, mode } from "./lib.mjs";

// PC-175 against the REAL stack: k6 in a container on the apps' private network driving a real app
// container that talks to a real Floci. The oversized-pool sample opens a connection per request in
// flight; the sized control caps itself at 8. The user states the database allows 10 connections (the
// lab cannot know; the seeded app, limited by how fast a small Python server can hit a fast local AWS,
// opens about 15 under 40 users, the control at most 8). The language model is a stand-in that suspects "oversized pool"; the load test,
// not the model, decides. Needs Docker; the first run pulls grafana/k6 as well.
const OVERSIZED = fileURLToPath(new URL("../../samples/orders-api-pool-oversized", import.meta.url));
const SIZED = fileURLToPath(new URL("../../samples/orders-api-pool-sized", import.meta.url));
const API_NODE = "aws_lambda_function.api";
const control = process.env.STUB_CONTROL;
if (!control) throw new Error("STUB_CONTROL is not set — run this spec through e2e/run.mjs");
writeFileSync(control, "ok");

const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-load-tests"; } });
await loadTemplate(page, "local-orders-api");
const closePanel = async () => { if (await page.getByTestId("local-run-close").count()) await page.getByTestId("local-run-close").click(); };
const linkTo = async (dir) => {
  await closePanel();
  await select(page, API_NODE);
  const panel = page.getByTestId("app-link-panel");
  await panel.getByRole("button", { name: /Link local folder|Edit link/ }).click();
  await page.getByLabel("Folder path").fill(dir);
  await panel.getByRole("button", { name: "Link app" }).click();
  await page.waitForTimeout(600);
};
const waitReady = async () => {
  try {
    await page.waitForFunction(() => ["ready", "failed", "cancelled"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") ?? ""), null, { timeout: 420000 });
  } catch (e) {
    console.log("WAITING FOR READY TIMED OUT; panel says:\n" + (await page.getByTestId("local-run-panel").innerText().catch(() => "(no panel)")));
    throw e;
  }
  if ((await page.getByTestId("local-run-status").getAttribute("data-status")) !== "ready") console.log("NOT READY:\n" + (await page.getByTestId("local-run-panel").innerText()));
};
const analyseAndOpenTest = async () => {
  await closePanel();
  await mode(page, "analyze");
  await page.getByTestId("code-analysis-run").click();
  await page.getByTestId("code-hypothesis").first().waitFor({ timeout: 60000 });
  await page.getByTestId("code-hypothesis-test").first().locator("summary").click();
};
const runLoad = async (scope, timeout = 300000) => {
  await scope.getByTestId("load-run").click();
  await scope.getByTestId("load-result").waitFor();
  await page.waitForFunction((el) => el && el.getAttribute("data-status") !== "running", await scope.getByTestId("load-result").elementHandle(), { timeout });
  return scope;
};

await linkTo(OVERSIZED);
await mode(page, "analyze");
await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
await mode(page, "design");
await page.getByTestId("open-local-run").click();
await page.getByTestId("local-run-build").click();
await waitReady();
check("the oversized-pool sample is built and running", (await page.getByTestId("local-step-connect_apps").getAttribute("data-status")) === "done");

// ---- the seeded defect: the pool outgrows the stated limit -----------------------------------
await analyseAndOpenTest();
const card = page.getByTestId("code-hypothesis-test").first();
check("the model suspects the pool and says so as unconfirmed", (await page.getByTestId("code-hypothesis").first().getAttribute("data-pattern")) === "oversized_pool" && (await page.getByTestId("code-hypothesis").first().getAttribute("data-status")) === "not_yet_confirmed");
check("a load test, not a fault, is offered for it", (await card.getByTestId("load-tester").count()) === 1 && (await card.getByTestId("fault-tester").count()) === 0);
await card.getByTestId("load-conn-limit").fill("10");
await runLoad(card);
const seeded = card.getByTestId("load-result");
check("the run finished", (await seeded.getAttribute("data-status")) === "done");
check("the live chart is drawn for the pool's connections", (await card.getByTestId("load-chart-conns").locator("polyline").getAttribute("points")).length > 0);
check("every chart says the figures were measured on this machine", (await card.getByTestId("load-chart-rps").innerText()).includes("measured on your machine") && (await seeded.getByTestId("load-totals").innerText()).includes("measured on your machine"));
const seededVerdict = await card.getByTestId("load-verdict").getAttribute("data-outcome");
if (seededVerdict !== "confirmed") console.log("SEEDED VERDICT:", await card.getByTestId("load-verdict").innerText(), "\nTOTALS:", await seeded.getByTestId("load-totals").innerText());
check("the oversized pool outgrew the 10 connections the user said the database allows: confirmed", seededVerdict === "confirmed");
check("the verdict is recorded against the hypothesis, with its evidence", (await card.getByTestId("load-recorded").innerText()).includes("Recorded") && (await page.getByTestId("code-hypothesis-result").first().innerText()).includes("opened"));
check("the hypothesis now shows the test's word", (await page.getByTestId("code-hypothesis-status").first().innerText()) === "Confirmed by a local test");
const claim = (await card.getByTestId("load-selfcheck").getAttribute("data-claim")) === "true";
const costsAvail = (await card.getByTestId("load-costs").getAttribute("data-available")) === "true";
check("the generator self-check is shown and decides whether timings and costs may be quoted", (await card.getByTestId("load-selfcheck").innerText()).includes("Is the load generator distorting this?") && claim === costsAvail);
if (costsAvail) {
  check("costs are tagged measured locally and not accepted until the user says so", (await card.getByTestId("load-costs").innerText()).includes("measured locally") && (await card.getByTestId("load-costs-accepted").count()) === 0);
  await card.getByTestId("load-costs-accept").click();
  await card.getByTestId("load-costs-accepted").waitFor();
  check("accepting stores them as a suggested input", (await card.getByTestId("load-costs-accepted").innerText()).includes("measured locally"));
}

// ---- the control: a sized pool stays within it ---------------------------------------------
await mode(page, "design");
await linkTo(SIZED);
await page.getByTestId("open-local-run").click().catch(() => undefined);
await page.waitForTimeout(2500); // the edit is sent on after a pause
await waitReady();
await analyseAndOpenTest();
const card2 = page.getByTestId("code-hypothesis-test").first();
await card2.getByTestId("load-conn-limit").fill("10");
await runLoad(card2);
check("the sized control stays within the limit: not confirmed", (await card2.getByTestId("load-verdict").getAttribute("data-outcome")) === "not_confirmed");
check("the control opened far fewer connections than the seeded app", (await card2.getByTestId("load-totals").innerText()).match(/at most (\d+) connections/)?.[1] <= 8);

// ---- the other shapes, and cancelling, from the environment panel ---------------------------
await mode(page, "design");
await page.getByTestId("open-local-run").click().catch(() => undefined);
const loads = page.getByTestId("local-loads");
await loads.locator("summary").click();
const gen = loads.getByTestId("load-tester");
await gen.getByTestId("load-shape").selectOption("spike");
await gen.getByTestId("load-concurrency").fill("20");
await gen.getByTestId("load-seconds").fill("10");
await runLoad(gen);
const vus = await gen.getByTestId("load-chart-vus").locator("polyline").getAttribute("points");
const ys = [...new Set(vus.split(" ").map((p) => p.split(",")[1]))];
check("a spike shows a base, a jump and a return: more than one level of users", ys.length > 2, ys.join(","));
check("a spike run says what it measured, with no hypothesis to judge", (await gen.getByTestId("load-verdict").count()) === 1 && (await gen.getByTestId("load-verdict").getAttribute("data-outcome")) === "inconclusive");

await gen.getByTestId("load-shape").selectOption("soak");
await gen.getByTestId("load-seconds").fill("120");
await gen.getByTestId("load-run").click();
await gen.getByTestId("load-cancel").waitFor();
await page.waitForTimeout(3000);
await gen.getByTestId("load-cancel").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-loads"] [data-testid="load-result"]')?.getAttribute("data-status") === "cancelled", null, { timeout: 60000 });
check("a soak can be cancelled", (await gen.getByTestId("load-result").getAttribute("data-status")) === "cancelled");

await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 180000 });
await close();
done("26-load-tests");
