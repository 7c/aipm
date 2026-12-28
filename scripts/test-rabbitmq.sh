#!/usr/bin/env bash
# Tries the example of a driver of one's own (aipm vault driver example) with real RabbitMQ servers:
# two containers, reachable only from this machine, that are removed afterwards. Needs docker,
# python3 and a built bin/aipm.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v docker >/dev/null || { echo "docker is needed for the test servers" >&2; exit 1; }
[ -x bin/aipm ] || { echo "bin/aipm is missing; run make build" >&2; exit 1; }

password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
started=()
work=$(mktemp -d)
stop() { for id in "${started[@]}"; do docker rm -fv "$id" >/dev/null 2>&1 || true; done; rm -rf "$work"; }
trap stop EXIT

bin/aipm vault driver example >"$work/rabbitmq.py"
chmod 700 "$work/rabbitmq.py"
for image in ${IMAGES:-rabbitmq:4-management rabbitmq:3.13-management}; do
  id=$(RABBITMQ_DEFAULT_PASS=$password docker run -d --memory 1g -p 127.0.0.1::15672 -p 127.0.0.1::5672 -e RABBITMQ_DEFAULT_USER=admin -e RABBITMQ_DEFAULT_PASS "$image")
  started+=("$id")
  address="http://$(docker port "$id" 15672/tcp | head -1)"
  for _ in $(seq 90); do
    curl -fsS -u "admin:$password" "$address/api/whoami" >/dev/null 2>&1 && break
    sleep 1
  done
  echo "== $image"
  printf '{"password": "%s"}' "$password" | bin/aipm vault driver try "$work/rabbitmq.py" "$address" --login user=admin --right 'names=shop.*' --right level=write
  python3 "scripts/rabbitmq-used.py" "$work/rabbitmq.py" "$address" "$(docker port "$id" 5672/tcp | head -1)" <<<"$password"
done
