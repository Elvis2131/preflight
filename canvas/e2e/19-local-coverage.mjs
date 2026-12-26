import { open, check, done } from "./lib.mjs";

// PC-178: the palette and the inspector say how much of a service the local lab can
// actually exercise, using the server's answer from the provider registry — never an
// invented badge.
const { page, close } = await open();
const library = page.getByTestId("service-palette");
const search = page.getByRole("textbox", { name: "Search AWS services" });

await search.fill("SQS");
const sqs = library.locator('[data-service="aws_sqs_queue"]');
check("the palette offers SQS", await sqs.isVisible());
check("SQS is badged as running locally, in words", (await sqs.getByTestId("local-coverage-badge").innerText()) === "Runs locally");
check("SQS carries the registry's level on the badge", (await sqs.getByTestId("local-coverage-badge").getAttribute("data-coverage")) === "real_backend");

await search.fill("EC2");
const ec2 = library.locator('[data-service="aws_instance"]');
check("the badge of EC2 says that it is set up locally but does not run", (await ec2.getByTestId("local-coverage-badge").innerText()) === "Set up locally, not run");
check("the tooltip says configured, not that it worked", ((await ec2.getByTestId("local-coverage-badge").getAttribute("title")) ?? "").includes("not that it worked"));

await search.fill("Bedrock");
const directory = library.locator('[data-service="aws_service:bedrock"]');
check("a directory-only service carries no invented badge", (await directory.isVisible()) && (await directory.getByTestId("local-coverage-badge").count()) === 0);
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
check("the inspector explains local coverage for a queue", (await note.innerText()).includes("Runs locally") && (await note.innerText()).includes("real requests can go through it"));

await drop("compute", "aws_instance", 420);
await page.locator(".react-flow__node-golden").nth(1).waitFor();
await page.locator(".react-flow__node-golden").nth(1).dispatchEvent("click");
check("the inspector says a configuration-only service was configured, not proven", (await note.innerText()).includes("not that it worked"));
await page.screenshot({ path: "/tmp/preflight-local-coverage.png" });
await close();
done("19-local-coverage");
