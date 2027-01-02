#!/usr/bin/env bash
# Takes the product screenshots shown in the README.
#
# Starts the real binary on a spare port with an empty data directory, fills it with a
# believable demo (four projects, plans in different states, decisions, sessions), and
# captures every main screen in a real browser through agent-browser: desktop and phone.
# Nothing of your own AIPM data is read or shown.
#
#   ./scripts/screenshots.sh           write assets/screenshots/*.png
#   AIPM_SHOTS_TO=<dir> ...            write them somewhere else, to pick some
#   AIPM_SHOTS_BIN=<file> ...          another binary, for example one that calls itself by the number
#                                      of the release: make go-build BIN=<file> VERSION=0.2.0
#   AIPM_SHOTS_KEEP=1 ...              keep the demo's work directory
#   AIPM_SHOTS_HEADED=1 ...            watch the browser while it runs
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BIN=${AIPM_SHOTS_BIN:-$ROOT/bin/aipm}
AB_BIN="$ROOT/e2e/node_modules/.bin/agent-browser"
PORT=${AIPM_SHOTS_PORT:-7801} # and the next one; e2e/run.sh uses 7791 to 7794
URL="http://127.0.0.1:$PORT"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/aipm-shots.XXXXXX")
SESSION="aipm-shots-$$"
OUT=${AIPM_SHOTS_TO:-$ROOT/assets/screenshots}

G=$'\033[32m'; R=$'\033[31m'; M=$'\033[1;35m'; D=$'\033[2m'; N=$'\033[0m'

[ -x "$BIN" ] || { echo "${R}$BIN is missing; run make build${N}"; exit 2; }
[ -x "$AB_BIN" ] || (cd "$ROOT/e2e" && npm install --no-audit --no-fund >/dev/null 2>&1) || { echo "${R}agent-browser is not installed (cd e2e && npm install)${N}"; exit 2; }
if [ -z "${AGENT_BROWSER_EXECUTABLE_PATH:-}" ]; then
  for chrome in "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" /usr/bin/google-chrome "$HOME"/.cache/ms-playwright/chromium-*/chrome-linux/chrome; do
    [ -x "$chrome" ] && { export AGENT_BROWSER_EXECUTABLE_PATH="$chrome"; break; }
  done
fi
# Chrome refuses to start its sandbox as root on Linux.
[ "$(uname)" = Linux ] && [ "$(id -u)" = 0 ] && export AGENT_BROWSER_ARGS="${AGENT_BROWSER_ARGS:---no-sandbox}"
[ -n "${AIPM_SHOTS_HEADED:-}" ] && export AGENT_BROWSER_HEADED=1

export AIPM_URL="$URL" AIPM_HOME="$WORK/home" NO_COLOR=1 AIPM_COLOR=never
unset AIPM_PROJECT AIPM_SESSION AIPM_TOKEN CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID

ab() { "$AB_BIN" --session "$SESSION" "$@"; }
# agent <session> <aipm arguments...>: run the CLI as one agent session.
agent() { local s=$1; shift; (cd "$WORK" && AIPM_SESSION="$s" "$BIN" "$@"); }
js() { ab eval "$1" 2>&1 | tail -1; }
# work <session> <project> <path...>: the agent works on these parts, one after the other, and
# finishes them. Each takes a second or two, so that the pictures show a time and not a dash.
work() {
  local s=$1 project=$2 pause=1 p; shift 2
  for p in "$@"; do
    agent "$s" item "$p" in_progress --project "$project" >/dev/null
    sleep "$pause"; pause=$((3 - pause))
    agent "$s" item "$p" done --project "$project" >/dev/null
  done
}
section() { printf "\n${M}%s${N}\n" "$1"; }
die() { echo "${R}$1${N}"; exit 1; }

cleanup() {
  ab close >/dev/null 2>&1
  [ -n "${WAITERS:-}" ] && kill $WAITERS 2>/dev/null
  [ -n "${SERVER:-}" ] && kill "$SERVER" 2>/dev/null
  wait 2>/dev/null
  if [ -n "${AIPM_SHOTS_KEEP:-}" ]; then echo "${D}work directory kept: $WORK${N}"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT

# The human's side of the demo goes through the API with the admin token of the demo server.
human() { # human <method> <path> [json]
  curl -fsS -X "$1" "$URL$2" -H "Authorization: Bearer $(cat "$WORK/home/token")" -H "Content-Type: application/json" ${3:+-d "$3"}
}
# hook <agent> <session id> <event> <user> <host> <path>: what the agent's hooks report.
hook() {
  curl -fsS -X POST "$URL/api/v1/hooks/$1" -H "Content-Type: application/json" -d \
    "{\"native\":{\"hook_event_name\":\"$3\",\"session_id\":\"$2\",\"cwd\":\"$6\"},\"ctx\":{\"user\":\"$4\",\"host\":\"$5\",\"cwd\":\"$6\",\"root\":\"$6\",\"attended\":true$(runs "$5")}}" >/dev/null
}
# runs <host>: which AIPM the agents on that machine run, as its hooks say it, for the version map:
# the studio is up to date, the Mac mini is two versions behind, and on the warehouse the command
# was updated and the files it installs were not.
runs() {
  case $1 in
    studio) echo ",\"tools\":\"$NEWEST\",\"plugin\":\"$NEWEST\"" ;;
    macmini) echo ",\"tools\":\"$OLDER\",\"plugin\":\"$OLDER\"" ;;
    warehouse) echo ",\"tools\":\"$NEWEST\",\"plugin\":\"$OLDER\"" ;;
  esac
}
seen() { curl -fsS -H "Authorization: Bearer $(cat "$WORK/home/token")" "$URL/api/v1/$1"; } # as the human
handle_of() { seen "projects" | tr '{' '\n' | grep "\"name\":\"$1\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1; }
decision_id() { seen "decisions?project=$1" | tr '{' '\n' | grep "\"code\":\"$2\"" | sed -E 's/.*"id":"(dec_[a-z0-9]+)".*/\1/' | head -1; }

section "Demo server"
mkdir -p "$WORK/home" "$OUT"
(cd "$WORK" && exec "$BIN" serve --addr "127.0.0.1:$PORT" >"$WORK/server.out" 2>&1) &
SERVER=$!
for _ in $(seq 1 50); do seen "health" >/dev/null 2>&1 && break; sleep 0.1; done
seen "health" >/dev/null || die "the demo server did not start (see $WORK/server.out)"
echo "  $URL"
# The newest version that this server knows, the one before it, and the one before that.
NEWEST=$(seen "versions?days=1" | sed -E 's/.*"newest":"([0-9]+\.[0-9]+\.[0-9]+)".*/\1/')
[[ $NEWEST =~ ^([0-9]+)\.([0-9]+)\.[0-9]+$ ]] || die "the demo server does not say which version is the newest"
BEFORE="${BASH_REMATCH[1]}.$((BASH_REMATCH[2] > 0 ? BASH_REMATCH[2] - 1 : 0)).0"
OLDER="${BASH_REMATCH[1]}.$((BASH_REMATCH[2] > 1 ? BASH_REMATCH[2] - 2 : 0)).0"

# ---------------------------------------------------------------------------------------
section "Demo content"

# 1. Web shop: in the middle of a migration, one question waiting for the human.
S1="claude:7d3f1c52-shop"
agent "$S1" project --name "Web shop" --location "dev@studio:/srv/shop" --description "Storefront and checkout" \
  --stack typescript --stack react --stack postgres >/dev/null
SHOP=$(handle_of "Web shop"); [ -n "$SHOP" ] || die "the demo project was not registered"
hook claude 7d3f1c52-shop SessionStart dev studio /srv/shop
agent "$S1" plan --project "$SHOP" -f - >/dev/null <<'JSON'
{"title":"Stripe billing migration","goal":"Move billing to the new Stripe API without a minute of downtime.",
 "document":"# Stripe billing migration\n\nMove billing to the new Stripe API **without downtime**.\n\n## Order of work\n\n1. Schema first, with a backfill that can be repeated\n2. Refunds through the new API\n3. Webhooks for both API versions during the switch\n4. Cutover behind a flag, then cleanup\n\n## Risks\n\n- Old integrations still call the v1 webhooks\n- Refunds in flight during the cutover\n",
 "items":[
  {"ref":"M1","title":"Schema changes","summary":"New customer and invoice tables","children":[
    {"ref":"P1","title":"Add customer table"},{"ref":"P2","title":"Backfill customers"},{"ref":"P3","title":"Add invoice table"}]},
  {"ref":"M2","title":"Refund flow","summary":"Refunds go through the new API","children":[
    {"ref":"P1","title":"Refund endpoint"},{"ref":"P2","title":"Partial refunds"},{"ref":"P3","title":"Refund emails"}]},
  {"ref":"M3","title":"Webhook handlers","summary":"Events from both API versions during the switch","children":[
    {"ref":"P1","title":"Verify signatures"},{"ref":"P2","title":"Handle v1 events"},{"ref":"P3","title":"Handle v2 events"}]},
  {"ref":"M4","title":"Checkout page","summary":"Payment element on the new API"},
  {"ref":"M5","title":"Cutover behind a flag","summary":"Switch customers over in batches"},
  {"ref":"M6","title":"Cleanup","summary":"Remove the old client and tables"}]}
JSON
human POST "/api/v1/catchup/mark" >/dev/null   # the human looked; everything after this is news
work "$S1" "$SHOP" M1/P1 M1/P2 M1/P3
agent "$S1" item M1 done --project "$SHOP" -m "Tables are live; the backfill copied 48,210 customers" >/dev/null
work "$S1" "$SHOP" M2/P1
agent "$S1" ask "Run the customer backfill during business hours?" --project "$SHOP" --item M1/P2 \
  --context "It takes about 40 minutes and adds load to the primary database." \
  --option "now=Run it now" --option "night=Wait for tonight" --recommend night >/dev/null
# The agent parks on the question; the answer is pushed to it the moment the human sends it.
(agent "$S1" wait --project "$SHOP" --timeout 30 >"$WORK/wait-d1.out" 2>&1) & W1=$!
for _ in $(seq 1 50); do seen "sessions?project=$SHOP" | grep -q '"listening":true' && break; sleep 0.1; done
human POST "/api/v1/decisions/$(decision_id "$SHOP" D1)/answer" '{"option":"night","text":"After 22:00 please, and post the row counts when it is done."}' >/dev/null
wait "$W1"
MSG=$(grep -o 'msg_[a-z0-9]*' "$WORK/wait-d1.out" | head -1)
[ -n "$MSG" ] && agent "$S1" ack "$MSG" --project "$SHOP" >/dev/null
agent "$S1" item M2/P2 in_progress --project "$SHOP" -m "Partial refunds: amounts and line items" >/dev/null
agent "$S1" item M4 in_progress --project "$SHOP" >/dev/null
work "$S1" "$SHOP" M3/P1
agent "$S1" item M4 review --project "$SHOP" -m "Ready for a look on the staging shop" >/dev/null
agent "$S1" ask "Keep the v1 webhooks for old integrations?" --project "$SHOP" --item M3/P2 \
  --context "Three partners still send **v1** events. Keeping them means one more handler to maintain until they move." \
  --option "keep=Keep v1 for 90 days" --option "drop=Drop v1 at cutover" --option "ask=Ask the partners first" --recommend keep >/dev/null
hook claude 7d3f1c52-shop Stop dev studio /srv/shop
(agent "$S1" wait --project "$SHOP" --timeout 900 >/dev/null 2>&1) & WAITERS="$!"
human PATCH "/api/v1/projects/$SHOP" '{"theme":"ocean"}' >/dev/null

# 2. Mobile app: a Codex session at work, a question that does not block.
S2="codex:019a2e-mobile"
agent "$S2" project --name "Mobile app" --location "mia@macmini:/Users/mia/app" --description "iOS and Android client" \
  --stack swift --stack kotlin >/dev/null
APP=$(handle_of "Mobile app")
hook codex 019a2e-mobile SessionStart mia macmini /Users/mia/app
agent "$S2" plan --project "$APP" -f - >/dev/null <<'JSON'
{"title":"Offline mode","goal":"The app stays useful without a connection and syncs when it is back.",
 "items":[
  {"ref":"M1","title":"Local store","summary":"Orders and catalogue kept on the device","children":[
    {"ref":"P1","title":"Schema and migrations"},{"ref":"P2","title":"Read through the cache"}]},
  {"ref":"M2","title":"Sync engine","summary":"Queue changes and replay them","children":[
    {"ref":"P1","title":"Change queue"},{"ref":"P2","title":"Replay with retries"},{"ref":"P3","title":"Conflict handling"}]},
  {"ref":"M3","title":"Offline banner and states","summary":"Tell people what is saved and what is pending"},
  {"ref":"M4","title":"Background sync","summary":"Sync when the app is closed"},
  {"ref":"M5","title":"Beta rollout","summary":"TestFlight and internal track"}]}
JSON
work "$S2" "$APP" M1/P1 M1/P2
agent "$S2" item M1 done --project "$APP" >/dev/null
work "$S2" "$APP" M2/P1
agent "$S2" item M2/P2 in_progress --project "$APP" -m "Replaying queued changes with backoff" >/dev/null
agent "$S2" item M4 blocked --project "$APP" -m "Needs the push certificate for the beta bundle" >/dev/null
agent "$S2" ask "Which rule when the same order was changed on two devices?" --project "$APP" --item M2/P3 --non-blocking \
  --option "last=Last change wins" --option "server=The server copy wins" --option "ask=Ask the person" --recommend last >/dev/null
hook codex 019a2e-mobile UserPromptSubmit mia macmini /Users/mia/app
human PATCH "/api/v1/projects/$APP" '{"theme":"berry"}' >/dev/null

# 3. Data pipeline: almost done, nothing needed from the human.
S3="claude:55ab90e1-data"
agent "$S3" project --name "Data pipeline" --location "etl@warehouse:/opt/pipeline" --description "Nightly imports" \
  --stack python --stack postgres >/dev/null
DATA=$(handle_of "Data pipeline")
hook claude 55ab90e1-data SessionStart etl warehouse /opt/pipeline
agent "$S3" plan --project "$DATA" -f - >/dev/null <<'JSON'
{"title":"Nightly import rewrite","goal":"Imports finish before 06:00 and can be re-run safely.",
 "items":[
  {"ref":"M1","title":"Incremental extracts","summary":"Only read what changed"},
  {"ref":"M2","title":"Idempotent loads","summary":"A second run changes nothing"},
  {"ref":"M3","title":"Data quality checks","summary":"Row counts and null checks per table"},
  {"ref":"M4","title":"Alerting","summary":"A page when a run is late or fails"},
  {"ref":"M5","title":"Runbook","summary":"What to do when it breaks"}]}
JSON
work "$S3" "$DATA" M1 M2 M3 M4
agent "$S3" item M5 in_progress --project "$DATA" -m "Writing the recovery steps" >/dev/null
hook claude 55ab90e1-data UserPromptSubmit etl warehouse /opt/pipeline
human PATCH "/api/v1/projects/$DATA" '{"theme":"forest"}' >/dev/null

# 4. Docs site: planned, not started; its session has ended.
S4="claude:0c81d2aa-docs"
agent "$S4" project --name "Docs site" --location "dev@studio:/srv/docs" --description "Guides and API reference" \
  --stack go >/dev/null
DOCS=$(handle_of "Docs site")
hook claude 0c81d2aa-docs SessionStart dev studio /srv/docs
agent "$S4" plan --project "$DOCS" -f - >/dev/null <<'JSON'
{"title":"Search and versioned docs","goal":"People find the page for their version in one search.",
 "items":[
  {"ref":"M1","title":"Search index","summary":"Built at publish time"},
  {"ref":"M2","title":"Version switcher","summary":"One URL scheme for every release"},
  {"ref":"M3","title":"Redirects from the old site","summary":"No dead links"}]}
JSON
hook claude 0c81d2aa-docs SessionEnd dev studio /srv/docs

human POST "/api/v1/projects/$SHOP/notes" '{"body":"Before the cutover, show me the refund numbers from staging."}' >/dev/null
# Todos: the shop's list, for the human, the agents and the system; some recur.
agent "$S1" todo add "Write the refund runbook" --project "$SHOP" --item M2 --meta priority=high --meta file=docs/refunds.md >/dev/null
agent "$S1" todo add "Update the Stripe SDK" --project "$SHOP" --every monthly --meta file=package.json >/dev/null
agent "$S1" todo add "Check the dependency audit" --project "$SHOP" --every weekly --meta command="npm audit" >/dev/null
agent "$S1" todo add "Give the agent access to the staging dashboard" --project "$SHOP" --for human --why "Only you can give access to that dashboard, and the refund numbers of Checkout cannot be checked without it." --note "Under Settings, Members: add the agent's address as a viewer." >/dev/null
agent "$S1" todo add "Remove the old checkout feature flag" --project "$SHOP" >/dev/null
agent "$S1" todo done T3 T5 --project "$SHOP" >/dev/null
agent "$S1" todo add "Renew the certificate of the payout API" --project "$SHOP" --for human --why "The certificate is bought with your card, and payouts stop on the day it runs out." --due "$(date -d '+4 days' +%F 2>/dev/null || date -v+4d +%F)" >/dev/null
human POST "/api/v1/projects/$SHOP/todos" '{"title":"Call the bank about the payout schedule","metadata":{"phone":"555-0100"}}' >/dev/null
human POST "/api/v1/projects/$SHOP/todos" '{"title":"Rotate the webhook signing secret","owner":"system","recurrence":{"every":3,"unit":"month"}}' >/dev/null
human POST "/api/v1/projects/$SHOP/todos" '{"title":"Test the checkout on Safari","owner":"qa"}' >/dev/null

# Up next: what the human lined up for the shop's agent to do after its current work.
for step in "When partial refunds are done, run the full refund test suite and post the numbers." \
            "Then write the refund emails; keep the wording of the old templates." \
            "Then open a draft pull request and stop."; do
  human POST "/api/v1/projects/$SHOP/queue" "{\"body\":\"$step\"}" >/dev/null
done

# Security: what the agents met in things of third parties while they worked. All of it is made
# up, the names too: no package, image or service of these names is meant.
agent "$S1" security report "acme-pdf-kit writes outside its folder when a file name in the archive begins with ../" --project "$SHOP" \
  --severity high --kind package --ecosystem npm --name acme-pdf-kit --version 3.2.1 --stack node=22.11.0 --stack "alpine=3.20" \
  --link "https://registry.example.com/package/acme-pdf-kit" \
  --details "Unpacking an invoice archive with an entry named ../../etc/cron.d/x writes that file outside the folder it was given. Seen while testing refunds with attachments: the test archive came from a fixture, not from a customer.

New: its issues, its changelog up to 3.2.4 and the advisory databases say nothing about entries that leave the folder." >/dev/null
agent "$S3" security report "The image example/queue-worker starts its admin page without a password" --project "$DATA" \
  --severity medium --kind image --name example/queue-worker --version 1.8.0 --stack docker=27.3 \
  --details "The container listens on port 9000 with an admin page that lists and deletes jobs, and asks for nothing. The nightly imports run it on an inner network only, so nothing was exposed here.

New: the image's documents do not mention the page, and no issue or advisory about it was found." >/dev/null
agent "$S2" security report "Example Push API accepts a device token of another app with our key" --project "$APP" \
  --severity low --kind service --name "Example Push API" --version "v2" --stack "ios=18.2" \
  --details "A push sent with our key to a device token that belongs to another app is accepted with 200, and dropped later. It tells a caller that the token exists.

New: nothing about it in the service's status page, its changelog or its forum." >/dev/null
human PUT "/api/v1/security/S1/tags/report%20upstream" >/dev/null
human PUT "/api/v1/security/S2/tags/inner%20network" >/dev/null
human PATCH "/api/v1/security/S3" '{"state":"dismissed","note":"Their documents call it intended: a token is not a secret."}' >/dev/null
# asked <session> <project> <method> <path> <json>: the human asks, and the agent that gets the
# question acknowledges it, as one does that read it in its session.
asked() {
  local s=$1 project=$2 msg; shift 2
  msg=$(human "$@" | grep -o 'msg_[a-z0-9]*' | tail -1)
  [ -n "$msg" ] && agent "$s" ack "$msg" --project "$project" >/dev/null
}
asked "$S1" "$SHOP" POST "/api/v1/security/S1/questions" '{"text":"Does it also happen with the streaming unpacker, or only with unpack()?"}'
agent "$S1" security answer S1 "Only with unpack(). The streaming one refuses the entry with an error." --project "$SHOP" >/dev/null

# Feedback: what would make the things these projects use better for later work. Not about the
# projects themselves.
agent "$S1" feedback add "The deploy skill does not say that staging is only reachable through the VPN" --project "$SHOP" \
  --kind improvement --about skill --name deploy-staging --impact slowing --frequency always --version 1.4 --component "Step 2: push the build" \
  --benefit "Every agent that deploys to staging for the first time loses the same twenty minutes to a timeout that looks like a broken build." \
  --workaround "Connected the VPN profile named in the wiki, then the push went through." --label vpn --label "first run" \
  --body "## What happened

The skill says to run \`make push-staging\`. Without the VPN it waits for **five minutes** and ends with:

\`\`\`
push: dial tcp staging.example.com:443: i/o timeout
\`\`\`

Nothing in the skill or in that error says why.

## What would be better

1. A line before step 2: *staging answers only through the VPN*.
2. A check that fails at once and names the profile:

| Check | Today | Better |
|---|---|---|
| Without the VPN | timeout after 5 minutes | an error in a second |
| What it says | \`i/o timeout\` | which profile to connect |" >/dev/null
agent "$S3" feedback add "The warehouse server has no alert before its disk is full" --project "$DATA" \
  --kind request --about server --name warehouse --impact blocking --frequency once --where "warehouse, /var/lib/imports" \
  --benefit "An import that stops at a full disk leaves half a day of data behind. An alert at 85 percent gives whoever works there next a day to make room." \
  --body "The nightly import stopped at 03:12 with **no space left on device**. The disk had been above 90 percent for nine days, and nothing said so.

An alert at 85 percent, to the channel where the imports report, would have been early enough." >/dev/null
agent "$S2" feedback add "The build wrapper hides the first error behind two thousand lines of warnings" --project "$APP" \
  --kind improvement --about tool --name build-ios --impact slowing --frequency sometimes --version 0.9.2 \
  --benefit "Agents read the end of a build log first. With the first error at the end, a failed build is understood in one look instead of a search." \
  --body "When the build fails, \`build-ios\` prints every warning after the error. The line that matters is 2,000 lines up.

Printing the first error once more as the last line would be enough." >/dev/null
agent "$S4" feedback add "The reference of the search service has no example for going through pages" --project "$DOCS" \
  --kind bug --about docs --name "Search service API" --impact minor --frequency always --link "https://docs.example.com/search/api#paging" \
  --benefit "Every client of the search service pages through results. One example saves each of them a round of trying which of the two cursors to send back." \
  --body "The page names \`cursor\` and \`next\` and does not say which one a client sends back. It is \`next\`." >/dev/null
human PATCH "/api/v1/feedback/F1" '{"state":"accepted","note":"Right. I will add the line and the check to the skill this week.","labels":["vpn","first run","skills"]}' >/dev/null
asked "$S3" "$DATA" POST "/api/v1/feedback/F2/words" '{"text":"Which folder grew? If it is the import cache, a cleanup may be the better fix.","ask":true}'
agent "$S3" feedback reply F2 "The cache: /var/lib/imports/cache holds every file since March. A cleanup after 30 days would do, with the alert as the net below it." --project "$DATA" >/dev/null
human PATCH "/api/v1/feedback/F4" '{"state":"done","note":"The page has an example now."}' >/dev/null

# House rules: what the human wants of every agent, in two versions; one project keeps them in its
# repository and is a version behind.
RULE1='{"title":"Commit after every tested step","text":"Small commits, with a message that says what changed and why."}'
RULES='{"title":"Write in English","text":"Code, comments and commit messages. Talk to me in the language I use."},{"title":"Ask before you delete data"}'
human PUT "/api/v1/rules" "{\"base_version\":0,\"rules\":[$RULE1,$RULES]}" >/dev/null
human PATCH "/api/v1/projects/$DATA/rules" '{"kept":"repository"}' >/dev/null
curl -fsS -X PUT "$URL/api/v1/projects/$DATA/rules/files" -H "X-AIPM-Home: $DATA" -H "Content-Type: application/json" \
  -d '{"files":[{"path":"AGENTS.md","version":1,"rules":["R1@1","R2@1","R3@1"]}]}' >/dev/null
human PUT "/api/v1/rules" '{"base_version":1,"note":"The tests were skipped twice","rules":[
  {"code":"R1","title":"Commit after every tested step","text":"Small commits, with a message that says what changed and why. Run the tests first."},
  {"code":"R2","title":"Write in English","text":"Code, comments and commit messages. Talk to me in the language I use."},
  {"code":"R3","title":"Ask before you delete data"},
  {"title":"Run the type checker before every commit","scope":{"to":"stacks","values":["typescript"]}},
  {"title":"Keep the task list up to date","scope":{"to":"agents","values":["codex"]}}]}' >/dev/null
echo "  projects: Web shop ($SHOP), Mobile app ($APP), Data pipeline ($DATA), Docs site ($DOCS)"

# ---------------------------------------------------------------------------------------
section "Screens"
rm -f "$OUT"/*.png
shots=0

go() { ab open "$URL$1" >/dev/null 2>&1; }
# settle <boolean js expression>: wait until the page shows what the picture is about.
settle() {
  local deadline=$((SECONDS + 10))
  while [ "$SECONDS" -lt "$deadline" ]; do [ "$(js "$1")" = "true" ] && break; sleep 0.2; done
  sleep 0.6 # fonts and transitions
}
view() { # view <width> <height> <scale>
  VIEW_WIDTH=$1 VIEW_HEIGHT=$2 VIEW_SCALE=$3
  ab set viewport "$@" >/dev/null 2>&1
}
shot() { # shot <name> [--full]
  local name=$1 tall; shift
  # The side bar is as high as the window, so for a whole page the window is as high as the page.
  if [ "${1:-}" = --full ]; then
    tall=$(js "Math.max(innerHeight, document.documentElement.scrollHeight)")
    ab set viewport "$VIEW_WIDTH" "$tall" "$VIEW_SCALE" >/dev/null 2>&1
    sleep 0.3
  fi
  ab screenshot "$@" "$OUT/$name.png" >/dev/null 2>&1
  if [ "${1:-}" = --full ]; then ab set viewport "$VIEW_WIDTH" "$VIEW_HEIGHT" "$VIEW_SCALE" >/dev/null 2>&1; fi
  if [ -s "$OUT/$name.png" ]; then shots=$((shots + 1)); printf "  ${G}✔${N} %s\n" "${OUT#"$ROOT"/}/$name.png"; else printf "  ${R}✘ %s${N}\n" "$name"; fi
}
has() { echo "document.querySelector('[data-testid=\"$1\"]') !== null"; }
text() { echo "document.body.innerText.includes('$1')"; }

# Everything above was written a moment ago. The todos have been there for a while in the pictures.
node --no-warnings -e '
  const db = new (require("node:sqlite").DatabaseSync)(process.argv[1]);
  const todos = db.prepare("SELECT id FROM todos ORDER BY created_at DESC").all();
  const set = db.prepare("UPDATE todos SET created_at = ? WHERE id = ?");
  // As the server writes a time: nine digits behind the second.
  const stored = (ms) => new Date(ms).toISOString().replace("Z", "000000Z");
  todos.forEach((t, i) => set.run(stored(Date.now() - (i * 1.7 + 0.3) * 86400e3), t.id));
' "$WORK/home/aipm.db"
# Agents worked there before, too: the heatmap shows four weeks of it, and the version map which
# AIPM their machines ran on each of those days.
node --no-warnings "$ROOT/scripts/worklog.cjs" "$WORK/home/aipm.db" "$OLDER" "$BEFORE" "$NEWEST" >/dev/null

# --- desktop, light
view 1280 800 2
go "/?theme=light"
settle "$(has "project-$SHOP") && $(has decision-D2)"
shot home --full

js "document.querySelector('[data-testid=home-group]').click()" >/dev/null
settle "$(has home-in_progress) && $(has home-silent)"
js "scrollTo(0, document.querySelector('[data-testid=home-in_progress]').getBoundingClientRect().top + scrollY - 130)" >/dev/null
shot home-groups
js "document.querySelector('[data-testid=home-group]').click()" >/dev/null

go "/p/$SHOP"
settle "$(text 'Webhook handlers')"
shot roadmap --full

go "/rounds"
settle "$(has round-stop)"
shot rounds

go "/p/$SHOP?status=open"
settle "$(text 'Webhook handlers')"
shot roadmap-filter

go "/p/$SHOP/board"
settle "$(text 'Checkout page')"
shot board

go "/board"
settle "$(text 'Sync engine') && $(text 'Refund flow')"
shot board-all

go "/heatmap?range=week"
settle "$(has "heat-strip-$SHOP") && $(text 'at work')"
shot heatmap

go "/heatmap/versions"
settle "$(has versions-now) && document.querySelectorAll('[data-testid=version-row]').length >= 3"
shot versions --full

go "/search?q=refund"
settle "$(text 'Refund flow') && $(text 'Partial refunds')"
shot search

go "/security?open=S1"
settle "$(text 'acme-pdf-kit') && $(text 'streaming')"
shot security --full

go "/feedback?open=F1"
settle "$(has feedback-body) && $(text 'What would be better')"
shot feedback --full

go "/p/$SHOP/decisions"
settle "$(text 'Keep the v1 webhooks') && $(text 'business hours')"
shot decisions --full

go "/p/$SHOP/sessions"
settle "$(text 'Before the cutover')"
shot sessions --full

go "/p/$SHOP/todos"
settle "$(has todos-page) && $(text 'Update the Stripe SDK')"
shot todos --full

go "/p/$SHOP/document"
settle "$(text 'Order of work')"
shot plan-document

go "/p/$APP/activity"
settle "$(text 'Replaying queued changes')"
shot activity

go "/rules"
settle "$(text 'Run the type checker') && $(has "standing-$DATA")"
shot rules --full

go "/docs"
settle "$(has docs-concepts)"
shot docs-concepts

go "/docs/api"
settle "$(has op-createTodo)"
js "document.querySelector('[data-testid=op-createTodo]').open = true; document.querySelector('[data-testid=op-createTodo]').scrollIntoView({block: 'start'}); window.scrollBy(0, -140); true" >/dev/null
sleep 0.4
shot docs-api

go "/p/$SHOP"
settle "$(text 'Webhook handlers')"
js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.getClientRects().length > 0)?.click(); true" >/dev/null
settle "$(has palette-input)"
shot quick-actions
ab fill '[data-testid="palette-input"]' "webhook" >/dev/null 2>&1
settle "document.querySelector('[data-testid=palette-result] [data-title]') !== null"
shot quick-actions-search
# Tab on a phase that was found: what can be done to it, without going there.
ab fill '[data-testid="palette-input"]' "M3 P2" >/dev/null 2>&1
settle "document.querySelector('[data-testid=palette-result]')?.dataset.actions === 'true'"
ab press Tab >/dev/null 2>&1
settle "document.querySelector('[data-testid=palette]')?.dataset.mode === 'act'"
shot quick-actions-act
ab press Escape >/dev/null 2>&1
ab press Escape >/dev/null 2>&1
ab press Escape >/dev/null 2>&1

# Send-off: tick the agents that would stop for lack of work and pick an earlier instruction.
# Nothing is sent: the picture shows the screen just before the button is pressed.
sendoff_ready() {
  go "/sendoff?theme=light"
  settle "$(has sendoff-row) && $(has sendoff-chip)"
  js "document.querySelector('[data-testid=sendoff-tick-stopping]')?.click(); document.querySelector('[data-testid=sendoff-chip]')?.click(); true" >/dev/null
  settle "document.querySelector('[data-testid=sendoff-send]')?.disabled === false"
}
sendoff_ready
shot sendoff --full

# --- desktop, dark, with another global theme
human PATCH "/api/v1/settings" '{"theme":"grape"}' >/dev/null
go "/?theme=dark"
settle "$(has "project-$SHOP") && $(has decision-D2)"
shot home-dark
go "/p/$APP"
settle "$(text 'Sync engine')"
shot roadmap-dark
human PATCH "/api/v1/settings" '{"theme":"sunny"}' >/dev/null

# --- phone, light
view 390 844 3
go "/?theme=light"
settle "$(has "project-$SHOP") && $(has decision-D2)"
shot phone-home
go "/rounds"
settle "$(has round-stop)"
shot phone-rounds
go "/p/$SHOP/todos"
settle "$(has todos-page) && $(text 'Update the Stripe SDK')"
shot phone-todos
go "/p/$SHOP"
settle "$(text 'Webhook handlers')"
shot phone-roadmap
go "/p/$SHOP/decisions"
settle "$(text 'Keep the v1 webhooks')"
shot phone-decisions
go "/p/$SHOP/board"
settle "$(text 'Checkout page')"
shot phone-board
sendoff_ready
shot phone-sendoff

# --- a second demo server that asks for credentials, for the sign-in, pairing and tokens pictures
RPORT=$((PORT + 1)); RURL="http://127.0.0.1:$RPORT"
(cd "$WORK" && AIPM_HOME="$WORK/remote-home" exec "$BIN" serve --addr "127.0.0.1:$RPORT" --auth --logs "$WORK/remote-logs" >"$WORK/remote.out" 2>&1) &
WAITERS="${WAITERS:-} $!"
for _ in $(seq 1 50); do curl -fsS "$RURL/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
ADMIN=$(cat "$WORK/remote-home/token")
mkdir -p "$WORK/remote-shop"
(cd "$WORK/remote-shop" && AIPM_URL="$RURL" AIPM_HOME="$WORK/remote-home" AIPM_SESSION=claude:shots-remote "$BIN" project --name "Web shop" \
  --location "dev@studio:/srv/shop" --description "Storefront and checkout" --stack typescript --stack react --stack postgres >/dev/null) || die "the demo project on the second server was not registered"
# The token the server keeps for its own machine is named after that machine: not for a picture.
OWN=$(curl -fsS "$RURL/api/v1/tokens" -H "Authorization: Bearer $ADMIN" | tr '{' '\n' | grep 'agents on this machine' | sed -E 's/.*"id":"(tok_[a-z0-9]+)".*/\1/' | head -1)
[ -n "$OWN" ] && curl -fsS -X DELETE "$RURL/api/v1/tokens/$OWN" -H "Authorization: Bearer $ADMIN" >/dev/null
# let_in <kind> <name> <address> [user agent]: someone asks from an address and the human approves.
field() { sed -E "s/.*\"$1\":\"?([^\",}]*).*/\1/"; }
asks() { curl -fsS -X POST "$RURL/api/v1/pairings" -H "X-Forwarded-For: $3" ${4:+-A "$4"} -H "Content-Type: application/json" -d "{\"kind\":\"$1\",\"name\":\"$2\"}"; }
let_in() {
  local asked; asked=$(asks "$@")
  curl -fsS -X POST "$RURL/api/v1/pairings/$(field id <<<"$asked")/approve" -H "Authorization: Bearer $ADMIN" >/dev/null
  curl -fsS -X POST "$RURL/api/v1/pairings/collect" -H "X-Forwarded-For: $3" ${4:+-A "$4"} -H "Content-Type: application/json" -d "{\"secret\":\"$(field secret <<<"$asked")\"}" >/dev/null
}
let_in agent "build server" 100.64.0.12
let_in agent "studio" 100.64.0.5
let_in browser "" 100.64.0.9 "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
view 1280 800 2
ab open "$RURL/?theme=light" >/dev/null 2>&1
settle "$(has sign-in)"
shot sign-in
ab fill '[data-testid="sign-in-token"]' "$ADMIN" >/dev/null 2>&1
ab click '[data-testid="sign-in-submit"]' >/dev/null 2>&1
settle "$(has nav-home)"
ab open "$RURL/tokens" >/dev/null 2>&1
settle "document.querySelectorAll('[data-testid=token-row]').length >= 2 && document.querySelectorAll('[data-testid=browser-row]').length >= 2"
shot tokens --full
ab open "$RURL/" >/dev/null 2>&1
settle "$(text 'Web shop')"
asks agent macbook 100.64.0.7 >/dev/null
settle "(b => b && b.getAttribute('aria-disabled') !== 'true')(document.querySelector('[data-testid=pairing-approve]'))"
shot pairing

section "Result"
want=36
if [ "$shots" -eq "$want" ]; then
  echo "  ${G}$shots screenshots written to $OUT${N}"
else
  echo "  ${R}$shots of $want screenshots written${N}"; exit 1
fi
