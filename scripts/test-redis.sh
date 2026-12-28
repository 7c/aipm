#!/usr/bin/env bash
# Tests the vault's driver for Redis and Valkey against real servers: containers, reachable only from
# this machine, that are removed afterwards. The first one speaks without encryption. Needs docker.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v docker >/dev/null || { echo "docker is needed for the test servers" >&2; exit 1; }

password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
work=$(mktemp -d)
started=()
stop() {
  for id in "${started[@]}"; do docker rm -fv "$id" >/dev/null 2>&1 || true; done
  rm -f "$work/server.key" "$work/server.crt" "$work/plain.conf" "$work/tls.conf"
  rmdir "$work"
}
trap stop EXIT

openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=redis-test -keyout "$work/server.key" -out "$work/server.crt" 2>/dev/null
printf 'requirepass %s\n' "$password" >"$work/plain.conf"
printf 'requirepass %s\nport 0\ntls-port 6379\ntls-cert-file /test/server.crt\ntls-key-file /test/server.key\ntls-auth-clients no\n' "$password" >"$work/tls.conf"
chmod 755 "$work"; chmod 644 "$work"/* # the server in there is another user

addresses=()
conf=plain
for image in ${IMAGES:-redis:6.2 redis:8 valkey/valkey:9}; do
  program=redis-server; case "$image" in valkey*) program=valkey-server;; esac
  id=$(docker run -d --memory 512m -v "$work:/test:ro" -p 127.0.0.1::6379 "$image" "$program" "/test/$conf.conf")
  started+=("$id")
  addresses+=("$(docker port "$id" 6379/tcp | head -1)")
  conf=tls
done
for id in "${started[@]}"; do
  for _ in $(seq 60); do
    docker logs "$id" 2>&1 | grep -q 'Ready to accept connections' && break
    sleep 0.5
  done
done
export AIPM_TEST_REDIS_PASSWORD=$password
AIPM_TEST_REDIS=$(IFS=,; echo "${addresses[*]}")
export AIPM_TEST_REDIS
echo "Test servers: $AIPM_TEST_REDIS"

"${GO:-go}" test -count=1 ./internal/vault/driver "$@"
