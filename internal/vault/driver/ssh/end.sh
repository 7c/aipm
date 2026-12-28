# Removes a user, whatever it left running or lying around. The line before it says: user.
home="${base:-/home}/$user"
number=$(getent passwd "$user" | cut -d: -f3)
if [ -n "$number" ] && [ "$number" -lt 1000 ]; then
  fail "$user is a user of the system there, and not one that the vault made"
fi
rm -f "/etc/sudoers.d/$user"

# What it runs, and what it started as somebody else: Linux remembers who signed in.
running() {
  {
    grep -lxs "$number" /proc/[0-9]*/loginuid | cut -d/ -f3
    cat /proc/[0-9]*/status 2>/dev/null | awk -v u="$number" '$1 == "Pid:" { p = $2 } $1 == "Uid:" && ($2 == u || $3 == u || $4 == u || $5 == u) { print p }'
  } | sort -u | while read -r p; do
    case "$(awk '$1 == "State:" { print $2 }' "/proc/$p/status" 2>/dev/null)" in '' | Z | X) ;; *) echo "$p" ;; esac
  done
}

if [ -n "$number" ]; then
  usermod -e 1970-01-02 "$user" 2>/dev/null || fail "$user cannot be locked"
  if command -v loginctl >/dev/null; then loginctl disable-linger "$user" 2>/dev/null; fi
  tries=0
  while
    pids=$(running)
    [ -n "$pids" ]
  do
    [ "$tries" -lt 40 ] || fail "what $user has started cannot be stopped"
    tries=$((tries + 1))
    # Stopped first, so that nothing new begins while the others end.
    # shellcheck disable=SC2086
    kill -STOP $pids 2>/dev/null
    # shellcheck disable=SC2086
    kill -KILL $pids 2>/dev/null
    sleep 0.1
  done
  find /var/spool/cron /var/spool/at /tmp /var/tmp /dev/shm -xdev -uid "$number" -delete 2>/dev/null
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
echo "aipm: gone"
