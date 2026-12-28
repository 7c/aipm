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
for tool in useradd userdel usermod groupadd getent awk sed grep find stat date od install; do
  command -v "$tool" >/dev/null || fail "$tool is not there: it has to be a Linux server with the usual tools for users"
done
base=$(useradd -D | sed -n 's/^HOME=//p')
