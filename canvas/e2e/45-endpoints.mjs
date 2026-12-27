// A VPC endpoint is one question: which service should be reached privately? It can be asked from the library, from the
// settings of a VPC or subnet, and from an arrow to a service that nothing gets to. The server fills in the rest, one line
// says what that was, and Undo takes all of it back.
import { open, openAsProject, check, done, mode, drop, select, tool, fit, testDesign } from "./lib.mjs";

const { page, close } = await open();
const S3 = "s3", dialog = page.getByTestId("endpoint-dialog"), settings = page.locator(".inspector-panel"), offer = page.getByTestId("undo-offer");
const text = async (l) => (await l.innerText()).replace(/\s+/g, " ").trim();
const read = async () => {
  await tool(page, "canvas-json-toggle");
  const doc = JSON.parse(await page.locator("pre").innerText());
  await tool(page, "canvas-json-toggle");
  return doc;
};
const said = async () => (await offer.getAttribute("data-shown")) === "true" ? (await offer.innerText()).split("\n")[0].trim() : "";
const focused = () => page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName);
const marked = () => page.locator(".react-flow__node.selected").evaluateAll((all) => all.map((e) => e.dataset.id).join());
const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const box = (id) => card(id).boundingBox();
const ofService = (doc, id) => doc.nodes.filter((n) => n.service_id === id);
const leads = (doc, from, type) => doc.edges.filter((e) => e.from === from && e.type === type).map((e) => doc.nodes.find((n) => n.id === e.to).label).sort();
const onEdge = async (id, vpc) => { const [c, v] = [await box(id), await box(vpc)]; return Math.abs(c.y + c.height / 2 - v.y) < 3 && c.x >= v.x && c.x + c.width <= v.x + v.width; };

// A small shop: two private subnets, an app in one of them, a bucket and a queue. There is no way out of the VPC.
const rules = [{ direction: "egress", protocol: "tcp", from_port: 443, to_port: 443, cidr_blocks: ["0.0.0.0/0"] }];
const part = (id, type, service_id, label, more = {}) => ({ id, type, label, capability: {}, service_id, ...more });
const inside = (from, to) => ({ id: `${from}-in-${to}`, type: "contained_in", from, to });
const SHOP = { nodes: [
  part("network", "network_boundary", "aws_vpc", "Shop network", { cidr_block: "10.0.0.0/16" }),
  part("subnet-1", "network_boundary", "aws_subnet", "Private A", { cidr_block: "10.0.1.0/24", availability_zone: "eu-west-1a" }),
  part("subnet-2", "network_boundary", "aws_subnet", "Private B", { cidr_block: "10.0.2.0/24", availability_zone: "eu-west-1b" }),
  part("routes-1", "network_boundary", "aws_route_table", "Private routes"),
  part("group-1", "network_boundary", "aws_security_group", "App rules", { security_group_rules: rules }),
  part("server-1", "compute", "aws_instance", "Shop app"),
  part("bucket-1", "object_store", "aws_s3_bucket", "Pictures"),
  part("queue-1", "queue/stream", "aws_sqs_queue", "Jobs"),
], edges: [inside("subnet-1", "network"), inside("subnet-2", "network"), inside("server-1", "subnet-1"), ...["subnet-1", "subnet-2"].map((s) => ({ id: `${s}-routes`, type: "depends_on", from: s, to: "routes-1" })),
  { id: "group-of", type: "depends_on", from: "server-1", to: "group-1" },
  { id: "to-files", type: "reads/writes", purpose: "request", from: "server-1", to: "bucket-1" }, { id: "to-jobs", type: "routes_to", purpose: "request", from: "server-1", to: "queue-1" }] };
const openShop = (doc = SHOP) => openAsProject(page, doc);
await openShop();

// ---- from the library ----------------------------------------------------------------------------------------------------
const before = await read();
await page.getByLabel("Search AWS services").fill("endpoint");
const first = page.locator(".library-service").first();
check("a search for endpoint shows it first", (await text(first)).startsWith("VPC endpoint"), await text(first));
await first.focus();
await page.keyboard.press("Enter");
await dialog.waitFor();
check("it asks one question", await text(dialog.getByRole("heading", { level: 2 })) === "Which service should be reached privately?");
const listed = dialog.locator(".endpoint-services label");
await listed.first().waitFor();
check("the services of the design come first, and the first is chosen", (await listed.allInnerTexts()).slice(0, 2).map((t) => t.trim()).join() === "S3,SQS" && await listed.first().getByRole("radio").isChecked(), (await listed.allInnerTexts()).slice(0, 3).join());
const fills = dialog.getByTestId("endpoint-fills");
await fills.getByText("Filled in for you").waitFor();
check("S3 gets a gateway endpoint, with the reason and AWS's page", await dialog.getByRole("radio", { name: /^Gateway endpoint/ }).isChecked() && /AWS does not charge for it/.test(await text(dialog)) && await dialog.getByRole("link", { name: /AWS page/ }).count() === 1, await text(dialog));
check("and what is filled in is said before", await text(fills) === "Filled in for you: the route table Private routes and the DNS settings of Shop network that it needs.", await text(fills));
await dialog.getByRole("radio", { name: /^Interface endpoint/ }).check();
await fills.getByText("an address in").waitFor();
check("the other kind can be chosen, and brings along something else", /^Filled in for you: an address in Private A and Private B, a security group that lets Shop network in on port 443/.test(await text(fills)), await text(fills));
await page.keyboard.press("Escape");
check("Escape adds nothing, and the focus goes back", await dialog.count() === 0 && JSON.stringify(await read()) === JSON.stringify(before));

await first.focus();
await page.keyboard.press("Enter");
await dialog.getByLabel("Search services").fill("queue");
await fills.getByText("Filled in for you").waitFor();
check("a search finds a service by what people call it", await text(listed.first()) === "SQS" && await listed.first().getByRole("radio").isChecked(), (await listed.allInnerTexts()).join());
check("a service with one kind of endpoint asks for none", await dialog.getByRole("radio", { name: /endpoint/ }).count() === 0 && /^.*Interface endpoint\. It is an address/.test(await text(dialog)), await text(dialog));
await page.keyboard.press("Enter");
await dialog.waitFor({ state: "detached" });
await page.waitForTimeout(500);
let doc = await read();
let [queue] = ofService(doc, "aws_vpc_endpoint");
check("Enter adds it, and one line says what was filled in", (await said()).startsWith("VPC endpoint for SQS added to Shop network. Filled in: an address in Private A and Private B, a security group"), await said());
check("it has an address in one subnet per zone and a security group for the VPC", leads(doc, queue.id, "contained_in").join() === "Private A,Private B" && leads(doc, queue.id, "depends_on").length === 1
  && JSON.stringify(ofService(doc, "aws_security_group").find((n) => n.id !== "group-1").security_group_rules) === '[{"direction":"ingress","protocol":"tcp","from_port":443,"to_port":443,"cidr_blocks":["10.0.0.0/16"]}]');
check("private DNS is on, and so is what it needs of the VPC", queue.service_settings.private_dns_enabled === "true" && JSON.stringify(doc.nodes.find((n) => n.id === "network").service_settings) === '{"enable_dns_hostnames":"true","enable_dns_support":"true"}', JSON.stringify(queue));
check("the arrow still goes to the queue itself", doc.edges.some((e) => e.id === "to-jobs" && e.to === "queue-1"));
const [ea, eb, eq] = [await box("subnet-1"), await box("subnet-2"), await box(queue.id)];
check("its small card lies across both subnets", eq.x < ea.x + ea.width && eq.x + eq.width > eb.x && eq.y > ea.y && eq.y + eq.height <= ea.y + ea.height, JSON.stringify([ea, eb, eq]));
check("the card says what it is", await text(card(queue.id)) === "SQS, private Interface endpoint", await text(card(queue.id)));

// ---- its settings ----------------------------------------------------------------------------------------------------------
const endpoint = page.getByTestId("endpoint-settings");
await endpoint.getByText("Shop app uses it.").waitFor();
check("its settings are open, and say who uses it", true);
check("they ask in plain words", await endpoint.getByLabel("Which service is reached privately?").inputValue() === "aws_sqs_queue" && await endpoint.getByLabel("Private DNS").inputValue() === "true" && await endpoint.getByLabel("What it lets through").inputValue() === "");
check("and show its subnets and security group", await settings.getByTestId("configuration-subnets").locator(".resource-name").count() === 2 && await settings.getByTestId("configuration-security_groups").locator(".resource-name").count() === 1 && await settings.getByTestId("configuration-route_tables").count() === 0);
await endpoint.getByLabel("What it lets through").selectOption("own");
await endpoint.getByLabel("Policy, in JSON").fill("only reads");
await endpoint.getByText("This is not a policy in JSON").waitFor();
check("a policy that cannot be read says so at the field", await endpoint.getByLabel("Policy, in JSON").getAttribute("aria-invalid") === "true");
const POLICY = '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"sqs:*","Resource":"*"}]}';
await endpoint.getByLabel("Policy, in JSON").fill(POLICY);
await endpoint.getByText("This is not a policy in JSON").waitFor({ state: "detached" });
check("and one that can be read is in the design", ofService(await read(), "aws_vpc_endpoint")[0].service_settings.policy === POLICY);

// ---- another service, in the settings: everything it needs comes along ----------------------------------------------------
await endpoint.getByLabel("Which service is reached privately?").selectOption("aws_s3_bucket");
await settings.getByTestId("configuration-route_tables").waitFor();
await page.waitForTimeout(500);
doc = await read();
[queue] = ofService(doc, "aws_vpc_endpoint");
check("the kind, the route table and the name follow the service, and the policy of the other one goes", queue.service_settings.service_name === S3 && queue.service_settings.vpc_endpoint_type === "Gateway" && !queue.service_settings.policy
  && queue.label === "S3, private" && leads(doc, queue.id, "contained_in").join() === "Shop network" && leads(doc, queue.id, "depends_on").join() === "Private routes", JSON.stringify(queue));
check("its settings speak of the endpoint, not of a subnet", /The private network it is in\./.test(await text(settings)) && !/contains this subnet/.test(await text(settings)));
check("which is said", /policy was written for another service/.test(await said()), await said());
check("a gateway endpoint sits on the edge of its VPC", await onEdge(queue.id, "network"), JSON.stringify([await box(queue.id), await box("network")]));
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(400);
check("Undo gives back the service, its subnets and its policy", ofService(await read(), "aws_vpc_endpoint")[0].service_settings.policy === POLICY);

// ---- from an arrow that has no way out ---------------------------------------------------------------------------------------
await openShop();
const arrow = page.locator('.react-flow__edge[data-id="to-files"]');
await arrow.focus();
await page.keyboard.press("Enter");
const connection = page.locator(".connection-picker"), way = page.getByTestId("private-way");
await way.getByText("Filled in for you").waitFor();
check("the card of the arrow says that nothing gets there", (await text(way)).startsWith("Shop app has no way out to S3. With a VPC endpoint"), await text(way));
await way.getByRole("button", { name: "Reach S3 privately" }).click();
await connection.waitFor({ state: "detached" });
await page.waitForTimeout(500);
doc = await read();
let [door] = ofService(doc, "aws_vpc_endpoint");
check("one press puts the endpoint in", door.label === "S3, private" && (await said()).startsWith("VPC endpoint for S3 added to Shop network."), await said());
check("the arrow still goes to the bucket, and its settings stay closed", doc.edges.some((e) => e.id === "to-files" && e.to === "bucket-1") && !await settings.isVisible());
check("the card sits on the edge of the VPC", await onEdge(door.id, "network"));
await arrow.focus();
await page.keyboard.press("Enter");
await way.waitFor();
check("the arrow says where its calls go now, and offers nothing more", await text(way) === "Calls from Shop app to S3 go through the VPC endpoint (S3, private).", await text(way));
await page.keyboard.press("Escape");
await page.locator(".react-flow__pane").click({ position: { x: 8, y: 8 } });
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(400);
check("Cmd or Ctrl and Z takes all of it back", JSON.stringify(await read()) === JSON.stringify(before));

// ---- the same in the test ----------------------------------------------------------------------------------------------------
await testDesign(page);
const row = (id) => page.getByTestId(`connection-${id}`);
if (await row("to-files").getAttribute("data-open") !== "true") await row("to-files").locator(".test-row-head").click();
check("the test finds that nothing gets to the bucket", await row("to-files").getAttribute("data-status") === "blocked", await text(row("to-files")));
await row("to-files").getByRole("button", { name: "Reach S3 and SQS privately" }).click();
await page.getByTestId("connection-to-files").and(page.locator('[data-status="works"]')).waitFor();
check("beside the NAT gateway a private way is offered, for both calls, and one press repairs them and tests again", await row("to-jobs").getAttribute("data-status") === "works" && await page.locator(".react-flow__node", { hasText: ", private" }).count() === 2, await said());
if (await row("to-files").getAttribute("data-open") !== "true") await row("to-files").locator(".test-row-head").click();
check("and the test says that the call goes through it", /through the VPC endpoint \(S3, private\)/i.test(await text(row("to-files"))), await text(row("to-files")));
await offer.getByRole("button", { name: "Undo" }).click();
await page.getByTestId("connection-to-files").and(page.locator('[data-status="blocked"]')).waitFor();
check("Undo works here too, and the design is tested again", await said() === "");
if (await row("to-files").getAttribute("data-open") !== "true") await row("to-files").locator(".test-row-head").click();
await row("to-files").getByText("More about this", { exact: true }).click();
await row("to-files").getByRole("button", { name: "Change this arrow" }).click();
await way.getByRole("button", { name: "Choose the kind…" }).click();
await fills.getByText("Filled in for you").waitFor();
check("the kind can be chosen at the arrow, for the service of the arrow", await dialog.getByRole("radio", { name: "S3", exact: true }).isChecked());
await dialog.locator(".primary-action").click();
await dialog.waitFor({ state: "detached" });
await testDesign(page);
await page.getByTestId("connection-to-files").and(page.locator('[data-status="works"]')).waitFor();
await mode(page, "design");

// ---- from a VPC and a subnet ---------------------------------------------------------------------------------------------------
await select(page, "network");
const here = page.getByTestId("box-endpoints");
check("the VPC lists its endpoints", await here.getByRole("button", { name: "S3, private" }).count() === 1);
await here.getByRole("button", { name: "+ VPC endpoint" }).click();
await dialog.waitFor();
await fills.getByText("Filled in for you").waitFor();
check("what is private already is not offered first again", await listed.first().getByRole("radio").isChecked() && await text(listed.first()) === "SQS", await text(listed.first()));
await dialog.getByRole("radio", { name: "S3", exact: true }).check();
await fills.getByText("has everything it needs").waitFor();
check("a second one for the same service is not needed, and says so", await dialog.locator(".primary-action").isDisabled(), await text(fills));
await dialog.getByRole("button", { name: "Close" }).click();
await here.getByRole("button", { name: "S3, private" }).press("Enter");
await endpoint.waitFor();
check("one of the list opens with the keyboard, and the focus is in its settings", await focused() === "service-settings-title", await focused());
check("and it is the one that is marked in the drawing", await marked() === door.id, await marked());
await select(page, "subnet-2");
await here.getByRole("button", { name: "+ VPC endpoint" }).press("Enter");
await dialog.getByLabel("Search services").fill("zookeeper");
await dialog.getByText("Preflight knows no VPC endpoint for this.").waitFor();
check("a search that finds nothing says so, links AWS's own list, and adds nothing", await dialog.getByRole("link", { name: /Every service AWS has one for/ }).count() === 1 && await dialog.locator(".primary-action").isDisabled(), await text(dialog));
await dialog.getByLabel("Search services").fill("container registry");
await fills.getByText("Filled in for you").waitFor();
check("a service that needs two gets two", await dialog.locator(".primary-action").innerText() === "Reach ECR privately" && await dialog.locator(".endpoint-note").count() === 0, await text(fills));
await dialog.locator(".primary-action").press("Enter");
await page.waitForTimeout(500);
check("the button is gone with the settings of the subnet, so the focus is in those of the new one", await focused() === "service-settings-title", await focused());
const chosenNow = await marked();
doc = await read();
check("the new one is marked in the drawing, not the subnet it was asked from", chosenNow === ofService(doc, "aws_vpc_endpoint").find((n) => n.label.startsWith("ECR"))?.id, chosenNow);
check("both are in the design, and its way to S3 is there already", ofService(doc, "aws_vpc_endpoint").length === 3 && (await said()).startsWith("2 VPC endpoints for ECR added"), await said());

// ---- Arrange and Show network keep them where they belong ----------------------------------------------------------------------
await tool(page, "arrange-canvas");
await page.waitForTimeout(600);
[door] = ofService(doc, "aws_vpc_endpoint").filter((n) => n.label === "S3, private");
check("Arrange leaves the gateway endpoint on the edge", await onEdge(door.id, "network"));
await page.getByTestId("show-network").click();
await page.waitForTimeout(500);
check("without the network the endpoints are not on the drawing", await card(door.id).count() === 0);
await page.getByTestId("show-network").click();
await page.waitForTimeout(500);
check("and with it they are back on the edge", await onEdge(door.id, "network"));

// ---- instead of a NAT gateway ---------------------------------------------------------------------------------------------------
const NAT = { nodes: [...SHOP.nodes.map((n) => n.id === "routes-1" ? { ...n, routes: [{ destination_cidr: "0.0.0.0/0", target: "nat-1" }] } : n),
  part("gateway-1", "network_boundary", "aws_internet_gateway", "Internet gateway"), part("nat-1", "network_boundary", "aws_nat_gateway", "NAT gateway A"),
  part("subnet-3", "network_boundary", "aws_subnet", "Public A", { cidr_block: "10.0.3.0/24", availability_zone: "eu-west-1a" }),
  part("routes-2", "network_boundary", "aws_route_table", "Public routes", { routes: [{ destination_cidr: "0.0.0.0/0", target: "gateway-1" }] })],
edges: [...SHOP.edges, inside("gateway-1", "network"), inside("subnet-3", "network"), inside("nat-1", "subnet-3"), { id: "public-routes", type: "depends_on", from: "subnet-3", to: "routes-2" }] };
await openShop(NAT);
await arrow.focus();
await page.keyboard.press("Enter");
await way.waitFor();
check("with a NAT gateway the arrow says that its calls go out there, and the private way waits to be asked for", await text(way) === "Calls from Shop app to S3 go out through NAT gateway A. Reach S3 privately instead" && !await way.getByRole("button").first().isVisible(), await text(way));
await way.locator("summary").click();
await way.getByRole("button", { name: "Reach S3 privately" }).click();
await connection.waitFor({ state: "detached" });
await arrow.focus();
await page.keyboard.press("Enter");
await way.getByText("go through the VPC endpoint (S3, private)").waitFor();
check("one press, and the calls no longer use the NAT gateway", !/NAT/.test(await text(way)));
await page.keyboard.press("Escape");

// ---- what AWS would refuse, and what keeps the calls out: the card says it, and one press puts it right ---------------------------
const endpointOf = (id, label, settings) => part(id, "network_boundary", "aws_vpc_endpoint", label, { service_settings: settings });
const wrong = (nodes, edges) => ({ nodes: [...SHOP.nodes.map((n) => n.id === "network" ? { ...n, service_settings: { enable_dns_support: "true", enable_dns_hostnames: "true" } } : n), ...nodes], edges: [...SHOP.edges, ...edges] });
await openShop(wrong([part("other", "network_boundary", "aws_vpc", "Other network", { cidr_block: "10.9.0.0/16" }), endpointOf("door", "S3, private", { service_name: "s3", vpc_endpoint_type: "Gateway" })],
  [inside("door", "other"), { id: "door-routes", type: "depends_on", from: "door", to: "routes-1" }]));
await card("door").getByText("AWS refuses this").waitFor();
await arrow.focus();
await page.keyboard.press("Enter");
await way.waitFor();
check("an endpoint in another VPC is no way, and the arrow does not say it is", !/go through the VPC endpoint/.test(await text(way)), await text(way));
await page.keyboard.press("Escape");
await select(page, "door");
await endpoint.getByRole("button", { name: "Put it right" }).waitFor();
check("its settings say what AWS refuses, by the name on the drawing", /^AWS refuses it: the route table Private routes is in another VPC\./.test(await text(endpoint.locator(".endpoint-state"))), await text(endpoint.locator(".endpoint-state")));
await endpoint.getByRole("button", { name: "Put it right" }).press("Enter");
await endpoint.getByText("Shop app uses it.").waitFor();
check("the focus stays in the settings", await focused() === "service-settings-title", await focused());
doc = await read();
check("one press moves it to the VPC of its route table", leads(doc, "door", "contained_in").join() === "Shop network" && leads(doc, "door", "depends_on").join() === "Private routes" && !/refuses/.test(await text(card("door"))), await text(card("door")));
await offer.getByRole("button", { name: "Undo" }).click();
await card("door").getByText("AWS refuses this").waitFor();
check("Undo gives back what was there", leads(await read(), "door", "contained_in").join() === "Other network");

const twice = ["first", "second"].map((id) => endpointOf(id, `SQS, ${id}`, { service_name: "sqs", vpc_endpoint_type: "Interface", private_dns_enabled: "true" }));
await openShop(wrong([...twice, part("group-2", "network_boundary", "aws_security_group", "Endpoint rules", { security_group_rules: [{ direction: "ingress", protocol: "tcp", from_port: 443, to_port: 443, cidr_blocks: ["10.0.0.0/16"] }] })],
  twice.flatMap(({ id }) => [inside(id, "subnet-1"), { id: `${id}-rules`, type: "depends_on", from: id, to: "group-2" }])));
await card("second").getByText("AWS refuses this").waitFor();
await select(page, "second");
await endpoint.getByText("AWS allows only one of them").waitFor();
check("two that take the same calls: each names the other, and which one goes is for the engineer", /SQS, first takes the same calls/.test(await text(endpoint)) && await endpoint.getByRole("button", { name: "Put it right" }).count() === 0, await text(endpoint.locator(".endpoint-state")));

// ---- ECR in a design without a way to S3: its layers come from there, so that endpoint comes along ----------------------------------
await openShop({ nodes: [...SHOP.nodes, part("images-1", "object_store", "aws_ecr_repository", "Images")], edges: [...SHOP.edges, { id: "to-images", type: "reads/writes", purpose: "request", from: "server-1", to: "images-1" }] });
await page.locator('.react-flow__edge[data-id="to-images"]').focus();
await page.keyboard.press("Enter");
await way.getByRole("button", { name: "Reach ECR privately" }).click();
await connection.waitFor({ state: "detached" });
await page.waitForTimeout(500);
doc = await read();
check("ECR brings the endpoint for S3 along, and says why", ofService(doc, "aws_vpc_endpoint").length === 3 && /S3/.test(await said()), await said());
await page.locator('.react-flow__edge[data-id="to-images"]').focus();
await page.keyboard.press("Enter");
await way.getByText("go through the VPC endpoints").waitFor();
check("and the arrow names all of them", /ECR/.test(await text(way)) && /S3, private/.test(await text(way)), await text(way));
await page.keyboard.press("Escape");

// ---- on a drawing without a VPC, and one that is dropped on a subnet -------------------------------------------------------------
await openAsProject(page);
const place = async (x, y) => { // the drop opens a question, so nothing is on the drawing yet
  await page.locator(".canvas-stage").evaluate((stage, item) => {
    const rect = stage.getBoundingClientRect(), data = new DataTransfer();
    data.setData("application/preflight-node-type", "network_boundary");
    data.setData("application/preflight-service-id", "aws_vpc_endpoint");
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer: data, clientX: rect.x + item.x, clientY: rect.y + item.y }));
  }, { x, y });
  await dialog.waitFor();
};
await place(400, 300);
check("with nothing in the design nothing is chosen, and nothing can be added yet", await dialog.locator(".primary-action").isDisabled() && await dialog.getByRole("radio", { checked: true }).count() === 0);
await dialog.getByRole("radio", { name: "SQS", exact: true }).check();
await fills.getByText("The design has no VPC. Draw one and put the endpoint on it.").waitFor();
await dialog.locator(".primary-action").click();
await page.waitForTimeout(500);
doc = await read();
check("it can be added all the same, and says what it lacks", doc.nodes.length === 1 && await text(card(doc.nodes[0].id)) === "SQS, private Interface endpoint Not finished yet" && /It is in no subnet yet/.test(await text(endpoint)), await text(endpoint));
const lonely = doc.nodes[0].id;
const vpc = await drop(page, "network_boundary", "aws_vpc", 60, 420);
const stage = await page.locator(".canvas-stage").boundingBox(), inVPC = await box(vpc);
const subnet = await drop(page, "network_boundary", "aws_subnet", inVPC.x - stage.x + 40, inVPC.y - stage.y + 60);
await select(page, subnet);
const range = settings.getByLabel("Address range", { exact: true });
for (let i = 0; i < 100 && !(await range.inputValue()); i++) await page.waitForTimeout(100); // it comes with an answer of the server
check("the subnet has a range from the server, so nobody types one for the endpoint", /^10\.0\.\d+\.0\/24$/.test(await range.inputValue()), await range.inputValue());
await fit(page);
await select(page, lonely);
await endpoint.getByRole("button", { name: "Fill in the rest" }).click();
await settings.getByTestId("configuration-subnets").locator(".resource-name").waitFor();
await page.waitForTimeout(500);
doc = await read();
check("the rest is filled in once there is a network", leads(doc, lonely, "contained_in").length === 1 && leads(doc, lonely, "depends_on").length === 1 && doc.edges.some((e) => e.from === lonely && e.to === subnet) && doc.nodes.some((n) => n.id === vpc), JSON.stringify(doc.edges));

await close();
done("45-endpoints");
