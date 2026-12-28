#!/usr/bin/env bash
# Tests the vault's driver for MySQL and MariaDB against real servers: two containers, reachable
# only from this machine, that are removed afterwards. Needs docker.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v docker >/dev/null || { echo "docker is needed for the test servers" >&2; exit 1; }

password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
started=()
stop() { for id in "${started[@]}"; do docker rm -fv "$id" >/dev/null 2>&1 || true; done; }
trap stop EXIT

addresses=()
for image in ${IMAGES:-mariadb:11.4 mysql:8.4}; do
  id=$(MYSQL_ROOT_PASSWORD=$password MARIADB_ROOT_PASSWORD=$password docker run -d --memory 1g -p 127.0.0.1::3306 -e MYSQL_ROOT_PASSWORD -e MARIADB_ROOT_PASSWORD "$image")
  started+=("$id")
  addresses+=("$(docker port "$id" 3306/tcp | head -1)")
done
for id in "${started[@]}"; do
  for _ in $(seq 90); do
    # The first start sets the server up without a port, then the real one says which port it has.
    docker logs "$id" 2>&1 | grep -Eq 'port: 3306 ' && break
    sleep 1
  done
done
export AIPM_TEST_MYSQL_PASSWORD=$password
AIPM_TEST_MYSQL=$(IFS=,; echo "${addresses[*]}")
export AIPM_TEST_MYSQL
echo "Test servers: $AIPM_TEST_MYSQL"
"${GO:-go}" test -count=1 ./internal/vault/driver "$@"
