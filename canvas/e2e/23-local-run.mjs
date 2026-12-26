import { open, openAsProject, check, done, loadTemplate, tool } from "./lib.mjs";

// PC-173: the local environment's progress timeline, against the REAL stack: assessd (P1), the
// runner (P3), real OpenTofu and a real Floci in Docker. Needs Docker; the first run pulls Floci.
// Nothing about the run is faked: the steps, the durations and the box states are what the
// server projected from the runner's events.
const { page, close } = await open();
await loadTemplate(page, "event-driven");

await tool(page, "open-local-run");
const panel = page.getByTestId("local-run-panel");
check("the Local environment button opens the panel", await panel.isVisible());
check("nothing is running before Build is pressed, so there is nothing to cancel or to stop", (await page.getByTestId("local-run-cancel").count()) + (await page.getByTestId("local-run-stop").count()) === 0);

const pressed = Date.now();
await page.getByTestId("local-run-build").click();
const status = page.getByTestId("local-run-status");
await status.waitFor();
await page.waitForFunction(() => ["running", "ready", "failed"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status")), null, { timeout: 30000 });
check("pressing Build starts a run", ["running", "ready"].includes(await status.getAttribute("data-status")));
check("Cancel is available while it builds", (await status.getAttribute("data-status")) === "ready" || (await page.getByTestId("local-run-cancel").isEnabled()));

// Closing the panel must not stop the run.
await page.getByTestId("local-run-close").click();
check("the panel can be closed mid-run", (await page.getByTestId("local-run-panel").count()) === 0);
await page.getByTestId("local-toast").waitFor({ timeout: Number(process.env.RUN_WAIT_MS ?? 300000) });
const toast = await page.getByTestId("local-toast").innerText();
check("a toast announces the result without the panel being open", toast.includes("Your local environment is running.") || toast.includes("stopped before it was done"), toast);

await tool(page, "open-local-run");
await page.getByTestId("local-run-status").waitFor();
const end = await page.getByTestId("local-run-status").getAttribute("data-status");
check("the run finished ready (the run kept going with the panel closed)", end === "ready");

const stepStatus = async (id) => page.getByTestId(`local-step-${id}`).getAttribute("data-status");
check("checking the design is done", (await stepStatus("check_design")) === "done");
check("creating the resources is done", (await stepStatus("create_resources")) === "done");
check("building apps is skipped, not done: none is linked", (await stepStatus("build_apps")) === "skipped");
const ready = await stepStatus("ready");
check("the final step is done", ready === "done");
// Where the time of a real build goes, for the log: a build here is the only one that is measured on GitHub.
const times = await panel.locator('[data-testid^="local-step-time-"]').evaluateAll((els) => els.map((e) => `${e.getAttribute("data-testid").slice("local-step-time-".length)} ${e.textContent.trim()}`));
console.log(`TIMES ${times.join(", ")}; until the result was on screen ${Math.round((Date.now() - pressed) / 1000)} s`);
check("a finished step shows how long it really took", (await page.getByTestId("local-step-time-create_resources").innerText()).length > 0);

// Every box that was built shows its state on the canvas. The load balancer has parts that the local AWS may not be able to
// create yet. Its box then says so, and the panel says what is not there: nothing is quietly missing.
const chips = await page.getByTestId("local-state-chip").evaluateAll((els) => els.map((e) => e.getAttribute("data-state")));
const notThere = chips.filter((s) => s === "partly" || s === "left_out").length;
check("boxes show their local state on the canvas", chips.length > 0 && chips.every((s) => ["ready", "partly", "left_out"].includes(s)) && chips.filter((s) => s === "ready").length >= chips.length - 1, JSON.stringify(chips));
const named = (await page.getByTestId("local-left-out").allInnerTexts()).join("\n");
check("a box that is not all there is named in the panel, and only then", /in the local environment/.test(named) === notThere > 0, `${JSON.stringify(chips)} ${named}`);

await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 120000 });
check("after Stop the timeline says the environment was stopped, not ready", (await page.getByTestId("local-run-status").getAttribute("data-status")) === "stopped");
check("Stop ends the environment, so there is nothing to stop any more", (await page.getByTestId("local-run-stop").count()) === 0);
check("no box claims to be running locally any more", (await page.getByTestId("local-state-chip").count()) === 0);

// A design in which nothing can be built locally is refused before anything starts, with the reason in words. The one
// service here is a device that AWS sends by post.
await page.getByTestId("local-run-close").click();
await openAsProject(page, { nodes: [{ id: "box", type: "external_dependency", label: "Import device", capability: {}, service_id: "aws_service:snowball-edge" }], edges: [] });
await tool(page, "open-local-run");
await page.getByTestId("local-run-build").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "failed", null, { timeout: 60000 });
check("it opens the failed step by itself", (await stepStatus("check_design")) === "failed" && await page.getByTestId("local-failure").first().isVisible());
check("the reason is a sentence, and there is one", (await page.getByTestId("local-failure-explanation").allInnerTexts()).join() === "Preflight cannot build any of these services locally yet. Add one that it can, for example an SQS queue or a DynamoDB table.", await page.getByTestId("local-run-panel").innerText());
check("no tool said anything, so there are no details", (await page.getByTestId("local-failure-raw").count()) === 0);
check("nothing was started, so there is nothing to stop", (await page.getByTestId("local-run-stop").count()) === 0);

await close();
done("23-local-run");
