import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { open, check, done, loadTemplate, select, mode, tool } from "./lib.mjs";

// PC-171 + PC-172 against the REAL stack: assessd (P1), the runner (P3), real OpenTofu and Floci in
// Docker, and the sample app in samples/orders-api built and started as a container. Only the
// language model is a stand-in (stubreasond): the privacy gate, snippet selection, citation check,
// the request, and every hop's observation are the product's own. Needs Docker; the first run
// pulls Floci, python:3.12-alpine and curlimages/curl.
const APP = fileURLToPath(new URL("../../samples/orders-api", import.meta.url));
const API_NODE = "aws_lambda_function.api";
const control = process.env.STUB_CONTROL;
if (!control) throw new Error("STUB_CONTROL is not set — run this spec through e2e/run.mjs");
writeFileSync(control, "ok");

const { page, close } = await open({ id: "e2e-orders-journeys" });
await loadTemplate(page, "local-orders-api");
await select(page, API_NODE);
const link = page.getByTestId("app-link-panel");
await link.getByRole("button", { name: "Link local folder" }).click();
await page.getByLabel("Folder path").fill(APP);
await link.getByRole("button", { name: "Link app" }).click();
await page.waitForTimeout(600);
check("the sample app is linked to the API box", (await link.getByTestId("app-link-summary").innerText()).includes("orders-api"));

// ---- PC-171: code analysis -----------------------------------------------------------------
await mode(page, "analyze");
const run = page.getByTestId("code-analysis-run");
check("code analysis offers to run on the linked app", await run.isEnabled());
await run.click();
await page.getByTestId("code-analysis-error").waitFor();
check("without opt-in it refuses and nothing is sent", (await page.getByTestId("code-analysis-error").innerText()).includes("off for this project"));
await page.getByTestId("code-privacy-grant").click();
await page.waitForSelector('[data-testid="code-privacy-state"][data-state="on"]');
await run.click();
await page.getByTestId("code-hypothesis").first().waitFor({ timeout: 60000 });
const hyps = page.getByTestId("code-hypothesis");
check("the cited finding is shown", (await hyps.count()) === 1);
check("it is marked as suspected, not confirmed", (await page.getByTestId("code-hypothesis-status").first().innerText()) === "AI suspected — not yet confirmed" && (await hyps.first().getAttribute("data-status")) === "not_yet_confirmed");
check("it cites a real file of the sample app", (await page.getByTestId("code-hypothesis-cites").first().innerText()).includes("app.py:"));
check("it names the local test that would confirm it", (await page.getByTestId("code-hypothesis-check").first().innerText()).includes("fault injection"));
check("the invented citation was discarded, and that is said", (await page.getByText("1 finding discarded").count()) === 1);
check("the app outcome says how many snippets were sent", (await page.getByTestId("code-analysis-app").first().innerText()).includes("snippets sent"));
await mode(page, "design");
await mode(page, "analyze");
await page.getByTestId("code-hypothesis").first().waitFor();
check("the hypothesis is still unconfirmed after leaving and coming back: nothing the browser does changes it", (await page.getByTestId("code-hypothesis").first().getAttribute("data-status")) === "not_yet_confirmed");
const runs = await page.getByTestId("sent-run").count();
check("what was sent is in the sent-code log", runs >= 1);

// ---- PC-172: journeys end to end ------------------------------------------------------------
await mode(page, "design");
await tool(page, "open-local-run");
await page.getByTestId("local-run-build").click();
await page.waitForFunction(() => ["ready", "failed", "cancelled"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") ?? ""), null, { timeout: 600000 });
if ((await page.getByTestId("local-run-status").getAttribute("data-status")) !== "ready") console.log("BUILD DID NOT FINISH READY:\n" + (await page.getByTestId("local-run-panel").innerText()));
check("the sample app builds, starts and the environment is ready", (await page.getByTestId("local-step-connect_apps").getAttribute("data-status")) === "done");

const journeys = page.getByTestId("live-journeys");
check("the journeys the design declares are offered", (await journeys.getByTestId("live-journey-pick-checkout").count()) === 1 && (await journeys.getByTestId("live-journey-pick-order_record").count()) === 1);
await journeys.getByTestId("live-journey-all").check();
await journeys.getByTestId("live-message").locator("> summary").click();
await journeys.getByTestId("live-request-method").selectOption("POST");
await journeys.getByTestId("live-request-path").fill("/orders");
await journeys.getByTestId("live-request-body").fill('{"item":"book","qty":2}');
await journeys.getByTestId("live-journeys-run").click();
await journeys.getByTestId("live-journey-result").first().waitFor({ timeout: 120000 });
const results = journeys.getByTestId("live-journey-result");
check("both journeys report", (await results.count()) === 2);
const checkout = journeys.locator('[data-journey="checkout"]');
check("the real request was answered by the app", (await checkout.getByTestId("live-journey-entry").getAttribute("data-status")) === "passed");
const hop = (j, id) => j.locator(`[data-testid="live-hop"]:is([data-from="${id}"], [data-to="${id}"])`);
check("the hop into the queue passed because a message really arrived", (await hop(checkout, "aws_sqs_queue.orders").getAttribute("data-live")) === "passed");
check("a hop through DNS is 'can't test locally', never passed or failed", (await hop(checkout, "aws_route53_record.orders").first().getAttribute("data-live")) === "cant_test_locally");
check("its reason comes from what the local lab runs", (await hop(checkout, "aws_route53_record.orders").first().innerText()).includes("nothing runs behind it"));
const record = journeys.locator('[data-journey="order_record"]');
check("the hop into the table passed because an item really arrived", (await hop(record, "aws_dynamodb_table.orders").getAttribute("data-live")) === "passed");
check("timings are labelled as measured on this machine", (await checkout.innerText()).includes("measured on your machine"));
check("results are typed functional", (await checkout.innerText()).includes("Result type: functional"));
check("the static side and the live side are side by side", (await hop(checkout, "aws_sqs_queue.orders").getByTestId("live-hop-static").innerText()).length > 0);
const compared = await checkout.getByTestId("live-hop").evaluateAll((rows) => rows.map((r) => ({ verdict: r.dataset.verdict, live: r.dataset.live, undecided: r.innerText.includes("Couldn't check") })));
check("hops the design could not decide, or this machine could not test, are not compared", compared.length === 4 && compared.every((h) => (!h.undecided && h.live !== "cant_test_locally") || h.verdict === "not_compared"), JSON.stringify(compared));
check("the load balancer in front is 'can't test locally': the request goes straight to the app", (await hop(checkout, "aws_lb.orders").evaluateAll((rows) => rows.length === 2 && rows.every((r) => r.getAttribute("data-live") === "cant_test_locally"))));

// A request the app cannot serve: the hop fails honestly instead of passing.
await journeys.getByTestId("live-request-path").fill("/nope");
await journeys.getByTestId("live-journeys-run").click();
await page.waitForFunction(() => [...document.querySelectorAll('[data-testid="live-journey-entry"]')].some((e) => e.getAttribute("data-status") === "failed"), null, { timeout: 120000 });
const failed = journeys.locator('[data-journey="checkout"]');
check("a 404 from the app is a failed entry", (await failed.getByTestId("live-journey-entry").getAttribute("data-status")) === "failed");
check("and the queue hop fails because nothing arrived", (await hop(failed, "aws_sqs_queue.orders").getAttribute("data-live")) === "failed");

await page.getByTestId("local-run-stop").click();
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 180000 });
await close();
done("24-orders-journeys");
