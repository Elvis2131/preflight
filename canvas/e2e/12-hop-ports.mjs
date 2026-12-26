// PC-152: the Workload form authors a port per step. A step's port override reaches the real
// engine: pointing one hop at a port its security group does not admit blocks the journey at
// that hop with the server's own reason; clearing the override falls back to the journey's
// default port and the journey flows again. Also: the compliance option names v4.0.1.
import { open, check, done, mode, loadTemplate, baseline, flowOf, openWorkload, lastStepPort } from "./lib.mjs";

const { page, close } = await open();
await loadTemplate(page, "three-tier-vpc");
await mode(page, "design");
const panels = (await openWorkload(page, "traffic")).locator("summary", { hasText: "Steps and ports" });
check("every traffic path offers a 'Steps and ports' section", await panels.count() >= 3, String(await panels.count()));
await openWorkload(page, "targets");
check("PCI option is labelled v4.0.1", await page.locator("text=PCI DSS v4.0.1").count() > 0);

await mode(page, "simulate");
await baseline(page);
check("baseline: api flows end to end", (await flowOf(page, "api")) === "Works");

await mode(page, "design");
await (await lastStepPort(page, "api")).fill("2222");
await mode(page, "simulate");
await baseline(page);
const blocked = await flowOf(page, "api");
check("a hop port its SG does not admit blocks the journey", /^Blocked\. At /.test(blocked), blocked);

await mode(page, "design");
await (await lastStepPort(page, "api")).fill("");
await mode(page, "simulate");
await baseline(page);
check("clearing the override restores the journey default and it flows", (await flowOf(page, "api")) === "Works", await flowOf(page, "api"));

await close();
done("12-hop-ports");
