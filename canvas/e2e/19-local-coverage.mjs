import { open, check, done } from "./lib.mjs";

// PC-178: the settings of a service say how much of it the local lab can actually exercise,
// using the server's answer from the provider registry, never an invented one. The library
// does not say it: it is no reason to draw a service or not.
const { page, close } = await open();
const library = page.getByTestId("service-palette");
const search = page.getByRole("textbox", { name: "Search AWS services" });

await search.fill("SQS");
const sqs = library.locator('[data-service="aws_sqs_queue"]');
check("the palette offers SQS", await sqs.isVisible());
check("with its name and nothing else", (await sqs.innerText()).trim() === "Amazon SQS" && await library.getByTestId("local-coverage-badge").count() === 0, await sqs.innerText());
await search.fill("");

const drop = async (nodeType, serviceID, offset) => {
  await page.locator(".canvas-stage").evaluate((stage, { nodeType, serviceID, offset }) => {
    const rect = stage.getBoundingClientRect();
    const dataTransfer = new DataTransfer();
    dataTransfer.setData("application/preflight-node-type", nodeType);
    dataTransfer.setData("application/preflight-service-id", serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer, clientX: rect.x + offset, clientY: rect.y + 180 }));
  }, { nodeType, serviceID, offset });
};
await drop("queue/stream", "aws_sqs_queue", 200);
await page.locator(".react-flow__node-golden").first().waitFor();
await page.locator(".react-flow__node-golden").first().dispatchEvent("click");
const note = page.getByTestId("local-coverage-note");
check("the settings carry the registry's level", (await note.getByTestId("local-coverage-badge").getAttribute("data-coverage")) === "real_backend");
check("the inspector explains local coverage for a queue", (await note.innerText()).includes("Runs locally") && (await note.innerText()).includes("real requests can go through it"));

await drop("compute", "aws_instance", 420);
await page.locator(".react-flow__node-golden").nth(1).waitFor();
await page.locator(".react-flow__node-golden").nth(1).dispatchEvent("click");
check("the inspector says a configuration-only service was configured, not proven", (await note.innerText()).includes("Set up locally, not run") && (await note.innerText()).includes("not that it worked"));
await drop("external_dependency", "aws_service:bedrock", 640);
await page.locator(".react-flow__node-golden").nth(2).waitFor();
await page.locator(".react-flow__node-golden").nth(2).dispatchEvent("click");
await page.locator(".inspector-panel", { hasText: "Amazon Bedrock" }).waitFor();
check("a directory-only service carries no invented answer", await note.count() === 0);
await page.screenshot({ path: "/tmp/preflight-local-coverage.png" });
await close();
done("19-local-coverage");
