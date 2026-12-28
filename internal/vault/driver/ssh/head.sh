# What every script of the vault begins with. The lines before it say: user, home.
set -u
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL
umask 022
fail() {
  echo "$*" >&2
  exit 1
}
[ "$(id -u)" = 0 ] || fail "$(id -un) is not root there, and cannot do everything with sudo"
for tool in useradd userdel usermod groupadd getent awk sed grep find stat date od install flock; do
  command -v "$tool" >/dev/null || fail "$tool is not there: it has to be a Linux server with the usual tools for users"
done
base=$(useradd -D | sed -n 's/^HOME=//p')
# One script at a time works on a user. When the vault has given up on a slow server, the script goes
# on there: what removes the user has to wait for the one that makes it.
alone() {
  umask 077 # whoever can read a file can lock it
  exec 9>"/run/$1.lock" || fail "nothing can be written to /run there"
  umask 022
  flock -w "$2" 9 || fail "the server is still busy with $1"
}
