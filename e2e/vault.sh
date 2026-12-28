#!/usr/bin/env bash
# Real-browser tests of the vault: aipm vault serve, its page and a passkey (in software).
#
# Each viewport has a vault of its own, from the first start on: it is set up, a service is added
# and offered, an AIPM server asks for a project, the owner approves with the passkey, the login
# arrives sealed, and the access ends. Then a real AIPM server is connected to it: its agent asks, the
# board shows what waits, and the login reaches a program of the agent. At a database (redis.mjs stands
# in for one) the owner allows something beforehand, and the agent gets in without asking. queue.mjs is
# a driver of the owner's own: the vault gives its admin a new password, and the agent an account.
#
#   ./e2e/vault.sh                    desktop, then phone (Chrome)
#   AIPM_E2E_BROWSER=firefox ...      the same in the installed Firefox (geckodriver)
#   AIPM_E2E_VIEWPORT=phone ...       only one of them; with a port of its own (AIPM_E2E_PORT) both
#                                     can run at the same time
#   AIPM_E2E_KEEP=1 ...               keep the work directory
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BIN="$ROOT/bin/aipm"
BROWSER=${AIPM_E2E_BROWSER:-chrome}
PORT=${AIPM_E2E_PORT:-7796}
WDPORT=${AIPM_E2E_WD_PORT:-$((PORT + 200))}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/aipm-vault-e2e.XXXXXX")
SESSION="aipm-vault-$$"
ART="$ROOT/e2e/artifacts"
PHRASE="correct horse battery staple"
export NO_COLOR=1

[ -x "$BIN" ] || { echo "bin/aipm is missing; run make build"; exit 2; }
mkdir -p "$ART"

cleanup() {
  [ -n "${DEVICE:-}" ] && kill "$DEVICE" 2>/dev/null
  [ -n "${HOSTILE:-}" ] && kill "$HOSTILE" 2>/dev/null
  [ -n "${CACHE:-}" ] && kill "$CACHE" 2>/dev/null
  ab close >/dev/null 2>&1
  [ -n "${DRIVER:-}" ] && kill "$DRIVER" 2>/dev/null
  [ -n "${SERVER:-}" ] && kill "$SERVER" 2>/dev/null
  [ -n "${BOARD:-}" ] && kill "$BOARD" 2>/dev/null
  wait 2>/dev/null
  if [ -n "${AIPM_E2E_KEEP:-}" ] || [ "$fail" -gt 0 ]; then echo "${D}work directory kept: $WORK${N}"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT
. "$ROOT/e2e/lib.sh"

# The page is used the way a person reads it: buttons by their words, fields by their labels.
SEEN="const seen = e => e.getClientRects().length > 0;"
marked=0
# mark <js expression for an element>: gives it a name for the browser's driver.
mark() {
  marked=$((marked + 1))
  local deadline=$((SECONDS + 10)) out
  while [ "$SECONDS" -lt "$deadline" ]; do
    out=$(js "(() => { $SEEN const e = $1; if (!e) return 'none'; e.dataset.e2e = 'm$marked'; e.scrollIntoView({ block: 'center' }); return 'ok'; })()")
    case "$out" in *ok*) return 0 ;; esac
    sleep 0.2
  done
  return 1
}
# press <name of the button> [testid of the part it is in]
press() {
  local in="document"; [ -n "${2:-}" ] && in="($(q "$2") ?? document.createElement('p'))"
  mark "[...$in.querySelectorAll('button, a')].filter(seen).find(b => !b.disabled && (b.getAttribute('aria-label') ?? b.textContent).trim() === $(quoted "$1"))" || { ko "press $1" "there is no such button"; ab screenshot "$ART/fail-vault-$marked.png" >/dev/null 2>&1; return 1; }
  tap_at "[data-e2e=\"m$marked\"]" "press $1"
}
# field <label> <text> [testid of the part it is in]
field() {
  local in="document"; [ -n "${3:-}" ] && in="($(q "$3") ?? document.createElement('p'))"
  mark "(l => l && document.getElementById(l.htmlFor))([...$in.querySelectorAll('label[for]')].filter(seen).find(l => l.textContent.trim() === $(quoted "$1")))" || { ko "fill in $1" "there is no such field"; return 1; }
  ab fill "[data-e2e=\"m$marked\"]" "$2" >/dev/null 2>&1 || ko "fill in $1" "it cannot be filled in"
}
# choose <testid of a select> <value>
choose() { tap "$1" && tap "$1-option-$2"; }
# tick <label of a checkbox>
tick() {
  mark "[...document.querySelectorAll('[role=checkbox]')].filter(seen).find(b => b.getAttribute('aria-label') === $(quoted "$1"))" || { ko "tick $1" "there is no such checkbox"; return 1; }
  tap_at "[data-e2e=\"m$marked\"]" "tick $1"
}
says() { eventually "$1" "document.body.textContent.includes($(quoted "$2"))" "${3:-10}"; }
# pluck <path in JavaScript>: that part of the JSON on standard input.
pluck() { node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{const v=eval("("+s+")")'"$1"';console.log(typeof v==="string"?v:JSON.stringify(v))})'; }

# confirm <words the question must have>: the owner reads what will happen and uses the passkey.
confirm() {
  eventually "the vault asks: $1" "$(q confirm-power)?.textContent.includes($(quoted "$1")) === true"
  press "Confirm with a passkey" confirm-power
  eventually "and does it once the passkey has answered" "$(q confirm-power) === null"
}
# tidy <page> <name of its picture> [testid of the part to look at]: what every page has to be on every screen.
tidy() {
  no_sideways_scroll "$1"
  if [ "$PHONE" = 1 ]; then
    eventually "$1: every control is large enough for a finger" "(() => { $SEEN
      const small = [...(${3:+$(q "$3") ?? }document).querySelectorAll('button, input, a, [role=combobox]')].filter(seen).filter(e => { const r = (e.closest('label') ?? e).getBoundingClientRect(); return r.height < 43.5; });
      return small.length === 0 || small.map(e => (e.getAttribute('aria-label') ?? e.textContent).trim() + ' ' + e.getBoundingClientRect().height).join('; '); })()" 5
  fi
  ab screenshot "$ART/$LABEL-vault-$2.png" >/dev/null 2>&1
}
start_vault() {
  : >"$DATA.out"
  (cd "$WORK" && HOME="$WORK/$LABEL" exec "$BIN" vault serve --addr "127.0.0.1:$PORT" --data "$DATA" --drivers "$DRIVERS" >"$DATA.out" 2>&1) &
  SERVER=$!
  for _ in $(seq 1 50); do curl -fsS "$URL/api/v1/state" >/dev/null 2>&1 && return; sleep 0.1; done
  ko "the vault starts" "$(tail -3 "$DATA.out")"
}
# as_aipm <method> <path> [body]: what an AIPM server sends with its key.
as_aipm() { curl -sS -X "$1" -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" ${3:+-d "$3"} "$URL$2"; }
ask() {
  as_aipm POST /api/v1/requests "{\"project\":{\"handle\":\"0x995\",\"name\":\"Web shop\"},\"package_id\":\"$PACK\",\"hours\":$1,\"reason\":\"$2\",\"recipient\":\"$PUBLIC\"}" | pluck .id
}

# as_agent <command>...: an agent of the project "Web shop", on the machine of the AIPM server.
as_agent() { (cd "$SHOP" && AIPM_URL="http://localhost:$BOARDPORT" AIPM_HOME="$WORK/agent-$LABEL" AIPM_SESSION="claude:e2e-shop" "$BIN" "$@" 2>&1); }
at_board() { URL="http://localhost:$BOARDPORT" go "$1"; }

# on_card <name of a service> <name of a button there>
on_card() {
  mark "[...[...document.querySelectorAll('[data-testid=service]')].find(s => s.querySelector('h3').textContent === $(quoted "$1")).querySelectorAll('button')].find(b => b.textContent.trim() === $(quoted "$2"))"
  tap_at "[data-e2e=\"m$marked\"]" "press $2 at $1"
}
quiet() { eventually "the notice at the bottom goes by itself" "document.querySelector('[data-slot=toast-list] li') === null"; }

# own_kind: a service that the vault does not know, through a program of the owner's.
own_kind() {
  local state="$DRIVERS/.state.json" out code
  echo '{"password":"by-hand-7","accounts":{}}' >"$state"
  contains "the vault says at its start which driver it found" "$(cat "$DATA.out")" "Message queue"
  contains "and why it does not take another" "$(cat "$DATA.out")" "not used: $DRIVERS/broken.sh"
  go /services
  press "Add a service"
  choose kind queue
  eventually "the owner reads whose program does this kind" "$(q program)?.textContent.includes('queue.mjs') === true"
  field "Name" "Orders queue" add-service
  field "Address" "127.0.0.1" add-service
  field "Admin user" "keeper" add-service; field "Password" "wrong" add-service
  tidy "the form that a driver asks for" 21-own-kind
  press "Add the service…"
  eventually "the words of the driver are in the form" "$(q add-service)?.querySelector('[data-testid=error-note]')?.textContent.includes('the queue does not take this login') === true"
  field "Password" "by-hand-7" add-service
  press "Add the service…"
  eventually "and in the question, how it signs in" "$(q confirm-power)?.textContent.includes('Your own program queue.mjs signs in there. It says: On this machine only') === true"
  confirm "Add “Orders queue” at 127.0.0.1:5999."
  press "Set the ceiling"
  choose ceiling-level read; field "Queues: only these" "shop.*" ceiling-form; choose ceiling-hours 24
  press "Set the ceiling…"
  confirm "What it may do: Read; Queues: shop.*"
  quiet
  on_card "Orders queue" "Offer a package"
  field "Title" "Read the orders queue" package-form
  choose rights-level write; field "Queues" "shop.orders" package-form; choose package-hours 24
  press "Offer it…"
  says "the vault holds it to the ceiling" "this is above the ceiling of “Orders queue”: What it may do"
  choose rights-level read
  press "Offer it…"
  confirm "Queues: shop.orders"
  quiet

  eventually "the password is the one that was typed in" "$(q password)?.textContent.includes('the one that was typed in') === true"
  on_card "Orders queue" "New password"
  choose password-every 30
  tidy "a new password for the vault's account" 22-password password-form
  press "Change the password…"
  confirm "Change the password of the vault's account on “Orders queue” now, and again every 30 days."
  eventually "then only the vault knows it" "$(q password)?.textContent.includes('known only to the vault, since') === true && $(q password).textContent.includes('changes it every 30 days')"
  NEW=$(pluck .password <"$state")
  case "$NEW" in *_Aa1) ok "the service has a new one" ;; *) ko "the service has a new one" "it is still ${NEW:0:3}…" ;; esac
  quiet
  tidy "a service with a password of its own" 23-password-changed
  on_card "Orders queue" "Try the login"
  eventually "and the vault gets in with it" "$(q check)?.textContent.includes('The admin login works.') === true"

  code=$(as_agent vault ask read-the-orders-queue --hours 2 --reason "Look at the queue" | grep -oE 'V[0-9]+' | head -1)
  go /
  press "Approve…"
  confirm "for 2 hours."
  eventually "the driver makes the account" "$(q access)?.textContent.includes('Ends in 1h 59m') === true"
  for _ in $(seq 1 50); do as_agent vault --json | pluck ".asks.find(a => a.code === '$code').status" | grep -q active && break; sleep 0.2; done
  # shellcheck disable=SC2016
  out=$(as_agent vault run "$code" -- node -e 'const { readFileSync } = require("fs"); const a = JSON.parse(readFileSync(process.argv[1])).accounts[process.env.ACCESS_USER]; console.log(a?.password === process.env.ACCESS_PASSWORD, a?.rights.level, a?.rights.queues.join(), process.env.ACCESS_ADDRESS)' "$state")
  contains "with the rights of the package, and the agent has its login" "$out" "true read shop.orders 127.0.0.1:5999"
  press "End now" access
  tap confirm-ok
  eventually "ended, it is gone" "$(q access) === null"
  contains "also at the service" "$(cat "$state")" '"accounts":{}'

  # An account that somebody has touched at the service leaves something behind.
  as_agent vault ask read-the-orders-queue --hours 2 --reason "Look at it again" >/dev/null
  go /
  press "Approve…"
  confirm "for 2 hours."
  eventually "a second one is there" "$(q access)?.textContent.includes('Ends in 1h 59m') === true"
  quiet
  sed -i.old -E 's/"password":"[^"]+","rights"/"password":"","rights"/' "$state" && rm -f "$state.old"
  press "End now" access
  tap confirm-ok
  eventually "what stays of it waits for the owner" "$(q stays)?.textContent.includes('Its queue shop.orders.new is still there, with 3 messages') === true && $(q access) === null"
  eventually "and is counted" "document.title === '(1) AIPM Vault'"
  quiet
  tidy "what stays of an access" 24-stays
  press "I have seen to it" stays
  eventually "seen to, it is gone" "$(q stays) === null && document.title === 'AIPM Vault'"
}

# beforehand: the owner says yes to what is still to come, and is not asked again.
beforehand() {
  node "$ROOT/e2e/redis.mjs" "by-hand-9" >"$WORK/cache-$LABEL" &
  CACHE=$!
  for _ in $(seq 1 50); do [ -s "$WORK/cache-$LABEL" ] && break; sleep 0.1; done
  go /services
  press "Add a service"
  choose kind redis
  field "Name" "Cache" add-service
  field "Address" "127.0.0.1:$(cat "$WORK/cache-$LABEL")" add-service
  field "Password" "by-hand-9" add-service
  choose login-tls unchecked
  press "Add the service…"
  confirm "Add “Cache”"
  press "Set the ceiling"
  choose ceiling-level read; field "In these keys" "shop:*" ceiling-form; choose ceiling-hours 24
  press "Set the ceiling…"
  confirm "Change “Cache”."
  quiet
  on_card "Cache" "Offer a package"
  field "Title" "Read the cache" package-form
  choose rights-level read; field "Keys" "shop:*" package-form; choose package-hours 24
  press "Offer it…"
  confirm "Read the cache"

  contains "the first time the agent asks as ever" "$(as_agent vault ask read-the-cache --hours 2 --reason "Look at the carts")" "The human answers"
  go /
  press "Always allow…" request
  eventually "the owner reads what this means" "$(q always)?.textContent.includes('without asking you, this time and from now on') === true"
  choose stand-hours 4
  field "How many a day" "2" always
  tidy "a standing approval that is given" 18-always request
  press "Allow it from now on…"
  confirm "Give a project this access from now on without asking you: for 4 hours at most, 2 times a day at most, and for the next 30 days."
  eventually "what waited is granted" "$(q request) === null && $(q access)?.textContent.includes('Granted by your standing approval') === true"
  eventually "and the approval is on the page with its limits" "$(q standing)?.textContent.includes('For 4 hours at most, 2 times a day, only from') === true"

  local out code
  out=$(as_agent vault ask read-the-cache --hours 4 --reason "Look again")
  contains "from now on the agent gets it at once" "$out" "The human allowed this beforehand"
  code=$(echo "$out" | grep -oE 'V[0-9]+' | head -1)
  for _ in $(seq 1 50); do as_agent vault --json | pluck ".asks.find(a => a.code === '$code').status" | grep -q active && break; sleep 0.2; done
  out=$(as_agent vault run "$code" -- node "$ROOT/e2e/redis.mjs" login)
  contains "with an account that the vault made for it" "$out" "the database lets it in"
  contains "more than that waits" "$(as_agent vault ask read-the-cache --hours 1 --reason "Once more")" "The human answers"
  eventually "and the owner reads why" "$(q request)?.textContent.includes('Your standing approval does not cover this: it grants 2 a day, and has done so.') === true"
  tidy "standing approvals" 19-standing
  press "Decline" request
  press "Decline it" request
  eventually "declined, it is gone" "$(q request) === null"

  press "Ask me again" standing
  tick "End what it has granted too"
  tidy "taking a standing approval back" 20-ask-again standing
  press "Take it back now" standing
  eventually "taken back, it is gone with what it granted" "$(q standing) === null && $(q access) === null"
  contains "the agent hears that it is over" "$(as_agent vault)" "has ended"
  contains "and the owner is asked again" "$(as_agent vault ask read-the-cache --hours 1 --reason "After that")" "The human answers"
  press "Decline" request
  press "Decline it" request
  eventually "until they say so again" "$(q request) === null"
  kill "$CACHE"; wait "$CACHE" 2>/dev/null; CACHE=""
}

# board: AIPM and the vault together, from the page that connects them to the end of an access.
board() {
  BOARDPORT=$((PORT + 100)) SHOP="$WORK/shop-$LABEL"
  mkdir -p "$SHOP" "$WORK/board-$LABEL"
  (cd "$WORK/board-$LABEL" && AIPM_HOME="$WORK/board-$LABEL/home" AIPM_URL="http://localhost:$BOARDPORT" exec "$BIN" serve --addr "127.0.0.1:$BOARDPORT" >"$WORK/board-$LABEL/out" 2>&1) &
  BOARD=$!
  for _ in $(seq 1 50); do curl -fsS "http://localhost:$BOARDPORT/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
  local handle out
  handle=$(as_agent project --name "Web shop" --stack go | grep -oE '0x[0-9a-f]+' | head -1)
  contains "without a vault the agent is told so" "$(as_agent vault)" "not connected"

  at_board /vault
  says "the board says what to do first" "aipm vault serve"
  tidy "the page to connect a vault" 13-connect vault-page
  field "Address of the vault" "http://localhost:$PORT" vault-page
  field "Key of this server" "aipm_vault_0000" vault-page
  press "Connect" vault-page
  says "a wrong key is refused" "the vault does not know this key"
  field "Key of this server" "$KEY" vault-page
  press "Connect" vault-page
  eventually "with the right one it is connected" "$(q vault-link)?.dataset.state === 'open'"
  eventually "and the key is not on the page" "!document.documentElement.outerHTML.includes('$KEY')"
  tidy "the page of a connected vault" 14-connected vault-page

  at_board /
  out=$(as_agent vault ask look-at-the-numbers --hours 2 --reason "Compare the <b>numbers</b>")
  contains "the agent asks with one command" "$out" "V1"
  eventually "the board shows by itself what it wants" "$(q vault-ask)?.textContent.includes('“Look at the numbers” on Statistics') === true"
  eventually "with the words of the agent as they are" "$(q vault-ask)?.textContent.includes('Compare the <b>numbers</b>') === true"
  eventually "and the machine it comes from" "$(q vault-ask)?.textContent.includes(\"Asked from AIPM's own machine\") === true"
  eventually "and counts it" "document.title === '(1) AIPM' && $(q needs-you)?.dataset.count === '1'"
  eventually "it is answered at the vault" "$(q vault-ask)?.querySelector('a[target=_blank]')?.href === 'http://localhost:$PORT/'"
  tidy "what a project asks for, on the board" 15-ask vault-ask
  contains "the login is not there yet" "$(as_agent vault run V1 -- true)" "V1"

  go /
  press "Approve…"
  eventually "the owner sees which machine asked before the yes" "$(q confirm-power)?.textContent.includes(\"AIPM's own machine, says AIPM\") === true"
  confirm "Give a project this access for 2 hours."
  at_board /
  eventually "the board says that the account is to be made by hand" "$(q vault-ask)?.textContent.includes('Make its account yourself') === true" 20
  go /
  field "User" "guest" access; field "Password" "by-hand-2" access
  press "The account is made" access
  eventually "the login is handed over" "$(q access)?.textContent.includes('Ends in 1h 59m') === true"

  at_board "/p/$handle"
  tap tab-access
  eventually "the project's page shows what is open and for how long" "$(q ask-V1)?.textContent.includes('Ends in 1h 59m') === true && $(q ask-V1).textContent.includes('Granted by you')" 20
  tidy "the access of a project" 16-access access-page
  # shellcheck disable=SC2016
  out=$(as_agent vault run V1 -- sh -c 'echo "in as $ACCESS_USER"; [ "$ACCESS_PASSWORD" = by-hand-2 ] && echo "with the password"')
  contains "a program of the agent finds the login" "$out" "in as guest"
  contains "all of it" "$out" "with the password"
  press "End now" access-page
  tap confirm-ok
  eventually "ended on the board, the account is to be removed" "$(q vault-ask)?.textContent.includes('Remove the account') === true" 20
  go /
  press "I removed it" access
  at_board "/p/$handle/access"
  eventually "then nothing is open any more" "$(q asks-over) !== null && $(q vault-ask) === null && $(q access-page).textContent.includes('has no login')" 20
  tap asks-over
  eventually "and it is among those that are over" "$(q ask-V1)?.dataset.status === 'ended'"

  beforehand
  own_kind

  # the server gets a new key. What was opened under the old one is still open at the vault.
  as_agent vault ask look-at-the-numbers --hours 2 --reason "Compare again" >/dev/null
  go /
  press "Approve…"
  confirm "for 2 hours."
  field "User" "guest" access; field "Password" "by-hand-3" access
  press "The account is made" access
  eventually "a second access runs" "$(q access)?.textContent.includes('Ends in 1h 59m') === true"
  contains "and the agent sees it" "$(as_agent vault)" "ends in 1h 59m"
  local old=$KEY
  press "Keys"
  press "Take its key away" client
  press "Take it away now" client
  eventually "the server's key is taken away" "$(q client) === null"
  press "Let in an AIPM server"
  press "Let it in…"
  confirm "Let in the AIPM server “AIPM”"
  eventually "it gets a new one" "/aipm_vault_[0-9a-f]+/.test($(q new-key)?.textContent)"
  KEY=$(js "$(q new-key).textContent.match(/aipm_vault_[0-9a-f]+/)[0]" | tr -d '"')
  press "I have it"
  at_board /vault
  eventually "the board says that the vault refuses it" "$(q vault-link)?.dataset.state === 'refused'" 15
  press "Disconnect" vault-page
  tap confirm-ok
  field "Address of the vault" "http://localhost:$PORT" vault-page
  field "Key of this server" "$KEY" vault-page
  press "Connect" vault-page
  eventually "with the new key it is connected again" "$(q vault-link)?.dataset.state === 'open'"
  at_board /
  eventually "what the vault does not know any more is not called ended" "$(q vault-ask)?.textContent.includes('still open') === true" 40
  tidy "an access that the vault does not know" 17-forgotten vault-ask
  press "Mark as ended" vault-ask
  tap confirm-ok
  eventually "the human looked there and says that it is over" "$(q vault-ask) === null"
  go /
  eventually "at the vault it runs until it is ended there" "$(q access)?.textContent.includes('Ends in 1h 5') === true"
  press "End now" access
  tap confirm-ok
  press "I removed it" access

  # the vault starts again, and nobody has opened it when an agent needs something
  kill "$SERVER"; wait "$SERVER" 2>/dev/null
  start_vault
  at_board /
  contains "a vault that was just started takes no request, and the agent hears what comes next" "$(as_agent vault ask look-at-the-numbers --hours 2 --reason "Compare")" "The human sees on the board that you need it"
  eventually "the board shows by itself that somebody waits for it" "$(q vault-shut)?.textContent.includes('nobody has opened the vault') === true && $(q needs-you)?.dataset.count === '1'"
  eventually "with the way to the vault" "$(q vault-shut)?.querySelector('a[target=_blank]')?.href === 'http://localhost:$PORT/'"
  tidy "a vault that waits to be opened, on the board" 18-shut vault-shut
  at_board "/p/$handle/access"
  eventually "the project's page says so too" "$(q vault-shut)?.textContent.includes('nobody has opened the vault') === true"
  go /
  press "Sign in with a passkey"
  field "Passphrase" "$PHRASE" locked
  press "Open the vault" locked
  eventually "the owner opens it" "$(q locked) === null && document.querySelector('nav') !== null"
  at_board /
  eventually "then nobody waits any more" "$(q needs-you-empty) !== null && $(q vault-shut) === null" 45
  contains "and the agent is told that it can ask again" "$(as_agent inbox)" "The vault is open again"
  no_secrets "no login and no key is in what AIPM wrote" "$WORK/board-$LABEL/logs" "by-hand-2" "by-hand-3" "by-hand-7" "by-hand-9" "$NEW" "$old" "$KEY"
  at_board /vault
  press "Disconnect" vault-page
  tap confirm-ok
  says "disconnected, another one can be connected" "Address of the vault"
  go / # first, or the browser complains about the live stream that broke off
  kill "$BOARD"; wait "$BOARD" 2>/dev/null; BOARD=""
}

flows() {
  LABEL=$1 PHONE=$([ "$1" = phone ] && echo 1 || echo 0) DATA="$WORK/vault-$1" DRIVERS="$WORK/drivers-$1"
  URL="http://localhost:$PORT"
  mkdir -p "$WORK/$LABEL" "$DRIVERS"
  cp "$ROOT/e2e/queue.mjs" "$DRIVERS/queue.mjs"
  printf '#!/bin/sh\nexit 1\n' >"$DRIVERS/broken.sh"
  chmod 700 "$DRIVERS" "$DRIVERS"/*
  section "Vault, $LABEL (${2}x${3})"
  start_vault
  ab set viewport "$2" "$3" >/dev/null 2>&1
  go "/"
  # What the screen size before this one left there says "ready" too, and the new device writes over it
  # only once it has asked for the browser's address: a look in between found the file empty.
  rm -f "$WORK/device"
  if [ "$BROWSER" = chrome ]; then
    node "$ROOT/e2e/passkey.mjs" "$(ab get cdp-url | tail -1)" "$WORK/problems-$LABEL" >"$WORK/device" 2>&1 &
    DEVICE=$!
  else
    ab passkey >"$WORK/device" 2>&1
  fi
  # It is a program of its own that has to find the browser: on a busy machine that takes its time.
  for _ in $(seq 1 200); do grep -qs ready "$WORK/device" && break; sleep 0.1; done
  contains "the browser has a passkey device" "$(cat "$WORK/device")" ready

  # --- setting it up
  says "a new vault says what it is" "This vault is new"
  tidy "the first page" 1-new
  field "Code from the terminal" "0000000000"
  field "Passphrase" "$PHRASE"; field "The same again" "$PHRASE"
  press "Set up the vault"
  says "a wrong code is not taken" "not the code that the vault shows"
  field "Code from the terminal" "$(sed -nE 's/^  code +([0-9a-f]+).*/\1/p' "$DATA.out")"
  press "Set up the vault"
  says "then it wants a passkey" "One more thing: a passkey"
  field "Name of this passkey" "Test device"
  press "Add a passkey"
  says "and the owner is in" "Waiting for you"
  eventually "the vault is open" "$(q vault-state)?.textContent === 'Open'"
  tidy "the empty first page" 2-empty

  # --- a service that answers with nonsense, to bring the vault down
  node -e 'require("net").createServer(s => { s.on("error", () => {}); s.end(Buffer.from([2, 0, 0, 0, 10, 0])); }).listen(0, "127.0.0.1", function () { console.log(this.address().port); })' >"$WORK/hostile" &
  HOSTILE=$!
  for _ in $(seq 1 50); do [ -s "$WORK/hostile" ] && break; sleep 0.1; done
  press "Services"
  press "Add a service"
  choose kind ssh
  eventually "a server is let in by its address" "$(q own-key)?.textContent.includes('Type the address first') === true"
  local kind example
  for kind in "postgresql pg1.example.com:5432" "redis cache1.example.com:6379"; do
    example=${kind#* }; kind=${kind% *}
    choose kind "$kind"
    eventually "$kind has a form of its own, with an address as it looks there" "$(q add-service)?.querySelector('input[placeholder=$(quoted "$example")]') !== null && $(q add-service).textContent.includes('Admin user')"
    tidy "the form for $kind" "3-add-$kind"
  done
  choose kind mysql
  field "Name" "Nonsense" add-service
  field "Address" "127.0.0.1:$(cat "$WORK/hostile")" add-service
  field "Admin user" "admin" add-service; field "Password" "by-hand-0" add-service
  tidy "the form for a database" 3-add-database
  press "Add the service…"
  eventually "a server that answers with nonsense is refused, and the form says so" "$(q add-service)?.querySelector('[data-testid=error-note]')?.textContent.includes('cannot be understood') === true" 20
  contains "and the vault lives on" "$(curl -sS "$URL/api/v1/state")" '"state":"open"'
  kill "$HOSTILE"; wait "$HOSTILE" 2>/dev/null; HOSTILE=""

  # --- a server takes no login: the vault shows the line that lets it in
  choose kind ssh
  eventually "what went wrong with the other kind is gone" "!$(q add-service)?.querySelector('[data-testid=error-note]')"
  field "Address" "127.0.0.1:9" add-service
  eventually "then the line for this server is there" "/restrict ssh-ed25519 AAAA[A-Za-z0-9+\\/]+ aipm-vault/.test($(q own-key)?.textContent)"
  LINE=$(js "$(q own-key).textContent.match(/restrict ssh-ed25519 [A-Za-z0-9+\\/=]+/)[0]" | tr -d '"')
  field "Address" "127.0.0.1:22" add-service
  eventually "and another one for another server" "/restrict ssh-ed25519 /.test($(q own-key)?.textContent) && !$(q own-key).textContent.includes($(quoted "$LINE"))"
  field "Address" "127.0.0.1:9" add-service
  field "Name" "Web server" add-service
  eventually "and the first one again for the first" "$(q own-key)?.textContent.includes($(quoted "$LINE")) === true"
  tidy "the form for a server" 3-add-server
  press "Add the service…"
  eventually "nobody answers there, and the form says so" "$(q add-service)?.querySelector('[data-testid=error-note]') !== null" 20

  # --- a service, its ceiling and a package
  choose kind by_hand
  field "Name" "Statistics" add-service
  field "Address" "https://stats.example.com" add-service
  tidy "the form for a service" 3-add-service
  press "Add the service…"
  confirm "Add “Statistics” at https://stats.example.com."
  says "it needs a ceiling before anything can be offered" "No ceiling yet"
  press "Set the ceiling"
  choose ceiling-hours 24
  press "Set the ceiling…"
  confirm "Change “Statistics”."
  press "Offer a package"
  field "Title" "Look at the numbers" package-form
  field "What the project gets" "Read access to the statistics" package-form
  choose package-hours 12
  press "Offer it…"
  confirm "Look at the numbers"
  eventually "the package is offered" "$(q package)?.textContent.includes('for 12 hours at most') === true"
  tidy "the services" 4-services

  # --- an AIPM server gets in
  press "Keys"
  press "Let in an AIPM server"
  press "Let it in…"
  confirm "Let in the AIPM server “AIPM”"
  eventually "its key is shown" "/aipm_vault_[0-9a-f]+/.test($(q new-key)?.textContent)"
  tidy "the new key" 5-key
  KEY=$(js "$(q new-key).textContent.match(/aipm_vault_[0-9a-f]+/)[0]" | tr -d '"')
  press "I have it"
  eventually "and never again" "!document.body.textContent.includes('aipm_vault_')"
  contains "the key works" "$(as_aipm GET /api/v1/me)" '"role":"client"'
  PACK=$(as_aipm GET /api/v1/packages | pluck '[0].id')

  # --- a project asks, the owner approves
  press "Access"
  PUBLIC=$(node -e 'const c=require("crypto");console.log(c.generateKeyPairSync("x25519").publicKey.export({format:"jwk"}).x)')
  REQUEST=$(ask 12 "Compare the numbers of <b>November</b>")
  eventually "what a project asks for appears by itself" "$(q request)?.textContent.includes('Web shop wants “Look at the numbers” on Statistics') === true"
  eventually "the words of its agent are shown as they are" "$(q request)?.textContent.includes('Compare the numbers of <b>November</b>') === true"
  eventually "the tab counts what waits" "document.title.startsWith('(1)')"
  eventually "the words of the tabs stand on one line" "[...document.querySelectorAll('nav a')].every(a => { const r = document.createRange(); r.selectNode(a.firstChild); return r.getClientRects().length === 1; })" 3
  tidy "a request" 6-request
  choose hours 2
  press "Approve…"
  eventually "the question says for how long" "$(q confirm-power)?.textContent.includes('Give a project this access for 2 hours.') === true"
  eventually "and each part in a line of its own" "[...($(q confirm-power)?.querySelectorAll('dd') ?? [])].map(d => d.textContent).filter(t => ['Statistics, https://stats.example.com', 'Look at the numbers'].includes(t)).length === 2"
  eventually "and marks what the agent said as its words" "$(q agent-words)?.textContent.includes('not checked by the vault') === true"
  tidy "the question" 7-confirm
  press "Cancel" confirm-power
  eventually "cancelling gives nothing" "$(q confirm-power) === null && $(q request) !== null"
  contains "the project still has nothing" "$(as_aipm GET "/api/v1/requests/$REQUEST")" '"status":"waiting"'
  press "Approve…"
  confirm "for 2 hours."
  eventually "the owner is told to make this account" "$(q access)?.textContent.includes('Make this account yourself') === true"
  tidy "an account by hand" 8-by-hand
  field "User" "guest" access; field "Password" "by-hand-1" access
  press "The account is made" access
  eventually "the access runs" "$(q access)?.textContent.includes('Ends in 1h 59m') === true"
  ACCESS=$(as_aipm GET "/api/v1/requests/$REQUEST" | pluck .access_id)
  contains "the AIPM server collects the sealed login" "$(as_aipm GET "/api/v1/accesses/$ACCESS/login")" '"sealed":"'
  press "End now" access
  tap confirm-ok
  eventually "ended, the owner is told to remove the account" "$(q access)?.textContent.includes('Remove the account you made') === true"
  press "I removed it" access
  says "nobody has access any more" "No project has access to anything"

  # --- declining
  REQUEST=$(ask 1 "Once more")
  press "Decline"
  field "Why not (optional)" "Not today"
  press "Decline it"
  eventually "declined, it is gone" "$(q request) === null"
  contains "and the project reads why" "$(as_aipm GET "/api/v1/requests/$REQUEST")" '"note":"Not today"'

  # --- a real AIPM server and its agent
  board

  # --- a co-admin approves by itself, within its limits
  press "Keys"
  press "Let in a co-admin"
  field "Name" "Night shift" coadmin-form
  tick "Approve requests without you"
  field "Projects" "0x995" coadmin-form
  choose grant-hours 2
  tidy "the form for a co-admin" 9-coadmin
  press "Let it in…"
  confirm "Let in the co-admin “Night shift”."
  eventually "its key is shown too" "$(q new-key) !== null"
  NIGHT=$(js "$(q new-key).textContent.match(/aipm_vault_[0-9a-f]+/)[0]" | tr -d '"')
  eventually "with the command that takes it" "$(q key-command)?.textContent === 'aipm vault admin connect $URL'"
  tidy "the key of a co-admin" 9-coadmin-key new-key
  press "I have it"
  as_night() { KEY=$NIGHT as_aipm "$@"; }
  night() { (cd "$WORK" && AIPM_HOME="$WORK/night-$LABEL" "$BIN" vault admin "$@" 2>&1); }
  contains "an agent connects with it, on a machine without AIPM" "$(echo "$NIGHT" | night connect "$URL")" "2 hours at most"
  REQUEST=$(ask 4 "At night")
  contains "it hears what is asked for" "$(night wait --timeout 5)" "its agent says: \"At night\""
  contains "longer than it may is refused" "$(night approve "$REQUEST")" "may grant 2 hours at most"
  contains "what is within its limits is done without the owner" "$(night approve "$REQUEST" --hours 2)" "Granted"
  contains "and it is open" "$(night)" "acc_"
  contains "it cannot raise its own limits" "$(as_night GET /api/v1/coadmins)" '"forbidden"'
  eventually "the owner sees that it did" "$(q coadmin)?.textContent.includes('approved 1 in the last 24 hours') === true || (window.dispatchEvent(new Event('visibilitychange')), false)" 70
  tidy "the keys" 10-keys
  press "Take its key away" coadmin
  tick "End what it has granted too"
  press "Take it away now" coadmin
  eventually "its key is gone" "$(q coadmin) === null"
  contains "and works no longer" "$(as_night GET /api/v1/me)" '"unauthorized"'

  # --- the log, locking, a new start
  press "Log"
  says "the log says who did it" "“Web shop” got “Look at the numbers” on “Statistics” for 2 hours"
  tidy "the log" 11-log
  press "Lock"
  eventually "locked at once" "$(q locked) !== null"
  tidy "a locked vault" 12-locked
  eventually "locked by its owner it still knows what there is" "$(q locked) !== null && !$(q locked).textContent.includes('knows nothing') && document.querySelector('nav') !== null"
  field "Passphrase" "not the right one" locked
  press "Open the vault" locked
  eventually "a wrong passphrase does not open it" "$(q locked)?.textContent.includes('not the passphrase') === true"
  sleep 2.2 # after a wrong one it wants a moment
  field "Passphrase" "$PHRASE" locked
  press "Open the vault" locked
  eventually "the right one does" "$(q locked) === null"
  kill "$SERVER"; wait "$SERVER" 2>/dev/null
  start_vault
  go "/"
  press "Sign in with a passkey"
  eventually "after a new start it is locked again" "$(q locked) !== null"
  says "and says that it knows nothing yet" "knows nothing until you open it"
  eventually "when its file was changed last" "$(q locked)?.textContent.includes('Last change in its file: ') === true"
  eventually "and it shows nothing else" "document.querySelector('nav') === null && !document.body.textContent.includes('Waiting for you')"
  contains "nor does it know any key" "$(as_aipm GET /api/v1/requests)" '"locked"'
  tidy "a vault that was just started" 13-started
  field "Passphrase" "$PHRASE" locked
  press "Open the vault" locked
  eventually "opened, everything is there again" "$(q locked) === null && document.querySelector('nav') !== null"
  contains "and the AIPM server gets its answers" "$(as_aipm GET /api/v1/me)" '"role":"client"'
  press "Services"
  says "with what the owner had added" "https://stats.example.com"
  press "Sign out"
  eventually "signed out, nothing is shown" "$(q door) !== null && !document.body.textContent.includes('Statistics')"
  no_secrets "no secret is in the audit log" "$DATA/logs" "$PHRASE" "by-hand-0" "by-hand-1" "by-hand-7" "by-hand-9" "$NEW" "$KEY" "$NIGHT" "November"
  [ "$BROWSER" = chrome ] || ab errors >"$WORK/problems-$LABEL" 2>&1 # since the page was opened last
  if [ -s "$WORK/problems-$LABEL" ]; then ko "the browser has nothing to complain about" "$(sort -u "$WORK/problems-$LABEL" | head -5)"; else ok "the browser has nothing to complain about"; fi
  kill "$SERVER" ${DEVICE:-} 2>/dev/null; wait "$SERVER" 2>/dev/null; SERVER="" DEVICE=""
  ab close >/dev/null 2>&1
}

VIEWPORT=${AIPM_E2E_VIEWPORT:-}
[ "$VIEWPORT" = phone ] || flows desktop 1280 800
[ "$VIEWPORT" = desktop ] || flows phone 375 720

section "Result"
printf "  %s passed, %s failed\n" "$pass" "$fail"
for f in "${failed[@]:-}"; do [ -n "$f" ] && printf "  ${R}✘ %s${N}\n" "$f"; done
[ "$fail" = 0 ]
