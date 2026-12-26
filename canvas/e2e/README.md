# Browser end-to-end suite

These specs are the re-runnable evidence behind every "verified live in a browser" claim on the
Jira tickets. Each drives the **real** workspace in headless Chromium against a **real** assessd
— nothing is mocked — and **asserts**: a failed check prints what was expected and the process
exits non-zero.

```bash
cd canvas
npm run e2e                 # starts assessd + Vite on throwaway state, runs all specs, tears down
E2E_ONLY=02 npm run e2e     # only specs whose filename starts with 02 (comma-separate several: E2E_ONLY=09-narr,20)
E2E_THEME=dark npm run e2e  # exercise every workflow with system dark appearance
```

Needs Go, Node, and a Playwright Chromium (`npx playwright install chromium`). To point at servers
you already run, set `UI_URL` and `API_URL` (nothing is spawned then). The runner seeds a fixture
pricing snapshot (`tests/e2e/seedpricing`) so report/re-price are verified without live AWS pricing.

| Spec | Ticket(s) | What it proves |
|---|---|---|
| `01-sg-authoring` | PC-137 | An SG authored on the canvas is evaluated: allowing rule passes the SG step; removing it fails *at* that step |
| `02-network-controls` | PC-138, PC-139, PC-113 | A canvas-built multi-hop design flows end to end; editing one route/NACL control in the Inspector blocks at exactly that step; out-of-range rule numbers are flagged |
| `03-failure-lab` | PC-131 | Build/run/save a multi-fault scenario; after the design changes, the same saved scenario is *re-evaluated* (not replayed); the report lists it |
| `04-groupings-and-icons` | PC-105, PC-109 | Official icons and the service palette render; the service canvas omits expanded infrastructure groupings |
| `05-report-export` | PC-122, PC-123 | Export PDF is a real, date-normalized PDF; re-price creates a new version and leaves the old report unchanged |
| `17-baseline-validity` | PC-161 | A result opens with whether traffic flowed before the fault; a journey broken by the fault is labelled as such; a journey made to never carry traffic (wrong hop port) is "already blocked", the survival verdict is withheld, and the Failure Lab lists it separately from journeys the fault broke; an undecidable route is "could not be checked", not "already blocked"; a run with no fault only says whether traffic flows, with no survival verdict or cascade |
| `11-default-nacl` | PC-153 | The palette offers the default network ACL with its official icon; dropped inside a VPC it is tied to it by a `contained_in` edge; the Inspector explains it and switches from "assumed default" to "replaces the default" once a rule is authored |
| `06-service-library-and-toolbar` | AWS UI | Grouped service directory, official icons, service authoring and toolbar controls |
| `07-service-settings` | Service attributes | Clean sample layout retains its full graph; inline security rules change the real simulation; EC2 settings create real IAM, SG and subnet relationships; deleting services cleans up hidden edges |
| `09-network-templates` | Network architecture templates | Simple and enterprise designs are available through the API and UI; full graphs and clean layouts round-trip; assessed ingress and app hops work while unmodelled routing stays unknown |
| `10-traffic-playback` | Traffic animation | Packets move along directional edges; pause freezes them; sequential hops stop at actual rejections; fresh assessments replace old frames; reduced motion supports manual stepping; DNS-first network templates distinguish declared lookup from assessed HTTPS; status explains unknown capacity with a working edit action; playback never changes the saved graph or API input |
| `30-trace-a-flow` | Trace a flow | A path is picked with no declared journey; a hop the server cannot decide reads "Could not check", never "Does not flow"; a real deny still does; editing the design marks the check out of date and loading a template removes it |
| `31-late-and-cut-short-results` | Results and the design they belong to | Losing the component a journey starts at leaves the page standing and says why there is nothing to replay; an answer that arrives after another template was loaded is dropped, with no result, version, mode change or "out of date" notice on the new design |
| `32-answers-agree` | Page and server mean the same | A table nobody connected is "never connected", not a survivor; a network ACL that denies everything is headlined as broken traffic although every connection is still drawn; one lost availability zone reroutes and both stop everything, with no claim about capacity left; a target typed in the form is evaluated and shown in Analyze, and text in place of its number is named; a capacity of 0 is refused by name; 800 requests per second against 100 is 800% on the page and a failing finding; golden/aws from Terraform never reads "unaffected" when it loses its cluster |
| `33-plain-results` | Plain results | Journeys, hops, load, faults and scenario results use the drawing's names, with ids and check names only under Details; a load that is not known says why instead of "no component carries load"; the rate rules (rates add up, 0 means already counted) show beside the inputs and the results; a saved scenario's result goes out of date when the scenario is saved again with other faults or deleted; a design too small to check gets advice |
| `13-container-resizing` | VPC/subnet editing | Dragging corners expands real containers; minimap does not obscure handles; explicitly authored container sizes survive panel layout changes; resize metadata stays out of the API document and existing traffic still flows; simulation modes have no resize controls |

| `18-app-link` | PC-168 | Linking a box to a Dockerfile; a pasted token is refused; the link is in the canvas document in the contract's shape (token variable as a NAME, no UI-only or build state); unlinking restores the document |
| `19-local-coverage` | PC-178 | The palette and inspector say, in words, how much of a service the local lab can exercise, from the server's answer; a directory-only service carries no invented badge |
| `20-code-privacy` | PC-170 | Code analysis is off by default; the disclosure states the destination and the limits of redaction; consent is recorded with the project and survives a reload; the sent-code log shows each snippet exactly as sent; with no provider it is unavailable and cannot be turned on |
| `21-app-wiring` | PC-169 | A linked app is shown the variables it will be given, scoped to the services its box connects to; dummy credentials are hidden; a rename travels with the design, a reserved name is refused inline |
| `22-floci-settings` | PC-181 | The Settings dialog: Floci managed by default; choosing a server asks for its address; an AWS or metadata address is refused with the reason; the real runner tests the connection and tells apart connected, wrong version, and unreachable; the choice survives a reload; apps are told the configured address; back to managed |
| `23-local-run` | PC-173 | Against the real stack (assessd, runner, OpenTofu, real Floci in Docker — needs Docker, first run pulls Floci): Build locally shows the step timeline with real durations; closing the panel does not stop the run; a toast announces the result; boxes show their local state; Stop shows "stopped", not "ready"; a design that fails shows the explanation and the raw error |
| `24-orders-journeys` | PC-171, PC-172 | Against the real stack with the sample app (`samples/orders-api`) built and run as a container (needs Docker): code analysis refuses without opt-in, then shows a cited hypothesis marked "AI suspected — not yet confirmed" (the language model is a stand-in; the gate, selection and citation check are real); a real request goes through the checkout journey, the queue and table hops pass only because a message and an item really arrived, DNS hops are "can't test locally", timings are labelled "measured on your machine", results are typed functional, and a 404 fails the entry and the effect hops |
| `25-fault-injection` | PC-174 | Against the real stack (Docker; pulls Toxiproxy): a latency fault is injected between a running app and the local AWS with no change to the app. The control (`samples/orders-api`, 5 s timeout) handles it and the "no timeout" hypothesis is NOT confirmed; the seeded copy (`samples/orders-api-no-timeout`) waits out the whole delay and it IS confirmed, with the evidence attached; AZ and region loss say they cannot be reproduced locally; the request works again after the fault is removed |
| `26-load-tests` | PC-175 | Against the real stack (Docker; pulls grafana/k6): a ramp against the oversized-pool sample outgrows the 20 connections the user says the database allows (confirmed) and the sized control does not (not confirmed); live charts labelled "measured on your machine"; the generator self-check decides whether timings and per-request costs may be quoted; costs are stored only when accepted; a spike shows a base, a jump and a return; a soak can be cancelled |
| `28-apply-error-mapping` | PC-166 | Against the real stack (Docker): a design whose apply genuinely fails on Floci (two subnets with one CIDR) is mapped to its canvas box by exact address (never the VPC), gets the built-in plain-language explanation with no AI wait, keeps the raw error underneath, and the panel opens the failed entry by itself |
| `29-endpoint-settings` | Settings | The k6 image (pinned default, tested against real Docker, a floating latest or an option-carrying image refused, an unpullable one reported unusable) and the language-model endpoint (default NVIDIA; a remote address needs its own PREFLIGHT_LLM_KEY_ variable; the default key is never offered to another address; local needs none; the choice reaches the reason worker; remembered; one-click reset). No key is typed anywhere |
| `27-export-repo` | PC-177 | Against the real stack (Docker, tofu, terraform, tflint): the exported repository is checked under OpenTofu and Terraform and applied to a fresh Floci before the zip is offered; the zip holds the files by concern, tests, CI and README and no credentials; a push to a new branch works and an existing branch or an address with credentials is refused; parts the generator cannot emit must be acknowledged first |
Selectors here are deliberately the app's own stable hooks (`data-testid`, `data-mode`,
`data-id`); if a spec breaks after a UI change, fix the spec's selector, never loosen an assertion.

`15-connection-picker` exercises real port drags, deferred creation, cancellation,
editing without changing IDs, duplicate handling, read-only simulation and popup bounds.

`16-clear-and-switch.mjs` checks one-click clearing, deferred sample replacement, cancellation and Escape, keyboard focus, empty-canvas loading, mode restrictions, and dark-mode confirmation styling.
