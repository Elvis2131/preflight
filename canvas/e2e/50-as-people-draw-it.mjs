// Two things people draw that Preflight had no answer to.
//
// First: a call through a VPC endpoint, drawn the way AWS's own pictures show it: app -> endpoint -> S3. Both arrows are
// about one call and get its answer. When the call takes another way it says which, and one press sends it through the
// endpoint. Second: a service in the subnets of two VPCs, after somebody dragged one of its subnets away. AWS takes the
// subnets of one VPC, and only a person knows which.
import { API, UI, open, project, check, done, mode, connect, fit, select, testDesign, checkOnePath } from "./lib.mjs";

const { page, close } = await open();
const [width, height] = (process.env.E2E_SIZE ?? "1440x900").split("x").map(Number);
await page.setViewportSize({ width, height });
const shot = async (name) => { if (process.env.E2E_SHOTS) { await page.waitForTimeout(400); await page.screenshot({ path: `${process.env.E2E_SHOTS}/50-${name}-${width}-${process.env.E2E_THEME ?? "light"}.png` }); } };
const words = async (l) => (await l.innerText()).replace(/\s+/g, " ").trim();
const goTo = async (canvas) => { await page.goto(`${UI}/#/project/${await project({ canvas, view: { network: true } })}`); await page.getByTestId("project-menu").waitFor(); await page.waitForTimeout(1200); await fit(page); };
// The design as it is saved, in every step of the app.
const read = async () => {
  await page.waitForTimeout(600); // what was just done is not "Saving…" yet
  await page.locator('[data-testid="save-state"][data-state="saved"]').waitFor();
  return (await (await fetch(`${API}/projects/${page.url().split("/").at(-1)}`)).json()).content.canvas;
};

const part = (id, type, service_id, label, more = {}) => ({ id, type, label, capability: {}, service_id, ...more });
const net = (id, label, more = {}) => part(id, "network_boundary", "aws_vpc", label, more);
const subnet = (id, label, cidr_block, zone) => part(id, "network_boundary", "aws_subnet", label, { cidr_block, availability_zone: `eu-west-1${zone}` });
const inside = (from, to) => ({ id: `${from}-in-${to}`, type: "contained_in", from, to });
const uses = (from, to) => ({ id: `${from}-uses-${to}`, type: "depends_on", from, to });
const call = (from, to) => ({ id: `${from}-to-${to}`, type: "routes_to", from, to });
const group = (id, label, ...rules) => part(id, "network_boundary", "aws_security_group", label, { security_group_rules: rules.map(([direction, from_port, to_port]) => ({ direction, protocol: "tcp", from_port, to_port, cidr_blocks: ["0.0.0.0/0"] })) });
const gateway = (id, label) => part(id, "network_boundary", "aws_internet_gateway", label);
const routes = (id, label, target) => part(id, "network_boundary", "aws_route_table", label, target ? { routes: [{ destination_cidr: "0.0.0.0/0", target }] } : {});

const row = (id) => page.getByTestId(`connection-${id}`);
const answer = (id) => words(row(id).locator(".test-row-head"));
const why = async (id) => { if (await row(id).getAttribute("data-open") !== "true") await row(id).locator(".test-row-head").click(); return words(row(id).locator(".test-row-body")); };
const headline = () => words(page.getByTestId("test-headline"));
const fixes = page.getByTestId("test-to-fix").locator("> li");
// Presses a repair in the results. The design is tested again after it.
const repair = async (scope, name) => {
  const tested = page.waitForResponse((r) => r.url().endsWith("/test"));
  await scope.getByRole("button", { name, exact: true }).click();
  await tested;
  await page.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
  await page.waitForTimeout(500);
};

// ---- a call through a VPC endpoint -----------------------------------------------------------------------------------------
const names = { enable_dns_hostnames: "true", enable_dns_support: "true" };
const endpoint = (label, settings) => part("endpoint-1", "network_boundary", "aws_vpc_endpoint", label, { service_settings: settings });
const forS3 = endpoint("S3, private", { service_name: "s3", vpc_endpoint_type: "Gateway" });
const shop = (parts, edges) => ({ nodes: [net("shop-vpc", "Shop network", { cidr_block: "10.0.0.0/16", service_settings: names }), subnet("private-a", "Private A", "10.0.1.0/24", "a"), routes("private-routes", "Private routes"),
  group("app-rules", "App rules", ["egress", 443, 443]), part("app", "compute", "aws_instance", "Shop app"), part("pictures", "object_store", "aws_s3_bucket", "Pictures"), ...parts],
  edges: [inside("private-a", "shop-vpc"), inside("app", "private-a"), uses("private-a", "private-routes"), uses("app", "app-rules"), ...edges] });
const through = [call("app", "endpoint-1"), call("endpoint-1", "pictures")];

await goTo(shop([forS3, part("site", "dns", "aws_route53_record", "Shop site")], [inside("endpoint-1", "shop-vpc"), uses("endpoint-1", "private-routes"), call("site", "app")]));
await connect(page, "app", "endpoint-1");
await page.waitForTimeout(400);
await shot("half");
await testDesign(page);
check("half a call says in one sentence which arrow is missing", /Draw an arrow/.test(await words(fixes.first())) && !/works/i.test(await headline()), await words(fixes.first()));
await mode(page, "design");
await connect(page, "endpoint-1", "pictures");
await testDesign(page);
const ids = (await read()).edges.filter((e) => [e.from, e.to].includes("endpoint-1") && e.type === "routes_to").map((e) => e.id);
check("drawn as app, endpoint and bucket, both arrows work", ids.length === 2 && (await Promise.all(ids.map(answer))).every((t) => t.endsWith("Works")) && /^Works/.test(await headline()), `${await headline()}: ${await Promise.all(ids.map(answer))}`);
const said = [await why(ids[0]), await why(ids[1])];
check("and each says that the call goes through the endpoint", said.every((t) => t.includes("Shop app") && /through the VPC endpoint \(S3, private\)/.test(t)), said.join(" / "));
await shot("through");
await checkOnePath(page);
await page.getByTestId("flow-start").selectOption("app");
await page.getByTestId("flow-end").selectOption("pictures");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
await page.getByTestId("traffic-packet").first().waitFor();
const path = await words(page.getByTestId("flow-trace-panel"));
check("the path from the app to the bucket is one call that works, through the endpoint by its name", /Works/.test(await words(page.getByTestId("flow-verdict"))) && /through the VPC endpoint \(S3, private\)/.test(path), path);
const lit = await page.locator(".react-flow__edge").evaluateAll((all) => all.filter((e) => e.querySelector('[data-testid="traffic-packet"]')).map((e) => e.dataset.id));
check("and its traffic runs along the two arrows that are drawn", lit.length > 0 && lit.every((id) => ids.includes(id)), lit.join());
await shot("played");

// The same call drawn directly as well does not contradict them.
await goTo(shop([forS3], [inside("endpoint-1", "shop-vpc"), uses("endpoint-1", "private-routes"), ...through, call("app", "pictures")]));
await testDesign(page);
check("the same call drawn directly as well has the same answer", (await Promise.all(["app-to-endpoint-1", "endpoint-1-to-pictures", "app-to-pictures"].map(answer))).every((t) => t.endsWith("Works")), await words(page.getByTestId("test-connections")));

// A NAT gateway takes the call past the endpoint, which is only in the route table of the public subnet.
const withNAT = shop([forS3, subnet("public-a", "Public A", "10.0.2.0/24", "a"), gateway("internet", "Internet gateway"), routes("public-routes", "Public routes", "internet"), part("nat", "network_boundary", "aws_nat_gateway", "NAT gateway")],
  [inside("endpoint-1", "shop-vpc"), uses("endpoint-1", "public-routes"), inside("public-a", "shop-vpc"), uses("public-a", "public-routes"), inside("internet", "shop-vpc"), inside("nat", "public-a"), ...through]);
withNAT.nodes.find((n) => n.id === "private-routes").routes = [{ destination_cidr: "0.0.0.0/0", target: "nat" }];
await goTo(withNAT);
await testDesign(page);
const past = await why("app-to-endpoint-1");
check("a call that works another way says which way, and that it does not go through the endpoint", (await answer("app-to-endpoint-1")).endsWith("Works") && /NAT gateway/.test(past) && /does not go through S3, private/.test(past), past);
await shot("past");
await repair(row("app-to-endpoint-1"), "Put it right");
const now = await why("app-to-endpoint-1");
check("one press sends it through the endpoint", /through the VPC endpoint \(S3, private\)/.test(now) && !/does not go through/.test(now), now);

// An endpoint for another service.
await goTo(shop([endpoint("SQS, private", { service_name: "sqs", vpc_endpoint_type: "Interface", private_dns_enabled: "true" }), group("endpoint-rules", "Endpoint rules", ["ingress", 443, 443])],
  [inside("endpoint-1", "private-a"), uses("endpoint-1", "endpoint-rules"), ...through]));
await testDesign(page);
check("an endpoint for another service is something to fix, in the names on the drawing", await fixes.count() === 1 && (await words(fixes.first())).startsWith("SQS, private is not the way to Pictures"), await words(page.getByTestId("test-to-fix")));
await shot("wrong");
await repair(fixes.first(), "Make it an endpoint for S3");
check("one press makes it one for S3, and the call works", /^Works/.test(await headline()) && (await answer("app-to-endpoint-1")).endsWith("Works"), await headline());

// An endpoint just drawn, with nothing chosen: what stands behind it says what it is for.
await goTo(shop([part("endpoint-1", "network_boundary", "aws_vpc_endpoint", "VPC endpoint")], [inside("endpoint-1", "shop-vpc"), ...through]));
await testDesign(page);
await repair(fixes.first(), "Make it an endpoint for S3");
check("an endpoint that does not say what it is for is made one for the service behind it", /^Works/.test(await headline()) && /through the VPC endpoint/.test(await why("app-to-endpoint-1")), `${await headline()}: ${await why("app-to-endpoint-1")}`);

// The answer drawn back does not make the call unclear.
await goTo(shop([forS3], [inside("endpoint-1", "shop-vpc"), uses("endpoint-1", "private-routes"), ...through, call("endpoint-1", "app")]));
await testDesign(page);
check("with the answer drawn back, the call still works, and one sentence says what the third arrow lacks", (await Promise.all(["app-to-endpoint-1", "endpoint-1-to-pictures"].map(answer))).every((t) => t.endsWith("Works"))
  && await fixes.count() === 1 && /No traffic is drawn from a service other than Shop app to S3, private\./.test(await words(fixes.first())), await words(page.getByTestId("test-results")));

// Two callers and two buckets: nobody can tell who sends to which.
await goTo(shop([forS3, part("reports", "compute", "aws_instance", "Reports"), part("archive", "object_store", "aws_s3_bucket", "Archive")],
  [inside("endpoint-1", "shop-vpc"), uses("endpoint-1", "private-routes"), inside("reports", "private-a"), uses("reports", "app-rules"), ...through, call("reports", "endpoint-1"), call("endpoint-1", "archive")]));
await testDesign(page);
check("in doubt it asks for the arrow it needs, once", await fixes.count() === 1 && /do not say which sends to which\. Draw an arrow straight from each of them/.test(await words(fixes.first())), await words(page.getByTestId("test-to-fix")));
await shot("doubt");

// ---- a service in two VPCs -------------------------------------------------------------------------------------------------------
const TWO = { nodes: [net("shop", "Shop network", { cidr_block: "10.0.0.0/16" }), net("data", "Data network", { cidr_block: "10.1.0.0/16" }), gateway("shop-gateway", "Shop gateway"), gateway("data-gateway", "Data gateway"),
  routes("shop-routes", "Shop routes", "shop-gateway"), routes("data-routes", "Data routes", "data-gateway"), subnet("shop-a", "Public A", "10.0.0.0/24", "a"), subnet("shop-b", "Public B", "10.0.1.0/24", "b"), subnet("data-a", "Reports A", "10.1.0.0/24", "a"),
  group("entry-rules", "Entry rules", ["ingress", 443, 443], ["egress", 1, 65535]), group("app-rules", "App rules", ["ingress", 1, 65535], ["egress", 1, 65535]),
  part("entry", "load_balancer", "aws_lb", "Entry", { sizing: { load_balancer_type: "application" } }), part("app", "compute", "aws_instance", "Shop app"), part("both", "compute", "aws_instance", "Reports")],
  edges: [inside("shop-gateway", "shop"), inside("data-gateway", "data"), inside("shop-a", "shop"), inside("shop-b", "shop"), inside("data-a", "data"), uses("shop-a", "shop-routes"), uses("shop-b", "shop-routes"), uses("data-a", "data-routes"),
    inside("entry", "shop-a"), inside("entry", "shop-b"), uses("entry", "entry-rules"), inside("app", "shop-a"), uses("app", "app-rules"), inside("both", "data-a"), uses("both", "app-rules"), call("entry", "app")] };
const box = (id) => page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox();
const marked = () => page.getByTestId("part-mark").evaluateAll((all) => Object.fromEntries(all.map((m) => [m.closest(".react-flow__node").dataset.id, m.getAttribute("aria-label")])));
const placesOf = (doc, id) => doc.edges.filter((e) => e.type === "contained_in" && e.from === id).map((e) => e.to).sort();
const offer = page.getByTestId("undo-offer"), settings = page.locator(".inspector-panel"), problem = settings.getByTestId("part-problem");
// Nothing lies on anything it is not in, and every subnet lies in its VPC.
const untidy = async () => {
  const doc = await read(), drawn = {}, wrong = [];
  for (const n of doc.nodes) if (await page.locator(`.react-flow__node[data-id="${n.id}"]`).count()) drawn[n.id] = await box(n.id);
  const kind = (id) => ({ aws_vpc: "vpc", aws_subnet: "subnet" })[doc.nodes.find((n) => n.id === id).service_id] ?? "card", all = Object.keys(drawn);
  const meet = (a, b) => a.x < b.x + b.width - 1 && b.x < a.x + a.width - 1 && a.y < b.y + b.height - 1 && b.y < a.y + a.height - 1;
  for (const [i, a] of all.entries()) for (const b of all.slice(i + 1)) {
    const joined = placesOf(doc, a).includes(b) || placesOf(doc, b).includes(a) || kind(a) !== kind(b) && [kind(a), kind(b)].includes("vpc");
    if (!joined && meet(drawn[a], drawn[b])) wrong.push(`${a} lies on ${b}`);
  }
  for (const id of all.filter((n) => kind(n) === "subnet")) for (const vpc of placesOf(doc, id)) {
    const s = drawn[id], v = drawn[vpc];
    if (s.x < v.x - 1 || s.y < v.y - 1 || s.x + s.width > v.x + v.width + 1 || s.y + s.height > v.y + v.height + 1) wrong.push(`${id} sticks out of ${vpc}`);
  }
  return wrong.join(", ");
};
const dragInto = async (id, vpc) => {
  const from = await box(id), to = await box(vpc), grip = { x: 30, y: from.height - 12 };
  await page.mouse.move(from.x + grip.x, from.y + grip.y);
  await page.mouse.down();
  await page.mouse.move(from.x + grip.x + 8, from.y + grip.y + 8, { steps: 4 });
  await page.mouse.move(to.x + 40 + grip.x, to.y + 60 + grip.y, { steps: 20 });
  await page.mouse.up();
};

await goTo(TWO);
check("before, nothing is wrong", Object.keys(await marked()).length === 0, JSON.stringify(await marked()));
await dragInto("shop-b", "data");
const mark = page.locator('.react-flow__node[data-id="entry"] [data-testid="part-mark"]');
await mark.waitFor({ timeout: 4000 }).catch(() => {});
check("when one of its two subnets is dragged into another VPC, the load balancer has a mark at once", (await marked()).entry === "To fix: Entry stands in Shop network and Data network", JSON.stringify(await marked()));
check("a server in one subnet has none", !("both" in await marked()) && !("app" in await marked()));
await fit(page);
await select(page, "entry");
await problem.first().waitFor();
const asked = await words(problem.first());
check("its settings say why, with AWS's page and a button for each VPC", /All its subnets have to be in one VPC\./.test(asked) && await problem.first().getByRole("link", { name: /AWS page/ }).count() === 1
  && (await problem.first().getByRole("button").allInnerTexts()).join() === "Keep Entry in Shop network only,Keep Entry in Data network only", asked);
check("and what each of them does, also to its connection", /Keep Entry in Data network only: .*Its connection with Shop app then crosses to another VPC\./.test(asked) && !/Shop network only: [^:]*another VPC/.test(asked), asked);
await shot("two-vpcs");
const shared = JSON.stringify(await read());
await problem.first().getByRole("button", { name: "Keep Entry in Shop network only" }).click();
await mark.waitFor({ state: "detached" });
await page.waitForTimeout(900);
const kept = await read(), stands = placesOf(kept, "entry");
check("one press keeps it in the VPC of its app, and draws the second zone it needs there", stands.length === 2 && stands.includes("shop-a") && !stands.includes("shop-b") && stands.every((s) => placesOf(kept, s).join() === "shop"), stands.join());
check("the line says so, and tells the two subnets of one name apart", /Entry leaves Public B in Data network\./.test(await words(offer)), await words(offer));
await settings.getByLabel("Close service settings").click();
await fit(page);
check("the drawing stays tidy", await untidy() === "", await untidy());
await shot("kept");
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(700);
check("Undo takes all of it back", JSON.stringify(await read()) === shared);

// In the test: both buttons, no "Fix all" while it is a guess, and an end where everything works.
await testDesign(page);
const choice = fixes.filter({ hasText: "Entry stands in Shop network and Data network" });
check("the test shows both buttons too, and does not choose by itself", (await choice.locator(".button-row > button").allInnerTexts()).join() === "Keep Entry in Shop network only,Keep Entry in Data network only" && await page.getByRole("button", { name: /^Fix all/ }).count() === 0, await words(page.getByTestId("test-results")));
await shot("two-vpcs-tested");
await repair(choice, "Keep Entry in Shop network only");
await repair(fixes.first(), "Give Public B its own range");
check("two presses, and everything works", /^(Everything works|Works)/.test(await headline()) && (await answer("entry-to-app")).endsWith("Works"), await headline());
await mode(page, "design");
await fit(page);
check("and is still tidy", await untidy() === "", await untidy());

// An instance may have network interfaces in the subnets of two VPCs, so nothing is claimed about one.
const onBoth = structuredClone(TWO);
onBoth.edges.push(inside("both", "shop-b"));
await goTo(onBoth);
await page.waitForTimeout(800);
check("a server in the subnets of two VPCs has no mark", Object.keys(await marked()).length === 0, JSON.stringify(await marked()));

await close();
done("50-as-people-draw-it");
