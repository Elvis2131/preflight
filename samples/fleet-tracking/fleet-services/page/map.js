// The live map. It asks the fleet API every second and draws what comes back. No map service and no library: the vehicles are
// drawn on a plain grid, and their trails show the streets they drove. Text goes in with textContent only, never as HTML.
"use strict";

const $ = (id) => document.getElementById(id);
const SVG = "http://www.w3.org/2000/svg";
const METRES_PER_DEGREE = 111_320;

const seen = { now: 0, streamAgo: null, actions: {}, vehicles: [], alerts: [], trips: [], detail: null };
const away = { alerts: true, trips: true }; // the lists that could not be read the last time
const refused = new Map(); // vehicle -> why its last command was not taken
let chosen = null;
let heardAt = 0;

function element(name, attributes = {}, ...inside) {
  const made = name.startsWith("svg:") ? document.createElementNS(SVG, name.slice(4)) : document.createElement(name);
  for (const [key, value] of Object.entries(attributes)) made.setAttribute(key, value);
  made.append(...inside);
  return made;
}

async function ask(path, body) {
  const request = { signal: AbortSignal.timeout(8000) };
  if (body) Object.assign(request, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const answer = await fetch(path, request);
  const said = await answer.json();
  if (!answer.ok) throw new Error(said.error);
  return said;
}

// --- Words ---------------------------------------------------------------------------------------------------------------

const clock = (ms) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const kmh = (speed) => `${Math.round(speed)} km/h`;
const count = (n, one, many = one + "s") => `${n} ${n === 1 ? one : many}`;

function ago(ms) {
  const seconds = Math.max(0, Math.round((seen.now - ms) / 1000));
  if (seconds < 60) return `${seconds} s ago`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)} h ago`;
  return `${Math.floor(seconds / 86_400)} d ago`;
}

function duration(ms) {
  const minutes = Math.floor(ms / 60_000);
  return minutes < 1 ? `${Math.round(ms / 1000)} s` : minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

function measured(alert) {
  if (alert.type === "Harsh braking") return `${Math.round(alert.from_kmh)} to ${kmh(alert.to_kmh)} in ${alert.seconds.toFixed(1)} s`;
  return `${kmh(alert.speed_kmh)}, ${Math.round(alert.limit_kmh)} allowed`;
}

function commandState(command) {
  switch (command.state) {
    case "waiting": return "Waiting for the command sender";
    case "sent": return "Sent, no answer yet";
    case "answered": return `The vehicle answered: ${command.result} (after ${duration(Math.max(0, command.answered_at - command.issued_at))})`;
    default: return "The vehicle did not answer in time";
  }
}

// --- The map -------------------------------------------------------------------------------------------------------------

// Where the middle of the map is, and how many pixels a metre takes. While "all" is on, the map follows the vehicles.
const view = { lat: 0, lon: 0, zoom: 0.05, all: true, set: false };

const size = () => $("map").getBoundingClientRect();
const lonScale = () => Math.cos((view.lat * Math.PI) / 180);

function place(lat, lon) {
  const { width, height } = size();
  return [width / 2 + (lon - view.lon) * METRES_PER_DEGREE * lonScale() * view.zoom, height / 2 - (lat - view.lat) * METRES_PER_DEGREE * view.zoom];
}

function showAll(force) {
  const points = seen.vehicles.flatMap((v) => [[v.lat, v.lon], ...v.trail.map((point) => point.slice(1))]);
  if (!points.length) return;
  const { width, height } = size();
  const lats = points.map((p) => p[0]);
  const lons = points.map((p) => p[1]);
  const [north, south, west, east] = [Math.max(...lats), Math.min(...lats), Math.min(...lons), Math.max(...lons)];
  const inside = (lat, lon) => { const [x, y] = place(lat, lon); return x > 20 && y > 20 && x < width - 20 && y < height - 20; };
  if (!force && view.set && inside(north, west) && inside(south, east)) return; // a map that moves all the time is hard to read
  view.lat = (north + south) / 2;
  view.lon = (west + east) / 2;
  const high = Math.max((north - south) * METRES_PER_DEGREE, 800);
  const wide = Math.max((east - west) * METRES_PER_DEGREE * lonScale(), 800);
  view.zoom = Math.min((width - 140) / wide, (height - 110) / high);
  view.set = true;
}

function round(metres) { // 1, 2 or 5 with zeros
  const ten = 10 ** Math.floor(Math.log10(metres));
  return [1, 2, 5, 10].map((n) => n * ten).find((n) => n >= metres);
}

function drawGrid() {
  const { width, height } = size();
  const metres = round(60 / view.zoom);
  const step = metres * view.zoom;
  // The lines stay with the ground when the map is moved.
  const [x0, y0] = place(0, 0);
  const lines = [];
  for (let x = ((x0 % step) + step) % step; x < width; x += step) lines.push(element("svg:line", { x1: x, x2: x, y1: 0, y2: height }));
  for (let y = ((y0 % step) + step) % step; y < height; y += step) lines.push(element("svg:line", { y1: y, y2: y, x1: 0, x2: width }));
  $("grid").replaceChildren(...lines);
  $("scale-bar").style.width = `${step}px`;
  $("scale-text").textContent = metres >= 1000 ? `${metres / 1000} km` : `${metres} m`;
}

function drawTrails() {
  $("trails").replaceChildren(...seen.vehicles.filter((v) => v.trail.length > 1).map((v) => {
    let path = "";
    let before = null;
    for (const [at, lat, lon] of v.trail) {
      const [x, y] = place(lat, lon);
      // A line across a long gap, or to a place no car can have reached by then, would run through houses.
      const seconds = before && (at - before.at) / 1000;
      const near = before && seconds < 20 && Math.hypot(x - before.x, y - before.y) / view.zoom < 70 * seconds + 50;
      path += `${near ? "L" : "M"}${x.toFixed(1)} ${y.toFixed(1)}`;
      before = { at, x, y };
    }
    return element("svg:path", { d: path, class: v.vehicle === chosen ? "chosen" : "" });
  }));
}

function drawAlerts() {
  $("marks").replaceChildren(...seen.alerts.filter((a) => seen.now - a.at < 120_000).map((a) => {
    const [cx, cy] = place(a.lat, a.lon);
    return element("svg:circle", { cx, cy, r: 7 }, element("svg:title", {}, `${a.type}, ${a.vehicle}, ${clock(a.at)}`));
  }));
}

const drawn = new Map(); // vehicle -> its group in the map

function drawVehicles() {
  for (const v of seen.vehicles) {
    let group = drawn.get(v.vehicle);
    if (!group) {
      group = element("svg:g", { tabindex: 0, role: "button" }, element("svg:title"), element("svg:circle", { class: "ring", r: 17 }), element("svg:path", { class: "shape" }), element("svg:text", { x: 13, y: 4 }, v.vehicle));
      group.addEventListener("click", () => choose(v.vehicle));
      group.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); choose(v.vehicle); } });
      drawn.set(v.vehicle, group);
      $("vehicles").append(group);
    }
    const parked = v.state === "parked";
    group.setAttribute("class", `vehicle ${v.state.replace(" ", "-")}${v.vehicle === chosen ? " chosen" : ""}`);
    group.setAttribute("aria-label", `${v.vehicle}, ${v.state}`);
    group.querySelector("title").textContent = `${v.vehicle}: ${v.state}, ${kmh(v.speed_kmh)}, ${ago(v.at)}`;
    const shape = group.querySelector(".shape");
    shape.setAttribute("d", parked ? "M-5-5h10v10h-10z" : "M0-10L7 8 0 4.5-7 8z");
    shape.setAttribute("transform", `rotate(${parked ? 0 : v.heading})`);
    const [x, y] = place(v.lat, v.lon);
    group.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)`;
  }
}

function drawMap(still) {
  $("map").classList.toggle("still", Boolean(still)); // the vehicles glide when they drive, not when the map is moved
  drawGrid();
  drawTrails();
  drawAlerts();
  drawVehicles();
  $("map-empty").hidden = seen.vehicles.length > 0;
}

function zoomBy(factor, x = size().width / 2, y = size().height / 2) {
  const { width, height } = size();
  const zoom = Math.min(5, Math.max(0.0005, view.zoom * factor));
  const moved = 1 / view.zoom - 1 / zoom; // what is under the pointer stays there
  view.lon += ((x - width / 2) * moved) / (METRES_PER_DEGREE * lonScale());
  view.lat -= ((y - height / 2) * moved) / METRES_PER_DEGREE;
  Object.assign(view, { zoom, all: false });
  drawMap(true);
}

$("closer").addEventListener("click", () => zoomBy(1.6));
$("further").addEventListener("click", () => zoomBy(1 / 1.6));
$("all").addEventListener("click", () => { view.all = true; showAll(true); drawMap(true); });
$("map").addEventListener("wheel", (e) => {
  e.preventDefault();
  const { left, top } = size();
  zoomBy(Math.exp(-e.deltaY / 400), e.clientX - left, e.clientY - top);
}, { passive: false });
$("map").addEventListener("pointerdown", (down) => {
  let [x, y] = [down.clientX, down.clientY];
  const move = (e) => {
    if (!$("map").classList.contains("moving") && Math.hypot(e.clientX - x, e.clientY - y) < 4) return; // a click, not a drag
    $("map").classList.add("moving");
    view.lon -= (e.clientX - x) / (METRES_PER_DEGREE * lonScale() * view.zoom);
    view.lat += (e.clientY - y) / (METRES_PER_DEGREE * view.zoom);
    view.all = false;
    [x, y] = [e.clientX, e.clientY];
    drawMap(true);
  };
  const up = () => { $("map").classList.remove("moving"); removeEventListener("pointermove", move); removeEventListener("pointerup", up); removeEventListener("pointercancel", up); };
  addEventListener("pointermove", move);
  addEventListener("pointerup", up);
  addEventListener("pointercancel", up);
});
addEventListener("resize", () => { if (view.all) showAll(true); drawMap(true); });

// --- The lists -----------------------------------------------------------------------------------------------------------

function row(dot, title, more, end) {
  return element("li", {}, element("span", { class: `dot ${dot}` }), element("span", { class: "what" }, title, element("span", { class: "more" }, more)), element("span", { class: "end" }, end));
}

function fill(id, rows, none) {
  $(id).replaceChildren(...(rows.length ? rows : [element("li", { class: "none" }, away[id] ? "The table does not answer yet." : none)]));
}

function drawSummary() {
  const having = (state) => seen.vehicles.filter((v) => v.state === state).length;
  const parts = [count(seen.vehicles.length, "vehicle"), `${having("driving") + having("standing")} on the road`, `${having("parked")} parked`];
  if (having("no signal")) parts.push(`${having("no signal")} without a signal`);
  $("summary").textContent = seen.vehicles.length ? parts.join(", ") : "";
}

function drawList() {
  const list = $("list");
  const focused = list.contains(document.activeElement) ? document.activeElement.dataset.vehicle : null;
  list.replaceChildren(...seen.vehicles.map((v) => {
    const button = element("button", { type: "button", "aria-pressed": v.vehicle === chosen, "data-vehicle": v.vehicle }, element("span", { class: `dot ${v.state.replace(" ", "-")}` }), v.vehicle, element("span", { class: "end" }, v.state === "driving" ? kmh(v.speed_kmh) : v.state));
    button.addEventListener("click", () => choose(v.vehicle));
    return element("li", {}, button);
  }));
  if (focused) list.querySelector(`[data-vehicle="${CSS.escape(focused)}"]`)?.focus();
}

function drawChosen() {
  const v = seen.detail;
  $("chosen").hidden = !v;
  $("hint").hidden = Boolean(v);
  $("hint").textContent = seen.vehicles.length ? "Choose a vehicle to send it a command." : "None yet.";
  if (!v) return;
  $("chosen-name").textContent = v.vehicle;
  const trip = seen.trips.find((t) => t.vehicle === v.vehicle && t.state === "under way");
  const facts = [["State", v.state === "driving" ? `driving, ${kmh(v.speed_kmh)}` : v.state], ["Last heard", ago(v.at)], ["Trip", trip ? `since ${clock(trip.started_at)}, ${trip.distance_km} km` : "none"]];
  $("chosen-facts").replaceChildren(...facts.flatMap(([name, value]) => [element("dt", {}, name), element("dd", {}, value)]));
  if ($("actions").childElementCount !== Object.keys(seen.actions).length) {
    $("actions").replaceChildren(...Object.entries(seen.actions).map(([action, words]) => {
      const button = element("button", { type: "button", "data-action": action }, words);
      button.addEventListener("click", () => command(action, button));
      return button;
    }));
  }
  const commands = v.commands.map((c) => element("li", {}, seen.actions[c.action] ?? c.action, element("span", { class: `state ${c.state.replace(" ", "-")}` }, commandState(c))));
  const why = refused.get(v.vehicle);
  if (why) commands.unshift(element("li", {}, "The command was not taken", element("span", { class: "state failed" }, why)));
  $("commands").replaceChildren(...commands);
}

function drawRows() {
  fill("alerts", seen.alerts.slice(0, 20).map((a) => row("alert", `${a.type}, ${a.vehicle}`, `${measured(a)}${a.state === "sent" ? "" : ". People are being told"}`, clock(a.at))), "Nothing happened yet.");
  fill("trips", seen.trips.slice(0, 20).map((t) => {
    const way = t.state === "under way";
    const more = [`${t.distance_km} km in ${duration((way ? seen.now : t.ended_at) - t.started_at)}`, `at most ${kmh(t.max_speed_kmh)}`];
    if (t.harsh_brakings) more.push(count(t.harsh_brakings, "harsh braking"));
    if (t.speedings) more.push(`${count(t.speedings, "time")} too fast`);
    return row(way ? "" : "parked", t.vehicle, more.join(", "), way ? "under way" : clock(t.started_at));
  }), "No trip was found yet.");
}

// --- What people do ------------------------------------------------------------------------------------------------------

async function choose(vehicle) {
  chosen = chosen === vehicle ? null : vehicle;
  seen.detail = null;
  await askForDetail().catch(() => {});
  drawEverything();
}

async function command(action, button) {
  const vehicle = chosen;
  button.disabled = true;
  try {
    await ask(`/vehicles/${encodeURIComponent(vehicle)}/commands`, { action });
    refused.delete(vehicle);
  } catch (error) {
    refused.set(vehicle, error.message);
  }
  await askForDetail().catch(() => {});
  drawChosen();
  button.disabled = false;
}

// --- Asking --------------------------------------------------------------------------------------------------------------

async function askForDetail() {
  const vehicle = chosen;
  const detail = vehicle ? (await ask(`/vehicles/${encodeURIComponent(vehicle)}`)).vehicle : null;
  if (vehicle === chosen) seen.detail = detail;
}

async function askForPositions() {
  const answer = await ask("/vehicles");
  Object.assign(seen, { now: answer.now, streamAgo: answer.stream_answered_seconds_ago, actions: answer.actions, vehicles: answer.vehicles });
  heardAt = Date.now();
  await askForDetail();
}

async function askForTables() {
  const [trips, alerts] = await Promise.allSettled([ask("/trips"), ask("/alerts")]);
  Object.assign(away, { trips: trips.status === "rejected", alerts: alerts.status === "rejected" });
  if (!away.trips) seen.trips = trips.value.trips;
  if (!away.alerts) seen.alerts = alerts.value.alerts;
}

function drawEverything() {
  if (view.all) showAll(false);
  drawMap();
  drawSummary();
  drawList();
  drawChosen();
  drawRows();
}

function drawStatus() {
  let lost = "";
  if (!heardAt) lost = "No answer from the fleet services";
  else if (Date.now() - heardAt > 5000) lost = `No answer from the fleet services since ${clock(heardAt)}`;
  else if (seen.streamAgo === null || seen.streamAgo > 20) lost = "The stream does not answer. These positions may be old";
  $("status").className = lost ? "lost" : "live";
  $("status").textContent = lost || "Live";
}

async function every(milliseconds, work) {
  for (;;) {
    if (!document.hidden) {
      await work().catch(() => {});
      drawEverything();
      drawStatus();
    }
    await new Promise((resolve) => setTimeout(resolve, milliseconds));
  }
}

every(1000, askForPositions);
every(4000, askForTables);
