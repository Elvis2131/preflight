import { open, check, done, loadTemplate, select } from "./lib.mjs";

// PC-169: a linked app is shown exactly the variables it will be given, scoped to the services
// its box is connected to, with dummy credentials hidden, and the user can say what their own app
// calls each one. The names and values come from the server; nothing is computed in the browser.
const { page, close } = await open();
await loadTemplate(page, "event-driven");
const PRODUCER = "aws_lambda_function.producer";
const CONSUMER = "aws_lambda_function.consumer";

const linkLocal = async (id) => {
  await select(page, id);
  const panel = page.getByTestId("app-link-panel");
  await panel.getByRole("button", { name: "Link local folder" }).click();
  await page.getByLabel("Folder path").fill("/Users/dev/app");
  await panel.getByRole("button", { name: "Link app" }).click();
  await page.waitForTimeout(600);
};
const names = async () => page.getByTestId("wired-var").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-name")));
const rowFor = (name) => page.locator(`[data-testid="wired-var"][data-name="${name}"]`);

check("an unlinked box shows no injected variables", (await page.getByTestId("wiring-panel").count()) === 0);
await linkLocal(PRODUCER);
const panel = page.getByTestId("wiring-panel");
check("linking shows the injected-variables panel", await panel.isVisible());

let n = await names();
check("the producer is told about its queue, with a predictable name", n.includes("PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL"));
check("it is not told about the table its box has no connection to", !n.some((x) => x.startsWith("PREFLIGHT_TABLE_")));
check("the value says it is not known until the environment is built", (await rowFor("PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL").innerText()).includes("known after the local environment is built"));
check("the AWS endpoint and dummy credentials are listed", n.includes("AWS_ENDPOINT_URL") && n.includes("AWS_ACCESS_KEY_ID") && n.includes("AWS_SECRET_ACCESS_KEY"));
check("the endpoint is the local emulator's address", (await rowFor("AWS_ENDPOINT_URL").innerText()).includes("http://floci:4566"));
check("the secret key is hidden, never shown", (await rowFor("AWS_SECRET_ACCESS_KEY").getAttribute("data-secret")) === "true" && (await rowFor("AWS_SECRET_ACCESS_KEY").innerText()).includes("hidden"));
check("only the PREFLIGHT_ variables can be renamed", (await rowFor("AWS_ENDPOINT_URL").innerText()).includes("fixed"));

// Rename for the user's own app; it travels with the design.
const input = page.getByLabel("Name your app uses for PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL");
await input.fill("JOBS_QUEUE_URL");
await input.blur();
await page.waitForTimeout(500);
await page.getByTestId("canvas-json-toggle").click();
let doc = JSON.parse(await page.locator("pre").innerText());
let link = doc.nodes.find((x) => x.id === PRODUCER).app_link;
check("the rename is in the design, in the contract's shape", JSON.stringify(link.env_map) === JSON.stringify({ PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL: "JOBS_QUEUE_URL" }));
check("the document holds names only, no values", !JSON.stringify(doc).includes("floci") && !JSON.stringify(doc).includes("test"));
await page.getByTestId("canvas-json-toggle").click();

// A reserved name is refused where it is typed, and the design is unchanged.
await input.fill("AWS_REGION");
await input.blur();
await page.waitForTimeout(300);
check("a reserved name is refused inline", (await panel.innerText()).includes("reserved"));
await page.getByTestId("canvas-json-toggle").click();
doc = JSON.parse(await page.locator("pre").innerText());
check("a refused name does not reach the design", doc.nodes.find((x) => x.id === PRODUCER).app_link.env_map.PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL === "JOBS_QUEUE_URL");
await page.getByTestId("canvas-json-toggle").click();

// Another app sees its own connections only.
await linkLocal(CONSUMER);
n = await names();
check("the consumer is told about both its queue and its table", n.includes("PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL") && n.some((x) => x.startsWith("PREFLIGHT_TABLE_")));
check("the consumer's panel carries no rename the producer made", (await page.getByLabel("Name your app uses for PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL").inputValue()) === "");
await select(page, PRODUCER);
check("the producer's rename is still there", (await page.getByLabel("Name your app uses for PREFLIGHT_QUEUE_JOBS_QUEUE_SQS_URL").inputValue()) === "JOBS_QUEUE_URL");

await page.screenshot({ path: "/tmp/preflight-wiring.png" });
await page.getByTestId("app-link-panel").getByRole("button", { name: "Unlink" }).click();
await page.waitForTimeout(400);
check("unlinking removes the panel", (await page.getByTestId("wiring-panel").count()) === 0);
await close();
done("21-app-wiring");
