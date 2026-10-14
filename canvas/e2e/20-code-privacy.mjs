import { writeFileSync } from "node:fs";
import { open, check, done, mode } from "./lib.mjs";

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
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="off"]');
check("turning it off takes effect at once", (await state().innerText()).includes("No code is sent anywhere"));
check("withdrawing does not erase the record of what was sent", (await runs.count()) === 2);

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
