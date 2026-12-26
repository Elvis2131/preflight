// The first design of somebody who has never seen Preflight, twice. Once from an empty project to "Everything works": a
// name and a region are all that is typed, the drawing says each next step, and the rest is buttons that are offered.
// Once with the drawing somebody really made, with seven faults in it: all of them are named at once, one press puts one
// right and tests again, one press puts all of them right, and Undo takes it back.
import { readFile } from "node:fs/promises";
import { UI, open, check, done, breakIt, connect, drop, fit, mode, moreAboutIt, testDesign, tool, trafficAndLoad } from "./lib.mjs";

const shots = async (page, name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/48-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const said = async (locator) => (await locator.innerText()).replace(/\s+/g, " ").trim();
const { page, close } = await open();
const headline = page.getByTestId("test-headline"), panel = page.getByTestId("test-results"), rows = page.getByTestId("test-to-fix").locator("> li");
const hint = page.getByTestId("next-step");
const works = async () => (await headline.innerText()).trim() === "Everything works";
// Presses what the panel offers and waits for the next answer. The panel tests again by itself.
const press = async (button) => {
  const answered = page.waitForResponse((r) => r.url().endsWith("/test"));
  await button.click();
  await answered;
  await page.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
  await headline.waitFor();
};
const drawing = async () => {
  for (const id of ["more-tools", "canvas-json-toggle"]) await page.getByTestId(id).dispatchEvent("click");
  const { nodes, edges } = JSON.parse(await page.locator("pre").first().innerText());
  for (const id of ["more-tools", "canvas-json-toggle"]) await page.getByTestId(id).dispatchEvent("click");
  const byID = (a, b) => a.id < b.id ? -1 : 1;
  return JSON.stringify([nodes.sort(byID), edges.sort(byID)]);
};

// ---- from an empty project to one that works ------------------------------------------------------------------------------
await page.goto(`${UI}/#/new`);
await page.getByLabel("Name", { exact: true }).fill("Shop");
await page.getByLabel("Region", { exact: true }).selectOption("eu-west-1");
await page.getByRole("button", { name: "Create project" }).click();
await page.locator('.react-flow__node[data-id="private-b"]').waitFor();
await page.waitForTimeout(900);
check("the drawing says what to do first, by the names on it", (await said(hint)) === "Drop a load balancer on the public subnets, Public A and Public B.", await said(hint));
// Between the two subnets of a kind a card lies in both, as somebody would do it by hand.
const stage = await page.locator(".canvas-stage").boundingBox();
const middle = async (...ids) => {
  const all = await Promise.all(ids.map((id) => page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox()));
  const at = (from, size) => all.reduce((sum, b) => sum + b[from] + b[size] / 2, 0) / all.length;
  return [at("x", "width") - stage.x, at("y", "height") - stage.y];
};
const put = async (type, service, ...into) => {
  const id = await drop(page, type, service, ...await middle(...into));
  await page.waitForTimeout(500);
  return id;
};
const balancer = await put("load_balancer", "aws_lb", "public-a", "public-b");
check("then what comes behind it", (await said(hint)) === "Drop the service that Elastic Load Balancing sends data to.", await said(hint));
const server = await put("compute", "aws_instance", "private-a");
const store = await put("managed_database", "aws_db_instance", "private-b");
await page.getByLabel("Close service settings").click();
await fit(page);
check("then the arrows", (await said(hint)) === "Drag from a dot on one service to another to draw an arrow.", await said(hint));
await connect(page, balancer, server);
await connect(page, server, store);
check("and then the test", (await said(hint)) === "Press Test design to see whether it works.", await said(hint));
const tops = await Promise.all([balancer, server, store].map(async (id) => (await page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox()).y));
check("and the traffic goes from top to bottom, without anything being moved by hand", tops[0] < tops[1] && tops[1] < tops[2], tops.join());
await shots(page, "drawn");
await testDesign(page);
await shots(page, "tested");
const first = await said(panel);
// What was dropped got its subnets, its zones and its security group on the drop, so nothing is left to repair.
check("the first test says that everything works, with one main button", await works() && await rows.count() === 0 && await panel.locator(".primary-action").count() === 1, first);
check("and nothing of it is a question about an address, a zone, a port or a rule", await panel.getByRole("textbox").count() + await panel.getByRole("combobox").count() === 0, first);
await shots(page, "works");
const load = await trafficAndLoad(page);
check("what else could be known is one press away and asks for nothing first", (await said(load)).includes("Which ways a request takes") && await load.getByTestId("open-flow-trace").isEnabled(), await said(load));

await panel.getByTestId("see-what-breaks").click();
const lab = page.getByTestId("failure-lab"), failures = lab.getByTestId("failures").locator("button");
check("See what breaks begins with the zones of the design, the most likely one as its one main button", (await failures.allInnerTexts()).slice(0, 2).join() === "Lose zone eu-west-1a,Lose zone eu-west-1b" && await lab.locator(".primary-action").count() === 1 && await failures.first().evaluate((e) => e.matches(".primary-action")), await said(lab));
await breakIt(page, "Lose zone eu-west-1a");
const lost = await said(lab.getByTestId("failure-answer"));
check("one press gives one sentence", lost === "Lose zone eu-west-1a Everything stops No connection is left.", lost);
check("with what stops and the reason once", (await said(lab.getByTestId("failure-stops"))) === "Stops Amazon EC2 is lost in this failure. Elastic Load Balancing → Amazon EC2 Amazon EC2 → Amazon RDS", await said(lab.getByTestId("failure-stops")));
await breakIt(page, "Amazon RDS stops");
const part = await said(lab.getByTestId("failure-answer"));
check("another press answers for another failure, with what still works", part === "Amazon RDS stops The design stops working Only Elastic Load Balancing → Amazon EC2 still works.", part);
check("everything the server said about it is under one fold", (await moreAboutIt(page).then(said)).includes("What the check says"));
await shots(page, "breaks");
await lab.getByTestId("clear-result").click();
check("Clear goes back to the question", (await said(lab.getByTestId("failure-answer"))).startsWith("What if something fails?") && await page.locator(".node-sim-state").count() === 0);

// ---- a drawing with seven faults ----------------------------------------------------------------------------------------------
await mode(page, "design");
const file = await readFile(new URL("../../server/testdata/first-design.json", import.meta.url), "utf8");
await tool(page, "open-design");
const dialog = page.getByRole("dialog");
await dialog.getByLabel("Text").fill(file);
await dialog.getByRole("button", { name: "Open", exact: true }).click();
await dialog.waitFor({ state: "detached" });
await page.waitForTimeout(600);
const asDrawn = await drawing();
await testDesign(page);
await shots(page, "faults");
const faults = (await rows.locator(".fix-title").allInnerTexts()).map((t) => t.trim());
check("every fault is named at once, also the ones that hide behind another", faults.length === 7 && (await said(headline)) === "7 things to fix", faults.join(" | "));
for (const words of ["4 subnets have address ranges AWS would refuse", 'The NAT gateway "Internet Access" has no way to the internet', "Amazon Aurora needs subnets in 2 zones", 'The network ACL "Private" has a rule AWS would not take', "Amazon EC2 has no security group", 'The security group "ELB" lets nothing out', 'The network ACL "Public" stops'])
  check(`it says: ${words}`, faults.some((t) => t.includes(words)), faults.join(" | "));
check("in the names on the drawing, without an id", !/network_boundary-|config-|compute-\d|connection-\d|not_assessable|must_fix/.test(await said(panel)), await said(panel));
await rows.first().locator(".fix-why > summary").click();
const why = await said(rows.first());
check("Why says what is wrong with each one, what the button does, and shows the AWS page", why.includes("10.0.2.0/16 is larger than the range of VPC") && why.includes("Public Subnet A gets 10.0.1.0/27") && await rows.first().locator("a[href^='https://docs.aws.amazon.com']").count() > 0, why);

// The rule that cannot be read makes room for what the arrows need, also for their answers, by the ranges the subnets will have.
const rule = rows.filter({ hasText: "has a rule AWS would not take" });
await rule.locator(".fix-why > summary").click();
check("the rule nobody can read is replaced by what the connections need and no more", /Rule 20 is taken out\. In its place comes what your connections need: .*TCP 1024-65535 out to 10\.0\.1\.0\/27.*TCP 5432 out to 10\.0\.1\.96\/27/.test(await said(rule)) && !(await said(rule)).includes("/16"), await said(rule));

// One by one, with nothing but the button of the first line.
const left = [await rows.count()], where = [];
while (left.at(-1) > 0 && left.length < 12) {
  await press(rows.first().locator("> .button-row > button").first());
  left.push(await rows.count());
  where.push(await page.evaluate(() => document.activeElement?.hasAttribute("data-main")));
}
check("each press puts one thing right and the design is tested again by itself", left.join() === "7,6,5,4,3,2,1,0" && await works(), left.join());
check("and the keyboard is on the next thing to do every time", where.length === 7 && where.every(Boolean), where.join());
check("every connection has an answer", (await page.locator(".tested-chip").allInnerTexts()).map((t) => t.trim()).join() === "Works,Works", (await page.locator(".tested-chip").allInnerTexts()).join());

// All of it in one press, and back.
await mode(page, "design");
await tool(page, "open-design");
await dialog.getByLabel("Text").fill(file);
await dialog.getByRole("button", { name: "Open", exact: true }).click();
await dialog.waitFor({ state: "detached" });
await page.waitForTimeout(600);
await testDesign(page);
await press(page.getByTestId("fix-all"));
check("Fix all puts everything right in one press", await works() && (await said(page.getByTestId("undo-offer"))).startsWith("7 things are put right."), await said(panel));
check("and no mark on the drawing says otherwise", await page.getByTestId("part-mark").count() === 0, await page.getByTestId("part-mark").count());
await shots(page, "fixed");
const boxes = await page.locator(".network-box, .service-node").evaluateAll((all) => { const s = document.querySelector(".canvas-stage").getBoundingClientRect(); return all.every((e) => { const b = e.getBoundingClientRect(); return b.left >= s.left && b.right <= s.right && b.top >= s.top && b.bottom <= s.bottom; }); });
check("and the drawing is shown whole, with what was added", boxes);
await press(page.getByTestId("undo-offer").getByRole("button", { name: "Undo" }));
check("Undo takes it back, and what stands there is tested again", (await said(headline)) === "7 things to fix", await said(headline));
await mode(page, "design");
check("the design is the one that was drawn", (await drawing()) === asDrawn);

await close();
done("48-first-design");
