// While drawing, every arrow says what the server found about it, and the card behind it says why, what would change
// the answer, and lets a person accept a warning. The owner's own case: a database with an arrow to a DynamoDB table.
import { open, check, done, mode, loadTemplate, tool, API } from "./lib.mjs";

const { page, close } = await open();
const INTERNAL = /aws_|_path\b|not_assessable|not_supported|routes_to|undefined|\[object/;

async function drop(nodeType, serviceID, x, y) {
  await page.locator(".canvas-stage").evaluate((stage, item) => {
    const rect = stage.getBoundingClientRect();
    const data = new DataTransfer();
    data.setData("application/preflight-node-type", item.nodeType);
    data.setData("application/preflight-service-id", item.serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer: data, clientX: rect.x + item.x, clientY: rect.y + item.y }));
  }, { nodeType, serviceID, x, y });
  await page.getByLabel("Close service settings").click();
  await page.waitForTimeout(500);
}
const nodeOf = (serviceID) => page.locator(`.react-flow__node:has([data-service-id="${serviceID}"])`).last().getAttribute("data-id");
const dialog = page.getByRole("dialog");
const answer = page.getByTestId("connection-answer");
async function connect(from, to) {
  await tool(page, "arrange-canvas"); // so that no service lies over another's ports
  await page.waitForTimeout(600);
  const a = await page.locator(`.react-flow__node[data-id="${from}"] .react-flow__handle.source`).first().boundingBox();
  const b = await page.locator(`.react-flow__node[data-id="${to}"] .react-flow__handle.target`).first().boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  await dialog.waitFor({ timeout: 3000 });
}
const edges = () => page.locator(".react-flow__edge");
const mark = (kind) => page.locator(`.arrow-mark[data-kind="${kind}"]`);
const says = (locator, text, timeout = 3000) => locator.filter({ hasText: text }).first().waitFor({ timeout }).then(() => true, () => false);
const choose = (type, purpose) => dialog.locator(`[data-connection-type="${type}"]${purpose ? `[data-purpose="${purpose}"]` : ":not([data-purpose])"}`).click();
// The document as it would be sent. Read by script, because an open card covers the button.
const saved = async () => {
  const toggle = async () => { for (const id of ["more-tools", "canvas-json-toggle"]) await page.getByTestId(id).dispatchEvent("click"); };
  await toggle();
  const doc = JSON.parse(await page.locator("pre").first().innerText());
  await toggle();
  return doc;
};

// --- The library says how much it knows, in the server's numbers.
const coverage = (await (await fetch(`${API}/catalog/coverage`)).json()).find((c) => c.cloud === "aws");
const line = page.getByTestId("library-coverage");
const counted = `${coverage.listed} services to draw · connections checked for ${coverage.reviewed} · failures and cost for ${coverage.simulated}`;
check("the library shows the server's counts", await line.getByText(counted, { exact: true }).isVisible());
const fold = line.locator("summary"), explained = line.getByText(`For ${coverage.reviewed} of them, each arrow is checked against the AWS documentation.`);
check("the explanation waits behind a button", (await fold.innerText()) === "What this means" && !(await explained.isVisible()));
await fold.focus();
await page.keyboard.press("Enter");
check("and opens from the keyboard", await explained.isVisible());
await page.keyboard.press("Enter");
check("and closes again", !(await explained.isVisible()));
await page.getByLabel("Search AWS services").fill("route");
const services = await (await fetch(`${API}/catalog/services`)).json();
const unchecked = services.find((s) => s.coverage === "listed" && s.resource_type.startsWith("aws_service:"));
await page.getByLabel("Search AWS services").fill(unchecked.resource_type);
check("a service without rules carries a quiet note", (await page.locator(`[data-service="${unchecked.resource_type}"]`).innerText()).includes("Connections not checked yet"));
await page.getByLabel("Search AWS services").fill("lambda");
check("a service with rules does not", !(await page.locator('[data-service="aws_lambda_function"]').innerText()).includes("not checked"));
await page.getByLabel("Search AWS services").fill("");

// --- Amazon RDS to Amazon DynamoDB, from an empty canvas.
await drop("managed_database", "aws_db_instance", 250, 200);
await drop("managed_database", "aws_dynamodb_table", 640, 480);
const rds = await nodeOf("aws_db_instance"), table = await nodeOf("aws_dynamodb_table");
await connect(rds, table);
check("the warning is there within a second", await says(answer, "No documented way", 1000));
const banner = await answer.innerText();
check("it says why, in words", /no documented way for Amazon RDS/.test(banner), banner);
check("it says what to do about it", /What to do\. .*function or application between them/.test(banner), banner);
check("it links to the AWS page, with the date it was checked", (await answer.getByRole("link").first().getAttribute("href")).startsWith("https://docs.aws.amazon.com/") && /checked \d+ \w+ \d{4}/.test(banner), banner);
check("no internal words", !INTERNAL.test(await dialog.innerText()), await dialog.innerText());
check("nobody is told the arrow is backwards", !/backwards|wrong way|reverse/i.test(await dialog.innerText()));
check("only what could go there is offered at once", await dialog.locator('[data-connection-type="contained_in"]').isHidden() && await dialog.locator('[data-connection-type="routes_to"]').first().isVisible());
check("drawing it anyway is offered", (await dialog.getByRole("heading", { level: 3 }).innerText()).startsWith("Draw it anyway."));
await answer.locator("summary").click();
check("the pages behind the answer are quoted", await answer.locator(".connection-pages li").count() > 1 && (await answer.locator(".connection-pages li").first().innerText()).startsWith("“"));
await choose("routes_to", "replication");
check("the arrow is drawn", await edges().count() === 1 && (await saved()).edges[0].purpose === "replication");
check("with the warning on it", await says(mark("warning"), "Undocumented"));
check("an icon and words, not the colour alone", await mark("warning").locator("svg").count() === 1);
check("the arrow is named for a screen reader", /Amazon RDS to Amazon DynamoDB.*No documented way/.test(await edges().first().getAttribute("aria-label")));
const counts = page.getByTestId("canvas-count");
check("the line under the canvas counts it", (await counts.innerText()).replace(/\s+/g, " ").trim() === "2 services · 1 connection · 1 warning", await counts.innerText());

// --- The count goes to the arrow, and the card explains what would change the answer.
await counts.getByRole("button", { name: "1 warning" }).click();
check("the count selects the arrow and names it", await edges().first().evaluate((e) => e.classList.contains("selected")) && await says(counts, "Amazon RDS → Amazon DynamoDB. No documented way"));
await counts.getByRole("button", { name: "Open", exact: true }).click();
const meaning = page.getByTestId("connection-meaning");
check("the card shows what the arrow means now", await meaning.inputValue() === "routes_to:replication");
const engine = dialog.getByLabel("Database engine of Amazon RDS");
await engine.focus();
await engine.selectOption("oracle");
check("a setting that matters can be stated right there", await says(answer, "Couldn't check") && (await saved()).nodes.find((n) => n.id === rds).service_settings.engine === "oracle");
check("the arrow follows: not a warning, not clean", await mark("unchecked").getAttribute("aria-label") === "Couldn't check" && await mark("warning").count() === 0);
check("the keyboard stays on the setting while the answer changes", await engine.evaluate((e) => e === document.activeElement));
await engine.selectOption("mysql");
check("and back", await says(mark("warning"), "Undocumented"));
await meaning.selectOption("depends_on");
check("changing the type does not keep a purpose that no longer fits", (await saved()).edges[0].purpose === undefined && (await saved()).edges[0].type === "depends_on");
await page.waitForFunction(() => document.querySelectorAll(".arrow-mark").length === 0);
check("an arrow that carries no traffic shows no problem", await says(answer, "Not traffic"));
await meaning.selectOption("reads/writes:request");
check("type and purpose are chosen together", (await saved()).edges[0].purpose === "request" && (await saved()).edges[0].type === "reads/writes");

// --- Accepting needs a tested design, and says what is missing in plain words.
await dialog.getByRole("button", { name: "Accept this warning…" }).click();
const accept = page.getByTestId("accept-warning");
check("a name and a reason are both needed", await accept.getByRole("button", { name: "Accept warning" }).isDisabled());
await accept.getByLabel("Your name").fill("Ada");
check("a name alone is not enough", await accept.getByRole("button", { name: "Accept warning" }).isDisabled());
await accept.getByLabel("Why is it fine?").fill("A nightly copy job is planned.");
await accept.getByRole("button", { name: "Accept warning" }).click();
check("a design that was never tested has to be tested first", await says(accept.getByRole("alert"), "Test the design first"));
await accept.getByRole("button", { name: "Test the design and accept" }).click();
check("what the test needs is said plainly", await says(accept.getByRole("alert"), "A warning can be accepted once the design is more complete.") && !INTERNAL.test(await accept.innerText()), await accept.innerText());
check("nothing was accepted meanwhile", await mark("accepted").count() === 0);
await page.keyboard.press("Escape");

// --- The same arrow in a design that can be tested: accept, see who and why, withdraw.
await loadTemplate(page, "three-tier-vpc");
await page.waitForTimeout(600);
await drop("managed_database", "aws_dynamodb_table", 700, 120);
await connect(await nodeOf("aws_db_instance"), await nodeOf("aws_dynamodb_table"));
await says(answer, "No documented way");
await choose("routes_to", "replication");
await says(mark("warning"), "No documented way");
// Its middle lies behind the load balancer and the application, on the arrow between those two.
const boxOf = async (locator) => { const b = await locator.boundingBox(); return { ...b, right: b.x + b.width, bottom: b.y + b.height }; };
await tool(page, "arrange-canvas");
await page.waitForTimeout(700);
const pill = await boxOf(mark("warning"));
const inTheWay = [];
for (const other of await page.locator(".react-flow__node").all()) {
  const b = await boxOf(other);
  if (pill.x < b.right && b.x < pill.right && pill.y < b.bottom && b.y < pill.bottom) inTheWay.push(await other.innerText());
}
check("the warning lies on its own arrow, not over a service", inTheWay.length === 0, inTheWay.join(", "));
check("nor under the line below the canvas", pill.bottom <= (await boxOf(counts)).y);
check("only the arrow with a problem is counted", (await counts.innerText()).includes("1 warning"), await counts.innerText());
await mark("warning").click();
await dialog.getByRole("button", { name: "Accept this warning…" }).click();
check("the name is asked once", await accept.getByLabel("Your name").inputValue() === "Ada");
await accept.getByLabel("Why is it fine?").fill("A nightly copy job is planned.");
await accept.getByLabel("Accept until (optional)").fill("2099-01-31");
await accept.getByRole("button", { name: "Accept warning" }).click();
await accept.getByRole("button", { name: "Test the design and accept" }).click();
const accepted = page.getByTestId("accepted-warning");
await accepted.waitFor();
check("an accepted warning stays a warning, with a name", await says(answer, "No documented way (accepted by Ada)") && (await answer.locator(".connection-explained").getAttribute("data-tone")) === "warn");
check("who, when, why and until when", /Accepted by Ada on \d+ \w+ \d{4}/.test(await accepted.innerText()) && (await accepted.innerText()).includes("A nightly copy job is planned.") && (await accepted.innerText()).includes("Until 31 Jan 2099"), await accepted.innerText());
await page.keyboard.press("Escape");
check("the arrow says so too", await says(mark("accepted"), "Accepted") && await mark("accepted").getAttribute("aria-label") === "No documented way (accepted by Ada)");
check("and so does the count", (await counts.innerText()).includes("1 accepted") && !(await counts.innerText()).includes("1 warning"), await counts.innerText());
await mark("accepted").click();
await accepted.getByRole("button", { name: "Withdraw" }).click();
check("withdrawing brings the warning back", await dialog.getByRole("button", { name: "Accept this warning…" }).waitFor({ timeout: 3000 }).then(() => true, () => false));
await page.keyboard.press("Escape");
check("on the arrow as well", await says(mark("warning"), "Undocumented") && await mark("accepted").count() === 0);

// --- Not supported: red, and nothing to accept.
page.once("dialog", (d) => d.accept());
await tool(page, "clear-architecture");
const confirm = page.getByRole("dialog").getByRole("button", { name: /clear/i });
if (await confirm.count()) await confirm.first().click();
await page.waitForTimeout(500);
await drop("load_balancer", "aws_lb", 250, 180);
await drop("compute", "aws_lambda_function", 640, 460);
const lb = await nodeOf("aws_lb"), fn = await nodeOf("aws_lambda_function");
await connect(lb, fn);
check("an answer that depends on a setting asks for it", await says(answer, "Couldn't check") && await dialog.getByLabel("Load balancer type of Elastic Load Balancing").count() === 1);
await dialog.getByLabel("Load balancer type of Elastic Load Balancing").selectOption("network");
check("a Network Load Balancer cannot call a function", await says(answer, "Not supported"));
await choose("routes_to", "request");
check("it can still be drawn, in red", await says(mark("refused"), "Not supported") && (await counts.innerText()).includes("1 not supported"));
await mark("refused").click();
check("there is no accepting it, and the card says why", await says(dialog.locator("p"), "there is no risk to accept") && await dialog.getByRole("button", { name: /accept/i }).count() === 0);
await dialog.getByLabel("Load balancer type of Elastic Load Balancing").selectOption("application");
check("the right type makes it make sense, and says what it needs", await says(answer, "Makes sense") && (await answer.innerText()).includes("What it needs"));
await page.keyboard.press("Escape");
await page.waitForFunction(() => document.querySelectorAll(".arrow-mark").length === 0);
check("an arrow that makes sense is drawn as before", (await counts.innerText()).replace(/\s+/g, " ").trim() === "2 services · 1 connection", await counts.innerText());

// --- The same setting in the service's own panel. A value nobody offers is kept.
await page.locator(`.react-flow__node[data-id="${lb}"]`).focus();
await page.keyboard.press("Enter");
const type = page.getByTestId("service-settings").getByLabel("Load balancer type");
check("Enter on a service opens its settings, with the type as a choice", await type.inputValue() === "application" && (await type.locator("option").first().innerText()) === "Not stated");
check("it is asked for once", await page.locator(".inspector-panel").getByText("Load balancer type", { exact: true }).count() === 1);
await type.selectOption("");
check("Not stated takes it out of the design", (await saved()).nodes.find((n) => n.id === lb).sizing === undefined);

// --- Without a mouse: a service from the library, and an arrow to it.
await page.getByLabel("Search AWS services").fill("sqs");
await page.locator('[data-service="aws_sqs_queue"]').focus();
await page.keyboard.press("Enter");
const queue = await nodeOf("aws_sqs_queue");
const connectTo = page.locator(".inspector-panel").getByLabel("Connect to");
await connectTo.focus();
await connectTo.selectOption(fn);
await page.getByTestId("connected").filter({ hasText: "Amazon SQS is connected to AWS Lambda." }).waitFor({ state: "attached" });
check("an arrow from the settings leaves the keyboard where it was", await page.evaluate(() => document.activeElement?.closest("label")?.textContent.startsWith("Connect to")));
const drawn = (await saved()).edges.find((e) => e.from === queue && e.to === fn);
check("an arrow that works is drawn without a question", !!drawn && await dialog.count() === 0);
await page.locator(`.react-flow__edge[data-id="${drawn.id}"]`).focus();
await page.keyboard.press("Enter");
await dialog.waitFor();
check("who asks is said, not that the arrow is the wrong way round", await meaning.locator("option", { hasText: "Requests: AWS Lambda asks Amazon SQS" }).waitFor({ state: "attached", timeout: 3000 }).then(() => true, () => false), await meaning.innerText());
await page.keyboard.press("Escape");
await page.getByLabel("Close service settings").click();

// --- Two databases of a kind: it may as well be a copy, and that is another connection. So this one is asked.
await drop("managed_database", "aws_db_instance", 250, 520);
await drop("managed_database", "aws_db_instance", 640, 640);
const [main, copy] = await page.locator('.react-flow__node:has([data-service-id="aws_db_instance"])').evaluateAll((all) => all.map((n) => n.dataset.id));
await page.locator(`.react-flow__node[data-id="${main}"]`).focus();
await page.keyboard.press("Enter");
check("the second one of a kind has a name of its own", (await page.locator(`.react-flow__node[data-id="${copy}"]`).innerText()).includes("Amazon RDS 2") && !(await page.locator(`.react-flow__node[data-id="${main}"]`).innerText()).includes("Amazon RDS 2"));
await page.locator(".inspector-panel").getByLabel("Connect to").selectOption({ label: "Amazon RDS 2" });
await dialog.waitFor();
check("the first suggestion has the keyboard", await page.waitForFunction(() => document.activeElement?.getAttribute("data-connection-type")).then(() => true, () => false));
await page.keyboard.press("Enter");
check("Enter draws it", await page.waitForFunction(() => !document.querySelector("dialog[open]")).then(() => true, () => false) && (await saved()).edges.some((e) => e.from === main && e.to === copy));
for (const id of [main, copy]) {
  await page.locator(`.react-flow__node[data-id="${id}"]`).focus();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Delete");
  await page.waitForTimeout(300);
}

// --- No server: never a clean arrow, and still nothing refused.
await page.route("**/canvas/derive", (route) => route.abort());
await page.getByLabel("Search AWS services").fill("");
await drop("managed_database", "aws_dynamodb_table", 300, 460);
check("arrows without an answer say so", await mark("unchecked").first().getAttribute("aria-label") === "Couldn't check just now" && await mark("unchecked").count() === 2);
check("the line under the canvas says so once, with a way out", await says(counts, "Couldn't check just now") && await counts.getByRole("button", { name: "Retry" }).count() === 1);
await connect(fn, await nodeOf("aws_dynamodb_table"));
check("the card says so too", await says(answer, "Couldn't check just now"));
await choose("routes_to", "request");
check("and the arrow can still be drawn", await edges().count() === 3 && await says(counts, "Couldn't check just now") && await mark("unchecked").count() === 3);
await page.unroute("**/canvas/derive");
await counts.getByRole("button", { name: "Retry" }).click();
await page.waitForFunction(() => !document.querySelector('.arrow-mark[aria-label="Couldn\'t check just now"]'));
check("Retry asks again", !(await counts.innerText()).includes("just now"));
// A server from before this answer existed replies, but says nothing about the arrows.
await page.route("**/canvas/derive", (route) => route.fulfill({ status: 200, contentType: "application/json", body: '{"subnets":[]}' }));
await page.locator(".react-flow__edge").first().focus();
await page.keyboard.press("Enter");
check("a reply without answers is not a clean one either", await says(answer, "Couldn't check just now") && await dialog.getByRole("button", { name: "Retry" }).count() === 1);
await page.unroute("**/canvas/derive");
await dialog.getByRole("button", { name: "Retry" }).click();
check("and Retry in the card asks again", await page.waitForFunction(() => document.querySelector('[data-testid="connection-answer"] [data-verdict]')).then(() => true, () => false));
await page.keyboard.press("Escape");

await page.locator(".react-flow__edge").first().focus();
await page.keyboard.press("Enter");
await dialog.waitFor();
await page.keyboard.press("Escape");
await dialog.waitFor({ state: "detached" });
check("closing the card gives the keyboard back to the arrow", await page.evaluate(() => document.activeElement?.classList.contains("react-flow__edge")));

// --- Only Design shows them. A test has its own answers.
await mode(page, "simulate");
check("the marks belong to drawing", await page.locator(".arrow-mark").count() === 0);

await close();
done("35-connection-answers");
