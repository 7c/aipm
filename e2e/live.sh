#!/usr/bin/env bash
# Tests an installed AIPM server through the address people and machines really use: DNS, TLS,
# the reverse proxy in front, the sign-in, pairing, the live stream, the agents' API.
#
#   ./e2e/live.sh https://aipm.example.net        (or: make e2e-live URL=https://aipm.example.net)
#
# Run it on the machine the server runs on: it signs its first browser in with `aipm login`, which
# needs the server's data directory, and it cleans up with the admin token from there, past the
# proxy, so that a dead network leaves nothing behind. AIPM_URL (a loopback address) and AIPM_HOME
# say where that server is when it is not on the default port with the default directory.
#
# The server holds real work, so this only lets in machines and browsers of its own, named
# "AIPM live test", and takes every one of them away again, also when it is interrupted. It makes no
# project, plan, note or answer, changes no setting, never restarts anything, and does not test
# limits. What it asks for counts towards them: 5 of the 20 requests per address in ten minutes.
set -uo pipefail

URL=${1:-}
URL=${URL%/}
case "$URL" in
  https://* | http://*) ;;
  *) echo "usage: $0 https://<the server's address>"; exit 2 ;;
esac
HOST=${URL#*://}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BIN="$ROOT/bin/aipm"
BROWSER=chrome
WORK=$(mktemp -d "${TMPDIR:-/tmp}/aipm-live.XXXXXX")
ART="$ROOT/e2e/artifacts"
RUN=$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')
NAME="AIPM live test $RUN"
DESK="aipm-live-desk-$$" PHONE="aipm-live-phone-$$"
SESSION=$DESK
secret=""; mine=(); browsers=() # what this run asked with, the codes it showed, the browsers it signed in
case "${AIPM_URL:-}" in
  http://127.0.0.1* | http://localhost* | 'http://[::1]'*) LOCAL=${AIPM_URL%/} ;;
  *) LOCAL=http://127.0.0.1:7717 ;; # AIPM_URL or `aipm connect` may lead elsewhere, also back here from outside
esac
[ -x "$BIN" ] || { echo "bin/aipm is missing; run make build"; exit 2; }
export NO_COLOR=1 AIPM_COLOR=never
mkdir -p "$ART"
rm -f "$ART"/live-*.png

desk() { SESSION=$DESK; }
phone() { SESSION=$PHONE; }
curl() { command curl -m 15 "$@"; } # a connection that hangs must not hold this up
on_server() { env -u AIPM_PROJECT -u AIPM_TOKEN -u CLAUDE_CODE_SESSION_ID AIPM_URL="$LOCAL" "$BIN" "$@"; }
# past_proxy <header> <curl arguments> <path>: a request to the server itself. The header holds a
# secret, so curl reads it from its input and nobody sees it in the list of processes.
past_proxy() {
  local header=$1 path=${*: -1} args=("${@:2:$#-2}")
  curl -fsS -H @- ${args[@]+"${args[@]}"} "$LOCAL$path" 2>/dev/null <<<"$header"
}
as_admin() { past_proxy "Authorization: Bearer $(cat "${AIPM_HOME:-$HOME/.aipm}/token" 2>/dev/null)" "$@"; }
# tokens <text in the name>: the ids of the tokens whose name has it; fails when nobody can say.
tokens() {
  local list; list=$(as_admin /api/v1/tokens) || return 1
  grep -o '{[^}]*}' <<<"$list" | grep -F "$1" | while read -r t; do json id <<<"$t"; done
  return 0 # none is an answer too
}
# note_browser: remembers which of the signed-in browsers the one in front is, if it is signed in.
# Its cookie says so, also when its page cannot reach the server any more.
note_browser() {
  local cookie id
  cookie=$(ab cookies get 2>/dev/null | grep -oE 'aipm_session=[0-9a-f]+' | head -1)
  [ -n "$cookie" ] || return 1
  id=$(past_proxy "Cookie: $cookie" /api/v1/browsers | grep -o '{[^}]*}' | grep '"current":true' | json id)
  [ -n "$id" ] || return 1
  case " ${browsers[*]-} " in *" $id "*) ;; *) browsers+=("$id") ;; esac
}

# Everything here goes past the proxy and ends by itself, also when the network is gone. What was
# only asked for is refused first, so that nothing new is let in while the rest is taken away.
cleanup() {
  trap '' INT TERM
  local left="" id code list
  [ -n "${CONNECT:-}" ] && kill "$CONNECT" 2>/dev/null
  for SESSION in "$PHONE" "$DESK"; do
    note_browser
    code=$(js "$(q pair-code)?.textContent.trim()" | grep -oE '[A-Z]{4}-[A-Z]{4}') && mine+=("$code")
  done
  list=$(as_admin /api/v1/pairings)
  for code in ${mine[@]+"${mine[@]}"}; do
    id=$(grep -o '{[^}]*}' <<<"$list" | grep -F "\"$code\"" | json id)
    [ -n "$id" ] && as_admin -X POST "/api/v1/pairings/$id/refuse" >/dev/null
  done
  for id in $(tokens "AIPM live test"); do as_admin -X DELETE "/api/v1/tokens/$id" >/dev/null; done
  # Once more: one may have been let in while the requests were refused.
  for SESSION in "$PHONE" "$DESK"; do note_browser; ab close >/dev/null 2>&1; done
  for id in ${browsers[@]+"${browsers[@]}"}; do as_admin -X DELETE "/api/v1/browsers/$id" >/dev/null; done
  wait 2>/dev/null
  if ! id=$(tokens "AIPM live test"); then left="It cannot be said whether anything of this test is left: the server does not answer at $LOCAL."
  elif [ -n "$id" ]; then left="Tokens named “AIPM live test” are left."; fi
  list=$(as_admin /api/v1/browsers)
  for id in ${browsers[@]+"${browsers[@]}"}; do case "$list" in *"$id"*) left="$left A browser of this test is still signed in ($id)." ;; esac; done
  [ -z "$left" ] || echo "${R}$left Look at the Agent tokens page and take it away there.${N}"
  rm -rf "$WORK"
}
. "$ROOT/e2e/lib.sh"
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

status_of() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
in_the_app() { echo "$(q sign-in) === null && [...document.querySelectorAll('[data-testid=nav-home]')].some(e => e.getClientRects().length > 0)"; }
# answer <approve|refuse> <code>: presses the button only while the card shows our own code.
# Somebody real may be asking at the same time, and this test must never let them in.
answer() {
  local said
  [[ "$2" =~ ^[A-Z]{4}-[A-Z]{4}$ ]] || { ko "press $1 on our own request" "“$2” is no code"; return 1; }
  said=$(js "(() => { const card = $(q pairing-card), code = $(q pairing-code); if (!card || !code?.textContent.replace(/\\s/g, '').includes('$2')) return 'another request'; $(q "pairing-$1").click(); return 'pressed'; })()")
  [ "$said" = '"pressed"' ] && return 0
  ko "press $1 on our own request" "$said"; return 1
}
stop() { echo "${R}$1 Nothing more is tested.${N}"; summary; exit 1; }

section "The address"
check "the server answers at $URL" curl -fsS "$URL/api/v1/health" || true
[ "$fail" -eq 0 ] || stop "The server does not answer."
contains "it is AIPM with credentials asked of everyone" "$(curl -s "$URL/api/v1/me")" '"auth_required":true'
contains "it serves the web UI" "$(curl -s "$URL/")" "<title>AIPM</title>"
if [ "${URL%%:*}" = https ]; then
  contains "plain http is sent to https" "$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' "http://$HOST/tokens")" "301 $URL/tokens"
  days=$(( ($(date -d "$(openssl s_client -connect "${HOST%%:*}:443" -servername "${HOST%%:*}" </dev/null 2>/dev/null | openssl x509 -noout -enddate | cut -d= -f2)" +%s 2>/dev/null || echo 0) - $(date +%s)) / 86400 ))
  [ "$days" -gt 7 ] && ok "its certificate is good for another $days days" || ko "its certificate is good for another week" "$days days left"
fi
contains "the API refuses a caller without credentials" "$(status_of "$URL/api/v1/projects")" "401"
contains "looking like the web UI is not enough" "$(status_of -H 'Sec-Fetch-Site: same-origin' "$URL/api/v1/projects")" "401"
contains "claiming to come from the machine itself is not enough" "$(status_of -H 'X-Forwarded-For: 127.0.0.1' -H 'X-Real-IP: 127.0.0.1' "$URL/api/v1/projects")" "401"
contains "the agents' tools are refused too" "$(status_of -X POST -H 'Content-Type: application/json' -d '{}' "$URL/mcp")" "401"
contains "so is the live stream" "$(status_of "$URL/api/v1/events/stream")" "401"
contains "another web site cannot call it" "$(status_of -H 'Origin: https://evil.example' "$URL/api/v1/health")" "403"
contains "nobody without credentials sees who is asking" "$(status_of "$URL/api/v1/pairings")" "401"

section "The first browser: a link from aipm login (1280x900)"
link=$(on_server login --json 2>"$WORK/login.err" | json url)
case "$link" in
  "$URL/#login=aipm_ask_"*) ok "aipm login prints a link on this address" ;;
  *) ko "aipm login prints a link on this address" "${link%%login=*} $(head -c 300 "$WORK/login.err")"; stop "Without a signed-in browser nobody can approve." ;;
esac
desk
ab set viewport 1280 900 >/dev/null 2>&1
ab open "$link" >/dev/null 2>&1
eventually "the link signs the browser in" "$(in_the_app)" 20 || stop "Without a signed-in browser nobody can approve."
if note_browser; then ok "it is in the list of signed-in browsers"; else ko "it is in the list of signed-in browsers"; fi
eventually "the secret is gone from the address" "!location.href.includes('aipm_ask_')"
contains "the link works only once" "$(status_of -H 'Content-Type: application/json' -d "{\"secret\":\"${link##*#login=}\"}" "$URL/api/v1/pairings/collect")" "404"
eventually "the live stream runs through the proxy" "$(q live-indicator)?.dataset.state === 'live'" 20
contains "the cookie is out of reach for scripts" "$(js "document.cookie")" '""'
projects=$(js "fetch('/api/v1/projects').then(r => r.json()).then(l => l.length)")
[ "$(js "fetch('/api/v1/pairings').then(r => r.json()).then(l => l.filter(p => p.state === 'waiting').length)")" = 0 ] \
  || stop "Somebody else is asking to be let in right now. Answer them first."

section "A phone asks to be let in (390x844)"
phone
ab set viewport 390 844 >/dev/null 2>&1
go "/"
eventually "the phone gets the sign-in page" "$(q pair-start) != null" 20
no_sideways_scroll "the sign-in page"
tap pair-start
eventually "it shows a code and waits" "/^[A-Z]{4}-[A-Z]{4}\$/.test($(q pair-code)?.textContent.trim())" || stop "The server takes no requests now."
code=$(js "$(q pair-code).textContent.trim()" | tr -d '"'); mine+=("$code")
ab screenshot "$ART/live-phone-waiting.png" >/dev/null 2>&1
desk
card_for "the desktop shows the phone's request with the same code" "$code"
eventually "marked as full access" "$(q pairing-card)?.dataset.kind === 'browser' && $(q pairing-card).textContent.includes('Full access')"
ab screenshot "$ART/live-desk-browser.png" >/dev/null 2>&1
answer approve "$code"
eventually "it asks once more, with the code" "$(q confirm-ok) != null && document.querySelector('[role=alertdialog], [role=dialog]')?.textContent.includes('$code') === true" \
  && { sleep 0.7; tap confirm-ok; }
phone
eventually "the phone is let in by itself" "$(in_the_app)" 20 || stop "The phone was not let in."
if note_browser; then ok "it is in the list of signed-in browsers"; else ko "it is in the list of signed-in browsers"; fi
eventually "its live stream runs" "$(q live-indicator)?.dataset.state === 'live'" 20
no_sideways_scroll "the app on the phone"
desk
close_card "the desktop says so" "is signed in"

section "A machine asks to be let in: aipm connect ${URL#https://}"
mac="$WORK/mac"
machine_asks "$mac" "${URL#https://}" --name "$NAME" || stop "aipm connect does not ask."
mine+=("$CODE")
phone
card_for "the phone shows the request with the code of the terminal" "$CODE"
eventually "it names the machine" "$(q pairing-card)?.textContent.includes('$NAME') === true"
no_sideways_scroll "the phone with a request"
ab screenshot "$ART/live-phone-machine.png" >/dev/null 2>&1
answer approve "$CODE"
machine_done "the machine is connected" "$mac" 0 "Connected"
close_card "the phone says so" "is connected"
desk
close_card "the desktop shows how it ended, although the phone answered" "is connected"
token=$(json token <"$mac/.aipm/remote.json")
contains "it saved the address of the server" "$(json url <"$mac/.aipm/remote.json")" "$URL"
contains "nobody else can read what it saved" "$(stat -c %a "$mac/.aipm/remote.json" 2>/dev/null || stat -f %Lp "$mac/.aipm/remote.json")" "600"
auth="Authorization: Bearer $token"
contains "the server knows it as an agent" "$(curl -s -H "$auth" "$URL/api/v1/me")" '"role":"agent"'
contains "it can read what is for every agent" "$(status_of -H "$auth" "$URL/api/v1/rules")" "200"
if as_admin /api/v1/settings | grep -q '"cross_project":true'; then
  contains "as the human lets agents work across projects, it sees all of them" "$(status_of -H "$auth" "$URL/api/v1/overview")" "200"
else
  contains "it does not see the projects of others" "$(curl -s -H "$auth" "$URL/api/v1/overview")" '"code":"home_unknown"'
fi
# Nothing is written: there is no such project. What counts is who answers. A proxy that may not write its
# temporary folder lets small requests through and fails with an error of its own on large ones.
for kb in 20 300 3000; do
  head -c "$((kb * 1000))" /dev/zero | tr '\0' x | sed 's/^/{"title":"/; s/$/"}/' >"$WORK/large.json"
  contains "a request of $kb KB reaches AIPM" "$(curl -s -H "$auth" -H 'Content-Type: application/json' --data-binary "@$WORK/large.json" "$URL/api/v1/projects/0xfffff/plans")" '"code":"not_found"'
done
contains "the agents' tools answer it" "$(curl -s -H "$auth" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"aipm live test","version":"1"}}}' "$URL/mcp")" '"serverInfo"'
contains "it cannot see or make tokens" "$(status_of -H "$auth" "$URL/api/v1/tokens")" "403"
contains "it cannot let others in" "$(status_of -H "$auth" "$URL/api/v1/pairings")" "403"
contains "connecting again asks nobody" "$(machine "$mac" connect "${URL#https://}" </dev/null 2>&1)" "Already connected"

section "Requests that get nothing"
stranger="$WORK/stranger"
if [ "${URL%%:*}" = https ]; then
  machine_asks "$stranger" "http://$HOST" --name "$NAME stranger" || stop "aipm connect does not ask."
  contains "an address typed with http:// is taken to https" "$(cat "$stranger/connect.out")" "https://$HOST"
else
  machine_asks "$stranger" "$URL" --name "$NAME stranger" || stop "aipm connect does not ask."
fi
mine+=("$CODE")
desk
card_for "the desktop shows the stranger" "$CODE"
answer refuse "$CODE"
machine_done "the refused machine is told so" "$stranger" 1 "refused"
[ -e "$stranger/.aipm/remote.json" ] && ko "it has saved nothing" || ok "it has saved nothing"
close_card "the card says that it was refused" "was refused"

out=$(curl -s -H 'X-Forwarded-For: 203.0.113.9' -H 'Content-Type: application/json' -d "{\"kind\":\"agent\",\"name\":\"$NAME liar\"}" "$URL/api/v1/pairings")
secret=$(json secret <<<"$out"); code=$(json code <<<"$out"); mine+=("$code")
card_for "a request that lies about its address appears" "$code"
case "$HOST" in
  127.0.0.1* | localhost* | '[::1]'*) printf "  ${Y}skipped: without a proxy in front, a caller on the server's own machine may name any address${N}\n" ;;
  *) eventually "with its real address" "!$(q pairing-card).textContent.includes('203.0.113.9') && /from [0-9a-f.:]+/.test($(q pairing-card).textContent)" ;;
esac
contains "asking alone gives nothing" "$(curl -s -H 'Content-Type: application/json' -d "{\"secret\":\"$secret\"}" "$URL/api/v1/pairings/collect")" '"state":"waiting"'
contains "knowing the code gives nothing" "$(status_of -H 'Content-Type: application/json' -d "{\"secret\":\"$code\"}" "$URL/api/v1/pairings/collect")" "404"
contains "it can be taken back" "$(status_of -H 'Content-Type: application/json' -d "{\"secret\":\"$secret\"}" "$URL/api/v1/pairings/cancel")" "204"
contains "and is gone" "$(status_of -H 'Content-Type: application/json' -d "{\"secret\":\"$secret\"}" "$URL/api/v1/pairings/collect")" "404"
secret=""
close_card "the card says that it ended" "gave up"
ab open "about:blank" >/dev/null 2>&1; ab open "$link" >/dev/null 2>&1
eventually "opening the old link again leaves this browser signed in" "$(in_the_app)" 20

section "Taking access back"
go "/tokens"
eventually "the desktop lists the machine" "[...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('$NAME'))" 15
eventually "the page shows the command for the next machine" "$(q connect-command)?.textContent.includes('aipm connect') === true && $(q connect-command).textContent.includes('$HOST')"
ab screenshot "$ART/live-desk-tokens.png" >/dev/null 2>&1
js "[...document.querySelectorAll('[data-testid=token-row]')].find(r => r.textContent.includes('$NAME')).querySelector('[data-testid=token-revoke]').click(); true" >/dev/null
eventually "revoking asks first, with the name" "$(q confirm-ok) != null && document.querySelector('[role=alertdialog], [role=dialog]')?.textContent.includes('$NAME') === true" \
  && tap confirm-ok
eventually "the machine leaves the list" "![...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('$NAME'))"
contains "its token opens nothing any more" "$(status_of -H "$auth" "$URL/api/v1/overview")" "401"
contains "its commands are refused" "$(machine "$mac" status 2>&1; echo "exit=$?.")" "exit=1."
gone=$(js "fetch('/api/v1/logout', { method: 'POST' }).then(r => r.status)")
contains "the desktop signs out" "$gone" "20"
go "/"
eventually "and is outside" "$(q sign-in) != null" 15
phone
eventually "the phone is still in" "$(in_the_app)"
now=$(js "fetch('/api/v1/projects').then(r => r.json()).then(l => l.length)")
[ "$now" = "$projects" ] && ok "the projects on the server are as they were ($projects)" || ko "the projects on the server are as they were" "$projects before, $now after"
js "fetch('/api/v1/logout', { method: 'POST' }).then(r => r.status)" >/dev/null
go "/"
eventually "the phone signs out" "$(q sign-in) != null" 15
if left=$(tokens "$NAME") && [ -z "$left" ]; then ok "no token of this test is left"; else ko "no token of this test is left" "$left"; fi

summary
