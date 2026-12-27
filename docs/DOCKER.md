# Preflight in Docker

```bash
docker compose up --build       # then open http://localhost:8080
```

The first build takes a few minutes. You need [Docker](https://docs.docker.com/get-started/get-docker/) with Compose; Go and Node.js are not needed. To update, run `git pull` and the same command again.

| Service | What it does |
|---|---|
| `assessd` | The engine, the canvas, the API and MCP, all on port 8080 |
| `reasond` | Explanations by a language model, if you give it a key |
| `prices` | Loads AWS prices once, when you ask for it |

**Preflight has no login.** The port is open to your computer only. Put something that asks for a login in front of it before you let other people in. If that is a proxy, it has to pass on the `Host` header as the browser sent it (in nginx, `proxy_set_header Host $http_host;`). Otherwise Preflight takes its own page for a foreign one, and projects and settings can't be saved.

## Settings

Set these in your shell or in a file called `.env` beside `compose.yaml`. The file is not copied into the image.

| Variable | For |
|---|---|
| `PREFLIGHT_PORT` | Another port than 8080 |
| `NVIDIA_API_KEY` | Explanations by a language model. Only `reasond` gets the key |
| `PREFLIGHT_PRICE_REGION` | The AWS region to load prices for; `us-east-1` without it |
| `PREFLIGHT_RUNNERD_URL` | The local environment, see below |

If you chose another language model in Settings, with a key of its own, name that key in `compose.override.yaml`:

```yaml
services:
  reasond:
    environment: [PREFLIGHT_LLM_KEY_EXAMPLE]
```

A language model that runs on your own computer, at an address like `http://localhost:11434`, can't be used from the containers: there, `localhost` is the container itself, and Preflight sends nothing to another machine without https. Run Preflight [without Docker](../README.md#quick-start) for that.

## Your data

Projects and prices are in the volume `preflight_data`. They stay when you stop, update or remove the containers. `docker compose down --volumes` deletes them.

## Your own Terraform

The API reads files inside the container. The examples from the README are there, under `golden/`. To add yours, put this in `compose.override.yaml` and ask for `"bundle_dir": "infra"`:

```yaml
services:
  assessd:
    volumes: ["/path/to/your/terraform:/workspace/infra:ro"]
```

## Prices

Costs need a price list. Loading it reads several hundred megabytes from AWS's public price list, without an AWS account:

```bash
docker compose run --build --rm prices                                     # prints the name of the snapshot
curl -X POST localhost:8080/pricing/snapshots/<name of the snapshot>/activate
```

Then test your design again. A design that was tested before gets its costs with that test. `--build` keeps this loader at the version you have; `docker compose up --build` leaves it as it was.

## The local environment

**Build locally**, load tests and the checks on an export start containers of their own, so the program behind them runs on your computer and not in a container. It needs Go and [OpenTofu](https://opentofu.org/):

```bash
go run ./cmd/runnerd
PREFLIGHT_RUNNERD_URL=http://host.docker.internal:8097 docker compose up --build      # in a second terminal
```

This is for Docker Desktop, where a container can reach a program that listens on your computer only. With Docker Engine on Linux it can't, so run [without Docker](../README.md#quick-start) there if you need the local environment.

The image has no sample code, so the button **Use the sample code** is missing. For the [fleet tracking sample](../samples/fleet-tracking/README.md), run Preflight [without Docker](../README.md#quick-start).

## Check the image

`tests/container/check.sh` builds the image, tries it out under its own name and port, and removes it again. CI runs it for every pull request.
