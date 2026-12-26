import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { open, check, done, mode, loadTemplate, select } from "./lib.mjs";

// PC-170: sending snippets of the user's code to an AI provider is opt-in, explained in plain
// words, recorded with the project, and every run's log shows exactly what went out. The
// session id is pinned so the runs seeded into the throwaway store (tests/e2e/seedcodeprivacy)
// belong to this browser session.
const control = process.env.STUB_CONTROL;
if (!control) throw new Error("STUB_CONTROL is not set — run this spec through e2e/run.mjs");
// Earlier specs (09) leave the stand-in worker keyless; this one sets the mode it needs.
writeFileSync(control, "ok");
const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-code-privacy-session"; } });
await mode(page, "analyze");
const panel = page.getByTestId("code-privacy-panel");
const state = () => page.getByTestId("code-privacy-state");

check("the panel is in Analyze mode", await panel.isVisible());
check("code analysis is off by default", (await state().getAttribute("data-state")) === "off");
check("it says no code is sent", (await state().innerText()).includes("No code is sent anywhere"));

const disclosure = page.getByTestId("code-privacy-disclosure");
check("it states where code would go and that it leaves the machine", (await disclosure.innerText()).includes("over the internet to https://stub.invalid/v1"));
check("it says what is never sent, including the limit of redaction", (await disclosure.innerText()).includes("cannot be recognised and would be sent as it is"));

await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
check("agreeing turns it on", (await state().innerText()).includes("on for this project"));
await page.reload();
await page.waitForTimeout(800);
await page.locator('[data-mode="analyze"]').click();
await page.waitForSelector('[data-testid="code-privacy-state"]');
check("the choice is recorded with the project (it survives a reload)", (await state().getAttribute("data-state")) === "on");

// The log: what went out, exactly, and a refused run shown as not sent.
const runs = page.getByTestId("sent-run");
check("the log lists both runs", (await runs.count()) === 2);
const refused = runs.filter({ hasText: "Not sent" });
check("a refused run says nothing was sent and why", (await refused.count()) === 1 && (await refused.first().innerText()).includes("code analysis was off"));
const sent = runs.filter({ hasText: "2 snippets sent" });
await sent.first().locator("summary").click();
await sent.first().getByTestId("sent-snippet").first().waitFor(); // a run's snippets are read when its row is opened
const snippets = sent.first().getByTestId("sent-snippet");
check("the sent run shows each snippet with its file, lines and purpose", (await snippets.count()) === 2 && (await snippets.first().innerText()).includes("service/db.go:9-11") && (await snippets.first().innerText()).includes("how the database connection is configured"));
check("the snippet text is shown exactly as sent, secrets already redacted", (await snippets.first().innerText()).includes('DB_PASSWORD = "[redacted]"') && !(await sent.first().innerText()).includes("plantedDbPassw0rd"));
check("it counts what was redacted without showing values", (await snippets.first().innerText()).includes("1 connection string, 1 password redacted"));
check("a snippet with no secrets says nothing was redacted", (await snippets.nth(1).innerText()).includes("nothing redacted"));

await page.getByTestId("code-privacy-withdraw").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="withdrawn"]');
check("turning it off takes effect at once", (await state().innerText()).includes("No code is sent anywhere"));
check("withdrawing does not erase the record of what was sent", (await runs.count()) === 2);

// A recorded withdrawal reads differently from never having been asked.
check("after withdrawing it says you turned it off", (await state().getAttribute("data-state")) === "withdrawn" && (await state().innerText()).includes("You turned code analysis off"));
check("the button offers to turn it back on", (await page.getByTestId("code-privacy-grant").innerText()) === "Turn back on");

// The description changes while the user is reading it: the server refuses (409) and records nothing.
const consentURL = "**/code-privacy/consent";
let blockGrant = true;
await page.route(consentURL, async (route) => {
  if (blockGrant && route.request().method() === "PUT") {
    // The real current disclosure with new wording, so agreeing again names a version the server accepts.
    const real = await (await page.request.get(route.request().url().replace(/\/consent$/, ""))).json();
    const disclosure = { ...real.disclosure, destination: "https://stub.invalid/v2", willSend: ["Short snippets, now including test files"] };
    return route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ error_code: "disclosure_changed", message: "The description changed.", disclosure }) });
  }
  return route.continue();
});
await page.getByTestId("code-privacy-grant").click();
await page.getByTestId("code-privacy-changed").getByText("changed while you were reading").waitFor();
check("a changed description is announced and nothing is turned on", (await state().getAttribute("data-state")) !== "on");
check("the new description replaces the old one", (await disclosure.innerText()).includes("now including test files") && (await disclosure.innerText()).includes("https://stub.invalid/v2"));
check("focus moves to the new description", await disclosure.evaluate((el) => el === document.activeElement));
check("the user must agree to the updated description", (await page.getByTestId("code-privacy-grant").innerText()) === "Agree to the updated description");
blockGrant = false;
await page.unroute(consentURL);
await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
check("agreeing again turns it on and clears the notice", (await page.getByTestId("code-privacy-changed").innerText()) === "");
await page.getByTestId("code-privacy-withdraw").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="off"], [data-testid="code-privacy-state"][data-state="withdrawn"]');

// Consent_required refetch: a run refused due to withdrawn consent fires a CODE_PRIVACY_CHANGED event,
// and the privacy panel re-reads consent and the log without a page reload. This requires running
// analysis, so we set up a minimal app link and then test the flow.
const APP = fileURLToPath(new URL("../../samples/orders-api", import.meta.url));
const API_NODE = "aws_lambda_function.api";
await mode(page, "design");
// Load a template with the API node
await loadTemplate(page, "local-orders-api");
// Select the API node
await select(page, API_NODE);
// Link the app
const link = page.getByTestId("app-link-panel");
await link.getByRole("button", { name: "Link local folder" }).click();
await page.getByLabel("Folder path").fill(APP);
await link.getByRole("button", { name: "Link app" }).click();
await page.waitForTimeout(600);
// Now we have an app linked; go to analyze mode and test the refetch flow.
await mode(page, "analyze");
const runCountBefore = (await runs.count());
const analysisRun = page.getByTestId("code-analysis-run");
await analysisRun.click();
await page.getByTestId("code-analysis-error").waitFor();
check("a run is refused when consent is withdrawn", (await page.getByTestId("code-analysis-error").innerText()).includes("off for this project"));
check("the refused run does not add to the sent log", (await runs.count()) === runCountBefore);
check("after refusal, the privacy panel still shows withdrawn state", (await state().getAttribute("data-state")) === "withdrawn");
// Grant again and run; the event dispatch should update the log without a reload.
await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
const logCountBeforeRun = (await runs.count());
await analysisRun.click();
// The real server's run succeeds, triggering a CODE_PRIVACY_CHANGED event that the privacy panel
// listens to, refetching consent and the log without a reload. Wait for the analysis to produce a result.
await page.getByTestId("code-hypothesis").first().waitFor({ timeout: 30000 });
// The log should have gained a new run entry from the refetch.
const logCountAfterRun = (await runs.count());
check("granting and running adds the new run to the log via event dispatch, without a reload", logCountAfterRun === logCountBeforeRun + 1);

// Consent that was given but went stale says what changed, most significant reason first.
await page.route("**/code-privacy", async (route) => {
  const res = await route.fetch();
  const body = await res.json();
  return route.fulfill({ response: res, json: { ...body, consent: { sessionId: "e2e-code-privacy-session", granted: true }, covered: false, consentStale: ["provider", "disclosure"] } });
});
await page.reload();
await page.waitForTimeout(800);
await page.locator('[data-mode="analyze"]').click();
await page.getByTestId("code-privacy-stale").waitFor();
check("stale consent says the provider changed", (await page.getByTestId("code-privacy-stale").innerText()).includes("provider changed"));
check("stale consent is off until agreed again", (await state().getAttribute("data-state")) === "needs_renewal");
// The page asks more than once; let every changed answer arrive before the page is reloaded.
await page.unrouteAll({ behavior: "wait" });

// A run whose snippets fail to load offers a retry.
await page.reload();
await page.waitForTimeout(800);
await page.locator('[data-mode="analyze"]').click();
await page.waitForSelector('[data-testid="sent-run"]');
let failLoad = true;
await page.route("**/code-privacy/runs/*", (route) => (failLoad ? route.fulfill({ status: 500, body: "boom" }) : route.continue()));
await runs.filter({ hasText: "2 snippets sent" }).first().locator("summary").click();
await page.getByTestId("sent-run-error").waitFor();
failLoad = false;
await page.getByTestId("sent-run-error").getByRole("button", { name: "Try again" }).click();
await runs.filter({ hasText: "2 snippets sent" }).first().getByTestId("sent-snippet").first().waitFor();
check("a failed run load can be retried without closing the row", (await runs.filter({ hasText: "2 snippets sent" }).first().getByTestId("sent-snippet").count()) === 2);
await page.unroute("**/code-privacy/runs/*");

// The provider goes away: the feature is unavailable and cannot be turned on.
writeFileSync(control, "nokey");
await page.reload();
await page.waitForTimeout(800);
await page.locator('[data-mode="analyze"]').click();
await page.waitForSelector('[data-testid="code-privacy-state"]');
check("with no provider the panel says analysis is unavailable", (await state().getAttribute("data-state")) === "unavailable");
check("it gives the reason", (await page.getByTestId("code-privacy-unavailable").innerText()).includes("NVIDIA_API_KEY"));
check("agreeing is not possible", await page.getByTestId("code-privacy-grant").isDisabled());
writeFileSync(control, "ok");
await page.screenshot({ path: "/tmp/preflight-code-privacy.png" });
await close();
done("20-code-privacy");
