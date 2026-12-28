# Makes a user. The lines before it say: user, until, latest, groups, others, rules, key.
alone "$user" 1
getent passwd "$user" >/dev/null && fail "there is a user $user already"
for g in $groups; do
  getent group "$g" >/dev/null || fail "there is no group $g"
done
for o in $others; do
  getent passwd "$o" >/dev/null || fail "there is no user $o"
done
if [ -n "$rules" ]; then
  command -v visudo >/dev/null || fail "sudo is not installed there, and this access needs it"
  [ -d /etc/sudoers.d ] || fail "there is no folder /etc/sudoers.d, and this access needs it"
fi
# A number of its own, above those of people and below those of containers: the next user that
# somebody makes does not get it, and with it what may still lie around.
number=
for _ in 1 2 3 4 5 6 7 8 9 10; do
  n=$((65536 + $(od -An -N2 -tu2 /dev/urandom) % 34000))
  if ! getent passwd "$n" >/dev/null && ! getent group "$n" >/dev/null; then
    number=$n
    break
  fi
done
[ -n "$number" ] || fail "there is no free number for a user"
home="${base:-/home}/$user"
[ ! -e "$home" ] || fail "$home is there already"
shell=/bin/bash
[ -x "$shell" ] || shell=/bin/sh
# On a slow server the vault may have given up, and looked whether something is there, before this began.
[ "$(date +%s)" -le "$latest" ] || fail "it is too late for this user: the vault does not wait any more"
groupadd -g "$number" "$user" 2>/dev/null || fail "the group $user cannot be made"
# The day after its end the server itself lets it in no more, whatever keys it has by then.
useradd -u "$number" -g "$number" -m -d "$home" -s "$shell" -p '*' -c 'AIPM Vault, for a time' \
  -e "$(date -u -d "@$((until + 86400))" +%Y-%m-%d)" -G "$(echo "$groups" | sed 's/ /,/g')" "$user" 2>/dev/null || fail "the user $user cannot be made"
chmod 700 "$home"
mkdir -p "$home/.ssh"
# In the time of the server: before OpenSSH 9.1 nothing else is understood.
printf 'expiry-time="%s",restrict,pty,port-forwarding %s\n' "$(date -d "@$until" +%Y%m%d%H%M%S)" "$key" >"$home/.ssh/authorized_keys"
chown "$user:" "$home/.ssh"
chmod 700 "$home/.ssh"
if command -v restorecon >/dev/null; then restorecon -R "$home/.ssh" 2>/dev/null; fi
if [ -n "$rules" ]; then
  file=$(mktemp) || fail "no file can be made there"
  printf '%s\n' "$rules" >"$file"
  if ! visudo -cqf "$file" >/dev/null 2>&1; then
    rm -f "$file"
    fail "sudo does not understand the rules of this access"
  fi
  install -o root -g root -m 440 "$file" "/etc/sudoers.d/$user"
  rm -f "$file"
fi
rm -f "/run/$user.lock"
echo "aipm: made"
