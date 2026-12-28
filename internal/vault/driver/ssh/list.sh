# Lists the users of the vault, each with how many connections it has open.
{
  getent passwd | cut -d: -f1,3
  for file in /etc/sudoers.d/aipm_*; do [ -e "$file" ] && echo "${file##*/}:"; done
} | grep '^aipm_' | sort -t: -k1,1 -u | while IFS=: read -r name number; do
  open=0
  [ -z "$number" ] || open=$(cat /proc/[0-9]*/status 2>/dev/null | awk -v u="$number" '$1 == "Name:" { n = $2 } $1 == "Uid:" && $2 == u && n ~ /^sshd/ { c++ } END { print c + 0 }')
  echo "aipm: $name $open"
done
echo "aipm: listed"
