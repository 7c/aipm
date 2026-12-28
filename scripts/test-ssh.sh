#!/usr/bin/env bash
# Tests the vault's driver for servers, and what an agent does with its access, against real ones: small containers with sshd and sudo,
# reachable only from this machine, that are removed afterwards. Needs docker and ssh.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v docker >/dev/null || { echo "docker is needed for the test servers" >&2; exit 1; }

work=$(mktemp -d)
started=()
stop() {
  for id in "${started[@]}"; do docker rm -fv "$id" >/dev/null 2>&1 || true; done
  rm -rf "$work"
}
trap stop EXIT

mkdir "$work/image"
cat >"$work/image/Dockerfile" <<'EOF'
ARG BASE
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -yqq --no-install-recommends openssh-server sudo cron procps >/dev/null; \
    else dnf install -yq openssh-server openssh-clients sudo procps-ng cronie shadow-utils >/dev/null; fi \
 && ssh-keygen -A && mkdir -p /run/sshd /root/.ssh && chmod 700 /root/.ssh && useradd -m deploy
CMD ["/usr/sbin/sshd", "-D", "-e"]
EOF
ssh-keygen -q -t ed25519 -N '' -C test -f "$work/key"

bases=(${IMAGES:-ubuntu:22.04 ubuntu:26.04 almalinux:9})
building=()
for base in "${bases[@]}"; do
  docker build -q --build-arg "BASE=$base" -t "aipm-test-ssh:${base//[:\/]/-}" "$work/image" >/dev/null &
  building+=($!)
done
for one in "${building[@]}"; do wait "$one"; done

addresses=()
for base in "${bases[@]}"; do
  # Where it can mount something, as a user can with FUSE, an account has to end all the same.
  # Elsewhere a profile of the host's AppArmor would reach into the container and refuse root.
  mounts=()
  case $base in ubuntu:*) mounts=(--cap-add SYS_ADMIN --security-opt apparmor=unconfined) ;; esac
  id=$(docker run -d --memory 512m "${mounts[@]}" -p 127.0.0.1::22 "aipm-test-ssh:${base//[:\/]/-}")
  started+=("$id")
  docker exec -i "$id" sh -c 'cat >/root/.ssh/authorized_keys; chmod 600 /root/.ssh/authorized_keys' <"$work/key.pub"
  addresses+=("$(docker port "$id" 22/tcp | head -1)")
done
for address in "${addresses[@]}"; do
  for _ in $(seq 50); do
    ssh -i "$work/key" -p "${address##*:}" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "root@${address%:*}" true 2>/dev/null && break
    sleep 0.2
  done
done
AIPM_TEST_SSH=$(IFS=,; echo "${addresses[*]}")
export AIPM_TEST_SSH AIPM_TEST_SSH_KEY=$work/key
echo "Test servers: $AIPM_TEST_SSH"
"${GO:-go}" test -count=1 ./internal/vault/driver "$@"
[ $# -gt 0 ] || "${GO:-go}" test -count=1 ./internal/cli -run TestOnRealServers
