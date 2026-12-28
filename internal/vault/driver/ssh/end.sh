# Removes a user, whatever it left running or lying around. The line before it says: user.
alone "$user" 15
home="${base:-/home}/$user"
number=$(getent passwd "$user" | cut -d: -f3)
if [ -n "$number" ] && [ "$number" -lt 1000 ]; then
  fail "$user is a user of the system there, and not one that the vault made"
fi
rm -f "/etc/sudoers.d/$user"

# What it runs, and what it started as somebody else: Linux remembers who signed in. A process
# whose first thread has ended calls itself a zombie, also when others of its threads go on.
running() {
  {
    grep -lxs "$number" /proc/[0-9]*/loginuid | cut -d/ -f3
    cat /proc/[0-9]*/status 2>/dev/null | awk -v u="$number" '$1 == "Pid:" { p = $2 } $1 == "Uid:" && ($2 == u || $3 == u || $4 == u || $5 == u) { print p }'
  } | sort -u | while read -r p; do
    [ -z "$(cat "/proc/$p/task/"*/status 2>/dev/null | awk '$1 == "State:" && $2 != "Z" && $2 != "X" { print "alive"; exit }')" ] || echo "$p"
  done
}

# One that starts itself anew and ends, again and again, is gone before a list of processes has
# been read. But it is always the newest one there is.
newest() {
  try=0
  while [ "$try" -lt 1500 ]; do
    try=$((try + 1))
    read -r _ _ _ _ last </proc/loadavg
    by=
    read -r by <"/proc/$last/loginuid"
    if [ "$by" = "$number" ] && kill -KILL "$last"; then echo "$last"; fi
  done 2>/dev/null
}

# Everything that the user started, until nothing is left of it.
stop() {
  tries=0
  while
    # All at once, as the user itself: nothing can start in between.
    if command -v setpriv >/dev/null; then setpriv --reuid "$number" --clear-groups sh -c 'kill -KILL -1' 2>/dev/null; fi
    pids=$(running)
    [ -n "$pids$(newest)" ]
  do
    [ "$tries" -lt 40 ] || fail "what $user has started cannot be stopped"
    tries=$((tries + 1))
    # Stopped first, so that nothing new begins while the others end.
    # shellcheck disable=SC2086
    [ -z "$pids" ] || kill -STOP $pids 2>/dev/null
    # shellcheck disable=SC2086
    [ -z "$pids" ] || kill -KILL $pids 2>/dev/null
    sleep 0.1
  done
}

if [ -n "$number" ]; then
  usermod -e 1970-01-02 "$user" 2>/dev/null || fail "$user cannot be locked"
  if command -v loginctl >/dev/null; then loginctl disable-linger "$user" 2>/dev/null; fi
  stop
  find /var/spool/cron /var/spool/at /tmp /var/tmp /dev/shm /run/lock /var/crash -xdev -uid "$number" -delete 2>/dev/null
  stop # what one of those has started meanwhile; when the user is removed, nobody knows its number any more
fi

awk -v h="$home/" 'index($2, h) == 1 { print $2 }' /proc/mounts | sort -r | sed 's/\\\([0-7][0-7][0-7]\)/\\0\1/g' | while read -r mount; do
  umount -l "$(printf '%b' "$mount")" 2>/dev/null
done
if [ -n "$number" ]; then userdel -r "$user" >/dev/null 2>&1; fi
rm -rf --one-file-system -- "$home" 2>/dev/null
if getent group "$user" >/dev/null; then groupdel "$user" 2>/dev/null; fi

if getent passwd "$user" >/dev/null || getent group "$user" >/dev/null; then fail "$user cannot be removed"; fi
if [ -e "$home" ] || [ -L "$home" ]; then fail "the home folder of $user cannot be removed"; fi
if [ -e "/etc/sudoers.d/$user" ]; then fail "the rights of $user cannot be removed"; fi
rm -f "/run/$user.lock"
echo "aipm: gone"
