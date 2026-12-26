import { open, check, done, tool } from "./lib.mjs";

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
check("a box without an app says nothing about apps on the drawing", await node.getByTestId("app-link-badge").count() === 0);
await node.click();
const panel = page.getByTestId("app-link-panel");
check("the inspector offers the app-code panel, and says that nothing is wrong", await panel.isVisible() && (await panel.innerText()).includes("No app linked"));
await tool(page, "canvas-json-toggle");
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
// PC-168: the contract (canvas.schema.json 1.7.0) now carries the link. The document holds the
// repo and the token variable's NAME, in wire form, and nothing UI-only.
const linkedDoc = JSON.parse(await page.locator("pre").innerText());
const linkedNode = linkedDoc.nodes[0];
check("the link is in the canvas document in the contract's shape", JSON.stringify(linkedNode.app_link) === JSON.stringify({ source: { kind: "github", repo: "owner/name", token_env: "GITHUB_TOKEN" }, dockerfile: "Dockerfile" }));
check("no UI-only or build state leaks into the document", !("appLink" in linkedNode) && !("appBuild" in linkedNode) && !JSON.stringify(linkedDoc).includes("tokenEnv"));
await page.screenshot({ path: "/tmp/preflight-app-link.png" });

await page.setViewportSize({ width: 600, height: 800 });
await page.waitForTimeout(200);
check("the panel is reachable on a small screen", await panel.isVisible());
await panel.getByRole("button", { name: "Unlink" }).click();
check("unlinking returns to the neutral state", await node.getByTestId("app-link-badge").count() === 0 && await panel.getByTestId("app-link-state").getAttribute("data-state") === "unlinked");
check("unlinking removes the link from the document again", (await page.locator("pre").innerText()) === before);
await close();
done("18-app-link");
