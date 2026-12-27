# Canvas (PC-85)

## Local development and appearance

Start the current backend from the repository root with `go run ./cmd/assessd`,
then run `npm run dev` in `canvas/`. The frontend defaults to port 8080 for the
backend. For a different port, put `VITE_ASSESSD_URL=http://localhost:8091` in
`canvas/.env.local` and start the backend with `PREFLIGHT_ASSESSD_PORT=8091`.
Restart Vite after changing its environment. Use the current backend source:
older running binaries can answer `/healthz` while returning 404 for `/templates`
and `/catalog/services`. Template failures now show an explanation and a retry.

**Switch to dark mode** is in the menu under the project's name, and a moon/sun button
on the pages without a drawing. The first visit follows the system theme; an explicit choice persists in local
storage. Theme changes preserve the active canvas, form values and simulation.

Drag-and-drop architecture authoring canvas — PC-84's epic, PC-85's own shell-only
scope. React + TypeScript + Vite + `@xyflow/react` 12 (the confirmed library choice
per PC-85's own Card, validated earlier against the aws-resilience-simulator reference
implementation — studied for design, never vendored, per ADR-004's own vendor-vs-port
reasoning).

## Projects

A project is a design with a name that the server keeps. Its id is the id of its session, so tests, reports, scenarios
and accepted warnings belong to it. The address says where you are (`src/route.ts`): `#/` lists the projects, `#/new`
makes one, `#/project/<id>` is one, and a reload stays there.

- **New project** asks for a name and a region. The range of addresses is filled in, and the server says at the field
  how much room it has or what is wrong with it (`POST /projects/check`). It starts with a ready-made network (`POST
  /canvas/starter-network`), nothing, a template, or a file. Name, region, range, description, importance and owner are
  asked here only; later they are under **Project details**, in the menu under the project's name.
- **Another region** in Project details says what is drawn in the old one, and moves it to the same letters unless you
  leave it (`POST /canvas/move-region`). It can be undone.
- **Everything saves by itself** (`src/projectSaver.ts`, `src/useProjectSaving.ts`), a second after the last change. What
  is not on the server yet is also kept in this browser, so a reload, a crash or a server that is away loses nothing: the
  bar says "Not saved, trying again" and goes on trying. The copy goes when the server has it. A link to an app that
  looks as if it held a password is kept in neither place, and the project says so.
- **A save says which revision it was made from.** Another window has saved one since: nothing is written over. This
  window says so and offers to load that version, or to keep its own as a new project.
- **A project that was deleted elsewhere** can be saved as a new one, also after a reload when this browser has work on it.
- What is stored is in `src/projectContent.ts`: the drawing with every place and size in both views, the workload, and
  what is typed but not finished. Fields this version does not know are stored back as they were.
- **Save as file** and **Open a file** hold the same. A file becomes a project of its own. Files of earlier versions open
  too; what they do not say is asked.
- Clearing, deleting and replacing a design can be undone until the next edit. Deleting a project cannot.
- Sessions of agents, and those from before there were projects, stay in the database and are not listed.

Browser coverage: `e2e/46-projects.mjs`.

## Connections

Point at a service, drag from the dot on any of its sides and let go anywhere on the
other service, or choose it under **Connect to** in Service settings. A connection that
works, as the server says, is drawn at once, as traffic in general; its card has the other
meanings. A card asks first when the server has something to say: there is no documented way,
it is not supported, it could not be checked, it carries no traffic, or both ends are the same
kind of database and it may be a copy of the data. The server's suggestions come first there, each
with its reason; the rest is under **More types**. Choosing one draws the connection; Escape,
Cancel or clicking outside discards it. Pending connections never enter the saved
design. Nothing is ever refused: a connection without a documented way can be drawn,
and carries the warning.

Arrows show where data flows. In Draw each arrow shows the server's answer
(`POST /canvas/derive`): nothing when it makes sense, otherwise "No documented way",
"Not supported", or a "?" when it could not be checked. When the server does not
answer, every arrow says so and the line under the canvas offers Retry. That line also
counts the arrows that need a look; a click goes to the next one.

The canvas picks the line itself (`src/arrowRoutes.ts`): an arrow leaves and arrives at
the sides that face each other, keeps apart from other arrows, goes around services
and the names of boxes, and stays 12 pixels off the border of a box where there is room,
so that it never reads as part of one. Which dot it was drawn from makes no difference and is not saved.
An arrow that only says "Routes traffic to", "Reads / writes data" or "Requests" shows
its words on hover, focus and selection; events, logs, copies, administration and sign-in
always show theirs.

Click a connection to open its card: why, what it needs, the settings that would change
the answer, the AWS pages with the date they were read, and the type and purpose. A
warning can be accepted with a name and a reason, for a design that was tested. It stays
a warning. A "Not supported" cannot be accepted. Drawing the same connection again opens
its card instead of adding a duplicate.

The words for every status are in `src/connectionWords.ts`. The browser never works out
an answer.

## Buttons

Everything that can be pressed is one kind of button in two sizes: 36 px high in the toolbar, in dialogs and beside a
field, 28 px in panels, cards and on the drawing. The numbers are tokens in `src/theme.css` (`--button-…`), the rules are
in `src/buttons.css`, and no other file gives a button a height or a padding.

| Write | For |
|---|---|
| `<button>` | An action |
| `className="primary-action"` | The one thing to do here, at most one in a panel |
| `className="danger-action"` | It removes or breaks something |
| `className="quiet-action"` | One of many in a card or a list |
| `className="icon-action"` | Only a sign, on a square. It needs an `aria-label` |
| `className="row-action"` | A whole row that is pressed |
| `<div className="button-row">` | Buttons next to each other, the most useful first. A `<details>` in it opens under the row |
| `<PageLink href about>` | A page outside Preflight. It stays a link, looks like a small button, and says that it opens a new tab |
| `<details><summary>` | More to read. It is a small button with a chevron by itself |

`buttons.css` is imported before `index.css`, so a component can still place or stretch a button. The exported report
(HTML and PDF) keeps ordinary links, because it is read as a document.

`e2e/43-buttons` measures every button on every screen that `e2e/screens.mjs` walks past. A new screen, dialog or error
state belongs in that walk.

## The network on the drawing

Where a service lies is where it runs. Drop it on a subnet and it is in that subnet, lay it
across two and it is in both, drag it out and it is in none. A subnet dropped on a VPC
belongs to it. During the drag the box that will take the service says so ("Into App
zone A"); afterwards one line says what happened, with Undo, and Cmd or Ctrl and Z does
the same. A drop that changes no place says nothing. The arrow keys move a selected service
by 1, with Shift by 10, and **Subnets** and **VPC** in its settings say the same as the
drawing and move the card.

- A service is in a box when at least a third of its card lies on it. Two subnets of one VPC
  can stand further apart than that allows: a card that bridges the space between them, with
  about the same on each, is in both. Between two VPCs it never is.
- A service in two subnets is one card over both, whether it was dropped there, chosen in the
  settings or moved with them. It lies in the space between two that stand side by side, and
  over the border between two that stand one above the other, where the name of the lower one
  stands below the card. That goes up to 196 pixels apart. In subnets that are further apart or
  not next to each other, and in three or more, the card stands beside them in the VPC and
  names them.
- A saved design with a card outside its subnets opens with that card over them, when there is
  room for it, and saves that once. Every box and every other card stays where it was.
- Undo takes back what its line says, and what was moved by hand since stays where it was put.
  Cmd or Ctrl with Shift and Z does it again, until something else is changed, moved or resized.
- A box takes along what is in it, grows around what is dropped near its edge, moves its
  neighbours aside when it needs the room, and cannot be made smaller than its contents.
  Rows of subnets stay rows: what stands below goes down together.
  A card that sticks out only a little comes in instead, and the box keeps its size.
  Deleting one leaves its contents; Undo brings back all of it. Two subnets that are
  dragged together also take along what lies across both.
- What AWS runs outside the network, such as Amazon S3 or Amazon SQS, stays beside the VPC
  when it is dropped on a subnet, and the line says why. Which services those are is in the
  server's catalogue (`outside_network`, from `providers/aws/services/_addresses.yaml`).
  The canvas has no list of its own and claims nothing about any other service.
- Being inside something is never a line, here or in the report. A service that is dropped on
  a VPC and on none of its subnets lies whole in the VPC and says "Not in a subnet yet".
- Security groups, IAM roles, route tables, subnet groups and gateways are named on the card
  or on the box. One that was put on the drawing by hand is a small card, and a thin dashed
  line leads to it while one of the two is selected or has the focus.
- An arrow between a service and a subnet puts the service in the subnet. An arrow to a VPC
  does that for a subnet, a gateway or a security group; for a service the line says to choose
  a subnet, because a service is in a subnet and not in the VPC itself.
- What is let go with the mouse almost in line comes to lie in line: a subnet beside or under
  another one, a card level with another one or right under it. The arrow keys move exactly
  as far as they say. A row of key presses is one move with one Undo, and the boxes make room
  when the keys have been still for a moment.
- Undo, a setting, another design, **Arrange** or **Show network** in the middle of a drag ends
  that drag: the card stays where that puts it.
- Enter in the search of the library adds the best match, which the line under it names, and
  marks the word, so that the next one can be typed at once. A click on a service in the list, or
  Enter on it, adds that one, and a double click adds one too. It goes into the subnet that is
  selected, and a subnet into the VPC of what is selected, two in a row. With nothing selected the
  server chooses: the zone that has the fewest of its kind, so that two servers are not lost
  together.

What was added last is selected, because the settings are about it, and it is in sight. The
view belongs to the person who zooms or moves it: a click, a drop or closing the settings
moves it no further than needed to show what is selected, until **Show the whole design**
takes it back. The library starts with the search, which has the focus on a drawing without a
service, and lists first what is called like the search, then what begins like it, then what
contains it. The templates and how much is checked stand after the services.

**Show network** hides and shows the VPCs and subnets. It is a view: the design stays the
same, each view keeps its own places, and the browser remembers the choice. Without a
choice a design opens with its network when the text of its cards is still readable with
everything in view (9 pixels at 1440 by 900), and as services alone otherwise: the 3-tier,
the enterprise and the local orders template do. Adding a VPC or a subnet shows the network, and it stands
beside what is there already. **Arrange** lays out what is shown: the zones of a VPC as
columns, the kinds of subnets as rows, traffic from top to bottom, and what AWS runs
outside the network beside it. While no arrow says which of two comes first, the one that was put there first
stands on top. Two services that do the same work for the same neighbours,
such as a main line and its backup, stand side by side. The view has room for the arrows and
their words too, not only for the cards.

A subnet leaves out the name of its VPC in its own name ("data A", not "Production VPC ·
data A"), and the mark "private" or "public" moves to the second line when the name needs
the whole first one. The full name is in the tooltip and the settings.

**Without a mouse**: the search has the focus in a new drawing, and Enter there adds a service. On a card, Enter opens its
settings, Enter again goes to them, **Connect to** draws the arrow, and Escape goes back to the card. Cmd or Ctrl and Enter
does what Test design does, from anywhere. Browser coverage: `e2e/50-keyboard-only.mjs`, which counts the keys.

## Help with the network

Nobody has to type a range, a zone or a rule, and nobody is stopped from typing one. The server decides all of it
(`POST /canvas/place`, `/canvas/add-zone`); the canvas shows it.

- **A drop is filled in.** A VPC gets the next free range of the project, a subnet the next free range of its VPC and the
  next zone. A service gets the subnets it needs, a load balancer a public one in every zone, a database the database
  subnets, and the ready-made security group for its kind. What a person has said is never changed. The drop and what
  was filled in are one step: one line says it, and one Undo takes back both.
- **What is wrong is said at its place.** The box or the card gets a small mark, and the settings show the problem in plain
  words under the field it is about, with AWS's page and one button for each repair (`src/PartProblems.tsx`). The list is
  the one Test shows (`problems` of `POST /canvas/derive`). A repair says what it will do, is one press and can be undone.
  One that is pressed while the server still looks at a newer drawing waits for that answer (`src/useFreshFix.ts`), so it
  never puts back what was typed since.
- **Settings of a VPC and a subnet begin with the address range** (`src/AddressSettings.tsx`): how many addresses it has
  and how many AWS keeps. The zone of a subnet is a list of the zones of the project's region, with the ones in use; any
  other can be typed. A VPC has **+ Subnet** and **+ Subnets in another zone**, which repeats what the other zones have.
- **A drawing nobody has moved stays arranged**: after a drop, a repair or a new zone it is laid out again. Once a box or
  a card was moved by hand, things only get the room they need.
- A subnet is marked **isolated** when its route table leads nowhere outside the VPC, "private" when it has a way out but
  not through an internet gateway, and "public or private?" when it has no route table to read.

`src/useFilledIn.ts` asks and draws, `src/networkHelp.ts` says which problem belongs to which part and field. No range is
worked out in the browser. Browser coverage: `e2e/47-network-help.mjs`.

## Copies, lines and rulers

**Duplicate** is in the settings of a service, in the menu of the right mouse button (also
Shift and F10, or the Menu key) and on Cmd or Ctrl and D. Cmd or Ctrl with C and V copies and
pastes, and a drag with Alt held puts a copy down somewhere else. While a text field has the
keys, D, C and V belong to the text.

- A copy has the settings, security groups, role and place of the original and the next free
  name. The link to an app, a measured capacity and an accepted warning stay with the
  original. Arrows between copied services are copied; the others are offered in the line
  after it ("Also copy its 2 connections"). Undo takes all of it back.
- A VPC or a subnet comes with what is in it and nowhere else. Two cannot have the same
  addresses, so the server gives the copy the next free range, and one copied subnet the zone
  it fits best. Several copied together, or in a copied VPC, keep their zones. The
  line after it names a gateway that came along, because gateways are not on the drawing. A box
  that is copied while the network is hidden shows the network.
- Pasted into another design, a part comes alone, to the right of everything, and keeps its
  name when nothing there has it. What is pasted after its original was deleted takes the
  place of the original.
- While something is dragged, thin lines show what it is level with and where two gaps are the
  same, and it goes there from 6 pixels away. Cmd or Ctrl held lets it go anywhere. This never
  changes which box it falls into. Something new from the library has no such lines on its way,
  so it is laid in line when it is let go almost there.
- **Rulers** along the top and the left show the mouse and what is selected. Drag a line out
  of one and services snap to it; drag it back or press Delete to remove it. **More** adds a
  line without a mouse. Whether the rulers are shown is remembered in this browser. The lines
  last until the page is loaded again. None of it is in the design.
- Shift and a click, Shift and a frame, or Shift and Enter pick several services. A bar then
  lines them up, gives them the same gaps, duplicates or deletes them. What would leave its box
  or cover something stays where it is, and the line says so. It also says when there was
  nothing to do.
- In a large drawing, a drag works out only the arrows of what is dragged at every step, and
  finds good lines instead of the best ones. All of them are worked out again at the drop. The
  numbers are in `arrowRoutes.ts` and `drawnArrows.ts`. This is what keeps a drawing with 200
  services moving.

## Templates and settings

A template marked **partly checkable** has connections Preflight cannot fully check yet.
The server works that out by testing the design as it ships; **About this template** says
how many.

Select an EC2 or container service to assign an IAM role, security groups and subnets.
Choose an existing resource or use **+ New** to create and assign one. Click an assigned
resource's name to edit its details. Security group rules use named source groups;
subnet settings expose range, zone, VPC, route-table, ACL and gateway configuration. Database and
cache services keep their subnet-group relationships. Shared-resource edits apply to
every attached service; unassigning a resource retains it for other services.

Selecting a service focuses its settings and closes **Traffic and limits**. **More**
opens it again, with the targets, traffic paths and capacities as they were typed.

`serviceConfiguration.ts` authors ordinary resource nodes and graph edges; there is
no second attribute store or new API contract. Assessment, simulation and JSON export
always receive the complete document. IAM role assignments use the existing identity
relationship; this editor does not author IAM policy documents. Layout positions,
view state and card summaries stay in the browser. Browser coverage in
`e2e/07-service-settings.mjs` verifies inline edits against the real backend, including
blocking and restoring a journey by changing a security group rule.

## What exists

- **`src/goldenVocabulary.ts`** — the canonical node/edge vocabulary, mirrored
  deliberately from `preflight/core/ir.go`'s own frozen `core.NodeType`/`core.EdgeType`
  enums (11 node types, 6 edge types). One source of truth for the mirror; every other
  file imports from here.
- **`src/types.ts`** — `CanvasDocument`, the one serialized shape this app ever
  produces (nodes + edges + capability, no UI-only fields).
- **`src/serialize.ts`** — the one function permitted to turn React Flow's live state
  into a `CanvasDocument`. Unit-tested (`src/serialize.test.ts`) against React Flow's
  own real `NodeBase`/`EdgeBase` fields (position, selected, dragging, handles —
  verified directly against `@xyflow/system`'s type declarations, not guessed) to
  prove none of them leak through.
- **`src/GoldenNode.tsx`** — one custom node component for every golden type
  (deliberately one, not eleven — a per-type component list would just move
  CLAUDE.md's own "giant service conditional" anti-pattern into the canvas).
- **`src/placement.ts`** — what a drop means for the design, and what the card says about it.
  It writes the same `contained_in` edges as the settings, through the same function.
  **`src/containment.ts`** says which boxes a card lies on, **`src/boxRoom.ts`** how boxes move
  and grow, **`src/networkLayout.ts`** and **`src/arrange.ts`** what Arrange and Show network
  do. **`src/moves.ts`** puts them together for a drop, a setting and a deletion, and
  **`src/usePlacing.ts`** joins that to the mouse and the keyboard. `src/moves.test.ts` makes
  random changes to random designs and checks after each that the drawing and the design agree.
  **`src/boxTitle.ts`** decides what the title of a box says and where it stands.
- **`src/VPCEndpointDialog.tsx`** — the one question of a VPC endpoint: which service should be reached privately.
  **`src/PrivateWayOffer.tsx`** is the same beside an arrow, and **`src/VPCEndpointSettings.tsx`** what an endpoint says
  afterwards; **`src/EndpointMark.tsx`** is the word on its card when AWS refuses it or it is not finished. The server
  works out the change (`POST /canvas/endpoint-plan`); `src/vpcEndpoints.ts` puts it into the design
  in one step that can be undone. (`EndpointSettingsSections.tsx` is about other addresses: those of Floci and the language model.)
- **`src/copyParts.ts`** (what a copy is), **`src/lineUp.ts`** (lining up, and where a copy
  lies), **`src/snapping.ts`** (what a dragged service is level with) and
  **`src/rulerTicks.ts`** are pure functions. `src/useParts.ts` joins the first two to the keys,
  the menu and the bar; `src/useRulers.ts` keeps the lines; `src/Rulers.tsx`,
  `src/SnapLines.tsx`, `src/PartsBar.tsx` and `src/PartsMenu.tsx` draw them.
- **`src/arrowRoutes.ts`**, **`src/arrowLabels.ts`** — pure functions that work out the line of
  every arrow and the place of its words from where the services lie. `src/drawnArrows.ts` gives
  them the canvas; nothing they return is saved or sent. The work has a limit: in a design with
  hundreds of services the lines are simpler, and while something moves only its own arrows
  follow. **`src/steady.ts`** keeps the cards and arrows that look the same from being drawn again.
- **`src/App.tsx`** — the palette (drag source), the canvas (drop target and arrows,
  whose type is chosen on the connection card), the steps, **More**, and **View JSON**
  (the live `CanvasDocument`).
- **`src/toFix.ts`**, **`src/whatBreaks.ts`**, **`src/nextStep.ts`** — what there is to do after a test, what a
  failure did in one sentence, and the next step while drawing. Each puts the server's answers in an order and into
  words. None of them decides one.
- **`src/sampleCode.ts`** — which parts of the design have no code yet and get some from the server's samples
  (`GET /samples`), matched by id and by service. The local panel links all of them in one press, the settings of a part
  only its own; one Undo takes it back, and a link that is there is never replaced.
- **Live traffic** — while the local environment runs, Draw shows its traffic: dots on the arrows, a red outline and a short
  reason on a service that failed, and a bar that sends a test along one traffic path and says how it ended.
  **`src/liveFeed.ts`** reads the frames of `GET /sessions/{id}/local/traffic` (pure), **`src/liveStore.ts`** plays them, so
  that a frame draws only the arrows and cards it changes, and **`src/LiveBar.tsx`** is the bar with **Edit message** and the log.
  Every result, reason and sentence about them is the server's. Without movement (`prefers-reduced-motion`) an arrow lights up.
- **`src/api.ts`** — the ONLY place this app calls assessd's HTTP routes (PC-88): thin
  `fetch` wrappers around routes such as `POST /sessions/{id}/test`, `POST /canvas/derive`
  and `POST /simulate` — no fault logic of its own, matching this
  project's "MCP tools and HTTP routes must call identical underlying functions"
  discipline extended to this second client.

## Verified, not just typechecked

Per this project's own "run it, don't just typecheck it" discipline: the app was
actually launched (`npm run dev`) and driven with a real, headless Chromium browser
(Playwright) — dragged two real node types from the palette onto the canvas, drew a
real edge between them with a non-default edge type selected, and confirmed the live
`CanvasDocument` JSON output was exactly correct (right node types/labels, right edge
type, `from`/`to` correctly mapped from React Flow's own `source`/`target`, zero
UI-only fields). Screenshots taken and inspected, not just the JSON. The driver script
itself was scratch-only and not committed — the unit tests in `serialize.test.ts` are
what's kept.

## Backend wiring (PC-86)

PC-86 landed `POST /sessions/{id}/canvas` (`preflight/server/canvas.go`): the same
`CanvasDocument` this app's `serialize.ts` produces is now the sixth frozen wire
contract (`contracts/canvas.schema.json`), consumed server-side by
`ingest.IngestCanvas` and run through the identical assessment pipeline `/assess`
already uses. Live-verified end to end: a real browser-captured `CanvasDocument`
(`contracts/samples/canvas.sample.json`) posted via curl against a running `assessd`
produced real findings honestly reflecting the canvas's entered/missing capability
data. **Test design** posts the same document to `POST /sessions/{id}/test`, which runs
the same pipeline.

## Traffic and limits (PC-87)

**More**, **Traffic and limits** opens a form over the exact `workload.schema.json` shape (`core.Workload`), not a new or looser schema. Everything
may stay blank, and the server then says what it could not check. Name, region and importance are the project's and are
changed in Project details.

| Tab | What it holds |
|---|---|
| Targets | Checked by the test: data loss (RPO) and monthly budget, each with "If missed: Fail the design / Just tell me" (`hard` / `preference`). Recorded, not checked yet: recovery time and availability. Any other declared requirement is listed with Remove. Compliance frameworks and data classification change no result, and the form says so |
| Traffic and capacity | Traffic paths (journeys), picked on the drawing or chosen from a list, and what each service can handle. The same capacity field is in the service's settings |

- **A blank number is left out, never sent as 0.** `buildWorkload` (`workloadModel.ts`) is the only way from the form to
  a workload. No capacity means "unknown" to the server.
- **An unfinished path stays on the screen and is not sent.** Its card says "Not used yet: needs a port".
  `pathGaps` decides both, so the card and what is sent cannot differ.
- **Nothing declared is lost.** Fields the form does not show, such as ranks, service times, a declared fallback or a
  permission check, travel with the loaded workload and are sent back unchanged. The read-only ones are listed.
  `workloadModel.test.ts` checks this field by field for every template, the golden workload and the contract sample.
- **A capacity belongs to one service** (`node_capacity_rps`) and is deleted with it. A value a loaded workload sets for
  a whole type is shown as "For every database". A service's own value wins, and its row says so.
- **A path's id is made once and never typed.** A path with no name of its own is named after its two ends.

`WorkloadForm.tsx` holds the tabs, `WorkloadTargets.tsx` and `WorkloadTraffic.tsx` their content, and
`useWorkloadPanel.ts` the state App uses. Browser coverage: `e2e/37-workload-form.mjs`.

The server's own `AssessCanvasRequest` gained a `workload` field (an inline
`core.Workload`, alongside the existing `workload_path`) since a browser form has no
way to hand the server a server-filesystem path — validated with the identical
`Workload.Validate()` call the file-based path already used (`server/canvas.go`).

## The steps

Five steps stand at the top: **Draw, Test, See what breaks, Cost and compliance, Report**. They are the one way around a
project. Each step has one main button and says in one sentence what to do next.

**Draw.** One line on the drawing says the next step for what is on it (`src/nextStep.ts`): "Drop a load balancer on the
public subnets, Public A and Public B.", "Drop the service that Amazon EC2 sends data to.", "Press Test design to see
whether it works." While it says to drag from a dot, each service shows one. An empty canvas says what to begin with and has one button.

**Test design** is one click, at any time, with no form before it. The server checks every connection, every path through
the drawing and the traffic you described (`POST /sessions/{id}/test`), and then works out the load of the same version
(`POST /simulate` with no fault). Going to the step Test does the same when there is no current answer. The
panel answers three questions, in this order, and nothing else is open:

1. **Does it work?** One sentence: "Everything works", "3 things to fix" or "Works, as far as Preflight can check". It is
   green only when the server says that every connection works.
2. **What is there to fix?** One line for each problem, the most important first, each with one button. Where the server
   has a repair, the button makes it, the design is tested again, and the next line has the focus. The same change can be
   taken back with **Undo**. Where only a person knows the answer ("Which port does Amazon EC2 use?"), its field stands in
   the line, with the documented value filled in when there is one. Otherwise the button opens the place where it is put
   right. **Fix all** is there when the server has one change for all of it.
3. **What about this arrow?** One line for each connection, with a mark and one word. A press says why, in one sentence,
   and offers every way to put it right, the usual one first. **More about this** has the rest: both of the server's answers ("Does it make sense?", "Is the network open?"), the
   port and where it comes from, other uses, the AWS pages, accepting a warning, and the arrow's own card.

**Traffic and load** is a fold: Check one path, the ways through the drawing, the traffic you described, what each service
carries and how long an answer takes. What Preflight cannot check stands last, once for each reason, with the words "That
is no fault in your design." An arrow that carries no traffic is under **Good to know**.

The words on the arrows and in the list are the same (`connectionWords.ts`, `shortWords` in `toFix.ts`): Works, Blocked,
Not supported, Undocumented, Accepted, To fix, Not checked, No traffic. "To fix" is an arrow that something is missing
for, and what is missing is in the list. An answer that is missing, that failed or that this page does not know is never
shown as fine. When the load cannot be worked out, the connections stay and the load says so.

**See what breaks** lists what can fail in this design, the likely ones first: a zone, the databases, the services, the
region. A service that is clicked in this step comes first. One press tries it, and the answer is one sentence with what still works, then
what stops, each reason once. What could not be checked says why, with a button to the settings of the part that leaves
it open, such as a database that does not say whether it has a standby in another zone. **More about this** has the paths and the server's full answer. **More that can fail** has
the network parts and rules, **Several at once** puts failures together, keeps them under a name and tries them again on
the design as it is then. Which zones there are is what the subnets of the design state.

**Report** starts with what was checked in this version. What is the same for every design, how much of each standard can
be checked from a drawing, is folded away. A total is given only when something has a price, since 0.00 reads as free.

Editing the design hides every answer and says "Design changed. Test again." Testing the same design again keeps its
version.

## Follow traffic

**Follow** on a path plays it on the canvas, with the server's steps. In See what breaks it plays the path under the
fault. Play or pause, change the speed, replay, or use **Next step** and the numbered steps. The view moves to the
chosen path; **Focus path** brings it back. Packets follow arrows from source to destination, and
parallel branches play together. A step that is not let through has a stop marker and the server's reason. A step the
server could not decide has a grey question mark and reads "Couldn't check", never "stopped"; it never receives a packet.
When the replay ends, the server's answer for the whole path is shown next to it, because a path can stay undecided
even when every step it lists is allowed.

The replay shows `/simulate`'s returned `Hops`/`GroupIndex`/`Allowed` fields. It works out no reachability, capacity,
security decision or latency. Entry cards and the replay's own arrows never enter the design. Changing the design or
the workload ends the replay. With reduced motion you step through the same results without moving packets. The speed is
visual, not network timing.

The simple and enterprise network templates show Internet clients connected to Route 53
for DNS, then separately to the ALB for HTTPS. Saved `design_dns_client` / `design_alias`
values describe this lookup. The blue DNS replay step illustrates declared architecture
and explicitly says DNS resolution is unassessed; it never creates an `Allowed` result
or sends HTTPS through Route 53. The client and DNS connection also remain visible in
Draw, using the declared internet origin without adding a resource to the backend graph.
The following traffic checks use the declared per-hop ports and stop at the current
backend's modelling limits.
Existing single-hop checks remain individually selectable.
**Steps and ports** in Traffic and limits preserves the template's per-hop ports and
lets you edit them, with a blank field using the journey's declared default port.

**Check one path.** In Test, under **Traffic and load**, *Check one path* lets you pick where traffic starts (a service, or Internet
clients) and where it should end, with no journey declared first. The server finds the connections the
design draws between the two (`POST /sessions/{id}/flow/paths`: `routes_to` and `reads/writes` between
services, in their direction, never subnets, security groups, identity or replication) and, for the path
you choose, gives the same per-hop verdict a declared journey gets (`POST /sessions/{id}/flow/check`,
`core.ComputeJourneyFlow`), which then plays in the traffic replay. Each step
has both answers; the steps after the one it stopped at are listed as not checked. Nothing is saved to the workload.
Rules: the browser never searches or decides; a path the design does not draw is refused; with no
connection it says so instead of inventing one, and when the drawing leads there only through parts of the network,
such as a subnet, it names them (a call drawn through a VPC endpoint counts as a connection of its two services); a port is yours to state. One that a declared
journey already uses for that destination is pre-filled and labelled with the journey; otherwise the provider's
documented default is pre-filled when there is exactly one, labelled as a default with a link to its source, and
the answer repeats that nobody stated it; without either you are asked for it. When the design draws more paths than
the five that are listed, the panel says so; the
Internet can start a flow only through a DNS record or load balancer nothing else routes to. A DNS record on
the path is a name lookup, not a hop, so it takes no port and no security group. A hop the
provider delivers itself, or a call to a service's own API, needs no port either, and the panel says why.

**Before the fault first (PC-161).** The full answer for a failure opens with "Did traffic get through before the fault?", the
server's own answer for each described traffic path: it got through before and after, never carried traffic even
before the fault (with the step and the reason), broken by the fault, running on a fallback, or could not
be checked. A path that was already blocked is never reported as having survived, and the headline
reads "No answer for this fault: some traffic did not get through even before it". With no path described the
panel says traffic was not checked. In See what breaks and the report, a scenario lists such paths
separately from the ones the fault broke. "Couldn't check" (an unreadable or unmodelled input) is
different from "blocked" (a real deny); the canvas shows what the server says and decides neither.

After it comes the server's `traffic` answer: what the fault did to the declared journeys.
The structural `verdict` follows under the words "Connections only", because it says which services are
still joined up and nothing about ports, security groups, network ACLs or routes. Data stores are listed by
the server's `status`: still connected, disconnected, never connected in this design, or could not be
checked. A field an older server does not send reads as "not reported", never as a success, and an empty
list reads "None" only when the server could work the structure out ("Not known" otherwise). A journey the
fault does break is still named when the answer for the design as a whole cannot be given.

See what breaks can lose one availability zone (`zone_loss`). It lists the zones the design's subnets state. How much
capacity the other zones have left is never claimed.

The no-fault run is part of Test design. It has nothing to survive, so it gives no survival verdict, cascade or
"before the fault" text.

Missing capacity is shown as unset, with **Set capacity** opening Traffic and limits; instance counts never substitute
for tested throughput. The results also list components whose capacity is unknown, with the traffic
arriving at them and the server's reason. When none of the arriving traffic is certain it shows no rate. When no
load could be worked out at all, it says why for each path (no peak rate declared, or where its traffic stops).

**Peak rates add up.** Where two journeys share a component, both peak rates are counted there. Give a journey a
peak rate of 0 when its traffic is already counted in another journey (a sub-path declared only to check its own
ports). The form says so.

Results name components as the drawing does. **Details** keeps the ids, the name of the check that decided
(`Step` on a hop) and the server's own values and reasons.

A result belongs to the design it was run on. Editing the design or workload replaces it with "Design changed.
Test again." (test, checked path, fault and scenario results) and removes the fault marks from the canvas; undoing
the edit brings it back. A saved scenario's result also belongs to the faults it was run with: saving the scenario
again with other faults, or deleting it, replaces the result with a sentence that says so. Loading a template or clearing the design drops every earlier result, and any answer
still on its way for the design it replaced.

## Failure/cascade animation (PC-89)

A real gap found before writing any animation code, worth recording since it changed
this ticket's actual scope: `cascade[]`'s "returned order" was alphabetical by node
ID (`sort.Strings` in `core/simulate.go`), carrying zero structural meaning — a node
six hops from the kill point could animate before one directly adjacent to it, purely
because its ID sorted earlier. Fixed at the source: `core/internal/analyse/zoneloss.go`
now has `CascadeOrder`, which orders cascade members by real hop distance from the
killed node (a structural, deterministic, topology fact — never a timing or rate claim;
Layer 2/3 remain untouched, per this ticket's own explicit boundary). `core/simulate.go`
uses it for both `cascade` and `severed_paths`.

`App.tsx`'s `applySimResult` reveals `cascade[]` members one at a time, in that exact
order, on a fixed `STEP_DELAY_MS` interval — a UI pacing choice only, displayed as a
step COUNT ("revealing step 2 of 3"), never a duration or rate. No intermediate state
is invented: a not-yet-revealed member simply stays unstyled until its own step.

**Verified live**, not just typechecked: built a linear chain (load balancer -> compute
-> database -> cache) deliberately chosen so alphabetical order (`cache-4`,
`container_workload-2`, `managed_database-3`) visibly disagrees with real hop order.
Killed the compute node and confirmed both the real backend response
(`cascade: [container_workload-2, managed_database-3, cache-4]` — hop order, not
alphabetical) and the live DOM at increasing delays: only the killed node styled at
~50ms, the database added at ~600ms, the cache added at ~1100ms — a genuinely staged
reveal, not an instant diff. Driver script scratch-only, not committed.

## Structured error handling (PC-95)

`src/api.ts`'s `APIError` mirrors `server.APIError`'s wire shape (`{error_code,
message}`) — `postJSON` parses it when present and throws `APIError` instead of a
bare `Error`, falling back to the old plain-text behavior for anything that doesn't
parse (an older/differently-versioned server). `describeSimError` is the one place
that turns any caught error into display text; it branches on `error_code ===
"session_not_found"` for a distinct, actionable message, proving the structured
signal is actually read somewhere rather than only theoretically available.
Unit-tested and negative-controlled (`api.test.ts`).

## Stopping one service (PC-88)

Pressing "Amazon RDS stops" in See what breaks sends the current canvas
(`POST /sessions/{id}/canvas` with `reuse_unchanged`, so an unchanged design keeps the
version it has), then calls `POST /simulate`
with `{type: "node_loss", target: <the service's id>}` — a fault type added to
`core.Simulate` specifically for this ticket (region_loss's whole-graph semantics
couldn't answer "what if this ONE node dies"; see `core/simulate.go`'s own doc
comment). The response's `severed_paths`/`cascade` are painted onto the graph exactly
as returned — the stopped node in red, `severed_paths` nodes greyed with a dashed border,
any other `cascade` member (unreachable but not itself a stateful target) in a lighter
grey — never reinterpreted or summarised differently for the canvas.

Requires assessd running locally (`go run ./cmd/assessd` from the repo root) on
its default port 8080; `server.WithCORS` (added for this ticket) is what lets the
Vite dev origin call it directly from the browser. The projects answer only a page that
comes from the same host as assessd, on any port.

**Verified, not just typechecked, twice**: once with a minimal two-node graph
(load balancer -> database, killed the database, got back `severed_paths: [that
node]` exactly), and once reproducing the golden architecture's own real chokepoint
shape (one compute tier feeding both a database and a cache, matching golden/aws's
actual EKS -> RDS / EKS -> ElastiCache structure) — killing the shared compute node
correctly severed both downstream stateful nodes, matched visually (both greyed,
both edges dashed) against the exact `severed_paths` the live backend returned, not
a guessed or assumed set. Driver scripts were scratch-only, not committed.

## Commands

```bash
npm install
npm run dev       # http://localhost:5173
npm run build      # tsc -b && vite build
npm test           # vitest
```

Requires a working Node.js — if your system `node`/`npm` are broken (a common cause:
a Homebrew library version mismatch), point PATH at a working install explicitly
rather than assuming the default resolves correctly.

In Draw, **More**, **Clear design** clears all services and connections, resets the template's traffic and limits, and removes assessment results. Selecting a sample over an existing design opens an in-app confirmation naming the sample and explaining what will be replaced. **Keep current design** or Escape cancels; **Switch sample** loads it. An empty canvas loads a sample directly.
