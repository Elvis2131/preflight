// Exercise service authoring and toolbar controls against the real app and API.
import { open, check, done, loadTemplate, tool } from "./lib.mjs";

const { page, close } = await open();
const library = page.getByTestId("service-palette");
check("all core headings are non-draggable", await library.locator("[data-component]").evaluateAll((els) => els.length === 11 && els.every((e) => !e.draggable)));
check("only AWS service cards are draggable", await library.locator('[draggable="true"]').evaluateAll((els) => els.length > 250 && els.every((e) => e.hasAttribute("data-service"))));
check("every service has an official AWS icon", await library.locator("[data-service]").evaluateAll((els) => els.every((e) => e.querySelector('img[data-testid="aws-icon"]') && !e.querySelector('[data-testid="service-mark"]'))));
const iconFailures = await library.evaluate(async (el) => {
  const urls = [...new Set(Array.from(el.querySelectorAll("img")).map((img) => img.src))];
  const failed = [];
  for (let i = 0; i < urls.length; i += 12) {
    const batch = await Promise.all(urls.slice(i, i + 12).map(async (url) => ({ url, response: await fetch(url) })));
    for (const { url, response } of batch) if (!response.ok || !(await response.text()).includes("<svg")) failed.push(url);
  }
  return failed;
});
check("all palette icons load as SVGs from the app", iconFailures.length === 0, iconFailures.join(", "));
check("category fallback icons identify themselves in the tooltip", await library.locator('img[data-icon-kind="category"]').evaluateAll((els) => els.length > 0 && els.every((e) => e.title.includes("no dedicated icon"))));
await library.locator('[data-component="dns"]').click();
check("DNS opens as a section with draggable AWS services", await library.locator('[data-service="aws_route53_record"]').isVisible());
await library.locator('[data-component="dns"]').click();

const search = page.getByRole("textbox", { name: "Search AWS services" });
await search.fill("EC2");
check("search finds EC2 under Compute", await library.locator('[data-group="compute"] [data-service="aws_instance"]').isVisible());
check("EC2 uses its own official service icon", (await library.locator('[data-service="aws_instance"] img').getAttribute("src")).endsWith("Arch_Amazon-EC2_48.svg"));
await search.fill("Bedrock");
check("search opens supporting categories to reveal matching services", await library.locator('[data-service="aws_service:bedrock"]').isVisible());
await search.fill("DevOps Agent");
check("a renamed service is found under its old name", (await library.locator('[data-service="aws_service:devops-agent"]').innerText()).includes("AWS Ops Agent"));
await search.fill("App Mesh");
const mesh = library.locator('[data-service="aws_appmesh_mesh"]');
const meshNote = mesh.locator("xpath=following-sibling::*[1]");
check("a service that AWS has ended is still found, and says so with the page", await mesh.isVisible() && (await meshNote.innerText()).startsWith("AWS ended this service on September 30, 2026.")
  && (await meshNote.locator("a").getAttribute("href")).startsWith("https://docs.aws.amazon.com/"));
check("a screen reader hears it with the service", await mesh.evaluate((el) => document.getElementById(el.getAttribute("aria-describedby"))?.textContent) === "AWS ended this service on September 30, 2026.");
await search.fill("no-such-aws-service");
check("search explains an empty result", await page.getByText("No service matches.").isVisible());
await search.press("Enter");
check("and Enter adds nothing then", await page.locator(".react-flow__node-golden").count() === 0);
await search.fill("");
await search.press("Enter");
check("nor without a word", await page.locator(".react-flow__node-golden").count() === 0);
const tops = await page.locator(".service-library").evaluate((el) => [["search", '[data-testid="library-search"]'], ["groups", '[data-testid="service-palette"]'], ["templates", '[data-testid="template-picker"]'], ["counts", '[data-testid="library-coverage"]']].map(([what, at]) => [what, el.querySelector(at).getBoundingClientRect().top]).sort((a, b) => a[1] - b[1]).map(([what]) => what).join());
check("what is used most stands first: the search, the services, then the templates and the numbers", tops === "search,groups,templates,counts", tops);
await search.fill("load balancer");
check("the line under the search says what Enter adds", (await page.locator(".library-drag-hint").innerText()) === "Press Enter to add Elastic Load Balancing, or click the one you want.", await page.locator(".library-drag-hint").innerText());
await search.press("Enter");
await page.locator('.react-flow__node-golden:has([data-service-id="aws_lb"])').waitFor();
check("Enter adds it, and the next word can be typed at once", await search.evaluate((el) => el === document.activeElement && el.selectionStart === 0 && el.selectionEnd === el.value.length));
await page.locator(".react-flow__node-golden").first().focus(); // it is chosen, and Enter would go to its settings
await page.keyboard.press("Delete");
await page.locator(".react-flow__node-golden").waitFor({ state: "detached" });
await search.fill("");

check("what AWS has ended stands after the services that go on", await library.locator('[data-ended="true"]').evaluateAll((notes) => notes.length >= 6 && notes.every((n) => {
  const after = [...n.parentElement.children].slice([...n.parentElement.children].indexOf(n) + 1).filter((el) => el.hasAttribute("data-service"));
  return after.every((el) => el.nextElementSibling?.getAttribute("data-ended") === "true");
})));

const drop = async (nodeType, serviceID, offset) => {
  await page.locator(".canvas-stage").evaluate((stage, { nodeType, serviceID, offset }) => {
    const rect = stage.getBoundingClientRect();
    const dataTransfer = new DataTransfer();
    dataTransfer.setData("application/preflight-node-type", nodeType);
    if (serviceID) dataTransfer.setData("application/preflight-service-id", serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer, clientX: rect.x + offset, clientY: rect.y + 180 }));
  }, { nodeType, serviceID, offset });
};
await drop("dns", "", 160);
check("dropping a core type without an AWS service creates nothing", await page.locator(".react-flow__node-golden").count() === 0);
await drop("compute", "aws_instance", 180);
await page.locator('.react-flow__node-golden').first().waitFor();
check("new AWS services can be placed on the canvas", await page.locator(".react-flow__node-golden").count() === 1);
check("the service icon is carried onto the canvas", (await page.locator('.react-flow__node-golden img').first().getAttribute("src")).endsWith("Arch_Amazon-EC2_48.svg"));
await page.locator('.react-flow__node-golden').first().dispatchEvent("click");
const limits = page.getByText("Preflight does not know yet how this service behaves when something fails.", { exact: false });
check("EC2 traffic is checked, so it is not said to have no checks of its own", await limits.count() === 0);
await drop("external_dependency", "aws_service:bedrock", 360);
await page.locator('.react-flow__node-golden').nth(1).dispatchEvent("click");
check("a service with no backend model explains its assessment limits", await limits.isVisible());
await drop("external_dependency", "aws_service:workmail", 540);
const mail = page.locator('.react-flow__node-golden').nth(2);
check("a placed service says that AWS ends it", (await mail.getByTestId("service-availability").innerText()).startsWith("AWS ends this service on March 31, 2027."));
await mail.dispatchEvent("click");
const mailNote = page.getByTestId("service-availability-note");
check("its settings say the rest, with the pages", (await mailNote.innerText()).includes("AWS ends this service on March 31, 2027. It takes no new customers.") && await mailNote.locator("a").first().isVisible());
await page.screenshot({ path: "/tmp/preflight-ended-service.png" });
await tool(page, "canvas-json-toggle");
const document = JSON.parse(await page.locator("pre").innerText());
check("real provider identities are preserved", document.nodes.some((n) => n.service_id === "aws_instance"));
check("a service Preflight only names still says which service it is", document.nodes.some((n) => n.label === "Amazon Bedrock" && n.type === "external_dependency" && n.service_id === "aws_service:bedrock"));
await tool(page, "canvas-json-toggle");

// The hint above the drawing says it while it is the next thing to do, and the line below it otherwise.
const guides = `${await page.getByTestId("next-step").innerText()} ${await page.locator("#connection-guide").innerText()}`;
check("connection type is chosen after drawing, without a global preset", await page.getByTestId("connection-type").count() === 0 && guides.split("Drag from a dot on one service to another to draw an arrow.").length === 2, guides);
const toolbar = page.getByRole("toolbar", { name: "Architecture tools" });
check("the expanded Infrastructure view is removed", await page.getByTestId("infrastructure-toggle").count() === 0);
await tool(page, "open-workload");
check("Traffic and limits opens from More", await page.locator(".workload-panel").count() === 1);
await page.getByLabel("Close traffic and limits").click();
check("and closes", await page.locator(".workload-panel").count() === 0);

await loadTemplate(page, "three-tier-vpc");
check("the template picker loads the main services in a clean architecture view", await page.locator('.react-flow__node-golden').count() === 5 && await page.locator('.react-flow__node[data-id="aws_lb.web"]').count() === 1, JSON.stringify(await page.locator('.react-flow__node-golden').evaluateAll((els) => els.map((el) => el.getAttribute("data-id")))));
await page.setViewportSize({ width: 1024, height: 800 });
check("the toolbar fits the smallest supported desktop width", await toolbar.evaluate((el) => el.scrollWidth <= el.clientWidth));
await toolbar.getByRole("button", { name: "Test design" }).click();
await page.getByTestId("test-headline").waitFor();
check("Test design opens the step Test with the results and the design preserved", await page.locator('[data-mode="simulate"]').getAttribute("aria-current") === "step" && await page.locator('.react-flow__node-golden').count() === 5);
check("authoring controls are hidden during simulation", await page.getByTestId("connection-type").count() === 0);

await close();
done("06-service-library-and-toolbar");
