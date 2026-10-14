import { open, check, done, loadTemplate } from "./lib.mjs";

// PC-173: the local environment's progress timeline, against the REAL stack: assessd (P1), the
// runner (P3), real OpenTofu and a real Floci in Docker. Needs Docker; the first run pulls Floci.
// Nothing about the run is faked: the steps, the durations and the box states are what the
// server projected from the runner's events.
const { page, close } = await open();
await loadTemplate(page, "event-driven");

await page.getByTestId("open-local-run").click();
const panel = page.getByTestId("local-run-panel");
check("the Local environment button opens the panel", await panel.isVisible());
check("nothing is running before Build is pressed", (await page.getByTestId("local-run-cancel").isDisabled()) && (await page.getByTestId("local-run-stop").isDisabled()));

await page.getByTestId("local-run-build").click();
const status = page.getByTestId("local-run-status");
await status.waitFor();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") !== "idle", null, { timeout: 30000 });
check("pressing Build starts a run", ["running", "ready"].includes(await status.getAttribute("data-status")));
check("Cancel is available while it builds", (await status.getAttribute("data-status")) === "ready" || (await page.getByTestId("local-run-cancel").isEnabled()));

// Closing the panel must not stop the run.
await page.getByTestId("local-run-close").click();
check("the panel can be closed mid-run", (await page.getByTestId("local-run-panel").count()) === 0);
await page.getByTestId("local-toast").waitFor({ timeout: Number(process.env.RUN_WAIT_MS ?? 300000) });
const toast = await page.getByTestId("local-toast").innerText();
check("a toast announces the result without the panel being open", toast.includes("ready") || toast.includes("failed"));

await page.getByTestId("open-local-run").click();
await page.getByTestId("local-run-status").waitFor();
const end = await page.getByTestId("local-run-status").getAttribute("data-status");
check("the run finished ready (the run kept going with the panel closed)", end === "ready");

const stepStatus = async (id) => page.getByTestId(`local-step-${id}`).getAttribute("data-status");
check("checking the design is done", (await stepStatus("check_design")) === "done");
check("creating the resources is done", (await stepStatus("create_resources")) === "done");
check("building apps is skipped, not done: none is linked", (await stepStatus("build_apps")) === "skipped");
const ready = await stepStatus("ready");
check("the final step is done", ready === "done");
check("a finished step shows how long it really took", (await page.getByTestId("local-step-time-create_resources").innerText()).length > 0);

// Every box that was built shows its state on the canvas.
const chips = await page.getByTestId("local-state-chip").evaluateAll((els) => els.map((e) => e.getAttribute("data-state")));
check("boxes show their local state on the canvas", chips.length > 0 && chips.every((s) => s === "ready"), JSON.stringify(chips));

await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 120000 });
check("after Stop the timeline says the environment was stopped, not ready", (await page.getByTestId("local-run-status").getAttribute("data-status")) === "stopped");
check("Stop ends the environment", await page.getByTestId("local-run-stop").isDisabled());
check("no box claims to be running locally any more", (await page.getByTestId("local-state-chip").count()) === 0);

// A design the generator cannot build fails in a named step, with the reason in words.
await page.getByTestId("local-run-close").click();
await loadTemplate(page, "three-tier-vpc");
await page.getByTestId("open-local-run").click();
await page.getByTestId("local-run-build").click();
await page.waitForFunction(() => {
  const s = document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status");
  return s === "failed" || document.querySelector('[data-testid="local-run-error"]');
}, null, { timeout: 180000 });
const failedRun = (await page.getByTestId("local-run-status").getAttribute("data-status").catch(() => null)) === "failed";
if (failedRun) {
  check("a failing build opens the failed step by itself", await page.getByTestId("local-failure").first().isVisible());
  check("the failure explains itself in words", (await page.getByTestId("local-failure-explanation").first().innerText()).length > 10);
  check("the raw error is still available", (await page.getByTestId("local-failure-raw").count()) > 0);
} else {
  const msg = await page.getByTestId("local-run-error").innerText();
  check("a design that cannot be built is refused with a reason", msg.length > 10, msg);
}

await close();
done("23-local-run");
