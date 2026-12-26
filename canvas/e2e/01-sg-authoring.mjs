// PC-137: a security group authored on the canvas is evaluated by the server. With the
// allowing rule the first hop passes the SG step; removing it fails AT that step; with no SG
// attached the answer is not_assessable. (Replaces the one-off pc137_playwright.mjs.)
// The request comes from the internet, so the load balancer first needs a public subnet: until it has
// one, the server says it cannot tell whether the internet reaches it. Its type is set because the types take
// different traffic: only a Network Load Balancer takes any TCP port.
import { open, check, done, flowOf, testDesign, tool, openWorkload, addPath } from "./lib.mjs";

const { page, close } = await open();
const form = await openWorkload(page, "targets");
await form.getByLabel("Name", { exact: true }).fill("checkout-svc");
await form.getByLabel("Business importance", { exact: true }).selectOption("tier1");
await form.getByLabel("Data classification", { exact: true }).fill("PCI");
await form.getByLabel("Region", { exact: true }).selectOption("eu-west-1");

async function drag(serviceID, group, x, y) {
  const card = page.locator(`[data-service="${serviceID}"]`);
  if (!await card.isVisible()) await page.locator(`[data-group="${group}"] > summary`).click();
  await card.hover();
  await page.mouse.down();
  const box = await page.locator(".react-flow__pane").boundingBox();
  await page.mouse.move(box.x + x, box.y + y, { steps: 10 });
  await page.mouse.up();
  await page.waitForTimeout(300);
}
await drag("aws_lb", "load_balancer", 300, 100);
await drag("aws_db_instance", "managed_database", 300, 300);
await drag("aws_security_group", "network_boundary", 300, 500);
const services = { "Elastic Load Balancing": "aws_lb", "Amazon RDS": "aws_db_instance", "Security group": "aws_security_group" };
const node = (label) => page.locator(`.react-flow__node:has([data-service-id="${services[label]}"])`).first();
const connect = async (from, to) => {
  const a = await node(from).boundingBox();
  const b = await node(to).boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y, { steps: 10 });
  await page.mouse.up();
  await page.getByRole("dialog").getByRole("button", { name: "Depends on", exact: false }).click();
  await page.waitForTimeout(200);
};
await connect("Elastic Load Balancing", "Amazon RDS");
await connect("Elastic Load Balancing", "Security group"); // attaches the SG node to the LB (depends_on)

await tool(page, "canvas-json-toggle");
await page.waitForTimeout(200);
const doc = JSON.parse(await page.locator("pre").innerText());
await tool(page, "canvas-json-toggle");
const lbID = doc.nodes.find((n) => n.type === "load_balancer").id;

const inspector = page.locator(".inspector-panel");
await node("Elastic Load Balancing").click({ force: true, position: { x: 10, y: 10 } });
await inspector.locator("select").first().selectOption("aws_lb");
await inspector.getByLabel("Load balancer type").selectOption("network");
await node("Security group").click({ force: true, position: { x: 10, y: 10 } });
await page.waitForTimeout(300);
const rule = async (port) => {
  await page.click("text=+ rule");
  const a = page.locator(".inspector-panel");
  await a.locator('input[placeholder="protocol"]').last().fill("tcp");
  await a.locator('input[placeholder="from"]').last().fill(String(port));
  await a.locator('input[placeholder="to"]').last().fill(String(port));
  await a.locator('input[placeholder="cidr_blocks (comma-separated)"]').last().fill("0.0.0.0/0");
};
await rule(5432); // the allowing rule
await rule(443); // an unrelated one, so removing the first leaves a real SG with no match

const checkout = await addPath(page, ["internet", lbID], 5432, "Checkout");

await page.click("[data-mode=simulate]");
await page.waitForTimeout(500);
await testDesign(page);
await page.waitForTimeout(2200);
const unplaced = await flowOf(page, checkout);
check("a load balancer in no subnet is not said to be reachable from the internet", /^Couldn't check\. At /.test(unplaced) && /not placed in a subnet/.test(unplaced), unplaced);

await page.click("[data-mode=design]");
await page.waitForTimeout(500);
await node("Elastic Load Balancing").click({ force: true, position: { x: 10, y: 10 } });
const create = async (setting, name) => {
  const section = inspector.getByTestId(`configuration-${setting}`);
  await section.getByRole("button", { name: /^Create / }).last().click();
  await section.getByLabel("Name", { exact: true }).last().fill(name);
  await section.getByRole("button", { name: "Create & assign", exact: true }).click();
};
await create("subnets", "Public subnet"); // each new resource opens its own settings, where the next one is made
await create("vpc", "Main VPC");
await create("internet_gateway", "Internet gateway");
await create("route_table", "Public routes");
const routes = inspector.getByTestId("routes-editor");
await routes.getByRole("button", { name: "+ route" }).click();
await routes.getByPlaceholder("destination CIDR").fill("0.0.0.0/0");

await page.click("[data-mode=simulate]");
await page.waitForTimeout(500);
await testDesign(page);
await page.waitForTimeout(2200);
const allowed = await flowOf(page, checkout);
check("with the allowing rule, the journey passes the SG step", allowed === "Works", allowed);

await page.click("[data-mode=design]");
await page.waitForTimeout(500);
await node("Security group").click({ force: true, position: { x: 10, y: 10 } });
await page.getByTestId("security-group-rules-editor").getByRole("button", { name: "Remove rule 1", exact: true }).click(); // remove the 5432 rule
await page.click("[data-mode=simulate]");
await page.waitForTimeout(500);
await testDesign(page);
await page.waitForTimeout(2200);
const blocked = await flowOf(page, checkout);
check("removing the one allowing rule fails the journey AT the SG step", /^Blocked\. At /.test(blocked) && /no inbound security group rule allows it/.test(blocked), blocked);

await close();
done("01-sg-authoring");
