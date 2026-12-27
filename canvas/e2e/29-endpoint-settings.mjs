import { open, check, done, tool } from "./lib.mjs";

// Settings for the load generator image (k6) and the language-model endpoint, against the real
// assessd and the real runner. The reason worker is the stand-in, which echoes the endpoint choice P1
// sent it, so the spec can see the choice reached the worker; the worker's own rules and its real
// test request are tested in Go (cmd/reasond). No key is ever typed anywhere: only the NAME of the
// variable that holds it.
const { page, close } = await open();
await tool(page, "open-settings");
const dialog = page.getByTestId("settings-dialog");
await dialog.waitFor();

// ---- k6 -----------------------------------------------------------------------------------------
const k6 = dialog.getByTestId("k6-settings");
// The section stands there before its saved values have arrived.
await page.waitForFunction(() => document.querySelector('[data-testid="k6-image"]')?.value, null, { timeout: 15000 }).catch(() => undefined);
check("the k6 section offers the pinned image by default", (await k6.getByTestId("k6-image").inputValue()) === "grafana/k6:2.3.0");
check("it says why k6 runs here and has no remote option", (await k6.innerText()).includes("Running it on another machine is not offered"));
await k6.getByTestId("k6-test").click();
await k6.getByTestId("k6-check").waitFor({ timeout: 120000 });
check("the default image is tested against the real Docker", (await k6.getByTestId("k6-check").getAttribute("data-ok")) === "true");

await k6.getByTestId("k6-image").fill("grafana/k6:latest");
await k6.getByTestId("k6-save").click();
check("a floating latest is refused in words before any request", (await k6.getByTestId("k6-image-note").innerText()).includes("not latest"));
await k6.getByTestId("k6-image").fill("grafana/k6:2.3.0 --privileged");
await k6.getByTestId("k6-save").click();
check("an image carrying an option is refused", (await k6.getByTestId("k6-image-note").innerText()).includes("not an image reference"));

await k6.getByTestId("k6-image").fill("registry.example.invalid/team/k6:1.2.3");
await k6.getByTestId("k6-save").click();
await k6.getByTestId("k6-saved").waitFor();
check("a pinned image from another registry is saved", (await k6.getByTestId("k6-saved").innerText()).includes("registry.example.invalid/team/k6:1.2.3"));
check("the screen warns that a different image runs as code on the apps' network", (await k6.innerText()).includes("Use one you trust"));
await k6.getByTestId("k6-test").click();
await k6.getByTestId("k6-check").waitFor({ timeout: 180000 });
check("an image that cannot be pulled is reported as unusable, with Docker's reason", (await k6.getByTestId("k6-check").getAttribute("data-ok")) === "false" && (await k6.getByTestId("k6-check").innerText()).includes("could not be pulled"));
await k6.getByTestId("k6-reset").click();
await page.waitForFunction(() => document.querySelector('[data-testid="k6-image"]')?.value === "grafana/k6:2.3.0", null, { timeout: 15000 }).catch(() => undefined);
check("one click returns to the pinned default", (await k6.getByTestId("k6-image").inputValue()) === "grafana/k6:2.3.0");

// ---- language model -----------------------------------------------------------------------------
const llm = dialog.getByTestId("llm-settings");
check("the language model defaults to NVIDIA's hosted API", (await llm.getByTestId("llm-kind").getAttribute("data-kind")) === "nvidia");
check("the key-variable field is off while the default is in use", await llm.getByTestId("llm-keyenv").isDisabled());

await llm.getByTestId("llm-url").fill("https://llm.corp.example/v1");
await llm.getByTestId("llm-model").fill("corp-model");
await llm.getByTestId("llm-save").click();
check("a remote address with no key variable is refused: it needs its own key", (await llm.getByTestId("llm-note").innerText()).includes("needs its own key"));
await llm.getByTestId("llm-keyenv").fill("NVIDIA_API_KEY");
await llm.getByTestId("llm-save").click();
check("the default provider's key is never offered to another address", (await llm.getByTestId("llm-note").innerText()).includes("only ever sent"));
await llm.getByTestId("llm-keyenv").fill("PREFLIGHT_LLM_KEY_CORP");
await llm.getByTestId("llm-save").click();
await llm.getByTestId("llm-saved").waitFor();
check("a remote endpoint with its own key variable is saved", (await llm.getByTestId("llm-kind").getAttribute("data-kind")) === "custom" && (await llm.getByTestId("llm-kind").innerText()).includes("https://llm.corp.example/v1"));
check("the screen says where findings and code would go", (await llm.innerText()).includes("over the internet"));
check("no key is shown or asked for anywhere in the section", !/sk-|nvapi-|Bearer/.test(await llm.innerText()) && (await llm.locator('input[type="password"]').count()) === 0);

await llm.getByTestId("llm-test").click();
await llm.getByTestId("llm-check").waitFor({ timeout: 60000 });
check("the test request reaches the reason worker with the saved choice", (await llm.getByTestId("llm-check").getAttribute("data-ok")) === "true");

// It survives a reload, and the default returns in one click.
await page.reload();
await page.waitForTimeout(800);
await tool(page, "open-settings");
await page.getByTestId("llm-kind").waitFor(); // is there once the saved values are
check("the choice is remembered", (await page.getByTestId("llm-url").inputValue()) === "https://llm.corp.example/v1" && (await page.getByTestId("llm-keyenv").inputValue()) === "PREFLIGHT_LLM_KEY_CORP");
await page.getByTestId("llm-reset").click();
await page.getByTestId("llm-saved").waitFor();
check("one click restores NVIDIA's hosted API", (await page.getByTestId("llm-kind").getAttribute("data-kind")) === "nvidia" && (await page.getByTestId("llm-url").inputValue()) === "");

// An endpoint on this machine needs no key.
await page.getByTestId("llm-url").fill("http://127.0.0.1:11434/v1");
await page.getByTestId("llm-model").fill("llama3");
await page.getByTestId("llm-save").click();
await page.getByTestId("llm-saved").waitFor();
check("an endpoint on this machine is saved without any key", (await page.getByTestId("llm-kind").getAttribute("data-kind")) === "local");
await page.getByTestId("llm-reset").click();
await page.getByTestId("llm-saved").waitFor();

await close();
done("29-endpoint-settings");
