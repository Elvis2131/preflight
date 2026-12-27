import { createServer } from "node:http";
import { readFileSync } from "node:fs";
import { open, check, done, loadTemplate, select, tool } from "./lib.mjs";

// PC-181: where Floci runs. Real assessd, the real runner (P3) doing the connection test, and a
// small fake Floci server started here. Nothing about the safety rules is mocked: the address
// rules, the reachability probe and the identity check are the product's own.
const ref = readFileSync(new URL("../../validate/floci.ref", import.meta.url), "utf8").trim();
const PINNED = ref.split(":")[1].split("@")[0];

const fakeFloci = (version) => new Promise((resolve) => {
  const srv = createServer((req, res) => {
    if (req.url === "/_floci/health") { res.end(JSON.stringify({ version })); return; }
    res.setHeader("Content-Type", "text/xml");
    res.end("<GetCallerIdentityResponse><GetCallerIdentityResult><Account>000000000000</Account></GetCallerIdentityResult></GetCallerIdentityResponse>");
  });
  srv.listen(0, "127.0.0.1", () => resolve({ srv, url: `http://127.0.0.1:${srv.address().port}` }));
});

const { page, close } = await open();
const dialog = page.getByTestId("settings-dialog");
// The choices are locked until the stored one has arrived.
const openSettings = async () => { await tool(page, "open-settings"); await dialog.waitFor(); await page.waitForFunction(() => document.querySelector('[data-testid="floci-mode-managed"]')?.matches(":enabled")); };
const endpoint = page.getByTestId("floci-endpoint");
const view = async () => page.getByTestId("floci-check").getAttribute("data-view");

await openSettings();
check("the gear opens a Settings dialog", await dialog.isVisible());
check("Floci is managed by Preflight by default", await page.getByTestId("floci-mode-managed").isChecked());
check("no server address is asked for while managed", (await endpoint.count()) === 0);
check("Save is off while nothing has changed", await page.getByTestId("settings-save").isDisabled());

await page.getByTestId("floci-mode-external").check();
check("choosing a server asks for its address", await endpoint.isVisible());
await page.getByTestId("floci-test").click();
check("an empty address is caught in words before any request", (await page.getByTestId("floci-endpoint-note").innerText()).includes("Enter the address"));

// An address the browser-side hint does not know is wrong; the server and runner refuse it.
await endpoint.fill("http://169.254.169.254:80");
await page.getByTestId("floci-test").click();
await page.getByTestId("floci-check").waitFor();
check("the metadata address is refused as an unusable address", (await view()) === "address" && (await page.getByTestId("floci-check").innerText()).includes("link-local"));
await page.getByTestId("settings-save").click();
await page.getByTestId("settings-error").waitFor();
check("saving it is refused by the server with the reason", (await page.getByTestId("settings-error").innerText()).includes("link-local"));

await endpoint.fill("https://sqs.us-east-1.amazonaws.com:443");
await page.getByTestId("floci-test").click();
check("an AWS address is refused in words, before any request", (await page.getByTestId("floci-endpoint-note").innerText()).includes("AWS address"));

// The pinned Floci: connected, saved, remembered.
const good = await fakeFloci(PINNED);
await endpoint.fill(good.url);
await page.getByTestId("floci-test").click();
await page.getByTestId("floci-check").waitFor();
check("the pinned Floci passes the connection test", (await view()) === "ok" && (await page.getByTestId("floci-check").innerText()).includes(PINNED));
await page.getByTestId("settings-save").click();
await page.getByTestId("settings-saved").waitFor();
check("saving confirms what Preflight will now do", (await page.getByTestId("settings-saved").innerText()).includes("will use the server above"));
const warnings = await page.getByTestId("floci-warnings").innerText();
check("the consequences are stated: coverage differs, one environment at a time", warnings.includes("local-coverage badges") && warnings.includes("one environment at a time"));
check("saving clears the error from the refused attempt", (await page.getByTestId("settings-error").count()) === 0);
await page.getByTestId("settings-close").click();

await page.reload();
await page.waitForTimeout(800);
await openSettings();
check("the choice survives a reload", (await page.getByTestId("floci-mode-external").isChecked()) && (await endpoint.inputValue()) === good.url);

// Every way a server can be wrong reads differently.
const other = await fakeFloci("0.0.1-other");
await endpoint.fill(other.url);
await page.getByTestId("floci-test").click();
await page.waitForFunction(() => document.querySelector('[data-testid="floci-check"]')?.getAttribute("data-view") === "not_floci");
check("a different Floci version is named, with the pinned one", (await page.getByTestId("floci-check").innerText()).includes("0.0.1-other") && (await page.getByTestId("floci-check").innerText()).includes(PINNED));
other.srv.close();
await page.getByTestId("floci-test").click();
await page.waitForFunction(() => document.querySelector('[data-testid="floci-check"]')?.getAttribute("data-view") === "unreachable");
check("a server that is not there is called unreachable, not 'not Floci'", (await page.getByTestId("floci-check").innerText()).includes("refused"));
good.srv.close();

// Apps are given the configured address.
await endpoint.fill("http://10.0.0.5:4566");
await page.getByTestId("settings-save").click();
await page.getByTestId("settings-saved").waitFor();
await page.getByTestId("settings-close").click();
await loadTemplate(page, "event-driven");
await select(page, "aws_lambda_function.producer");
const panel = page.getByTestId("app-link-panel");
await panel.getByRole("button", { name: "Link local folder" }).click();
await page.getByLabel("Folder path").fill("/Users/dev/app");
await panel.getByRole("button", { name: "Link app" }).click();
await page.waitForTimeout(700);
const given = page.locator('[data-testid="wired-var"][data-name="AWS_ENDPOINT_URL"]');
check("an app is told to use the configured server, not the managed alias", (await given.innerText()).includes("http://10.0.0.5:4566"));
// In a container localhost is the container, so a server on this computer has another name there.
await openSettings();
await endpoint.fill("http://localhost:4599");
await page.getByTestId("settings-save").click();
await page.getByTestId("settings-saved").waitFor();
await page.getByTestId("settings-close").click();
await page.reload();
await page.waitForTimeout(1200);
await select(page, "aws_lambda_function.producer");
await given.waitFor();
check("a server on this computer has the name that a container can reach it by", (await given.innerText()).includes("http://host.docker.internal:4599"), await given.innerText());

// Back to managed.
await openSettings();
await page.getByTestId("floci-mode-managed").check();
await page.getByTestId("settings-save").click();
await page.getByTestId("settings-saved").waitFor();
check("going back to managed removes the address", (await endpoint.count()) === 0 && (await page.getByTestId("settings-saved").innerText()).includes("start Floci itself"));
await page.screenshot({ path: "/tmp/preflight-floci-settings.png" });
await close();
done("22-floci-settings");
