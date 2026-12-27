// A local environment that runs, without Docker: the server's answers about it, its feed of traffic and the offers for a test.
// say() puts frames on the feed. A stream ends after each answer, as one that breaks, and the page opens it again by itself.
// feed.refuses is what the server says when it does not take a test.
const json = (body, status = 200) => (route) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
const sse = (event, all) => (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body: `retry: 60\n\n${all().map((d) => `event: ${event}\ndata: ${JSON.stringify(d)}\n\n`).join("")}` });

export const STARTED = "2026-01-01T00:00:00Z";
const at = (seconds) => new Date(Date.parse(STARTED) + seconds * 1000).toISOString();

export async function liveEnvironment(page, { nodes = [], offers }) {
  let seq = 0, queue = [];
  const sent = [], timeline = { generation: 1, status: "ready", pendingChanges: false, startedAt: STARTED, steps: [], notices: [], hasEnvironment: true, nodes: Object.fromEntries(nodes.map((id) => [id, { state: "ready" }])) };
  const view = { runnerAvailable: true, active: true, timeline }, feed = { answer: null, offers, refuses: "" };
  await page.route("**/local/check", json({ needs: [] }));
  await page.route("**/local/stream", sse("view", () => [view]));
  await page.route(/\/sessions\/[^/]+\/local$/, (route) => json(view)(route));
  await page.route("**/local/traffic", sse("frame", () => queue.splice(0)));
  await page.route("**/journeys/live*", async (route) => {
    if (route.request().method() === "GET") return json({ offers: feed.offers })(route);
    sent.push(route.request().postDataJSON());
    if (feed.refuses) return json({ error_code: "journeys_not_run", message: feed.refuses }, 422)(route);
    await json(await feed.answer)(route);
  });
  const say = (frame) => { seq += 1; queue.push({ seq, at: at(seq), ready: true, ...frame }); };
  say({ reset: true });
  return { say, sent, timeline, at, feed, seq: () => seq };
}
