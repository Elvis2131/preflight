#!/usr/bin/env bash
# Builds the container image, starts it as compose.yaml does, and asks it for what people use it for. It has a project
# name, port and volume of its own, and removes them at the end, so a Preflight that is already running is left alone.
#
#   tests/container/check.sh           # needs Docker with Compose, and jq
#   tests/container/check.sh npm ...   # then also runs this command, in canvas/, with UI_URL and API_URL set
set -euo pipefail
cd "$(dirname "$0")/../.."

export COMPOSE_PROJECT_NAME=preflight-check PREFLIGHT_PORT=18080
export NVIDIA_API_KEY= PREFLIGHT_RUNNERD_URL= # whatever .env says: no key, no call to a language model
url=http://localhost:$PREFLIGHT_PORT
tmp=$(mktemp -d)

finish() {
  result=$?
  [ $result = 0 ] || docker compose logs --tail 50 || true
  docker compose --profile prices down --volumes --rmi local --timeout 5 >/dev/null 2>&1 || true
  rm -rf "$tmp"
  [ $result = 0 ] && echo "THE CONTAINER WORKS" || echo "THE CONTAINER CHECK FAILED"
}
trap finish EXIT
ok() { echo "  ok   $1"; }
fail() { echo "  FAIL $1"; exit 1; }
inside() { docker compose exec -T assessd "$@"; }

docker compose --profile prices build
docker compose up --detach --wait --wait-timeout 60
ok "both programs start and answer their health check"
echo "       size of the image: $(docker image inspect preflight-check-assessd --format '{{.Size}}' | awk '{printf "%d MB", $1/1e6}')"

script=$(curl -fsS "$url/" | grep -o '/assets/[^"]*\.js')
curl -fsS "$url$script" -o "$tmp/canvas.js"
! grep -q 'localhost:8080' "$tmp/canvas.js" || fail "the page calls a fixed address"
ok "the canvas is served, and calls the engine it came from"

for design in aws-broken aws; do
  curl -fsS "$url/assess" -d '{"session_id":"check","bundle_dir":"golden/'$design'","workload_path":"golden/workload.yaml"}' -o "$tmp/$design.json"
done
[ "$(jq '[.assurance_delta[] | select(.kind == "improvement")] | length' "$tmp/aws.json")" -gt 0 ] || fail "the corrected example is no better than the broken one"
ok "the README's API example works"

report=$url/sessions/check/versions/2/report
curl -fsS "$report?format=html" -o "$tmp/report.html"
grep -q '<svg' "$tmp/report.html" || fail "the report has no graph"
ok "the report has its graph (Graphviz)"
curl -fsS "$report?format=pdf" -o "$tmp/report.pdf"
[ "$(head -c 5 "$tmp/report.pdf")" = "%PDF-" ] || fail "the report is not a PDF"
ok "the report is printed to a PDF (Chromium)"

curl -fsS --max-time 20 "$url/sessions/check/versions/2/annotations" | grep -q 'has no API key' || fail "the engine does not reach the explanation worker"
ok "the engine reaches the explanation worker, which says that it has no key"

[ "$(inside id -u)" != 0 ] || fail "the engine runs as root"
! inside sh -c 'touch /srv/canvas/x' 2>/dev/null || fail "the program files can be changed"
[ -z "$(inside sh -c 'env | grep NVIDIA; find / -xdev -name ".env*" -type f 2>/dev/null' || true)" ] || fail "the engine's container holds a key"
[ "$(docker compose port assessd 8080)" = "127.0.0.1:$PREFLIGHT_PORT" ] || fail "the port is open to other computers"
ok "no root, no writable program files, no key beside the engine, and a port for this computer only"

docker compose down --timeout 5 >/dev/null 2>&1
docker compose up --detach --wait --wait-timeout 60 >/dev/null 2>&1
[ "$(curl -fsS "$url/sessions/check/versions" | jq length)" = 2 ] || fail "the versions are gone after the containers were replaced"
ok "the data outlives the containers"

if [ $# -gt 0 ]; then (cd canvas && UI_URL=$url API_URL=$url "$@"); fi
