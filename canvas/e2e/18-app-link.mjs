import { open, check, done } from "./lib.mjs";

// PC-168 UI half: linking a compute/container box to a Dockerfile (UI-side only; the
// canvas contract does not carry the link yet, so the document must stay unchanged).
const { page, close } = await open();
await page.locator(".canvas-stage").evaluate((stage) => {
  const rect = stage.getBoundingClientRect();
  const data = new DataTransfer();
  data.setData("application/preflight-node-type", "container_workload");
  data.setData("application/preflight-service-id", "aws_eks_cluster");
  stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer: data, clientX: rect.x + 220, clientY: rect.y + 200 }));
});
await page.waitForTimeout(400);
const node = page.locator(".react-flow__node").first();
check("an unlinked box says 'No app attached' and is not an error", (await node.getByTestId("app-link-badge").innerText()).includes("No app attached"));
await node.click();
const panel = page.getByTestId("app-link-panel");
check("the inspector offers the app-code panel", await panel.isVisible());
await page.getByTestId("canvas-json-toggle").click();
const before = await page.locator("pre").innerText();

await panel.getByRole("button", { name: "Link GitHub repo" }).click();
await page.getByLabel("Repository").fill("https://x:ghp_abcdefghijklmnop1234@github.com/o/r");
await panel.getByRole("button", { name: "Link app" }).click();
check("a token pasted into the repo URL is refused", (await panel.innerText()).includes("Remove the token"));
await page.getByLabel("Repository").fill("owner/name");
await page.getByLabel(/Token variable/).fill("GITHUB_TOKEN");
await panel.getByRole("button", { name: "Link app" }).click();
check("a valid GitHub link is saved and shown", (await panel.getByTestId("app-link-summary").innerText()).includes("owner/name"));
check("the node shows the linked state", (await node.getByTestId("app-link-badge").getAttribute("data-state")) === "linked");
check("the link does not leak into the canvas document", (await page.locator("pre").innerText()) === before);
await page.screenshot({ path: "/tmp/preflight-app-link.png" });

await page.setViewportSize({ width: 600, height: 800 });
await page.waitForTimeout(200);
check("the panel is reachable on a small screen", await panel.isVisible());
await panel.getByRole("button", { name: "Unlink" }).click();
check("unlinking returns to the neutral state", (await node.getByTestId("app-link-badge").getAttribute("data-state")) === "unlinked");
await close();
done();
