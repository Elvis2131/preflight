# syntax=docker/dockerfile:1

# One image with the canvas, the engine (assessd) and the explanation worker (reasond). compose.yaml runs each program
# in its own container, and only reasond's gets the language-model key. runnerd is here for loading prices only:
# everything else it does starts containers of its own, so it runs on the computer itself (docs/DOCKER.md).
#
# Every base image is pinned to its digest. To move to a newer one, change the tag and the digest together.

FROM --platform=$BUILDPLATFORM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS canvas
WORKDIR /src/canvas
COPY canvas/package.json canvas/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY canvas/ ./
# An empty address: the page calls the engine it was loaded from, whatever host and port that is.
# Only the bundle is made here; CI checks the types, which needs files from outside canvas/.
RUN VITE_ASSESSD_URL= npx vite build

FROM --platform=$BUILDPLATFORM golang:1.25.7-alpine@sha256:f6751d823c26342f9506c03797d2527668d095b0a15f1862cddb4d927a7a4ced AS programs
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/assessd ./cmd/reasond ./cmd/runnerd

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
# graphviz draws the architecture graph, Chromium prints the PDF report, tini passes on the stop signal and clears up
# after Chromium, and curl asks the health check.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates chromium-headless-shell curl fonts-liberation graphviz tini \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --no-create-home --home-dir /tmp preflight \
 && install -d -o preflight -g preflight /data

COPY --from=programs /out/ /usr/local/bin/
COPY --from=canvas /src/canvas/dist /srv/canvas
# The example designs, so the API calls in the README work. Mount your own Terraform beside them.
WORKDIR /workspace
COPY golden/workload.yaml golden/
COPY golden/aws golden/aws
COPY golden/aws-broken golden/aws-broken

# Chromium's own sandbox needs rights a container does not have. It is off here because Chromium only ever opens the
# report that the engine wrote, as a user without rights.
ENV HOME=/tmp \
    PREFLIGHT_ASSESSD_PORT=8080 \
    PREFLIGHT_CANVAS_DIR=/srv/canvas \
    PREFLIGHT_CHROMIUM=/usr/bin/chromium-headless-shell \
    PREFLIGHT_CHROMIUM_NO_SANDBOX=1 \
    PREFLIGHT_DB_PATH=/data/preflight.db \
    PREFLIGHT_PRICING_DB_PATH=/data/pricing.db

USER preflight
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s CMD curl -fsS -o /dev/null "http://127.0.0.1:$PREFLIGHT_ASSESSD_PORT/healthz"
ENTRYPOINT ["tini", "--"]
CMD ["assessd"]
