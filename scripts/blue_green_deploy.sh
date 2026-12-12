#!/usr/bin/env bash
set -euo pipefail

# Zero-downtime blue-green deploy script for new-api on 147.124.216.251
# Usage: ./blue_green_deploy.sh <NEW_TAG> <BASE_TAG>
# Example: ./blue_green_deploy.sh rc433 rc432

NEW_TAG="${1:?Usage: $0 <NEW_TAG> <BASE_TAG>}"
BASE_TAG="${2:?Usage: $0 <NEW_TAG> <BASE_TAG>}"
BUILD_DIR="${BUILD_DIR:-/tmp/newapi-build-rc385}"
ENV_FILE="${ENV_FILE:-/tmp/newapi-rc385.env}"
NETWORK="${NETWORK:-new-api_new-api-network}"
DATA_VOL="${DATA_VOL:-/data/new-api/data:/data}"
NGINX_UPSTREAM="${NGINX_UPSTREAM:-/etc/nginx/conf.d/upstream_newapi.conf}"
DRAIN_MAX_WAIT="${DRAIN_MAX_WAIT:-120}"
STOP_TIMEOUT="${STOP_TIMEOUT:-120}"

wait_healthy() {
  local port="$1"
  local label="$2"
  for i in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:${port}/api/status" >/dev/null 2>&1; then
      echo "${label}_HEALTHY"
      return 0
    fi
    sleep 2
  done
  echo "ERROR: ${label} on port ${port} failed health check" >&2
  return 1
}

drain_port() {
  local port="$1"
  local label="$2"
  local elapsed=0
  echo "Draining active connections on ${label} (port ${port}), max wait ${DRAIN_MAX_WAIT}s..."
  while [ "${elapsed}" -lt "${DRAIN_MAX_WAIT}" ]; do
    local conns
    conns=$(ss -Htn state established "( sport = :${port} or dport = :${port} )" 2>/dev/null | wc -l | tr -d ' ')
    if [ "${conns:-0}" -eq 0 ]; then
      echo "${label} (port ${port}) drained cleanly (0 active connections) after ${elapsed}s"
      return 0
    fi
    echo "  waiting: ${conns} active connections on port ${port} (${elapsed}s/${DRAIN_MAX_WAIT}s)"
    sleep 3
    elapsed=$((elapsed + 3))
  done
  echo "WARNING: drain timeout after ${DRAIN_MAX_WAIT}s on port ${port}; proceeding with graceful docker stop -t ${STOP_TIMEOUT}"
}

echo "[1/7] Compiling Go binary in golang:1.26-bookworm..."
docker run --rm -v "${BUILD_DIR}:/src" -v go-mod-cache:/go/pkg/mod -w /src \
  -e CGO_ENABLED=0 -e GOPROXY=https://proxy.golang.org,direct \
  golang:1.26-bookworm go build -o /src/new-api-bin .

echo "[2/7] Building image local/new-api:${NEW_TAG} from local/new-api:${BASE_TAG}..."
cat <<EOF > "${BUILD_DIR}/Dockerfile.${NEW_TAG}"
FROM local/new-api:${BASE_TAG}
COPY new-api-bin /app/new-api
RUN chmod +x /app/new-api
EOF
docker build -f "${BUILD_DIR}/Dockerfile.${NEW_TAG}" -t "local/new-api:${NEW_TAG}" "${BUILD_DIR}"

echo "[3/7] Starting new-api-blue (3006) alongside new-api-green (3005)..."
docker rm -f new-api-blue 2>/dev/null || true
docker run -d --name new-api-blue --restart unless-stopped \
  --network "${NETWORK}" \
  --env-file "${ENV_FILE}" \
  -p 3006:3000 -v "${DATA_VOL}" \
  "local/new-api:${NEW_TAG}"

wait_healthy 3006 BLUE

echo "[4/7] Switching nginx traffic 3005 -> 3006 (both containers alive)..."
sed -i "s/127.0.0.1:3005/127.0.0.1:3006/g" "${NGINX_UPSTREAM}"
nginx -s reload || systemctl reload nginx
sleep 2

drain_port 3005 new-api-green
docker stop -t "${STOP_TIMEOUT}" new-api-green
docker rm new-api-green

echo "[5/7] Starting new-api-green (3005) with local/new-api:${NEW_TAG}..."
docker run -d --name new-api-green --restart unless-stopped \
  --network "${NETWORK}" \
  --env-file "${ENV_FILE}" \
  -p 3005:3000 -v "${DATA_VOL}" \
  "local/new-api:${NEW_TAG}"

wait_healthy 3005 GREEN

echo "[6/7] Switching nginx traffic 3006 -> 3005 (both containers alive)..."
sed -i "s/127.0.0.1:3006/127.0.0.1:3005/g" "${NGINX_UPSTREAM}"
nginx -s reload || systemctl reload nginx
sleep 2

drain_port 3006 new-api-blue
docker stop -t "${STOP_TIMEOUT}" new-api-blue
docker rm new-api-blue

echo "[7/7] Deployment complete. Final status:"
docker ps --format "table {{.Names}}\t{{.Image}}\t{{.Ports}}\t{{.Status}}" | grep -E "new-api|NAMES"
curl -s http://127.0.0.1:3005/ | grep -o "index\.[a-z0-9]*\.js" | head -n 5
