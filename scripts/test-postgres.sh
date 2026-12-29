#!/usr/bin/env bash
# Tests the vault's driver for PostgreSQL against real servers, the oldest and the newest version that
# it knows: containers, reachable only from this machine, that are removed afterwards. Needs docker.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v docker >/dev/null || { echo "docker is needed for the test servers" >&2; exit 1; }

password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
started=()
stop() { for id in "${started[@]}"; do docker rm -fv "$id" >/dev/null 2>&1 || true; done; }
trap stop EXIT

addresses=()
for image in ${IMAGES:-postgres:14 postgres:19}; do
  id=$(POSTGRES_PASSWORD=$password docker run -d --memory 1g -p 127.0.0.1::5432 -e POSTGRES_PASSWORD "$image" -c ssl=on \
    -c ssl_cert_file=/etc/ssl/certs/ssl-cert-snakeoil.pem -c ssl_key_file=/etc/ssl/private/ssl-cert-snakeoil.key -c max_prepared_transactions=5)
  started+=("$id")
  addresses+=("$(docker port "$id" 5432/tcp | head -1)")
done
for id in "${started[@]}"; do
  for _ in $(seq 90); do
    # The first start sets the server up, and only the real one listens to others.
    docker logs "$id" 2>&1 | grep -A20 'init process complete' | grep -q 'ready to accept connections' && break
    sleep 1
  done
done
export AIPM_TEST_POSTGRES_PASSWORD=$password
AIPM_TEST_POSTGRES=$(IFS=,; echo "${addresses[*]}")
export AIPM_TEST_POSTGRES
echo "Test servers: $AIPM_TEST_POSTGRES"
# All of them take more than the ten minutes that go test gives a run by itself.
"${GO:-go}" test -count=1 -timeout 30m ./internal/vault/driver "$@"
