<div align="center">

# Preflight

**Find out what breaks before you build it.**

Draw a cloud architecture, or send in your Terraform. Preflight tests every connection, takes out a zone or a database, and shows what still works, with the evidence.

[![CI](https://github.com/Elvis2131/preflight/actions/workflows/ci.yml/badge.svg)](https://github.com/Elvis2131/preflight/actions/workflows/ci.yml)
![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)
![React 19](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)

[Quick start](#quick-start) · [How it works](#how-it-works) · [API and MCP](#use-it-from-code-or-an-ai-agent) · [Docs](#documentation) · [Contributing](CONTRIBUTING.md)

<img src="docs/images/test-a-design.png" alt="A three-tier web app on the canvas. Every connection is marked as working." width="900">

</div>

## Features

- **Test a design.** Checks routes, security groups, network ACLs and IAM for each connection, and names the rule that stops the traffic.
- **See what breaks.** Lose a zone, a database or a NAT gateway, and see which connections survive.
- **Fix it in one press.** Many network faults come with a repair that says what it will do, and can be undone.
- **Check compliance and cost.** PCI DSS 4 and SOC 2 checks with evidence, and costs from dated AWS price lists.
- **Run it locally.** Builds the design in a local AWS emulator, with your own app in it. Send a test down a path, watch it move on the drawing, and see which service is the cause when it stops. The [fleet tracking sample](samples/fleet-tracking/README.md) has the code for a whole system.
- **Take it with you.** Export an OpenTofu/Terraform repository, chaos experiments (AWS FIS, Litmus) or a PDF report.
- **Let an agent use it.** The same engine over HTTP and MCP.

Every answer says where it comes from. When Preflight can't tell, it says "not assessable" instead of guessing.

## Quick start

With [Docker](https://docs.docker.com/get-started/get-docker/):

```bash
git clone https://github.com/Elvis2131/preflight.git
cd preflight
docker compose up --build   # open http://localhost:8080
```

Create a project, pick a template, and press **Test design**. No cloud account is needed. [More on Docker](docs/DOCKER.md): your data, prices, explanations and the local environment.

<details>
<summary><b>Without Docker</b></summary>

You need [Go](https://go.dev/dl/) 1.25.7+ and [Node.js](https://nodejs.org/) 22.12+. In the same folder:

```bash
go run ./cmd/assessd        # the engine, on port 8080
```

In a second terminal:

```bash
cd preflight/canvas
npm ci
npm run dev                 # open http://localhost:5173
```

Some parts need more:

| For | You need |
|---|---|
| Architecture graphs in the API and report | [Graphviz](https://graphviz.org/download/) |
| PDF reports | Chrome or Chromium |
| The local environment and checks on an export | `go run ./cmd/runnerd`, [Docker](https://www.docker.com/) and [OpenTofu](https://opentofu.org/) |
| Written explanations by a language model | `go run ./cmd/reasond` with `NVIDIA_API_KEY` set in `.env` |

Start the engine with the address of each extra you run:

```bash
PREFLIGHT_RUNNERD_URL=http://localhost:8097 PREFLIGHT_REASOND_URL=http://localhost:8098 go run ./cmd/assessd
```

If port 8080 is taken, set `PREFLIGHT_ASSESSD_PORT` for the engine and `VITE_ASSESSD_URL` for the canvas.

</details>

## See what breaks

<img src="docs/images/see-what-breaks.png" alt="The same design after losing one availability zone. All connections still work through the other zone." width="900">

## Use it from code or an AI agent

Assess the deliberately broken example, then the corrected one, and see what improved. This needs [jq](https://jqlang.org/):

```bash
for design in aws-broken aws; do
  curl -s localhost:8080/assess -d '{
    "session_id": "demo",
    "bundle_dir": "golden/'$design'",
    "workload_path": "golden/workload.yaml"
  }' > result.json
done
jq -r '.assurance_delta[] | select(.kind == "improvement") | .finding_id' result.json
```

```text
finding.compliance.iam-least-privilege-wildcard-admin.aws_iam_role.payments_app
finding.compliance.nat-gateway-redundancy
finding.compliance.rds-storage-encryption.aws_db_instance.payments
```

An agent can run the same loop over MCP, at `http://localhost:8080/mcp`:

```bash
claude mcp add --transport http preflight http://localhost:8080/mcp
```

The API is described at `http://localhost:8080/swagger`.

## How it works

```mermaid
flowchart LR
  C[Canvas] --> E
  T[Terraform] --> E
  A[AI agent, over MCP] --> E
  E["<b>assessd</b><br/>the engine: every verdict<br/>no credentials, no network"] --> R[Findings, simulation,<br/>cost, report]
  E -.optional.-> L["<b>reasond</b><br/>explains, never decides"]
  E -.optional.-> X["<b>runnerd</b><br/>local AWS and experiments"]
```

- **The same input gives the same answer.** The engine has no clock, no network and no randomness.
- **Cloud behaviour is data with a source.** What a service can connect to comes from the provider's documentation, with the quote, the page and the date.
- **A language model never decides.** It can explain a finding, not change one.

## Status

Preflight is under active development. AWS is covered best; Azure is at an early stage.

| Services (December 2026) | AWS | Azure |
|---|---:|---:|
| On the canvas | 271 | 40 |
| Connections reviewed against documentation | 232 | 12 |
| Failures simulated | 32 | 8 |

Known limits:

- Terraform is read as written: `count`, `for_each` and computed values are reported as unresolved.
- It does not scan live cloud accounts.
- An export lists the services it can't write yet.
- The canvas is tested in Chromium only.

[The build log](docs/STATUS.md) has every part, how it was checked and what is missing. [Predicted vs. observed](docs/PREDICTED_VS_OBSERVED.md) shows where the simulation was wrong, and what changed.

## Documentation

| | |
|---|---|
| [Canvas guide](canvas/README.md) | Projects, connections, testing and network help |
| [Preflight in Docker](docs/DOCKER.md) | Settings, your data, prices and the local environment |
| [Product brief](docs/architecture-assurance-prd.md) and [technical design](docs/preflight-technical-design.md) | What it is for and how it is built |
| [Decision records](docs/adr/README.md) | Why Go, SQLite, three processes and the rest |
| [The model behind it](docs/IR_DESIGN_NOTE.md) | How a design is represented |
| [Reference architecture](golden/README.md) | The example designs, sound and broken |
| [Working on the code](docs/DEVELOPMENT.md) | Folder layout and notes on each part |

## Contributing

Bug reports, corrections to a service's facts and pull requests are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache License 2.0](LICENSE). The AWS icons are Amazon's and have [their own terms](canvas/public/aws-icons/ICONS-LICENSE.md). [NOTICE](NOTICE) names what comes from others.
