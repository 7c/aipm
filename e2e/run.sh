#!/usr/bin/env bash
# Real-browser end-to-end tests for AIPM.
#
# Starts the real binary on a spare port with an empty data directory, plays an agent with
# the aipm CLI, and drives the web UI in a real browser through agent-browser. Every flow
# runs on a desktop viewport and on a phone viewport.
#
#   ./e2e/run.sh                      run everything in Chrome (through agent-browser)
#   AIPM_E2E_BROWSER=firefox ...      the same in the installed Firefox (geckodriver)
#   AIPM_E2E_BROWSER=safari ...       the same in Safari (safaridriver; needs Allow remote automation)
#   AIPM_E2E_WD_URL=http://127.0.0.1:7891 AIPM_E2E_WD_PROFILE='C:\...' ...   Firefox on another machine:
#                                     its geckodriver, which reaches the ports from AIPM_E2E_PORT on
#   AIPM_E2E_HEADED=1 ...             watch the browser while it runs (Safari always shows it)
#   AIPM_E2E_KEEP=1 ...               keep the work directory (server output, audit log, screenshots)
#   AIPM_E2E_VIEWPORT=phone ...       only the flows on a phone, or on a desktop. With a port of its own
#                                     (AIPM_E2E_PORT) one of each can run at the same time
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BIN="$ROOT/bin/aipm"
BROWSER=${AIPM_E2E_BROWSER:-chrome}
PORT=${AIPM_E2E_PORT:-7791}
WDPORT=${AIPM_E2E_WD_PORT:-$((PORT + 100))}
URL="http://127.0.0.1:$PORT"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/aipm-e2e.XXXXXX")
SESSION="aipm-e2e-$$"
ART="$ROOT/e2e/artifacts"
# The why of a todo for the human, where a flow is about something else: an agent's todo for the
# human is not taken without one (why_flow has that rule).
WHY="only you can do this, and the launch of the shop waits on it."
# What a security report says of being new: where its agent looked. Without it a report is refused.
NEW="New: no CVE, advisory or issue names it, and their main branch still has it."

[ -x "$BIN" ] || { echo "bin/aipm is missing; run make build"; exit 2; }

export AIPM_URL="$URL" AIPM_HOME="$WORK/home" AIPM_SESSION="claude:e2e-agent" NO_COLOR=1 AIPM_COLOR=never
unset AIPM_PROJECT CLAUDE_CODE_SESSION_ID

cleanup() {
  ab close >/dev/null 2>&1
  [ -n "${SERVER:-}" ] && kill "$SERVER" 2>/dev/null
  [ -n "${RSERVER:-}" ] && { kill "$RSERVER"; kill -CONT "$RSERVER"; } 2>/dev/null # one that is stopped, too
  [ -n "${CONNECT:-}" ] && kill "$CONNECT" 2>/dev/null
  [ -n "${DRIVER:-}" ] && kill "$DRIVER" 2>/dev/null
  wait 2>/dev/null
  if [ -n "${AIPM_E2E_KEEP:-}" ] || [ "$fail" -gt 0 ]; then echo "${D}work directory kept: $WORK${N}"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT

. "$ROOT/e2e/lib.sh"

aipm() { (cd "$WORK/shop" && "$BIN" "$@"); }

# audit_count <regex>: how many requests from the browser the audit log has for paths matching.
audit_count() { cat "$WORK"/logs/audit-*.jsonl 2>/dev/null | grep '"kind":"http"' | grep '"actor":"human"' | grep -cE "$1"; }
DETAIL_PATH='"path":"/api/v1/projects/0x[0-9a-f]+"'
BOARD_PATH='"path":"/api/v1/board"'

# whole_words <css selector>: JS that says whether every word in these elements stands on one line.
# A word broken in the middle has a box on each of its lines.
whole_words() {
  echo "(els => els.length > 0 && els.every(el => {
    const texts = document.createTreeWalker(el, NodeFilter.SHOW_TEXT), range = document.createRange();
    for (let t = texts.nextNode(); t; t = texts.nextNode())
      for (const word of t.data.matchAll(/[\\p{L}\\p{N}]+/gu)) {
        range.setStart(t, word.index); range.setEnd(t, word.index + word[0].length);
        if (new Set([...range.getClientRects()].map(r => Math.round(r.top))).size > 1) return false;
      }
    return true;
  }))([...document.querySelectorAll('$1')])"
}

# run <flow> <desktop|phone> <size...> [n]: a flow on one viewport. n tells the first run from the
# second, on the same data; where only one viewport is wanted, its run is the first.
VIEWPORT=${AIPM_E2E_VIEWPORT:-}
case "$VIEWPORT" in "" | desktop | phone) ;; *) echo "AIPM_E2E_VIEWPORT must be desktop or phone, not $VIEWPORT"; exit 2 ;; esac
run() {
  if [ -z "$VIEWPORT" ]; then "$@"; return; fi
  [ "$2" = "$VIEWPORT" ] || return 0
  local flow=$1 args=("${@:2}"); [ "${#args[@]}" = 4 ] && args[3]=1
  "$flow" "${args[@]}"
}

mkdir -p "$WORK/shop/.git" "$ART"
rm -f "$ART/fail-"*.png "$ART/${VIEWPORT:-}"*.png

section "Server"
(cd "$WORK" && exec "$BIN" serve --addr "127.0.0.1:$PORT" >"$WORK/server.out" 2>&1) &
SERVER=$!
for _ in $(seq 1 50); do curl -fsS "$URL/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
check "the binary serves the API" curl -fsS "$URL/api/v1/health"
check "the server says the version the command has" test "aipm $(curl -fsS "$URL/api/v1/health" | json version)" = "$("$BIN" --version)"
contains "the version command finds this server and says it fits" "$(AIPM_URL="$URL" "$BIN" version)" "the same as this command"
contains "the binary serves the embedded web UI" "$(curl -fsS "$URL/")" "<title>AIPM</title>"
contains "the binary serves its API contract" "$(curl -fsS "$URL/api/openapi.yaml" | head -1)" "openapi: 3"

# seen <path>: what the API answers the human. An agent would hear of its own project only.
seen() { curl -fsS -H "Authorization: Bearer $(cat "$WORK/home/token")" "$URL/api/v1/$1"; }
# map_query <heatmap|versions>: what the page last asked that map for, as an expression for the page.
map_query() { echo "new URL(performance.getEntriesByType('resource').map(r => r.name).filter(n => n.includes('/api/v1/$1?')).at(-1) ?? 'http://none/').searchParams"; }
# The edges of two days in Berlin around the night in which the clock goes forward: the second has 23 hours.
SUNDAY='2027-03-26T23:00:00Z,2027-03-27T23:00:00Z,2027-03-28T22:00:00Z'

# ---------------------------------------------------------------------------------------
flows() {
  local label=$1 width=$2 height=$3 n=$4   # n makes refs and codes unique per viewport
  section "$label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1

  go "/"
  if [ "$n" = 1 ]; then
    eventually "home explains what to do when there are no projects" "$(q empty-state) != null"
    aipm project --name "Shop" --description "Web shop" >/dev/null
    HANDLE=$(seen "projects" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/')
    eventually "a newly registered project appears without reload" "$(q "project-$HANDLE") != null"
    aipm project rename "Web shop" >/dev/null
    eventually "an agent renames it and the card follows without reload" "$(q "project-$HANDLE")?.textContent.includes('Web shop') === true"
    contains "AIPM.conf has the new name" "$(cat "$WORK/shop/AIPM.conf")" "name = Web shop"
    aipm project rename "Shop" >/dev/null
    eventually "and back" "$(q "project-$HANDLE")?.textContent.includes('Web shop') === false"
    aipm plan -f - >/dev/null <<'JSON'
{"title":"Stripe migration","goal":"Move billing to the new Stripe API.","document":"# Stripe migration\n\nMove billing **without downtime**.\n\n- Schema first\n- Then refunds",
 "items":[{"ref":"M1","title":"Schema changes","summary":"New customer tables","children":[
            {"ref":"P1","title":"Add customer table"},{"ref":"P2","title":"Backfill customers"}]},
          {"ref":"M2","title":"Refund flow","summary":"Refunds through the new API"},
          {"ref":"M3","title":"Cutover"},{"ref":"M4","title":"Cleanup"}]}
JSON
    eventually "the submitted plan shows on the project card" "$(q "project-$HANDLE")?.textContent.includes('Stripe migration') === true"
    aipm item M1/P1 in_progress -m "creating the table" >/dev/null
    eventually "the card names what is in progress by title" "$(q "project-$HANDLE")?.querySelector('[data-testid=now-line]')?.textContent.includes('Add customer table') === true"
    aipm item M1/P1 done >/dev/null; aipm item M1/P2 done -m "all customers copied" >/dev/null
    eventually "finishing all phases completes the module on the progress bar" "$(q "project-$HANDLE")?.querySelector('[data-testid=progress-bar]')?.dataset.done === '1'"
  else
    eventually "the project card is shown" "$(q "project-$HANDLE") != null"
  fi
  no_sideways_scroll "home"

  # --- a decision: asked by the agent, answered in the browser, received by the agent
  local code="D$((2 * n - 1))" item="M$((n + 1))"   # two decisions per viewport: one answered on its card, one from the palette
  aipm ask "Keep v1 webhooks for round $n?" --item "$item" --context "v1 has **three** users left." \
    --option "keep=Keep v1" --option "drop=Drop v1" --recommend drop >/dev/null
  eventually "the agent's question appears under Needs you without reload" "$(q "decision-$code") != null"
  eventually "the project now says it needs you" "$(q "project-$HANDLE")?.dataset.attention === 'needs_you'"
  eventually "the tab title counts open decisions" "document.title.startsWith('(1)')"
  (aipm wait --timeout 40 >"$WORK/wait-$n.out" 2>&1; echo $? >"$WORK/wait-$n.code") &
  eventually "the waiting agent is shown as listening" "[...document.querySelectorAll('[data-testid=session-chip]')].some(e => e.dataset.listening === 'true')"

  tap "option-drop"
  ab fill '[data-testid="answer-text"]' "nobody uses v1 (round $n)" >/dev/null 2>&1 || ko "type a note into the answer form"
  [ "$width" -lt 600 ] && eventually "the send button is a comfortable tap target" "$(q answer-submit).getBoundingClientRect().height >= 44" 3
  eventually "the answer can be sent once an option is chosen" "$(q answer-submit)?.disabled === false" 5
  tap "answer-submit"
  eventually "the answered question leaves Needs you" "$(q needs-you)?.dataset.count === '0'"
  for _ in $(seq 1 60); do [ -f "$WORK/wait-$n.code" ] && break; sleep 0.2; done
  contains "the waiting agent receives the chosen option" "$(cat "$WORK/wait-$n.out" 2>/dev/null)" "Drop v1"
  contains "the waiting agent receives the human's note" "$(cat "$WORK/wait-$n.out" 2>/dev/null)" "nobody uses v1 (round $n)"
  contains "the answer names the unblocked item by title" "$(cat "$WORK/wait-$n.out" 2>/dev/null)" "This unblocks:"
  [ "$(cat "$WORK/wait-$n.code" 2>/dev/null)" = "0" ] && ok "aipm wait exits 0 on an answer" || ko "aipm wait exits 0 on an answer" "exit $(cat "$WORK/wait-$n.code" 2>/dev/null)"

  go "/p/$HANDLE/decisions?d=$code"
  eventually "the decision page shows the delivery trail as delivered" "$(q "decision-$code")?.querySelector('[data-testid=delivery-trail]')?.dataset.status === 'delivered'"
  local msg; msg=$(grep -o 'msg_[a-z0-9]*' "$WORK/wait-$n.out" | head -1)
  aipm ack "$msg" -m "v1 is gone, the three are told ($n)" >/dev/null
  eventually "acknowledging updates the trail without reload" "$(q "decision-$code")?.querySelector('[data-testid=delivery-trail]')?.dataset.status === 'acked'"
  eventually "and it shows in the agent's words what became of the answer" "$(q "decision-$code")?.querySelector('[data-testid=trail-reply]')?.textContent.includes('v1 is gone, the three are told ($n)') === true"
  no_sideways_scroll "decisions"

  # --- roadmap
  go "/p/$HANDLE"
  eventually "the roadmap shows the finished module as done" "$(q item-M1)?.dataset.status === 'done'"
  eventually "the roadmap shows titles, not bare refs" "$(q item-M2)?.textContent.includes('Refund flow') === true"
  aipm item M3 in_progress -m "switching traffic" >/dev/null
  eventually "a status change reaches the open roadmap live" "$(q item-M3)?.dataset.status === 'in_progress'"
  contains "the agent may say it as the human reads it" "$(aipm item M3 "not started")" "is now not started"
  eventually "what nobody has begun is called not started, not todo" "$(q item-M3)?.dataset.status === 'todo' && $(q item-M3).querySelector('[data-testid=status-pill]').textContent === 'not started'"
  no_sideways_scroll "the roadmap with a module that is not started"
  go "/p/$HANDLE?plan=PL1&item=M1%2FP2"
  eventually "a link to a phase opens and highlights it" "$(q item-M1/P2)?.dataset.highlighted === 'true'"
  no_sideways_scroll "roadmap"

  # --- filter the roadmap by status
  go "/p/$HANDLE"
  eventually "the roadmap offers status filters with counts" "$(q filter-open)?.textContent.startsWith('Not done') === true"
  tap "filter-open"
  eventually "Not done hides the finished module" "$(q item-M1) === null && $(q item-M2) != null"
  eventually "the filter is kept in the link" "location.search.includes('status=open')"
  [ "$width" -lt 600 ] && eventually "filter buttons are comfortable tap targets" "$(q filter-open).getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "filtered roadmap"
  tap "filter-done"
  eventually "Done shows only what is finished" "$(q item-M1) != null && $(q item-M2) === null"
  go "/p/$HANDLE?status=attention"
  eventually "a link can open the roadmap already filtered" "$(q status-filter)?.dataset.value === 'attention'"
  go "/p/$HANDLE?status=open"
  eventually "the filtered roadmap loads from its link" "$(q item-M1) === null && $(q item-M2) != null"
  tap "filter-all"
  eventually "All brings everything back" "$(q item-M1) != null && !location.search.includes('status')"

  # --- a note from the human to the agent (on a page that is not scrolling to a highlight)
  go "/p/$HANDLE"
  eventually "the project page is ready for a note" "$(q note-toggle) != null || $(q note-text) != null" 5
  # offsetParent is null inside a fixed sheet, so visibility is judged by layout boxes.
  [ "$(js "($(q note-text)?.getClientRects().length ?? 0) > 0")" = "true" ] || tap "note-toggle"
  eventually "the note box is open" "($(q note-text)?.getClientRects().length ?? 0) > 0" 5
  ab fill '[data-testid="note-text"]' "Please update the changelog (round $n)" >/dev/null 2>&1 || ko "type a note for the agent"
  eventually "the send button becomes active once there is text" "$(q note-send)?.disabled === false" 5
  tap "note-send"
  eventually "the note is confirmed in the UI" "$(q note-sent) != null || document.body.textContent.includes('queued') || document.body.textContent.includes('Sent')" 5
  local inbox=""; for _ in $(seq 1 20); do inbox=$(aipm inbox 2>&1); case "$inbox" in *"round $n"*) break ;; esac; sleep 0.2; done
  contains "the agent finds the human's note in its inbox" "$inbox" "Please update the changelog (round $n)"
  aipm ack "$(echo "$inbox" | grep -o 'msg_[a-z0-9]*' | head -1)" >/dev/null

  # --- other project tabs
  go "/p/$HANDLE/board"
  eventually "the project board has module cards" "document.querySelectorAll('[data-testid=board-card]').length >= 4"
  no_sideways_scroll "project board"
  go "/p/$HANDLE/activity"
  eventually "the activity feed lists events in plain words" "[...document.querySelectorAll('[data-testid=activity-row]')].some(e => e.textContent.includes('answered'))"
  no_sideways_scroll "activity"
  go "/p/$HANDLE/document"
  eventually "the plan document is rendered from markdown" "$(q doc-body)?.querySelector('strong')?.textContent === 'without downtime'"
  no_sideways_scroll "document"
  # An Antigravity conversation, through the real hook pipe. Antigravity runs its hooks in the
  # plugin's folder, so only the workspace in what it sends says which project this is.
  local agy
  agy=$(echo "{\"hookEventName\":\"SessionStart\",\"conversationId\":\"e2e-agy$n-0000\",\"workspacePaths\":[\"$WORK/shop\"],\"lastUserInput\":\"e2e-agy-words\"}" |
    (cd "$WORK" && "$BIN" hook antigravity 2>&1))
  contains "Antigravity is told the project at the start, as a step it injects" "$agy" '{"injectSteps":[{"systemMessage":{"systemMessage":"[AIPM] This directory is tracked as project'
  go "/p/$HANDLE/sessions"
  eventually "the sessions tab lists the agent session" "document.querySelectorAll('[data-testid=session-row]').length >= 1"
  eventually "the Antigravity conversation is listed by its agent's name" \
    "['Antigravity', 'e2e-agy$n'].every(w => document.querySelector('[data-testid=session-row][data-session=\"antigravity:e2e-agy$n-0000\"]')?.textContent.includes(w))"
  no_sideways_scroll "sessions"
  local details boards
  details=$(audit_count "$DETAIL_PATH"); boards=$(audit_count "$BOARD_PATH")
  go "/board"
  eventually "the cross-project board has cards" "document.querySelectorAll('[data-testid=board-card]').length >= 4"
  if [ "$(audit_count "$BOARD_PATH")" -gt "$boards" ] && [ "$(audit_count "$DETAIL_PATH")" -eq "$details" ]; then
    ok "the board across projects loads in one request, not one per project"
  else
    ko "the board across projects loads in one request, not one per project" "board requests $boards → $(audit_count "$BOARD_PATH"), project requests $details → $(audit_count "$DETAIL_PATH")"
  fi
  no_sideways_scroll "board"

  # --- resolver palette: agent shorthand to a human title
  go "/"
  eventually "home is back" "$(q projects) != null"
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.offsetParent != null)?.click(); true" >/dev/null
  eventually "the palette opens" "$(q palette-input) != null" 5
  ab fill '[data-testid="palette-input"]' "P2 of M1" >/dev/null 2>&1 || ko "type into the palette"
  eventually "shorthand resolves to the phase by its title" "[...document.querySelectorAll('[data-testid=palette-result]')].some(e => e.textContent.includes('Backfill customers'))"
  ab press Enter >/dev/null 2>&1
  eventually "choosing a result opens that phase" "location.search.includes('item=M1')" 5

  # --- quick actions: switch and act from the same palette
  go "/p/$HANDLE/board"
  eventually "the project board is ready" "$(q board) != null"
  open_palette "the palette opens on a project page"
  eventually "the palette lists this project's tabs and actions first" "[...document.querySelectorAll('[data-testid=palette-result] [data-title]')].some(e => e.textContent === 'Tell the agent…')"
  pick "decisions" "Decisions"
  eventually "choosing a tab switches to it" "location.pathname.endsWith('/decisions')" 5
  open_palette "the palette opens again"
  pick "not done" "Roadmap: Not done"
  eventually "choosing a filter opens the filtered roadmap" "location.search.includes('status=open') && $(q item-M1) === null" 6

  open_palette "the palette opens for a note"
  pick "tell" "Tell the agent"
  eventually "the palette asks for the note" "$(q palette)?.dataset.mode === 'note'" 5
  pick "Palette note round $n" "Send: Palette note round $n"
  eventually "the palette closes after sending" "$(q palette-input) === null" 6
  inbox=""; for _ in $(seq 1 20); do inbox=$(aipm inbox 2>&1); case "$inbox" in *"Palette note round $n"*) break ;; esac; sleep 0.2; done
  contains "a note typed in the palette reaches the agent" "$inbox" "Palette note round $n"
  aipm ack "$(echo "$inbox" | grep -o 'msg_[a-z0-9]*' | head -1)" >/dev/null

  local code2="D$((2 * n))"
  aipm ask "Ship round $n on Friday?" --option "yes=Ship it" --option "no=Hold it" --recommend yes >/dev/null
  (aipm wait --timeout 40 >"$WORK/wait-p$n.out" 2>&1; echo $? >"$WORK/wait-p$n.code") &
  go "/"
  eventually "the new question shows on home" "$(q "decision-$code2") != null"
  open_palette "the palette opens for an answer"
  eventually "open decisions are the first thing in the palette" "document.querySelector('[data-testid=palette-result]')?.dataset.kind === 'decision'" 6
  ab press Enter >/dev/null 2>&1
  eventually "the palette shows the options" "$(q palette)?.dataset.mode === 'answer'" 5
  eventually "the answer bar names the question's project" "(b => b?.dataset.handle === '$HANDLE' && b.textContent.includes('($HANDLE)'))($(q palette-mode))" 3
  pick "hold" "Hold it"
  eventually "answering from the palette clears Needs you" "$(q needs-you)?.dataset.count === '0'" 8
  for _ in $(seq 1 60); do [ -f "$WORK/wait-p$n.code" ] && break; sleep 0.2; done
  contains "the agent receives the answer given in the palette" "$(cat "$WORK/wait-p$n.out" 2>/dev/null)" "Hold it"
  aipm ack "$(grep -o 'msg_[a-z0-9]*' "$WORK/wait-p$n.out" | head -1)" >/dev/null

  open_palette "the palette opens for the theme"
  pick "dark mode" "Switch to dark mode"
  eventually "dark mode switches on from the palette" "document.documentElement.dataset.theme === 'dark'" 5
  open_palette "the palette opens once more"
  pick "follow the system" "Follow the system"
  eventually "and switches back" "document.documentElement.dataset.theme === undefined" 5

  # --- colour themes: one for the whole app, and one of its own for a project
  local theme="ocean"; [ "$n" = 2 ] && theme="forest"
  open_palette "the palette opens for the colour theme"
  pick "$theme" "Theme:"
  eventually "the whole app takes the chosen theme" "document.documentElement.dataset.palette === '$theme'" 6
  eventually "the theme is stored on the server" "fetch('/api/v1/settings').then(r => r.json()).then(s => s.theme === '$theme')" 6
  go "/"
  eventually "the theme is there right after a reload" "document.documentElement.dataset.palette === '$theme'" 6
  local own="berry"; [ "$n" = 2 ] && own="grape"
  go "/p/$HANDLE"
  eventually "the project page is ready" "$(q proj-menu) != null"
  tap "proj-menu"
  eventually "the project menu offers themes" "$(q "proj-theme-$own") != null" 5
  tap "proj-theme-$own"
  eventually "the project page takes the project's own theme" "document.documentElement.dataset.palette === '$own' && document.documentElement.dataset.paletteOf === '$HANDLE'" 6
  no_sideways_scroll "themed project page"
  go "/"
  eventually "home goes back to the global theme" "document.documentElement.dataset.palette === '$theme'" 6
  # What is looked at is the paint: the mark beside its name is in the project's colour, not in the
  # one that the app's theme gives to everything else.
  eventually "the project's card carries its own colour on home" "(c => c?.dataset.themeName === '$own' && (m => m && getComputedStyle(m).backgroundColor !== getComputedStyle($(q nav-home)).color && getComputedStyle(m).backgroundColor === (() => { const p = document.createElement('i'); p.style.color = getComputedStyle(c).getPropertyValue('--mark'); c.append(p); const v = getComputedStyle(p).color; p.remove(); return v; })())(c.querySelector('.bg-mark')))($(q "project-$HANDLE"))" 6

  # --- stack tags from the agent
  if [ "$n" = 1 ]; then
    contains "more than three stacks are refused with the reason" "$(aipm project --stacks go,react,shell,docker,make 2>&1)" "dominant"
    aipm project --stack go --stack react >/dev/null
    eventually "the stacks an agent tags appear on the card without reload" "[...$(q "project-$HANDLE").querySelectorAll('[data-testid=stack-chip]')].map(e => e.textContent).join() === 'go,react'" 8
  else
    go "/p/$HANDLE"
    eventually "the project page shows its stacks" "[...document.querySelectorAll('[data-testid=proj-header] [data-testid=stack-chip]')].map(e => e.textContent).join() === 'go,react'" 8
  fi
  go "/"
  eventually "home offers a filter for the stacks in use" "$(q stack-filter-react)?.textContent.startsWith('react') === true" 6
  tap "stack-filter-react"
  eventually "filtering by a stack keeps the projects built with it, and the link remembers" "$(q "project-$HANDLE") != null && location.search.includes('stack=react') && $(q stack-filter-react).dataset.active === 'true'" 6
  [ "$width" -lt 600 ] && eventually "stack filter buttons are comfortable tap targets" "$(q stack-filter-react).getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "home with a stack filter"
  tap "stack-filter-all"
  eventually "All shows every project again" "!location.search.includes('stack')" 5
  go "/board"
  eventually "cards on the board across projects carry their project's theme" "[...document.querySelectorAll('[data-testid=board-card]')].every(c => c.dataset.themeName === '$own')" 8

  local errors; errors=$(ab errors 2>&1 | grep -v '^$' | head -3)
  [ -z "$errors" ] && ok "no page errors in the browser" || ko "no page errors in the browser" "$errors"
  ab screenshot "$ART/$label-roadmap.png" >/dev/null 2>&1
}

run flows desktop 1280 900 1
run flows phone 390 844 2

# ---------------------------------------------------------------------------------------
# The frame around every page: the projects at the side where there is room, the pages at the
# bottom of a phone. What is chosen in another browser comes here without taking anything away.
frame_flow() {
  local label=$1 width=$2 height=$3
  section "Frame, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1

  go "/"
  eventually "home is there" "$(q "project-$HANDLE") != null"
  if [ "$width" -ge 1024 ]; then
    eventually "the projects stand at the side" "$(q rail)?.getClientRects().length > 0"
  else
    eventually "the pages are one tap away at the bottom" "[...document.querySelectorAll('nav')].some(n => { const r = n.getBoundingClientRect(); return r.height > 0 && Math.abs(r.bottom - innerHeight) < 2; })"
  fi

  # Chosen in another browser while something is being written here: the words and the keyboard stay.
  set_theme() { curl -fsS -X PATCH "$URL/api/v1/settings" -H "Authorization: Bearer $(cat "$WORK/home/token")" -H 'Content-Type: application/json' -d "{\"theme\":\"$1\"}" >/dev/null; }
  local before; before=$(seen "settings" | json theme)
  go "/p/$HANDLE"
  tap "note-toggle"
  ab fill '[data-testid="note-text"]' "Half a sentence" >/dev/null 2>&1
  set_theme slate
  eventually "a setting changed in another browser comes here" "JSON.parse(localStorage.getItem('aipm.palettes') ?? '{}').global?.name === 'slate'" 6
  eventually "what is being written stays, with the keyboard in it" "$(q note-text)?.value === 'Half a sentence' && document.activeElement === $(q note-text)" 5
  set_theme "$before"
  eventually "and stays when it is changed back" "JSON.parse(localStorage.getItem('aipm.palettes') ?? '{}').global?.name === '$before' && $(q note-text)?.value === 'Half a sentence' && document.activeElement === $(q note-text)" 6

  if [ "$width" -ge 1024 ]; then
    go "/p/$HANDLE" # Tab goes on from the last field in Firefox, and from the top in Chrome
    ab press Tab >/dev/null 2>&1; ab press Tab >/dev/null 2>&1
    eventually "the ring of the keyboard is white on the dark side bar" "$(q rail).contains(document.activeElement) && getComputedStyle(document.activeElement).outlineColor === 'rgb(255, 255, 255)' && getComputedStyle(document.activeElement).outlineStyle === 'solid'" 5
  fi
}

run frame_flow desktop 1280 900
run frame_flow phone 390 844

# ---------------------------------------------------------------------------------------
# Rounds: see what changed since the human last looked, then go through everything that
# needs them one at a time. Keys on the desktop, a swipe and taps on the phone.
rounds_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Rounds, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/desk$n" name="Desk $n"
  mkdir -p "$dir/.git"
  desk() { (cd "$dir" && AIPM_SESSION="claude:e2e-desk$n" "$BIN" "$@"); }
  stop_text() { echo "$(q round-stop)?.textContent.includes('$1') === true"; }

  go "/"
  eventually "the catch-up card lists what happened so far" "document.querySelectorAll('[data-testid^=catchup-line-]').length > 0"
  tap "catchup-mark"
  eventually "after 'I am caught up' nothing is listed as news" "document.querySelectorAll('[data-testid^=catchup-line-]').length === 0"

  desk project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  desk plan -f - >/dev/null <<'JSON'
{"title":"Tidy the desk","items":[{"ref":"M1","title":"Sort the drawers","children":[{"ref":"P1","title":"Empty them"},{"ref":"P2","title":"Label them"}]},
 {"ref":"M2","title":"Cable tray"}]}
JSON
  desk item M1/P1 done >/dev/null
  desk ask "Tabs or spaces on the labels ($n)?" --item M1/P2 --option "tabs=Tabs" --option "spaces=Spaces" --recommend spaces >/dev/null
  desk ask "Rename the desk ($n)?" --non-blocking --item M1 --option "yes=Yes" --option "no=No" >/dev/null
  desk item M1 in_progress -m "on with the drawers" >/dev/null   # it did not block, so the agent goes on
  desk item M2 review -m "Please look at the tray" >/dev/null

  eventually "news of the project appears on the card without reload" "$(q "catchup-line-$handle")?.textContent.includes('asked 2 questions') === true"
  eventually "the card says a phase was finished" "$(q "catchup-line-$handle")?.textContent.includes('1 phase done') === true"
  eventually "the card offers rounds with a count" "Number($(q rounds-start)?.querySelector('span')?.textContent) >= 3"
  no_sideways_scroll "home with the catch-up card"
  [ "$width" -lt 600 ] && eventually "the rounds button is a comfortable tap target" "$(q rounds-start).getBoundingClientRect().height >= 44" 3

  # A question that does not block is about its item. Nothing says that it holds the item up.
  local aside="document.querySelector('[data-testid=decision-D2][data-project=\"$handle\"]')"
  eventually "a question that does not block says what it is about" "$aside?.querySelector('[data-testid=dc-item]').parentElement.textContent.startsWith('aboutSort the drawers') === true && $aside.textContent.includes('not blocking')"
  go "/p/$handle"
  eventually "on the roadmap it is no gate" "$aside?.textContent.includes('A question about this item') === true && $aside.textContent.includes('not blocking') && !$aside.textContent.includes('Gate')"
  eventually "the one that blocks is" "(t => t.includes('Gate: this item waits for your decision') && !t.includes('not blocking'))($(q decision-D1)?.textContent ?? '')"
  go "/p/$handle/board"
  eventually "its card on the board says that it does not block" "[...document.querySelectorAll('[data-testid=card-decision]')].some(e => e.textContent.includes('Rename the desk ($n)?') && e.textContent.includes('not blocking'))"
  eventually "the time on a card under Needs you stays in one piece" "/^[0-9]+[sm]\$/.test(document.querySelector('[data-testid=board-column-needs] [data-testid=card-time]')?.textContent) && $(whole_words '[data-testid=card-time]')"
  no_sideways_scroll "the board with questions"
  go "/"
  eventually "home is back for the rounds" "$(q rounds-start) != null"

  (desk wait --timeout 60 >"$WORK/rounds-wait-$n.out" 2>&1) &
  if [ "$width" -ge 600 ]; then
    ab press r >/dev/null 2>&1
  else
    tap "rounds-start"
  fi
  eventually "rounds opens on the question that blocks an agent" "location.pathname === '/rounds' && $(stop_text "Tabs or spaces on the labels ($n)?")"
  eventually "the stop says which project and what it blocks" "$(stop_text "$name") && $(stop_text 'blocks Label them')"
  eventually "options are numbered and the recommendation is marked" "document.querySelectorAll('[data-testid=round-option]').length === 2 && document.querySelectorAll('[data-testid=round-option]')[1].textContent.includes('agent recommends')"
  no_sideways_scroll "rounds"

  if [ "$width" -ge 600 ]; then
    ab press Enter >/dev/null 2>&1
    eventually "Enter takes the recommendation and moves on" "$(stop_text "Rename the desk ($n)?")"
    eventually "the answer waits a moment and can be taken back" "$(q round-undo)?.textContent.includes('Spaces') === true"
    ab press z >/dev/null 2>&1
    eventually "Z takes it back" "$(stop_text "Tabs or spaces on the labels ($n)?") && $(q round-undo) === null"
    ab press 2 >/dev/null 2>&1
    eventually "a number key chooses that option" "$(stop_text "Rename the desk ($n)?")"
    eventually "a question that does not block says here too what it is about" "$(stop_text 'about Sort the drawers') && $(stop_text 'not blocking') && !($(stop_text 'blocks'))"
    ab press s >/dev/null 2>&1
    eventually "S snoozes the next question" "$(stop_text "Rename the desk ($n)?") === false"
  else
    js "(() => { const el = $(q round-stop); const ev = (t, x) => el.dispatchEvent(new PointerEvent(t, { bubbles: true, pointerType: 'touch', pointerId: 1, clientX: x, clientY: 300 })); ev('pointerdown', 60); ev('pointermove', 180); ev('pointerup', 300); return true })()" >/dev/null
    eventually "a swipe to the right takes the recommendation" "$(stop_text "Rename the desk ($n)?")"
    # On a short screen the bar with the answers stands over the end of a question, and for a few
    # seconds after an answer the notice to take it back stands on that bar.
    ab set viewport "$width" 480 >/dev/null 2>&1
    local seen="[...document.querySelectorAll('[data-testid=round-option]')].every(e => { e.scrollIntoView({ block: 'end' }); const r = e.getBoundingClientRect(); return e.contains(document.elementFromPoint(r.left + r.width / 2, r.bottom - 4)); })"
    eventually "no option the keyboard reaches is hidden under the notice to take the answer back" "$(q round-undo) !== null && $seen" 3
    eventually "nor under the answers once it is gone" "$(q round-undo) === null && $seen" 10
    eventually "every option is a comfortable tap target" "[...document.querySelectorAll('[data-testid=round-option], [data-testid=round-skip], [data-testid=round-snooze]')].every(e => e.getBoundingClientRect().height >= 44)" 3
    ab set viewport "$width" "$height" >/dev/null 2>&1
    js "document.querySelectorAll('[data-testid=round-option]')[1].click(); true" >/dev/null
    eventually "tapping an option answers" "$(stop_text "Rename the desk ($n)?") === false"
  fi

  # Whatever else waits (older review work from the other viewport) is skipped until our review shows.
  for _ in 1 2 3 4 5 6; do
    [ "$(js "$(stop_text 'Cable tray') && $(stop_text "$name")")" = "true" ] && break
    [ "$(js "$(q round-summary) != null")" = "true" ] && break
    if [ "$width" -ge 600 ]; then ab press ArrowRight >/dev/null 2>&1; else tap "round-skip"; fi
    sleep 0.4
  done
  eventually "work marked for review is a stop too" "$(stop_text 'Cable tray') && $(stop_text 'Please look at the tray')"
  if [ "$width" -ge 600 ]; then
    ab press n >/dev/null 2>&1
    eventually "N opens a note field" "document.activeElement === $(q round-note)"
    ab fill '[data-testid="round-note"]' "The tray is too short ($n)" >/dev/null 2>&1 || ko "type a note in rounds"
    ab press Enter >/dev/null 2>&1
  else
    tap "round-add-note"
    ab fill '[data-testid="round-note"]' "The tray is too short ($n)" >/dev/null 2>&1 || ko "type a note in rounds"
    tap "round-send-note"
  fi
  for _ in 1 2 3 4 5 6; do
    [ "$(js "$(q round-summary) != null")" = "true" ] && break
    if [ "$width" -ge 600 ]; then ab press ArrowRight >/dev/null 2>&1; else tap "round-skip"; fi
    sleep 0.4
  done
  eventually "rounds end with a summary" "$(q round-summary) != null"
  eventually "the summary lists the answer in the human's words" "$(q round-summary-answered)?.textContent.includes('Spaces') === true"
  eventually "the summary lists what went back" "$(q round-summary-sent-back)?.textContent.includes('The tray is too short ($n)') === true"
  for _ in $(seq 1 60); do grep -q "Spaces" "$WORK/rounds-wait-$n.out" 2>/dev/null && break; sleep 0.2; done
  contains "the waiting agent received the answer" "$(cat "$WORK/rounds-wait-$n.out" 2>/dev/null)" "Spaces"
  eventually "the summary says the answer reached the agent" "$(q round-summary-answered)?.textContent.includes('delivered via') === true" 15
  no_sideways_scroll "rounds summary"
  tap "round-done"
  eventually "Done goes back home" "location.pathname === '/'"
  if [ "$width" -ge 600 ]; then
    contains "the snoozed question stays open" "$(seen "rounds")" '"snoozed":1'
  fi
}

run rounds_flow desktop 1280 900 1
run rounds_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Up next: the human lines up instructions; the agent gets the next one each time its turn
# ends. The agent's hooks are played through the real hook pipe (aipm hook claude).
upnext_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Up next, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/queue$n" name="Queue $n"
  mkdir -p "$dir/.git"
  (cd "$dir" && AIPM_SESSION="claude:e2e-q$n" "$BIN" project --name "$name" >/dev/null)
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  agent_hook() { echo "{\"hook_event_name\":\"$1\",\"session_id\":\"e2e-q$n\",\"cwd\":\"$dir\"}" | (cd "$dir" && "$BIN" hook claude 2>&1); }
  entries() { echo "document.querySelectorAll('[data-testid=up-next-entry]').length"; }
  entry_text() { echo "document.querySelectorAll('[data-testid=up-next-entry]')[$1]?.textContent.includes('$2') === true"; }

  agent_hook SessionStart >/dev/null
  agent_hook UserPromptSubmit >/dev/null
  go "/p/$handle/sessions"
  eventually "the sessions tab has an Up next panel that explains itself" "$(q up-next-empty)?.textContent.includes('Nothing is lined up') === true"

  ab fill '[data-testid="up-next-text"]' "Write the tests ($n)" >/dev/null 2>&1 || ko "type an instruction"
  eventually "the add button wakes up once something is typed" "$(q up-next-add)?.disabled === false" 5
  tap "up-next-add"
  eventually "the instruction is on the list" "$(entries) === 1 && $(entry_text 0 "Write the tests ($n)")"
  ab fill '[data-testid="up-next-text"]' "Update the docs ($n)" >/dev/null 2>&1 || ko "type a second instruction"
  eventually "the add button is ready again" "$(q up-next-add)?.disabled === false" 5
  not_covered "up-next-add"
  tap "up-next-add"
  eventually "a second one follows it" "$(entries) === 2 && $(entry_text 1 "Update the docs ($n)")"
  eventually "the header counts what is lined up" "$(q up-next-chip)?.textContent.includes('2 lined up next') === true"
  contains "nothing goes out while the agent is working" "$(seen "projects/$handle/messages")" "[]"
  no_sideways_scroll "sessions tab with Up next"
  [ "$width" -lt 600 ] && eventually "the buttons of an instruction are comfortable tap targets" "[...document.querySelectorAll('[data-testid=up-next-entry] button')].every(b => b.getBoundingClientRect().height >= 44)" 3

  js "document.querySelectorAll('[data-testid=up-next-down]')[0].click(); true" >/dev/null
  eventually "an instruction can be moved down" "$(entry_text 0 "Update the docs ($n)") && $(entry_text 1 "Write the tests ($n)")"
  js "document.querySelectorAll('[data-testid=up-next-up]')[1].click(); true" >/dev/null
  eventually "and up again" "$(entry_text 0 "Write the tests ($n)")"

  # The human starts rewording the first one; the agent's turn ends before it is saved.
  js "document.querySelectorAll('[data-testid=up-next-edit]')[0].click(); true" >/dev/null
  eventually "an instruction can be reworded in place" "$(q up-next-edit-text)?.value === 'Write the tests ($n)'" 5
  ab fill '[data-testid="up-next-edit-text"]' "Write the tests, unit only ($n)" >/dev/null 2>&1 || ko "type a new wording"
  local out; out=$(agent_hook Stop)
  contains "when the agent's turn ends it is told to go on" "$out" '"decision":"block"'
  contains "with the first instruction, in the human's words" "$out" "Write the tests ($n)"
  case "$out" in *"Update the docs"*) ko "only one instruction is handed over at a time" ;; *) ok "only one instruction is handed over at a time" ;; esac
  case "$out" in *"unit only"*) ko "a wording that was not saved is not sent" "$out" ;; *) ok "a wording that was not saved is not sent" ;; esac
  eventually "the list shrinks without reload" "$(entries) === 1 && $(entry_text 0 "Update the docs ($n)")"
  eventually "the unsaved wording is kept and shown, not dropped" "$(q up-next-lost-edit)?.textContent.includes('Write the tests, unit only ($n)') === true"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[...$(q up-next-lost-edit).querySelectorAll('button')].every(b => b.getBoundingClientRect().height >= 44)" 3
  tap "up-next-lost-discard"
  eventually "it can be discarded" "$(q up-next-lost-edit) === null"
  eventually "what was handed over is listed with its delivery" "$(q messages)?.textContent.includes('Write the tests ($n)') === true && $(q messages)?.textContent.includes('Delivered') === true"

  tap "up-next-pause"
  eventually "the list can be paused, and says so" "$(q up-next)?.dataset.paused === 'true' && $(q up-next-holding)?.textContent.includes('Paused') === true"
  out=$(agent_hook Stop)
  case "$out" in *'"decision":"block"'*) ko "a paused list hands nothing over" "$out" ;; *) ok "a paused list hands nothing over" ;; esac
  # The idle agent parks its waiter, as Claude Code does at the end of every turn.
  (echo "{\"hook_event_name\":\"Stop\",\"session_id\":\"e2e-q$n\",\"cwd\":\"$dir\"}" | (cd "$dir" && "$BIN" hook claude --wait) >"$WORK/upnext-wake-$n.out" 2>&1
   echo $? >"$WORK/upnext-wake-$n.code") &
  eventually "the idle agent is parked and can be woken" "[...document.querySelectorAll('[data-testid=session-chip]')].some(e => e.dataset.listening === 'true')"
  tap "up-next-pause"
  eventually "resuming hands the next one to the idle agent at once" "$(q up-next)?.dataset.paused === 'false' && $(entries) === 0 && $(q messages)?.textContent.includes('Update the docs ($n)') === true"
  for _ in $(seq 1 60); do [ -f "$WORK/upnext-wake-$n.code" ] && break; sleep 0.2; done
  contains "the parked agent wakes with that instruction" "$(cat "$WORK/upnext-wake-$n.out" 2>/dev/null)" "Update the docs ($n)"
  [ "$(cat "$WORK/upnext-wake-$n.code" 2>/dev/null)" = "2" ] && ok "the waiter wakes the agent (exit code 2)" || ko "the waiter wakes the agent (exit code 2)" "exit $(cat "$WORK/upnext-wake-$n.code" 2>/dev/null)"

  # What the human said before, to use again: here in the panel, below in the note box.
  tap "said-before"
  eventually "the panel offers what was said before in this project" "[...document.querySelectorAll('[role=menuitem]')].some(e => e.textContent.includes('Write the tests ($n)') && e.textContent.includes('here'))" 5
  [ "$width" -lt 600 ] && eventually "the earlier words are comfortable tap targets" "[$(q said-before), ...document.querySelectorAll('[data-testid^=said-before-]')].every(e => e.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "the list of earlier words"
  ab screenshot "$ART/$label-said-before.png" >/dev/null 2>&1
  js "[...document.querySelectorAll('[role=menuitem]')].find(e => e.textContent.includes('Write the tests ($n)')).click(); true" >/dev/null
  eventually "picking one puts it in the field, with the keyboard" "$(q up-next-text)?.value === 'Write the tests ($n)' && document.activeElement === $(q up-next-text)" 5
  eventually "and lines nothing up by itself" "$(entries) === 0"
  ab fill '[data-testid="up-next-text"]' "" >/dev/null 2>&1

  tap "note-toggle"
  eventually "the note box offers them too" "$(q note-box)?.querySelector('[data-testid=said-before]') != null" 5
  ab fill '[data-testid="note-text"]' "Then open a draft pull request ($n)" >/dev/null 2>&1 || ko "type into the note box"
  eventually "the note box offers to queue it for later" "$(q note-queue)?.disabled === false" 5
  tap "note-queue"
  eventually "a note queued for later lands on the list" "$(entries) === 1 && $(entry_text 0 "Then open a draft pull request ($n)")"
  eventually "it waits for the end of the turn the woken agent is on" "$(entries) === 1 && $(q up-next-holding) === null"
  js "document.querySelector('[data-testid=up-next-remove]').click(); true" >/dev/null
  eventually "an instruction can be taken off the list" "$(entries) === 0"
  go "/"
  eventually "the project card shows no leftover count" "$(q "project-$handle") != null && $(q "project-$handle").querySelector('[data-testid=card-up-next]') === null"
}

run upnext_flow desktop 1280 900 1
run upnext_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Todos: the agent keeps the list from the command line, the human in the browser. An agent may
# tick off what is for the human, and the board says who did; what the human ticked off, only the
# human opens again.
todos_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Todos, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/chores$n" name="Chores $n"
  mkdir -p "$dir/.git"
  chores() { (cd "$dir" && AIPM_SESSION="claude:e2e-chores$n" "$BIN" "$@"); }
  trow() { echo "$(q "todo-$1")"; }
  chores project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)

  go "/p/$handle/todos"
  eventually "the project has a Todos tab that explains itself when empty" "$(q todos-empty)?.textContent.includes('Nothing to do') === true"
  contains "the agent adds a recurring todo from the command line" "$(chores todo add "Update the dependencies ($n)" --every weekly --meta source=TODO.md)" "every week"
  contains "and one for the human" "$(chores todo add "Hand over the staging key ($n)" --for human --why "$WHY")" "for human"
  eventually "both appear without reload, the human's section first" "[...document.querySelectorAll('[data-testid=todo-section]')].map(s => s.dataset.owner).join() === 'human,ai'"
  eventually "its code is as easy to see as its title" "(c => { const t = getComputedStyle(c.previousElementSibling), s = getComputedStyle(c); return c.textContent === 'T1' && s.color === t.color && +s.fontWeight >= 600 && s.backgroundColor !== 'rgba(0, 0, 0, 0)' && parseFloat(s.fontSize) >= 13; })($(trow T1).querySelector('[data-titled] > :last-child'))"
  eventually "a todo shows its rhythm and its metadata" "$(trow T1)?.textContent.includes('every week') === true && $(trow T1)?.textContent.includes('TODO.md') === true"
  eventually "it says an agent added it" "/^added today by Claude/.test($(trow T2)?.querySelector('[data-testid=todo-added]')?.textContent ?? '')"
  eventually "the tab counts what is to be done" "$(q tab-todos)?.textContent.includes('2') === true"

  ab fill '[data-testid="todo-title-input"]' "Call the bank ($n)" >/dev/null 2>&1 || ko "type a todo"
  eventually "the add button wakes up" "$(q todo-add)?.disabled === false" 5
  tap "todo-add"
  eventually "the human adds a todo for themselves" "$(trow T3)?.dataset.owner === 'human' && $(trow T3)?.textContent.includes('Call the bank ($n)') === true"
  contains "the agent sees it in its list" "$(chores todo)" "Call the bank ($n) (T3)"
  no_sideways_scroll "todos tab"
  [ "$width" -lt 600 ] && eventually "tick boxes and buttons are comfortable tap targets" "[...document.querySelectorAll('[data-testid=todo-tick], [data-testid=todo-edit], [data-testid=todo-add]')].every(b => b.getBoundingClientRect().height >= 44)" 3

  contains "the agent may tick off what is for the human" "$(chores todo done T2 2>&1)" "is done"
  eventually "it leaves the list without reload" "$(trow T2) === null"
  tap "todo-filter-all"
  eventually "finished todos show under All, saying which agent ticked it off" "$(q todo-done)?.textContent.includes('Hand over the staging key ($n)') === true && /^done today by Claude/.test($(trow T2)?.querySelector('[data-testid=todo-done-at]')?.textContent ?? '')"
  js "$(trow T2).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "the human can open it again" "$(trow T2)?.dataset.state === 'open'"
  js "$(trow T2).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "and tick it off themselves" "$(trow T2)?.dataset.state === 'done' && /^done today by you$/.test($(trow T2)?.querySelector('[data-testid=todo-done-at]')?.textContent ?? '')"
  # A tick by mistake: a notice says what it was and takes it back, and so does the row when the notice has gone.
  eventually "a notice says what was ticked off, by its title" "(t => t != null && t.textContent.includes('Ticked off') && t.textContent.includes('Hand over the staging key ($n) (T2)'))($(q toast))"
  [ "$width" -lt 600 ] && eventually "its Undo is a comfortable tap target" "$(q toast-action)?.getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "the notice with Undo"
  js "$(q toast-action).click(); true" >/dev/null
  eventually "Undo in the notice takes the tick back" "$(trow T2)?.dataset.state === 'open' && $(trow T2)?.querySelector('[data-testid=todo-done-at]') == null"
  eventually "and the notice goes" "$(q toast) === null" 5
  contains "the agent's list has it to be done again" "$(chores todo)" "Hand over the staging key ($n) (T2)"
  js "$(trow T2).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "ticked again, its row offers Undo too" "$(trow T2)?.dataset.state === 'done' && $(trow T2)?.querySelector('[data-testid=todo-undo]')?.textContent === 'Undo'"
  [ "$width" -lt 600 ] && eventually "which is a comfortable tap target" "$(trow T2).querySelector('[data-testid=todo-undo]').getBoundingClientRect().height >= 44" 3
  js "$(trow T2).querySelector('[data-testid=todo-undo]').click(); true" >/dev/null
  eventually "Undo on the row takes it back as well" "$(trow T2)?.dataset.state === 'open'"
  js "$(trow T2).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "and it is ticked off for good" "$(trow T2)?.dataset.state === 'done' && /^done today by you$/.test($(trow T2)?.querySelector('[data-testid=todo-done-at]')?.textContent ?? '')"
  contains "what the human ticked off, the agent cannot open again" "$(chores todo reopen T2 2>&1)" "only they can reopen it"
  eventually "it stays done" "$(trow T2)?.dataset.state === 'done'"
  tap "todo-filter-todo"

  contains "the agent ticks off its recurring todo" "$(chores todo done T1)" "comes back"
  eventually "a recurring todo rests instead of disappearing" "$(q todo-resting)?.textContent.includes('Update the dependencies ($n)') === true && /back [A-Z][a-z]{2} \d+(, \d{4})?, in \d+d/.test($(q todo-resting)?.textContent ?? '')"
  eventually "and says which agent ticked off its round" "/^done today by Claude/.test($(trow T1)?.querySelector('[data-testid=todo-done-at]')?.textContent ?? '')"
  js "$(trow T1).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "and can be made due again" "$(trow T1)?.dataset.state === 'open'"

  js "$(trow T3).querySelector('[data-testid=todo-edit]').click(); true" >/dev/null
  eventually "a todo can be edited in place" "$(trow T3)?.querySelector('[data-testid=todo-edit-title]') != null"
  ab fill "[data-testid=\"todo-T3\"] [data-testid=\"todo-edit-title\"]" "Call the bank about the card ($n)" >/dev/null 2>&1 || ko "retitle a todo"
  ab fill "[data-testid=\"todo-T3\"] [data-testid=\"todo-edit-meta\"]" "phone=555-0100" >/dev/null 2>&1 || ko "type metadata"
  js "$(trow T3).querySelector('[data-testid=todo-save]').click(); true" >/dev/null
  eventually "the new title and metadata show" "$(trow T3)?.textContent.includes('Call the bank about the card ($n)') === true && $(trow T3)?.textContent.includes('555-0100') === true"
  contains "the agent's status lists the todos" "$(chores status)" "TODOS"
  js "$(trow T3).querySelector('[data-testid=todo-edit]').click(); true" >/dev/null
  eventually "the edit form opens again" "$(trow T3)?.querySelector('[data-testid=todo-remove]') != null"
  js "$(trow T3).querySelector('[data-testid=todo-remove]').click(); true" >/dev/null
  eventually "a todo can be removed" "$(trow T3) === null"
  go "/"
  eventually "the project card does not claim todos for the human any more" "$(q "project-$handle") != null && $(q "project-$handle").querySelector('[data-testid=card-todos]') === null"
  contains "a todo can have a day it is due" "$(chores todo add "Renew the parking permit ($n)" --for human --why "$WHY" --due 2099-03-05)" "for human"
  contains "the command line says when it is due and when it was added" "$(chores todo)" "due 2099-03-05, in"
  contains "and on which day it was added" "$(chores todo)" "added $(date +%F)"
  go "/p/$handle/todos"
  eventually "its row says when it is due, with the exact time behind it" "(e => /^due Mar 5, 2099, in \d+d/.test(e?.textContent ?? '') && e.title.includes('2099'))(document.querySelector('[data-testid=todo-section][data-owner=human] [data-testid=todo-due]'))"
  no_sideways_scroll "a todo with its dates"
}

run todos_flow desktop 1280 900 1
run todos_flow phone 390 844 2

# The human answers a todo with more than a tick: a reply that asks back, or not needed any more.
todo_answers_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Answers to a todo, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/answers$n" name="Answers $n"
  mkdir -p "$dir/.git"
  asked() { (cd "$dir" && AIPM_SESSION="claude:e2e-answers$n" "$BIN" "$@"); }
  trow() { echo "$(q "todo-$1")"; }
  asked project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  asked todo add "Order a larger machine ($n)" --for human --why "$WHY" >/dev/null
  asked todo add "Renew the old domain ($n)" --for human --why "$WHY" >/dev/null
  go "/p/$handle/todos"
  eventually "a todo offers Reply and Not needed beside Edit" "$(trow T1)?.querySelector('[data-testid=todo-reply]') != null && $(trow T1)?.querySelector('[data-testid=todo-not-needed]') != null"
  [ "$width" -lt 600 ] && eventually "Reply and Not needed are comfortable tap targets" "[...document.querySelectorAll('[data-testid=todo-reply], [data-testid=todo-not-needed]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  js "$(trow T1).querySelector('[data-testid=todo-reply]').click(); true" >/dev/null
  eventually "Reply opens a box for words" "$(trow T1)?.querySelector('[data-testid=todo-answer-text]') != null"
  ab fill "[data-testid=\"todo-T1\"] [data-testid=\"todo-answer-text\"]" "Which size do you mean? ($n)" >/dev/null 2>&1 || ko "type a reply"
  eventually "Send wakes up" "$(trow T1)?.querySelector('[data-testid=todo-answer-send]')?.disabled === false" 5
  js "$(trow T1).querySelector('[data-testid=todo-answer-send]').click(); true" >/dev/null
  eventually "the reply shows as the human's speech bubble, and the todo stays open" "$(trow T1)?.querySelector('[data-testid=todo-reply-bubble][data-human=true]')?.textContent.includes('Which size do you mean? ($n)') === true && $(trow T1)?.dataset.state === 'open'"
  no_sideways_scroll "a todo with a reply"
  # What became of the words stands under them: nobody has read them, an agent has, and what it did with them.
  local became="$(trow T1)?.querySelector('[data-testid=todo-reply-bubble][data-human=true] [data-testid=todo-reply-delivery]')"
  eventually "under the reply it says that it waits for an agent" "$became?.dataset.status === 'queued' && $became.textContent.includes('Waiting for an agent')"
  local got; got=$(asked inbox)
  contains "the agent gets the human's words" "$got" "Which size do you mean? ($n)"
  eventually "then that it was delivered, and to whom, without reload" "$became?.dataset.status === 'delivered' && /Delivered to Claude e2e-answ/.test($became.textContent) && $became.textContent.includes('not acknowledged yet')"
  asked ack "$(echo "$got" | grep -o 'msg_[a-z0-9]*' | head -1)" -m "Looking up the sizes <i>($n)</i>" >/dev/null
  eventually "and that the agent acknowledged it, with what it said it did, as text" "$became?.dataset.status === 'acked' && /Acknowledged by Claude e2e-answ/.test($became.textContent) && $became.textContent.includes('Looking up the sizes <i>($n)</i>') && $became.querySelector('i') === null"
  no_sideways_scroll "a reply with what became of it"
  contains "the agent answers on the todo" "$(asked todo reply T1 "The 64 GB one <b>($n)</b>")" "shown to the human"
  eventually "the agent's answer shows without reload, as text and not markup" "$(trow T1)?.querySelector('[data-testid=todo-reply-bubble][data-human=false]')?.textContent.includes('The 64 GB one <b>($n)</b>') === true && $(trow T1)?.querySelector('[data-testid=todo-reply-bubble] b') === null"
  eventually "the card says the agent answered" "$(trow T1)?.querySelector('[data-testid=todo-answered]')?.textContent.includes('Claude answered') === true"
  # The answer needs the human, so it is under "Needs you" on Home and in the rounds.
  local card="document.querySelector('[data-testid=answered-todo][data-project=\"$handle\"]')"
  go "/"
  eventually "the answered todo is under Needs you, with the exchange" "$(q needs-you)?.contains($card) === true && $card.textContent.includes('Order a larger machine ($n)') && $card.textContent.includes('Claude answered') && $card.textContent.includes('Which size do you mean? ($n)') && $card.textContent.includes('The 64 GB one <b>($n)</b>')"
  eventually "a todo nobody wrote about is not" "$(q needs-you)?.textContent.includes('Renew the old domain ($n)') === false"
  no_sideways_scroll "Needs you with an answered todo"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[...$card.querySelectorAll('button, a')].every(b => b.getBoundingClientRect().height >= 44)" 3
  js "$card.querySelector('[data-testid=todo-reply]').click(); true" >/dev/null
  eventually "Reply opens the box on Home" "$card?.querySelector('[data-testid=todo-answer-text]') != null"
  ab fill "[data-testid=\"answered-todo\"][data-project=\"$handle\"] [data-testid=\"todo-answer-text\"]" "By Friday? ($n)" >/dev/null 2>&1 || ko "type a reply on Home"
  eventually "Send wakes up on Home" "$card?.querySelector('[data-testid=todo-answer-send]')?.disabled === false" 5
  js "$card.querySelector('[data-testid=todo-answer-send]').click(); true" >/dev/null
  eventually "once replied to, it leaves Needs you" "$card === null"
  contains "the agent gets the reply from Home" "$(asked inbox)" "By Friday? ($n)"
  asked todo reply T1 "Yes, by Friday ($n)" >/dev/null
  eventually "the agent's next answer brings it back without reload" "$card?.textContent.includes('Yes, by Friday ($n)') === true"
  go "/rounds"
  eventually "a round starts with an answered todo in it" "$(q round-stop) != null"
  for _ in $(seq 1 25); do
    [ "$(js "$(q round-stop)?.textContent.includes('Order a larger machine ($n)') === true")" = "true" ] && break
    tap "round-skip"; sleep 0.3
  done
  eventually "the rounds show the agent's answer" "$(q round-stop)?.dataset.kind === 'todo_answered' && $(q round-stop).textContent.includes('Yes, by Friday ($n)')"
  no_sideways_scroll "rounds with an answered todo"
  if [ "$width" -ge 600 ]; then
    ab press d >/dev/null 2>&1
  else
    eventually "its buttons in the rounds are comfortable tap targets" "['round-add-note', 'round-todo-done', 'round-todo-not-needed'].every(id => document.querySelector('[data-testid=' + id + ']')?.getBoundingClientRect().height >= 44)" 3
    tap "round-todo-done"
  fi
  eventually "ticked off, the round goes on or ends" "$(q round-stop)?.textContent.includes('Order a larger machine ($n)') !== true"
  local list=""
  for _ in $(seq 1 60); do list=$(asked todo --all --json 2>/dev/null); [[ "$list" == *'"done"'* ]] && break; sleep 0.2; done
  contains "the tick from the rounds reaches the board" "$list" '"done"'
  go "/p/$handle/todos"
  eventually "the other todo is still open" "$(trow T2)?.dataset.state === 'open'"
  js "$(trow T2).querySelector('[data-testid=todo-not-needed]').click(); true" >/dev/null
  eventually "Not needed asks why, without making it a must" "$(trow T2)?.querySelector('[data-testid=todo-answer-close]')?.disabled === false"
  js "$(trow T2).querySelector('[data-testid=todo-answer-close]').click(); true" >/dev/null
  eventually "closed as not needed, it leaves the list" "$(trow T2) === null"
  tap "todo-filter-all"
  eventually "under All it says it was not needed" "$(trow T2)?.querySelector('[data-testid=todo-resolution]')?.textContent.includes('Not needed') === true"
  contains "the agent is told it is not needed" "$(asked inbox)" "not needed any more"
  contains "and its list says so" "$(asked todo --all)" "not needed"
  tap "todo-filter-todo"

  # The todo is done while the human still writes about it on Home: their words stay.
  asked todo add "Choose the new colour ($n)" --for human --why "$WHY" >/dev/null
  local id; id=$(seen "projects/$handle/todos" | tr -d ' \n' | grep -o '"code":"T3"[^{]*"id":"tod_[a-z0-9]*"' | grep -o 'tod_[a-z0-9]*')
  js "fetch('/api/v1/todos/$id', { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ reply: 'Which ones are there? ($n)' }) }); true" >/dev/null
  eventually "the human asks about a todo" "$(trow T3)?.querySelector('[data-testid=todo-reply-bubble][data-human=true]') != null"
  asked todo reply T3 "The blue one? ($n)" >/dev/null
  go "/"
  eventually "a question of the agent about a todo is under Needs you" "$card?.textContent.includes('The blue one? ($n)') === true"
  js "$card.querySelector('[data-testid=todo-reply]').click(); true" >/dev/null
  eventually "and takes a reply" "$card?.querySelector('[data-testid=todo-answer-text]') != null"
  ab fill "[data-testid=\"answered-todo\"][data-project=\"$handle\"] [data-testid=\"todo-answer-text\"]" "Rather green ($n)" >/dev/null 2>&1 || ko "type a reply that is overtaken"
  asked todo done T3 >/dev/null
  eventually "done meanwhile, the card says so and keeps the words" "$card?.querySelector('[data-testid=answered-moved-on]') != null && $card.querySelector('[data-testid=todo-answer-text]').value === 'Rather green ($n)'"
  no_sideways_scroll "a reply that was overtaken"
  js "[...$card.querySelectorAll('button')].find(b => b.textContent.trim() === 'Cancel').click(); true" >/dev/null
  eventually "cancelled, it leaves Needs you" "$card === null"
  # A todo keeps its code when the agent rewords it: its exchange says so, with what it said before.
  asked todo add "Look at the invoice ($n)" --for human --why "$WHY" >/dev/null
  go "/p/$handle/todos"
  eventually "a new todo for the human is there" "$(trow T4)?.textContent.includes('Look at the invoice ($n)') === true"
  asked todo edit T4 --title "Look at the invoice of March ($n)" >/dev/null
  eventually "reworded by the agent, it says so and what it said before, without reload" "(b => b != null && b.textContent.includes('reworded the todo') && b.textContent.includes('Before: Look at the invoice ($n)'))($(trow T4)?.querySelector('[data-testid=todo-reply-bubble][data-kind=revised]')) && $(trow T4).textContent.includes('Look at the invoice of March ($n)')"
  no_sideways_scroll "a reworded todo"
}

run todo_answers_flow desktop 1280 900 1
run todo_answers_flow phone 390 844 2

# A project with many todos: the list is narrowed down by words, by who it is for and by a value of
# the metadata, and what is chosen stands in the address.
todo_filters_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A long list of todos, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/long$n" name="Long list $n"
  mkdir -p "$dir/.git"
  long() { (cd "$dir" && AIPM_SESSION="claude:e2e-long$n" "$BIN" "$@"); }
  trow() { echo "$(q "todo-$1")"; }
  local rows="document.querySelectorAll('[data-testid=todos-page] li[data-testid^=todo-T]').length"
  long project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  local i; for i in 1 2 3 4 5 6; do long todo add "Check partner $i ($n)" --for human --why "$WHY" --meta file=notes/partners.md >/dev/null; done
  long todo add "Call the bank about the card ($n)" --for human --why "$WHY" --meta file=notes/bank.md >/dev/null
  long todo add "Write the release notes ($n)" >/dev/null
  long todo add "Rebuild the search index ($n)" --for system >/dev/null
  go "/p/$handle/todos"
  eventually "a long list can be searched, and narrowed down three ways" "$(q todo-filters) != null && $(q todo-search) != null && $(q todo-filter-for) != null && $(q todo-filter-show) != null && $(q todo-filter-order) != null && $rows === 9"
  [ "$width" -lt 600 ] && eventually "the field and the choices are comfortable tap targets" "[...document.querySelectorAll('[data-testid=todo-search], [data-testid=todo-filter-for], [data-testid=todo-filter-show], [data-testid=todo-filter-order], [data-testid=todo-section-fold]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "a long list with its filters"
  ab screenshot "$ART/todo-filters-$label.png" >/dev/null 2>&1
  ab fill '[data-testid="todo-search"]' "bank" >/dev/null 2>&1 || ko "type into the search"
  eventually "words narrow it down, and it says how many it shows" "$rows === 1 && $(trow T7) != null && $(q todo-filter-count)?.textContent.includes('Showing 1 of 9') === true"
  eventually "what is chosen stands in the address" "location.search === '?q=bank'"
  go "/p/$handle/todos?q=bank"
  eventually "so it is still there after a reload" "$rows === 1 && $(q todo-search)?.value === 'bank'"
  ab screenshot "$ART/todo-filters-narrowed-$label.png" >/dev/null 2>&1
  tap "todo-filters-clear"
  eventually "Clear shows all of them again" "$rows === 9 && $(q todo-search)?.value === '' && location.search === ''"
  js "$(trow T2).querySelector('[data-testid=todo-meta]').click(); true" >/dev/null
  eventually "a click on a file shows the todos with that file" "$rows === 6 && $(q todo-filter-meta)?.textContent.includes('notes/partners.md') === true && $(q todo-filter-count)?.textContent.includes('Showing 6 of 9') === true"
  [ "$width" -lt 600 ] && eventually "what takes the file out again is a comfortable tap target" "$(q todo-filter-meta).querySelector('button').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a list narrowed down to a file"
  js "$(q todo-filter-meta).querySelector('button').click(); true" >/dev/null
  eventually "and it can be taken out again" "$rows === 9 && $(q todo-filter-meta) === null"
  tap "todo-filter-for"
  tap "todo-filter-for-option-system"
  eventually "one owner can be chosen" "$rows === 1 && [...document.querySelectorAll('[data-testid=todo-section]')].map(s => s.dataset.owner).join() === 'system' && location.search === '?for=system'"
  ab fill '[data-testid="todo-search"]' "partner" >/dev/null 2>&1 || ko "type into the search"
  eventually "it says when nothing matches, and how to get out" "$rows === 0 && $(q todos-no-match)?.textContent.includes('No todo matches') === true && $(q todo-search) != null"
  js "$(q todos-no-match).querySelector('button').click(); true" >/dev/null
  eventually "which shows all of them" "$rows === 9"
  js "document.querySelector('[data-testid=todo-section][data-owner=human] [data-testid=todo-section-fold]').click(); true" >/dev/null
  eventually "a section folds away" "$rows === 2 && document.querySelector('[data-testid=todo-section][data-owner=human] [data-testid=todo-section-fold]').getAttribute('aria-expanded') === 'false'"
  js "document.querySelector('[data-testid=todo-section][data-owner=human] [data-testid=todo-section-fold]').click(); true" >/dev/null
  eventually "and comes back" "$rows === 9"
}

run todo_filters_flow desktop 1280 900 1
run todo_filters_flow phone 390 844 2

# A question that cannot be answered as it stands is sent back, and comes back as its next version
# under the same code.
revision_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A question is sent back and revised, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/revise$n" name="Revise $n"
  mkdir -p "$dir/.git"
  asker() { (cd "$dir" && AIPM_SESSION="claude:e2e-revise$n" "$BIN" "$@"); }
  asker project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  asker ask "Keep the v1 webhooks? ($n)" --option keep="Keep v1" --option drop="Drop v1" --recommend drop >/dev/null
  local card="document.querySelector('[data-testid=decision-D1][data-project=\"$handle\"]')"
  go "/p/$handle/decisions"
  eventually "an open question waits on the human, and can be sent back" "$card?.dataset.waits === 'human' && $card.querySelector('[data-testid=dc-revise]') != null && $card.querySelector('[data-testid=dc-version]') === null"
  [ "$width" -lt 600 ] && eventually "Ask for a revision is a comfortable tap target" "$card.querySelector('[data-testid=dc-revise]').getBoundingClientRect().height >= 44" 3
  js "$card.querySelector('[data-testid=dc-revise]').click(); true" >/dev/null
  eventually "it opens a box for what should be different" "$card?.querySelector('[data-testid=revision-text]') != null && $card.querySelector('[data-testid=revision-send]').disabled === true"
  ab fill "[data-testid=\"decision-D1\"] [data-testid=\"revision-text\"]" "How many partners still use v1? ($n)" >/dev/null 2>&1 || ko "type what to revise"
  eventually "with words it can be sent back" "$card?.querySelector('[data-testid=revision-send]')?.disabled === false" 5
  [ "$width" -lt 600 ] && eventually "which is a comfortable tap target" "$card.querySelector('[data-testid=revision-send]').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a question with the box for a revision"
  js "$card.querySelector('[data-testid=revision-send]').click(); true" >/dev/null
  eventually "sent back, it waits on the agent and says what was asked" "$card?.dataset.waits === 'agent' && $card.querySelector('[data-testid=dc-revision-asked]') != null && $card.querySelector('[data-testid=dc-revision]')?.textContent.includes('How many partners still use v1? ($n)') === true && $card.querySelector('[data-testid=dc-waiting]') === null"
  eventually "and nothing on it is amber any more" "[...$card.querySelectorAll('*')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border|card)-warn/.test(c)))"
  eventually "it stands apart from what waits on the human, and the tab does not count it" "$(q decisions-revising)?.contains($card) === true && $(q decisions-open)?.contains($card) === false && $(q decisions-open).textContent.includes('Nothing is waiting on you') && $(q tab-decisions).textContent === 'Decisions'"
  toasts_gone "the notice"
  ab screenshot "$ART/decision-sent-back-$label.png" >/dev/null 2>&1
  go "/"
  eventually "Home does not have it among what needs the human" "$(q "project-$handle") != null && document.querySelector('[data-testid=decision-D1][data-project=\"$handle\"]') === null"
  contains "the agent is told, with the human's words and how to come back" "$(asker inbox)" "asks you to revise your question D1"
  local status; status=$(asker status)
  contains "its status has it as left to the agent" "$status" "the human asks for a revision before they answer: How many partners still use v1? ($n)"
  contains "the agent comes back with the next version, under the same code" "$(asker ask --revise D1 --changed "Two partners still use it; the options say what happens to them ($n)" --context "Two partners still use v1 ($n)." --option keep="Keep v1 for the two" --option drop="Drop v1 in March" --recommend drop)" "(D1) is version 2 now"
  eventually "Home has it again, in its second version, without reload" "(c => c != null && c.dataset.waits === 'human' && c.querySelector('[data-testid=dc-version]')?.textContent === 'Version 2')(document.querySelector('[data-testid=decision-D1][data-project=\"$handle\"]'))"
  go "/p/$handle/decisions"
  eventually "the card says what was asked and what changed" "(c => c?.textContent.includes('You asked: How many partners still use v1? ($n)') === true && c.textContent.includes('What changed: Two partners still use it; the options say what happens to them ($n)'))($card?.querySelector('[data-testid=dc-changed]'))"
  eventually "its code is the same, and the options are the new ones" "$card.querySelector('[data-testid=dc-question]').textContent.includes('D1') && $card.querySelector('[data-testid=option-drop]')?.textContent.includes('Drop v1 in March') === true"
  js "$card.querySelector('[data-testid=dc-earlier-toggle]').click(); true" >/dev/null
  eventually "the version before can be read" "(e => e?.textContent.includes('Version 1') === true && e.textContent.includes('Drop v1') && e.querySelector('[role=radio]') === null)($card.querySelector('[data-testid=dc-earlier]'))"
  [ "$width" -lt 600 ] && eventually "what opens it is a comfortable tap target" "$card.querySelector('[data-testid=dc-earlier-toggle]').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a revised question"
  ab screenshot "$ART/decision-revised-$label.png" >/dev/null 2>&1
  js "$card.querySelector('[data-testid=option-drop]').click(); true" >/dev/null
  eventually "it can be answered" "$card.querySelector('[data-testid=answer-submit]')?.disabled === false" 5
  js "$card.querySelector('[data-testid=answer-submit]').click(); true" >/dev/null
  eventually "and is answered" "$card?.dataset.status === 'answered'"
  contains "the agent gets the answer to the second version" "$(asker inbox)" "Drop v1 in March"
  contains "an answered question is not revised any more" "$(asker ask --revise D1 --changed "shorter" 2>&1)" "already answered"
}

run revision_flow desktop 1280 900 1
run revision_flow phone 390 844 2

# A todo for the human says why it is theirs to do, and the human sends one back that does not say
# enough: it comes back reworded under the same code.
why_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A todo for the human says why, and is sent back, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/why$n" name="Why $n"
  mkdir -p "$dir/.git"
  doer() { (cd "$dir" && AIPM_SESSION="claude:e2e-why$n" "$BIN" "$@"); }
  doer project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  local row="document.querySelector('[data-testid=todo-T1]')"
  local out
  out=$(doer todo add "Point the shop's domain to the new server ($n)" --for human --note "At the registrar." 2>&1)
  contains "an agent's todo for the human that does not say why is not taken" "$out" "the notes do not say why"
  contains "and the agent is told what to write" "$out" "why this is theirs to do and not yours, and what waits on it"
  out=$(doer todo add "Point the shop's domain to the new server ($n)" --for human --why "Needed." 2>&1)
  contains "nor one whose why says nothing" "$out" "the why has 7 characters (at least 40)"
  contains "with a why it is taken" "$(doer todo add "Point the shop's domain to the new server ($n)" --for human --why "Only you have the login of the registrar, and the launch on Friday waits on the new address." --note "At the registrar.")" "for human"
  contains "a todo for agents needs none" "$(doer todo add "Make CI faster ($n)")" "for ai"

  go "/p/$handle/todos"
  eventually "the board shows why it is the human's, without a click" "$row?.querySelector('[data-testid=todo-why]')?.textContent === 'WhyOnly you have the login of the registrar, and the launch on Friday waits on the new address.' && $row.querySelector('[data-testid=todo-why]').closest('details') === null"
  eventually "how to do it is behind Details, and the why is not said twice" "$row.querySelector('[data-testid=todo-notes]') != null && $row.textContent.split('Only you have the login').length === 2 && $row.textContent.includes('At the registrar.') === false"
  js "$row.querySelector('[data-testid=todo-notes]').click(); true" >/dev/null
  eventually "a click shows it" "$row.textContent.includes('At the registrar.') === true"
  eventually "an agent's open todo can be sent back, the agents' own too" "$row.querySelector('[data-testid=todo-revise]')?.textContent === 'Ask for a revision' && $(q todo-T2)?.querySelector('[data-testid=todo-revise]') != null"
  [ "$width" -lt 600 ] && eventually "Ask for a revision is a comfortable tap target" "$row.querySelector('[data-testid=todo-revise]').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a todo with its why"
  ab screenshot "$ART/todo-why-$label.png" >/dev/null 2>&1

  js "$row.querySelector('[data-testid=todo-revise]').click(); true" >/dev/null
  eventually "it opens a box for what is missing, which can be sent without a word" "$row.querySelector('[data-testid=todo-answer]')?.dataset.mode === 'revise' && $row.querySelector('[data-testid=todo-answer-revise]')?.disabled === false && $row.querySelector('[data-testid=todo-answer-text]').placeholder.includes('What is missing?')"
  eventually "what happens then is said above the field, with the code that stays" "(p => p != null && p.textContent.includes('It keeps its code, T1') && p.textContent.includes('Without a word the agent is asked to say why it is yours') && p.scrollWidth <= p.clientWidth + 1)($row.querySelector('[data-testid=todo-revise-how]'))"
  eventually "the button that opens the box and the one that sends have names of their own" "$row.querySelector('[data-testid=todo-answer-revise]').textContent === 'Send it back'"
  ab fill "[data-testid=\"todo-T1\"] [data-testid=\"todo-answer-text\"]" "Which registrar, and what is the new address? ($n)" >/dev/null 2>&1 || ko "type what is missing"
  [ "$width" -lt 600 ] && eventually "the button that sends it is a comfortable tap target" "$row.querySelector('[data-testid=todo-answer-revise]').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a todo with the box for a revision"
  js "$row.querySelector('[data-testid=todo-answer-revise]').click(); true" >/dev/null
  eventually "sent back, it says that it waits for the agent" "$row.querySelector('[data-testid=todo-revision]')?.textContent === 'revision asked, waiting for the agent' && $row.querySelector('[data-testid=todo-answer]') === null"
  eventually "quietly: it is the agent's turn, so nothing of it is amber" "(e => ![...e.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c)))($row.querySelector('[data-testid=todo-revision]'))"
  eventually "the exchange has the request" "(b => b.length === 1 && b[0].dataset.kind === 'revise' && b[0].textContent.includes('Revise: Which registrar, and what is the new address? ($n)'))([...$row.querySelectorAll('[data-testid=todo-reply-bubble]')])"
  toasts_gone "the notice"
  ab screenshot "$ART/todo-sent-back-$label.png" >/dev/null 2>&1

  contains "the agent is told, with the human's words and how to come back" "$(doer inbox)" "The human asks you to revise their todo"
  local status; status=$(doer status)
  contains "its status has it as left to the agent" "$status" "LEFT TO YOU: the human asks for a revision"
  contains "with what the human wrote" "$status" "Which registrar, and what is the new address? ($n)"
  contains "the agent rewords it under its code" "$(doer todo edit T1 --why "Only the owner of the account at registrar.example can change the address, and that is you. The launch on Friday waits on it." --note "At registrar.example, under DNS: set the A record to 203.0.113.7.")" "T1"
  eventually "the board shows the new why without reload" "$row?.querySelector('[data-testid=todo-why]')?.textContent.includes('registrar.example') === true"
  eventually "it does not wait for a revision any more, and says that the agent reworded it" "$row.querySelector('[data-testid=todo-revision]') === null && $row.querySelector('[data-testid=todo-answered]')?.textContent.includes('reworded it') === true"
  eventually "what it said before can be read" "(d => d != null && d.querySelector('summary').textContent === 'What it said before' && d.textContent.includes('At the registrar.'))($row.querySelector('[data-testid=todo-reply-before]'))"
  [ "$width" -lt 600 ] && eventually "what opens it is a comfortable tap target" "$row.querySelector('[data-testid=todo-reply-before] summary').getBoundingClientRect().height >= 44" 3
  contains "the agent's status has nothing left about it" "$(doer status | grep -c 'the human asks for a revision' || true)" "0"
  no_sideways_scroll "a reworded todo"
  ab screenshot "$ART/todo-reworded-$label.png" >/dev/null 2>&1

  # A todo for agents is sent back too, and stops waiting when its agent rewords it.
  local own="document.querySelector('[data-testid=todo-T2]')"
  js "$own.querySelector('[data-testid=todo-revise]').click(); true" >/dev/null
  eventually "for a todo of the agents, nobody is asked why it is the human's" "$own.querySelector('[data-testid=todo-revise-how]')?.textContent.includes('say what is to be done, and how') === true"
  js "$own.querySelector('[data-testid=todo-answer-revise]').click(); true" >/dev/null
  eventually "it waits for its agent" "$own.querySelector('[data-testid=todo-revision]') != null"
  contains "the agent is asked what is to be done, not why it is the human's" "$(doer inbox)" "Say what is to be done, and how"
  doer todo edit T2 --title "Halve the time of CI by caching the modules ($n)" >/dev/null
  eventually "reworded, it does not wait any more and shows what it said before" "$own.querySelector('[data-testid=todo-revision]') === null && [...$own.querySelectorAll('[data-testid=todo-reply-bubble]')].at(-1)?.textContent.includes('Before: Make CI faster ($n)') === true"
  toasts_gone "the notice"

  # In the rounds: the why stands on the card, and V sends it back.
  go "/rounds/todos?project=$handle"
  eventually "the rounds show why the todo is the human's, and offer to send it back with V" "$(q round-stop)?.querySelector('[data-testid=todo-why]')?.textContent.includes('registrar.example') === true && $(q round-todo-revise)?.textContent === 'Ask for a revision V'"
  # R starts the rounds from Home: pressed again here, it must not send the todo back.
  ab press r >/dev/null 2>&1
  # Had it sent the todo back, the round would have gone on, and the request would go out when the
  # moment for Undo is over: wait for longer than that.
  sleep 6
  eventually "the key that starts the rounds does not move the round on" "$(q round-stop)?.textContent.includes('Point the shop') === true && $(q round-todo-revise) != null" 3
  contains "and sends nothing back" "$(doer status | grep -c 'the human asks for a revision' || true)" "0"
  [ "$width" -lt 600 ] && eventually "Ask for a revision in the rounds is a comfortable tap target" "$(q round-todo-revise).getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a todo with its why in the rounds"
  ab screenshot "$ART/todo-why-round-$label.png" >/dev/null 2>&1
}

run why_flow desktop 1280 900 1
run why_flow phone 390 844 2

# The human searches everything on the board for a word, and finds who ordered what it names.
search_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "The human searches every project, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local a="$WORK/seek-a$n" b="$WORK/seek-b$n" word="zq${n}_rlimit_nofile"
  mkdir -p "$a/.git" "$b/.git"
  first() { (cd "$a" && AIPM_SESSION="claude:e2e-seek-a$n" "$BIN" "$@"); }
  second() { (cd "$b" && AIPM_SESSION="claude:e2e-seek-b$n" "$BIN" "$@"); }
  first project --name "Seek A $n" >/dev/null
  second project --name "Seek B $n" >/dev/null
  local ha hb; ha=$(sed -n 's/^handle = //p' "$a/AIPM.conf"); hb=$(sed -n 's/^handle = //p' "$b/AIPM.conf")
  first ask "May the web server open more files at once? ($n)" --context "Its log said too many open files on two mornings. The change in the configuration: \`$word 65536\`." --option yes="Yes, more files" --option no="No, as it is" >/dev/null
  second todo add "Let the web server of the blog open more files ($n)" --for human --why "$WHY" --note "In the configuration: $word 65535, then a reload." >/dev/null
  # The human answers the question: that is the order the search is to find.
  go "/p/$ha/decisions"
  local card="document.querySelector('[data-testid=decision-D1][data-project=\"$ha\"]')"
  eventually "the question is there to answer" "$card?.querySelector('[data-testid=option-yes]') != null"
  js "$card.querySelector('[data-testid=option-yes]').click(); true" >/dev/null
  eventually "it can be answered" "$card.querySelector('[data-testid=answer-submit]')?.disabled === false" 5
  js "$card.querySelector('[data-testid=answer-submit]').click(); true" >/dev/null
  eventually "and is answered" "$card?.dataset.status === 'answered'"
  toasts_gone "the notice"

  check "the API refuses the search to an agent" test "$(curl -s -o /dev/null -w '%{http_code}' -H 'X-AIPM-Via: cli' -H "X-AIPM-Session: claude:e2e-seek-a$n" -H "X-AIPM-Home: $ha" "$URL/api/v1/search?q=$word")" = 403

  # By name nothing is found: the quick find offers the search of everything.
  go "/"
  eventually "Home is there" "document.querySelector('[data-testid=palette-open]') != null" 6
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.offsetParent != null)?.click(); true" >/dev/null
  eventually "the quick find opens" "$(q palette-input) != null"
  ab fill '[data-testid="palette-input"]' "$word" >/dev/null 2>&1 || ko "type the word"
  eventually "it finds nothing by that name, and offers to search everything" "$(q palette-search-all)?.textContent.includes('Search everything for “$word”') === true && $(q palette-empty)?.textContent.includes('Enter searches everything for it') === true"
  [ "$width" -lt 600 ] && eventually "the offer is a comfortable tap target" "$(q palette-search-all).getBoundingClientRect().height >= 44" 3
  ab press Enter >/dev/null 2>&1
  eventually "Enter goes to the search, with the word in the address and in the field" "location.pathname === '/search' && new URLSearchParams(location.search).get('q') === '$word' && $(q search-field)?.value === '$word'"

  local hits="[...document.querySelectorAll('[data-testid=search-hit]')]"
  eventually "both projects are found: the question and the todo" "$hits.length === 2 && $hits.map(h => h.dataset.kind).sort().join() === 'decision,todo'"
  local dec="$hits.find(h => h.dataset.kind === 'decision')" td="$hits.find(h => h.dataset.kind === 'todo')"
  eventually "the question says where the word stands, with the word marked" "$dec.querySelector('[data-testid=search-where]').textContent === 'in its background' && [...$dec.querySelectorAll('mark')].map(m => m.textContent).join() === '$word'"
  eventually "and what was answered: who ordered it" "$dec.querySelector('[data-testid=search-fact]').textContent.startsWith('you answered: Yes, more files') === true"
  eventually "each hit names its project and who wrote it" "$dec.querySelector('[data-testid=search-project]').textContent.includes('Seek A $n') && $td.querySelector('[data-testid=search-project]').textContent.includes('Seek B $n') && $td.querySelector('[data-testid=search-by]').textContent.startsWith('added by Claude')"
  eventually "nothing of it is amber: nothing here waits on the human" "[...$(q search-page).querySelectorAll('*')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border|card)-warn/.test(c)))"
  [ "$width" -lt 600 ] && eventually "the field, the button, the kinds and the links are comfortable tap targets" "[...document.querySelectorAll('[data-testid=search-field], [data-testid=search-go], [data-testid^=search-kind-], [data-testid=search-open], [data-testid=search-audit]')].every(e => e.getBoundingClientRect().height >= 44)" 3
  eventually "the button beside the field keeps its word on one line" "(b => b.getBoundingClientRect().height <= 48 && b.scrollWidth <= b.clientWidth + 1)($(q search-go))" 3
  no_sideways_scroll "the search with its hits"
  ab screenshot "$ART/search-$label.png" >/dev/null 2>&1

  tap "search-kind-todo"
  eventually "narrowed down to todos, which stands in the address" "$hits.length === 1 && $hits[0].dataset.kind === 'todo' && new URLSearchParams(location.search).get('kinds') === 'todo' && $(q search-kind-decision)?.textContent === 'Questions 1'"
  tap "search-kind-all"
  eventually "and all kinds again" "$hits.length === 2"
  tap "search-audit"
  eventually "on request the audit log is read: the request that wrote the todo stands there" "$hits.some(h => h.dataset.kind === 'audit' && h.textContent.includes('POST /api/v1/projects/$hb/todos') && h.querySelector('[data-testid=search-open]') === null) && $(q search-audit-note)?.textContent.startsWith('The audit log of the last 1 day was read') === true" 12
  eventually "the searches themselves are not found by what they look for" "$hits.every(h => !h.textContent.includes('/api/v1/search'))"
  no_sideways_scroll "the search with lines of the audit log"
  ab screenshot "$ART/search-audit-$label.png" >/dev/null 2>&1
  js "$dec.querySelector('[data-testid=search-open]').click(); true" >/dev/null
  eventually "a hit leads to the thing on the board" "location.pathname === '/p/$ha/decisions' && new URLSearchParams(location.search).get('d') === 'D1'"

  # Of what was found, one project: the page offers those that have hits, each with how many.
  go "/search?q=$word"
  eventually "the search again, by its address" "$hits.length === 2 && $(q search-understood) === null"
  eventually "the projects that have hits are there to choose from" "$(q search-project-filter)?.textContent.includes('Any project') === true"
  [ "$width" -lt 600 ] && eventually "the choice of a project is a comfortable tap target" "$(q search-project-filter).getBoundingClientRect().height >= 44" 3
  tap "search-project-filter"
  eventually "each with its name, its handle and how many hits it has" "$(q "search-project-filter-option-$hb")?.textContent.includes('Seek B $n ($hb)') === true && $(q "search-project-filter-option-$hb").textContent.includes('1 hit')"
  tap "search-project-filter-option-$hb"
  eventually "one project chosen: its hits, kept in the address, and the kinds counted in it" "$hits.length === 1 && $hits[0].dataset.kind === 'todo' && new URLSearchParams(location.search).get('in') === '$hb' && $(q search-kind-all)?.textContent === 'All 1' && $(q search-kind-decision) === null"
  tap "search-project-filter"
  tap "search-project-filter-option-@any"
  eventually "and every project again" "$hits.length === 2 && new URLSearchParams(location.search).get('in') === null"

  # The search language: the search itself is narrowed down, and the page says how it was read.
  ab fill '[data-testid="search-field"]' "$word in:\"Seek A $n\" kind:question by:agent -nosuchword$n" >/dev/null 2>&1 || ko "type a search in the language"
  ab press Enter >/dev/null 2>&1
  eventually "a project, a kind and an author in the search narrow it down" "$hits.length === 1 && $hits[0].dataset.kind === 'decision'"
  eventually "the page says how it read the search" "['without “nosuchword$n”', 'in Seek A $n ($ha)', 'only questions', 'written by an agent'].every(w => $(q search-understood)?.textContent.includes(w))"
  eventually "one project has it all: there is none to choose" "$(q search-project-filter) === null"
  ab fill '[data-testid="search-field"]' "where:answer by:me in:$ha" >/dev/null 2>&1 || ko "type qualifiers alone"
  ab press Enter >/dev/null 2>&1
  eventually "qualifiers alone are a search: what the human answered in a project" "$hits.length === 1 && $hits[0].dataset.kind === 'decision' && $hits[0].querySelector('[data-testid=search-where]').textContent === 'in the answer'"
  ab fill '[data-testid="search-field"]' "$word OR nothing${n}here sort:oldest" >/dev/null 2>&1 || ko "type either word"
  ab press Enter >/dev/null 2>&1
  eventually "either word, the oldest first, which the page says" "$hits.length === 2 && $hits[0].dataset.kind === 'decision' && $(q search-count)?.textContent === '2 hits, oldest first'"
  eventually "the language is explained beside what was found" "(d => d != null && d.querySelector('summary').textContent === 'How to narrow a search down' && d.querySelector('[data-testid=search-language]').textContent.includes('by:me'))($(q search-help))"
  [ "$width" -lt 600 ] && eventually "what opens the explanation is a comfortable tap target" "$(q search-help).querySelector('summary').getBoundingClientRect().height >= 44" 3
  js "$(q search-help).querySelector('summary').click(); true" >/dev/null
  no_sideways_scroll "the search with its language explained"
  ab screenshot "$ART/search-language-$label.png" >/dev/null 2>&1
  ab fill '[data-testid="search-field"]' "$word is:pending" >/dev/null 2>&1 || ko "type a search that cannot be read"
  ab press Enter >/dev/null 2>&1
  eventually "what the server cannot read of a search it says" "$(q search-page).textContent.includes('is: takes open, closed or answered') === true && $hits.length === 0"

  # The quick find speaks the same language: a question mark, or a qualifier, searches the words.
  go "/"
  eventually "Home is there once more" "document.querySelector('[data-testid=palette-open]') != null" 6
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.offsetParent != null)?.click(); true" >/dev/null
  eventually "the quick find opens again" "$(q palette-input) != null && $(q palette-words-hint)?.textContent === '? search the words'"
  ab fill '[data-testid="palette-input"]' "?$word" >/dev/null 2>&1 || ko "type a question mark and the word"
  local found="[...document.querySelectorAll('[data-testid=palette-result]')]"
  eventually "after a question mark it lists what stands in things, in both projects" "$found.length === 2 && $found.map(r => r.dataset.kind).sort().join() === 'decision,todo' && $found.every(r => r.textContent.includes('$word'))"
  ab fill '[data-testid="palette-input"]' "$word kind:todo" >/dev/null 2>&1 || ko "type a qualifier"
  eventually "a qualifier does the same, and narrows down" "$found.length === 1 && $found[0].dataset.kind === 'todo' && $found[0].textContent.includes('Seek B $n') && $(q palette-search-all)?.getAttribute('href') === '/search?q=' + encodeURIComponent('$word kind:todo')"
  [ "$width" -lt 600 ] && eventually "a hit in the quick find is a comfortable tap target" "$found[0].getBoundingClientRect().height >= 44" 3
  ab press Enter >/dev/null 2>&1
  eventually "Enter opens the hit" "location.pathname === '/p/$hb/todos' && new URLSearchParams(location.search).get('q') === 'T1'"

  # From Home with one key, and a search that finds nothing says so.
  go "/"
  eventually "Home is there again" "document.querySelector('[data-testid=palette-open]') != null" 6
  ab press / >/dev/null 2>&1
  eventually "the key / opens the search, which says what it reads" "location.pathname === '/search' && $(q search-start)?.textContent.includes('every project') === true"
  ab fill '[data-testid="search-field"]' "nothing${n}has${n}this" >/dev/null 2>&1 || ko "type a word nothing has"
  ab press Enter >/dev/null 2>&1
  eventually "it says when nothing has the word" "$(q search-none)?.textContent.includes('Nothing on the board has') === true"
}

run search_flow desktop 1280 900 1
run search_flow phone 390 844 2

# A screenshot is pasted into what the human writes, goes to the agent with the words, and the agent looks at it.
pictures_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Pictures in answers and replies, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/pictures$n" name="Pictures $n"
  mkdir -p "$dir/.git"
  seer() { (cd "$dir" && AIPM_SESSION="claude:e2e-pictures$n" "$BIN" "$@"); }
  trow() { echo "$(q "todo-$1")"; }
  seer project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  seer ask "Which of the two layouts? ($n)" --option left="The left one" --option right="The right one" >/dev/null
  seer todo add "Look at the invoice ($n)" --for human --why "$WHY" >/dev/null
  local card="document.querySelector('[data-testid=decision-D1][data-project=\"$handle\"]')"
  # What a browser does when a screenshot is pasted: an event with the picture among its files. A red square of 2 by 2.
  # Firefox gives a made-up paste event a clipboard of its own, which is empty: there the picture is
  # dropped on the field, which the page takes the same way. A paste by hand is not tried in Firefox.
  local png="iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAEUlEQVR42mP4z8DwH4QZYAwAR8oH+Rq28akAAAAASUVORK5CYII="
  paste_into() {
    js "(el => { const bytes = Uint8Array.from(atob('$png'), c => c.charCodeAt(0)); const data = new DataTransfer(); data.items.add(new File([bytes], 'shot.png', { type: 'image/png' })); const pasted = new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }); el.dispatchEvent(pasted.clipboardData?.files.length ? pasted : new DragEvent('drop', { dataTransfer: data, bubbles: true, cancelable: true })); return true; })($1)" >/dev/null
  }
  go "/p/$handle/decisions"
  eventually "an open question can take a picture" "$card?.querySelector('[data-testid=answer-text]') != null && $card.querySelector('[data-testid=picture-add]') != null"
  [ "$width" -lt 600 ] && eventually "Add a picture is a comfortable tap target" "$card.querySelector('[data-testid=picture-add]').getBoundingClientRect().height >= 44" 3
  paste_into "$card.querySelector('[data-testid=answer-text]')"
  eventually "a pasted screenshot is kept and shown small, with its size" "(p => p?.dataset.state === 'kept' && p.textContent.includes('2×2') && p.querySelector('img')?.naturalWidth === 2)($card.querySelector('[data-testid=pasted-picture]'))"
  [ "$width" -lt 600 ] && eventually "what takes it out again is a comfortable tap target" "$card.querySelector('[data-testid=pasted-picture-remove]').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "an answer with a picture"
  ab screenshot "$ART/picture-pasted-$label.png" >/dev/null 2>&1
  js "$card.querySelector('[data-testid=pasted-picture-remove]').click(); true" >/dev/null
  eventually "it can be taken out again" "$card.querySelector('[data-testid=pasted-picture]') === null"
  paste_into "$card.querySelector('[data-testid=answer-text]')"
  eventually "and pasted once more" "$card.querySelector('[data-testid=pasted-picture]')?.dataset.state === 'kept'"
  js "$card.querySelector('[data-testid=option-left]').click(); true" >/dev/null
  eventually "the answer can be sent" "$card.querySelector('[data-testid=answer-submit]')?.disabled === false" 5
  js "$card.querySelector('[data-testid=answer-submit]').click(); true" >/dev/null
  eventually "answered, the card shows the picture that went with it" "$card?.dataset.status === 'answered' && (i => i != null && i.complete && i.naturalWidth === 2)($card.querySelector('[data-testid=sent-picture]'))"
  no_sideways_scroll "an answered question with its picture"
  local inbox; inbox=$(seer inbox)
  contains "the agent's message says that a picture came with the answer" "$inbox" "The human sent 1 picture with it"
  local pic; pic=$(echo "$inbox" | grep -o 'pic_[a-z0-9]*' | head -1)
  local saved; saved=$(seer picture "$pic" -o "$dir/shot.png")
  contains "the agent saves it with one command" "$saved" "$pic (image/png, 2x2"
  check "and has the very picture" bash -c "echo '$png' | base64 -d | cmp -s - '$dir/shot.png'"
  toasts_gone "the notice"
  # With a reply on a todo: the picture alone is enough.
  go "/p/$handle/todos"
  eventually "the todo is there" "$(trow T1) != null"
  js "$(trow T1).querySelector('[data-testid=todo-reply]').click(); true" >/dev/null
  eventually "a reply can take a picture too" "$(trow T1)?.querySelector('[data-testid=todo-answer-text]') != null && $(trow T1).querySelector('[data-testid=todo-answer-send]').disabled === true"
  paste_into "$(trow T1).querySelector('[data-testid=todo-answer-text]')"
  eventually "with a picture it can be sent without a word" "$(trow T1).querySelector('[data-testid=pasted-picture]')?.dataset.state === 'kept' && $(trow T1).querySelector('[data-testid=todo-answer-send]').disabled === false"
  js "$(trow T1).querySelector('[data-testid=todo-answer-send]').click(); true" >/dev/null
  eventually "the reply shows with its picture" "(b => b != null && b.textContent.includes('See the picture.') && b.querySelector('[data-testid=sent-picture]')?.naturalWidth === 2)($(trow T1)?.querySelector('[data-testid=todo-reply-bubble][data-human=true]'))"
  no_sideways_scroll "a reply with a picture"
  ab screenshot "$ART/picture-sent-$label.png" >/dev/null 2>&1
  contains "the agent hears of that one as well" "$(seer inbox)" "See the picture."
  # Nobody but who may read the project gets it.
  local other="$WORK/pictures-other$n"; mkdir -p "$other/.git"
  (cd "$other" && AIPM_SESSION="claude:e2e-other$n" "$BIN" project --name "Not theirs $n" >/dev/null)
  contains "an agent of another project is refused the picture" "$(cd "$other" && AIPM_SESSION="claude:e2e-other$n" "$BIN" picture "$pic" 2>&1)" "its own project"
}

run pictures_flow desktop 1280 900 1
run pictures_flow phone 390 844 2

# What agents write for the human has a format: a wall of text is refused, and one from before
# says quietly on the board that its agent is asked to shorten it.
format_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A format for todos and questions, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/format$n" name="Format $n"
  mkdir -p "$dir/.git"
  writer() { (cd "$dir" && AIPM_SESSION="claude:e2e-format$n" "$BIN" "$@"); }
  frow() { echo "$(q "todo-$1")"; }
  writer project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  local wall; wall=$(printf 'the release waits for the numbers of the last days %.0s' $(seq 1 45))

  local out
  out=$(writer todo add "M4 P2 S1 S2 S3 moved ($n)" --note "$wall" 2>&1) && ko "an agent's wall of text is refused" "it was taken: $out"
  contains "an agent's wall of text is refused, and says so" "$out" "not in the format for todos"
  contains "the row of codes in its title is named" "$out" "the title names 5 codes"
  contains "the length of its notes is named" "$out" "(at most 1,200)"
  contains "and the paragraph, with what to do about it" "$out" "break it into short paragraphs or a list"
  out=$(writer ask "Keep the old address for partners? ($n)" --context "$wall" 2>&1) && ko "a question with a wall behind it is refused" "it was asked: $out"
  contains "a question with a wall behind it is refused" "$out" "not in the format for questions"
  printf '# TODO\n\n## For agents\n\n- [ ] Make CI faster (%s)\n- [ ] Shorten the report (%s)\n  %s\n' "$n" "$n" "$wall" > "$dir/TODO.md"
  out=$(writer todo sync 2>&1) && ko "a list with a wall in it is refused" "it was mirrored: $out"
  contains "a list with a wall in it is refused as a whole, with the line named" "$out" "1 todo of the list is not in the format for todos"
  contains "the board has nothing of it" "$(writer todo --all)" "Nothing"

  # In the format: short paragraphs and a list, which the board draws as a list.
  printf '# TODO\n\n## For agents\n\n- [ ] Make CI faster (%s)\n- [ ] Shorten the report (%s)\n  Why: nobody reads 40 pages.\n\n  - keep the numbers\n  - drop the history\n\n  More in docs/report.md.\n' "$n" "$n" > "$dir/TODO.md"
  contains "the same in short paragraphs and a list is taken" "$(writer todo sync 2>&1)" "is mirrored on the board"
  go "/p/$handle/todos"
  eventually "the todo is on the board, with nothing said about a format" "$(frow T2) != null && $(frow T2).querySelector('[data-testid=todo-off-format]') === null"
  js "$(frow T2).querySelector('[data-testid=todo-notes]').click(); true" >/dev/null
  eventually "its details are drawn as paragraphs and a list" "$(frow T2).querySelectorAll('ul li').length === 2 && $(frow T2).querySelectorAll('p').length >= 2"

  # One from before the format: the human may write a wall, and what an agent wrote stays the agent's to shorten.
  local id; id=$(seen "projects/$handle/todos" | tr -d ' \n' | grep -o '"code":"T2"[^{]*"id":"tod_[a-z0-9]*"' | grep -o 'tod_[a-z0-9]*')
  js "fetch('/api/v1/todos/$id', { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ notes: '$wall' }) }); true" >/dev/null
  local mark="$(frow T2)?.querySelector('[data-testid=todo-off-format]')"
  eventually "a todo that is not in the format says so, and that its agent is asked to shorten it" "$mark?.textContent === 'Not in the format for todos yet. Its agent is asked to shorten it.'"
  eventually "what it does not meet is there for who wants to know" "$mark.getAttribute('title').includes('(at most 1,200)') && !$mark.getAttribute('title').includes('keep what is needed')"
  eventually "it is not amber: nothing here is the human's to do" "![...$mark.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c)) && getComputedStyle($mark).color === getComputedStyle($(frow T2).querySelector('[data-testid=todo-notes]')).color"
  eventually "the todo that fits says nothing" "$(frow T1) != null && $(frow T1).querySelector('[data-testid=todo-off-format]') === null"
  no_sideways_scroll "a todo that is not in the format"
  ab screenshot "$ART/todo-off-format-$label.png" >/dev/null 2>&1
  local status; status=$(writer status)
  contains "the agent's status has it as left to the agent" "$status" "LEFT TO YOU: 1 todo is from before the format and not in it"
  contains "with what it does not meet" "$status" "(at most 1,200)"
  contains "and how it is shortened" "$status" "shorten a todo in TODO.md, then aipm todo sync"
  contains "a new session is told at its start" "$(cd "$dir" && printf '{"session_id":"e2e-format-start%s","hook_event_name":"SessionStart","cwd":"%s","source":"startup"}' "$n" "$dir" | "$BIN" hook claude 2>/dev/null)" "from before the format and not in it"

  # Shortened by the agent, the mark is gone.
  writer todo edit T2 --note "Why: nobody reads 40 pages. More in docs/report.md." >/dev/null
  eventually "shortened by the agent, it says nothing any more" "$(frow T2) != null && $(frow T2).querySelector('[data-testid=todo-off-format]') === null" 10
  case "$(writer status)" in *"not in it"*) ko "the status still names it" ;; *) ok "and the status names nothing" ;; esac
}

run format_flow desktop 1280 900 1
run format_flow phone 390 844 2

# What agents find in things of third parties goes to one list that only the human reads.
security_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "The Security list, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/security$n" name="Security $n"
  mkdir -p "$dir/.git"
  reporter() { (cd "$dir" && AIPM_SESSION="claude:e2e-security$n" "$BIN" "$@"); }
  srow() { echo "$(q "finding-$1")"; }
  local rows="document.querySelectorAll('[data-testid=security-page] li[data-testid^=finding-S]').length"
  reporter project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")

  # An agent reports, and gets a code and nothing to read.
  local out one two
  # The list is for what is new: a report says where its agent looked, and what it is about by a
  # name in its standard form. What says neither is refused, with what to write.
  local known; known=$(printf 'Unpacking an archive with a **long path** writes outside the folder.\n\n- seen while the import tests ran\n- 2.4.0 does the same')
  out=$(reporter security report "The parser runs code from a crafted archive ($n)" --severity high --kind package --name tarsplit --version "2.4.$n" --stack node=22.3.0 --stack Debian=12.8 --details "$known" 2>&1) && ko "a report that does not say it is new is refused" "it was taken: $out"
  contains "a report that does not say it is new is refused, with what to look at first" "$out" "Look first whether its makers know it already"
  contains "and how to say that it is new" "$out" 'begin a paragraph of the details with "New:"'
  contains "a package without its registry is refused too, with how to write it" "$out" "npm:lodash"
  local details; details=$(printf '%s\n\n%s' "$known" "$NEW")
  # The registry in front of the name and the version behind it, as an agent on an older version writes them.
  out=$(reporter security report "The parser runs code from a crafted archive ($n)" --severity high --kind package --name "npm:tarsplit@2.4.$n" --version "2.4.$n" --stack node=22.3.0 --stack Debian=12.8 --details "$details" \
    --advisory "https://advisories.example.com/tarsplit-$n" --link "https://registry.example.org/package/tarsplit" --link "https://code.example.org/tarsplit" 2>&1)
  contains "an agent reports what it found in a package of somebody else" "$out" "Reported"
  contains "and is told that only the human reads the list" "$out" "Only the human reads the Security list"
  one=$(echo "$out" | grep -o '(S[0-9]*)' | head -1 | tr -d '()')
  out=$(reporter security report "The parser runs code from a crafted archive ($n)" --severity high --kind package --ecosystem NPM --name TarSplit --version "2.4.$n" --stack node=22.3.0 --stack Debian=12.8 --details "$details" 2>&1)
  contains "the same finding again is counted, not added, however its name is written" "$out" "was reported before"
  out=$(reporter security report "The admin page answers without a login ($n)" --severity critical --kind service --name "Acme Mail" --version "seen 2026-12-0$n" --stack curl=8.5.0 --details "$(printf 'Anybody reaches the admin page.\n\n%s' "$NEW")" --reference "ACME-SA-17" 2>&1)
  two=$(echo "$out" | grep -o '(S[0-9]*)' | head -1 | tr -d '()')
  case "$one$two" in S*S*) ok "each finding has a code for the whole board ($one, $two)" ;; *) ko "each finding has a code" "got: $one and $two" ;; esac
  out=$(reporter security report "Something is off ($n)" --severity urgent --kind package --name tarsplit --version 2.4 --details "It is off." 2>&1) && ko "a report that says too little is refused" "it was taken: $out"
  contains "a report that says too little is refused, with every point" "$out" "it names no part of the stack"
  contains "and with what the severity can be" "$out" "is no severity: critical, high, medium, low or info"
  out=$(reporter security list 2>&1) && ko "the command has nothing to list" "it listed: $out"
  contains "the command has nothing to list, and says why" "$out" "Only the human reads the Security list"
  case "$out" in *tarsplit*) ko "the command gives nothing of a finding back" ;; *) ok "and gives nothing of a finding back" ;; esac
  check "the API refuses the list to an agent" test "$(curl -s -o /dev/null -w '%{http_code}' -H 'X-AIPM-Via: cli' -H "X-AIPM-Session: claude:e2e-security$n" "$URL/api/v1/security")" = 403
  case "$(reporter status; cd "$dir" && AIPM_SESSION="claude:e2e-security$n" "$BIN" todo 2>&1)" in *"crafted archive"*) ko "nothing of a finding is in the agent's status" ;; *) ok "nothing of a finding is in the agent's status" ;; esac
  no_secrets "the audit log has nothing of what a finding says, nor of what a refusal quoted" "$WORK/logs" "outside the folder" "Debian" "Anybody reaches" "It is off"

  # The human sees that findings wait, on Home and in the navigation.
  go "/"
  eventually "Home says that findings wait for the human" "$(q security-waits)?.textContent.includes('wait for you') === true || $(q security-waits)?.textContent.includes('waits for you') === true"
  eventually "the navigation counts them at its entry" "[...document.querySelectorAll('[data-testid=nav-security] [data-testid=security-waiting]')].some(e => e.getClientRects().length > 0)"
  [ "$width" -lt 600 ] && eventually "the way to them is a comfortable tap target" "$(q security-waits).querySelector('a').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "Home with findings that wait"
  js "$(q security-waits).querySelector('a').click(); true" >/dev/null
  eventually "which leads to the findings that wait" "location.pathname === '/security' && location.search === '?show=needs' && $(srow "$one") != null"
  # Opening one counts as looking at it: it waits no longer, and must not be gone from this list at that moment.
  js "$(srow "$two").querySelector('[data-testid=finding-open]').click(); true" >/dev/null
  eventually "opened there, a finding stays in the list though it waits no longer" "$(srow "$two")?.dataset.waits === '' && $(srow "$two").querySelector('[data-testid=finding-details]') != null && $(q security-none) === null" 10
  go "/security"
  eventually "the list has the finding with how severe it is and what it is about" "$(srow "$one")?.querySelector('[data-testid=finding-severity]').textContent === 'High' && $(srow "$one").querySelector('[data-testid=finding-about]').textContent.includes('tarsplit') === true"
  eventually "and the project that reported it" "$(srow "$one").querySelector('a[href=\"/p/$handle\"]')?.textContent.includes('$name') === true"
  eventually "what is new waits for the human, in amber" "(e => e?.textContent === 'New' && getComputedStyle(e).backgroundColor !== 'rgba(0, 0, 0, 0)')($(srow "$one").querySelector('[data-testid=finding-waits]'))"
  eventually "how severe a finding is has no amber: that is for what needs the human" "[...document.querySelectorAll('[data-testid=finding-severity]')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c)))"
  [ "$width" -lt 600 ] && eventually "the field, the choices and what opens a finding are comfortable tap targets" "[...document.querySelectorAll('[data-testid=security-search], [data-testid^=security-filter-], [data-testid=finding-open]')].every(e => e.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "the Security list"
  ab screenshot "$ART/security-$label.png" >/dev/null 2>&1
  if [ "$width" -lt 600 ]; then
    # Seven entries in the bar at the bottom: they still fit on the narrowest phone.
    ab set viewport 360 780 >/dev/null 2>&1
    eventually "on a phone of 360 px every entry of the navigation fits its place and can be hit" "(all => all.length === 7 && all.every(e => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().width >= 44 && e.getBoundingClientRect().height >= 44))([...document.querySelectorAll('nav[aria-label=Main] a, nav[aria-label=Main] button')].filter(e => e.getClientRects().length > 0))" 5
    no_sideways_scroll "the Security list at 360 px"
    ab screenshot "$ART/security-360.png" >/dev/null 2>&1
    # The name of the page one is on stays on one line and inside its place: "Heatmap" in heavier
    # letters did not, and broke in two.
    local page
    for page in / /board /heatmap /security /feedback /rules; do
      go "$page"
      eventually "at 360 px the navigation's names stay on one line with $page open" "(all => all.length === 6 && all.some(a => a.getAttribute('aria-current') === 'page') && all.every(a => { const t = [...a.childNodes].find(n => n.nodeType === 3 && n.textContent.trim() !== ''); if (!t) return false; const r = document.createRange(); r.selectNodeContents(t); const lines = r.getClientRects(); return lines.length === 1 && lines[0].width <= a.getBoundingClientRect().width + 0.5; }))([...document.querySelectorAll('nav[aria-label=Main] a')].filter(e => e.getClientRects().length > 0))" 5
    done
    ab screenshot "$ART/navigation-360.png" >/dev/null 2>&1
    go "/security"
    eventually "and the Security list is there again" "$(srow "$one") != null && $(srow "$two") != null"
    ab set viewport "$width" "$height" >/dev/null 2>&1
  fi

  # Narrowed down and grouped, and the address keeps it.
  eventually "the field to find by has a line of its own, wide enough to say what it finds" "(i => i.getBoundingClientRect().width >= Math.min(innerWidth - 48, 560))($(q security-search))" 3
  ab fill '[data-testid="security-search"]' "acme ($n)" >/dev/null 2>&1 || ko "type into the search"
  eventually "words narrow the list down" "$rows === 1 && $(srow "$two") != null && $(q security-count)?.textContent.startsWith('Showing 1 of ') === true"
  tap "security-clear"
  eventually "Clear shows the list again" "$(srow "$one") != null && $(srow "$two") != null && location.search === ''"
  tap "security-filter-severity"
  tap "security-filter-severity-option-critical"
  eventually "a severity can be chosen, and stands in the address" "$(srow "$one") === null && $(srow "$two") != null && location.search === '?sev=critical'"
  tap "security-clear"
  tap "security-filter-group"
  tap "security-filter-group-option-name"
  eventually "grouped by name, each service and package has its findings together, a package with its registry" "[...document.querySelectorAll('[data-testid=security-group] h2')].some(h => h.textContent.startsWith('Acme Mail')) && [...document.querySelectorAll('[data-testid=security-group] h2')].some(h => h.textContent.startsWith('tarsplit (npm)')) && location.search === '?by=name'"
  no_sideways_scroll "the Security list in groups"
  ab screenshot "$ART/security-groups-$label.png" >/dev/null 2>&1
  tap "security-filter-group"
  tap "security-filter-group-option-@any"

  # A finding opens in place; who opens it has looked at it.
  js "$(srow "$one").querySelector('[data-testid=finding-open]').click(); true" >/dev/null
  eventually "a finding opens with its details as the agent wrote them" "$(srow "$one").querySelector('[data-testid=finding-details] strong')?.textContent === 'long path' && $(srow "$one").querySelectorAll('[data-testid=finding-details] li').length === 2"
  eventually "and the versions of the stack it was seen with" "$(srow "$one").querySelector('[data-testid=finding-stack]').textContent.includes('22.3.0') === true && $(srow "$one").querySelector('[data-testid=finding-stack]').textContent.includes('12.8') === true"
  eventually "it was reported twice, which it says" "$(srow "$one").querySelector('[data-testid=finding-times]')?.textContent.includes('1 more time') === true"
  eventually "opened, it waits for the human no longer" "$(srow "$one").querySelector('[data-testid=finding-waits]') === null" 10
  eventually "nothing in the details is fetched or followed" "$(srow "$one").querySelector('[data-testid=finding-details] img') === null && $(srow "$one").querySelector('[data-testid=finding-details] a') === null"
  eventually "the name stands in its standard form, with the registry beside it" "$(srow "$one").querySelector('[data-testid=finding-about]').textContent.replace(/\s+/g, ' ').includes('package tarsplit (npm) 2.4.$n') === true"
  eventually "the advisory that came with it is a link that says where it leads, and opens beside the board" "(a => a != null && a.getAttribute('href') === 'https://advisories.example.com/tarsplit-$n' && a.target === '_blank' && a.rel.includes('noopener') && a.rel.includes('noreferrer') && a.textContent.startsWith('advisories.example.com'))($(srow "$one").querySelector('[data-testid=finding-advisories] [data-testid=finding-link]'))"
  eventually "and so are the public links to the package" "$(srow "$one").querySelectorAll('[data-testid=finding-links] [data-testid=finding-link]').length === 2"
  [ "$width" -lt 600 ] && eventually "the links are comfortable tap targets" "[...$(srow "$one").querySelectorAll('[data-testid=finding-link]')].every(a => a.getBoundingClientRect().height >= 44)" 3
  [ "$width" -lt 600 ] && eventually "what can be done with it are comfortable tap targets" "[...$(srow "$one").querySelectorAll('[data-testid=finding-note-add], [data-testid=finding-ask], [data-testid=finding-copy], [data-testid=finding-address], [data-testid=finding-dismiss]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "an open finding"

  # The human keeps notes of their own on a finding: they stand in its thread and go to no agent.
  js "$(srow "$one").querySelector('[data-testid=finding-note-add]').click(); true" >/dev/null
  eventually "a note of the human's own says that only they see it" "$(srow "$one").querySelector('[data-testid=finding-note-box]')?.textContent.includes('Only you see it. It goes to no agent.') === true"
  ab fill "[data-testid=\"finding-$one\"] [data-testid=\"finding-own-note\"]" "Told the **maintainers** by mail, wombat$n." >/dev/null 2>&1 || ko "type a note"
  [ "$width" -lt 600 ] && eventually "the field and the button of a note are comfortable tap targets" "[...$(srow "$one").querySelectorAll('[data-testid=finding-own-note], [data-testid=finding-own-note-save]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  js "$(srow "$one").querySelector('[data-testid=finding-own-note-save]').click(); true" >/dev/null
  eventually "the note stands in the thread of the finding, as the human wrote it" "(r => r != null && r.textContent.includes('Your note') && r.textContent.includes('only you see it') && r.querySelector('strong')?.textContent === 'maintainers')($(srow "$one").querySelector('[data-testid=finding-note-row]'))"
  eventually "and the row says that it has one" "$(srow "$one").querySelector('[data-testid=finding-notes-count]')?.textContent === '1 note of yours'"
  js "$(srow "$one").querySelector('[data-testid=finding-note-edit]').click(); true" >/dev/null
  ab fill "[data-testid=\"finding-$one\"] [data-testid=\"finding-own-note\"]" "Told the maintainers by mail, wombat$n. They answered." >/dev/null 2>&1 || ko "change the note"
  js "$(srow "$one").querySelector('[data-testid=finding-own-note-save]').click(); true" >/dev/null
  eventually "a note can be changed, which it says" "$(srow "$one").querySelector('[data-testid=finding-note-row]')?.textContent.includes('They answered.') === true && $(srow "$one").querySelector('[data-testid=finding-note-edited]') != null"
  [ "$width" -lt 600 ] && eventually "what changes and removes a note are comfortable tap targets" "[...$(srow "$one").querySelectorAll('[data-testid=finding-note-edit], [data-testid=finding-note-remove]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "a finding with a note"

  # The human asks back, the project's agent gets the question and answers on the code.
  js "$(srow "$one").querySelector('[data-testid=finding-ask]').click(); true" >/dev/null
  ab fill "[data-testid=\"finding-$one\"] [data-testid=\"finding-question\"]" "Does it need a login to reach? ($n)" >/dev/null 2>&1 || ko "type the question"
  js "$(srow "$one").querySelector('[data-testid=finding-question-send]').click(); true" >/dev/null
  eventually "a question of the human stands in the exchange and waits for an agent" "$(srow "$one").querySelector('[data-testid=todo-reply-bubble]')?.textContent.includes('Does it need a login to reach? ($n)') === true && $(srow "$one").querySelector('[data-testid=finding-waits]')?.textContent === 'Waiting for an agent'"
  # It reaches the project's agent at its next prompt, with the report as it was written.
  out=$(cd "$dir" && printf '{"session_id":"e2e-security%s","hook_event_name":"UserPromptSubmit","cwd":"%s"}' "$n" "$dir" | "$BIN" hook claude 2>/dev/null)
  contains "the project's agent gets the question at its next prompt" "$out" "Does it need a login to reach? ($n)"
  contains "with the whole report, so that any session of the project can answer" "$out" "Unpacking an archive with a **long path** writes outside the folder."
  out=$(reporter inbox 2>&1)
  contains "the inbox has the question too, with the code of the finding" "$out" "Does it need a login to reach? ($n)"
  contains "the report stands there as a quote, to read and not to do" "$out" "> Unpacking an archive with a **long path** writes outside the folder."
  contains "with the versions of the stack" "$out" "> Seen with: node 22.3.0, Debian 12.8"
  contains "and how to answer it" "$out" "aipm security answer $one"
  case "$out" in *"wombat$n"*) ko "the human's note goes to no agent" "the inbox has it" ;; *) ok "the human's note goes to no agent: the question came without it" ;; esac
  contains "the report comes back with what it said of being new" "$out" "> New: no CVE, advisory or issue names it"
  contains "and with the addresses that came with it" "$out" "> Advisories: https://advisories.example.com/tarsplit-$n"
  no_secrets "what carried the report to its project is not in the audit log either, and neither is a note" "$WORK/logs" "outside the folder" "Debian" "Anybody reaches" "wombat$n" "advisories.example.com"
  out=$(reporter security answer "$one" "No login: the upload form is open to everybody. ($n)" 2>&1)
  contains "the agent answers on the code" "$out" "Your words are on the finding"
  eventually "the answer is in the exchange, and the finding waits for the human again" "[...$(srow "$one").querySelectorAll('[data-testid=todo-reply-bubble]')].some(b => b.dataset.human === 'false' && b.textContent.includes('the upload form is open')) && $(srow "$one").dataset.waits !== 'agent'" 12
  eventually "the question says that it was acknowledged" "$(srow "$one").querySelector('[data-testid=todo-reply-delivery]')?.dataset.status === 'acked'" 10
  eventually "the thread has it all in its order: the note, the question, the answer" "[...$(srow "$one").querySelector('[data-testid=finding-thread]').children].map(li => li.dataset.testid).join() === 'finding-note-row,todo-reply-bubble,todo-reply-bubble'"
  ab screenshot "$ART/security-finding-$label.png" >/dev/null 2>&1
  # Removing a note asks first: it is gone for good.
  js "$(srow "$one").querySelector('[data-testid=finding-note-remove]').click(); true" >/dev/null
  eventually "removing a note asks first" "document.querySelector('[role=alertdialog]')?.textContent.includes('Remove this note?') === true"
  js "[...document.querySelectorAll('[role=alertdialog] button')].find(b => b.textContent === 'Remove').click(); true" >/dev/null
  eventually "and then it is gone from the thread" "$(srow "$one").querySelector('[data-testid=finding-note-row]') === null && $(srow "$one").querySelector('[data-testid=finding-notes-count]') === null"

  # Dealt with, with a note; and opened again from what is dealt with.
  js "$(srow "$one").querySelector('[data-testid=finding-address]').click(); true" >/dev/null
  ab fill "[data-testid=\"finding-$one\"] [data-testid=\"finding-note\"]" "Told the maintainers. ($n)" >/dev/null 2>&1 || ko "type the note"
  js "$(srow "$one").querySelector('[data-testid=finding-close-confirm]').click(); true" >/dev/null
  eventually "addressed, it leaves the list of what is not dealt with" "$(srow "$one") === null && $(srow "$two") != null"
  eventually "a notice says what it was, with the way back" "[...document.querySelectorAll('button')].some(b => b.textContent === 'Open again' && b.getClientRects().length > 0)"
  go "/security?show=addressed&open=$one"
  eventually "it is among what was addressed, with the note, and opens when the address names it" "$(srow "$one")?.querySelector('[data-testid=finding-details]') != null && $(srow "$one").querySelector('[data-testid=finding-closed]')?.textContent.includes('Told the maintainers. ($n)') === true"
  js "$(srow "$one").querySelector('[data-testid=finding-reopen]').click(); true" >/dev/null
  eventually "and can be opened again" "$(srow "$one")?.dataset.state === 'open'"
  js "$(srow "$one").querySelector('[data-testid=finding-dismiss]').click(); true" >/dev/null
  js "$(srow "$one").querySelector('[data-testid=finding-close-confirm]').click(); true" >/dev/null
  eventually "or dismissed" "$(srow "$one")?.dataset.state === 'dismissed'"
  case "$(seen "projects/$handle/activity?limit=100" 2>/dev/null; seen "events?project=$handle&limit=200" 2>/dev/null)" in
    *"crafted archive"* | *"outside the folder"* | *"Told the maintainers"*) ko "the project's activity has nothing of a finding" ;;
    *) ok "the project's activity has nothing of a finding" ;;
  esac
}

run security_flow desktop 1280 900 1
run security_flow phone 390 844 2

# Feedback: what an agent would improve in something its project uses, such as a tool or a skill.
# It hands that in by itself and reads only what its own project handed in; the human reads all of
# it on one page, where the body is shown as the page its markdown describes, says what becomes of
# it, asks back and copies it. Nothing of it is amber: it asks nothing of the human.
feedback_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Feedback, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/feedback$n" other="$WORK/feedback-other$n" name="Toolshop $n"
  mkdir -p "$dir/.git" "$other/.git"
  giver() { (cd "$dir" && AIPM_SESSION="claude:e2e-feedback$n" "$BIN" "$@"); }
  neighbour() { (cd "$other" && AIPM_SESSION="claude:e2e-feedback-other$n" "$BIN" "$@"); }
  frow() { echo "$(q "feedback-$1")"; }
  local rows="document.querySelectorAll('[data-testid=feedback-page] li[data-testid^=feedback-F]').length"
  giver project --name "$name" >/dev/null
  neighbour project --name "Neighbour $n" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  local gives="Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes."

  # The body is a markdown file: a heading, code, a table wider than a phone, a link and a picture from elsewhere.
  printf '%s\n' '## What happened' '' '`plugkit install ./plugin` printed **done** and left the folder empty. See [its documents](https://tools.example.com/plugkit/docs).' '' \
    '| Case | Today | What would be better for whoever runs it |' '|---|---|---|' '| a relative path | says done and writes nothing at all | installs the plugin, or fails with a message that names the path |' '' \
    '```sh' 'plugkit install ./plugin --target ~/.plugkit/plugins --verbose --no-cache --registry https://registry.example.org' '```' '' \
    '![a screenshot](https://pictures.example.com/shot.png)' '' \
    "See also [the list of projects](/api/v1/projects) and [the same on this address]($URL/api/v1/projects)." >"$dir/notes.md"
  local out one two
  out=$(giver feedback 2>&1)
  contains "an agent that handed in nothing is told what feedback is for" "$out" "Not about the project you work in"
  out=$(giver feedback add "The install command says done although nothing was written ($n)" --kind bug --about tool --name plugkit --impact blocking --benefit "$gives" --body-file notes.md \
    --version "3.2.$n" --component install --where https://tools.example.com/plugkit --frequency always --workaround "Gave the absolute path." --link https://tools.example.com/plugkit/docs/install --stack node=22.3.0 --label install 2>&1)
  contains "an agent hands in feedback about a tool that its project uses" "$out" "Handed in"
  contains "and is told who reads it" "$out" "The human reads it on their Feedback page"
  one=$(echo "$out" | grep -o '(F[0-9]*)' | head -1 | tr -d '()')
  out=$(giver feedback add "The install command says done although nothing was written ($n)" --kind bug --about tool --name PlugKit --impact blocking --benefit "$gives" --body "The same." 2>&1) && ko "the same feedback twice is refused" "it was taken: $out"
  contains "the same feedback again is refused, with the code of the first" "$out" "handed that in already"
  out=$(giver feedback add "Something is off ($n)" --kind rant --about tool --name "$name" --impact minor --body "It is off." 2>&1) && ko "feedback that says too little is refused" "it was taken: $out"
  contains "feedback that says too little is refused, with every point" "$out" "is no kind of feedback"
  contains "and with what it is to say of what it gives" "$out" "it does not say what it gives later work and other agents"
  contains "feedback about the project itself is refused: that belongs in its plan and its todos" "$out" "is the project you work in"
  out=$(giver feedback add "Say in the skill how to run its checks ($n)" --kind improvement --about skill --name page-review --impact minor \
    --benefit "The next agent that uses the skill runs the checks instead of guessing their command." --body "The skill names the checks and not the command that runs them." --label skills 2>&1)
  two=$(echo "$out" | grep -o '(F[0-9]*)' | head -1 | tr -d '()')
  case "$one$two" in F*F*) ok "each feedback has a code for the whole board ($one, $two)" ;; *) ko "each feedback has a code" "got: $one and $two" ;; esac
  out=$(giver feedback 2>&1)
  contains "the agent lists what its project handed in" "$out" "($one)"
  contains "and the other one" "$out" "($two)"
  contains "and gets one as a markdown file" "$(giver feedback show "$one" --md 2>&1 | head -1)" "# The install command says done although nothing was written ($n)"
  # Every agent in its own project.
  out=$(neighbour feedback 2>&1)
  contains "an agent of another project lists nothing of it" "$out" "handed in no feedback yet"
  out=$(neighbour feedback show "$one" 2>&1) && ko "an agent of another project cannot read it" "it read: $out"
  contains "an agent of another project cannot read it by its code either" "$out" "this project handed in no feedback $one"
  out=$(neighbour feedback reply "$one" "Me too." 2>&1) && ko "an agent of another project cannot write on it" "it wrote: $out"
  check "the API refuses the list of all feedback to an agent" test "$(curl -s -o /dev/null -w '%{http_code}' -H 'X-AIPM-Via: cli' -H "X-AIPM-Session: claude:e2e-feedback$n" "$URL/api/v1/feedback")" = 403
  check "and a project's feedback to the agent of another one" test "$(curl -s -o /dev/null -w '%{http_code}' -H 'X-AIPM-Via: cli' -H "X-AIPM-Session: claude:e2e-feedback-other$n" "$URL/api/v1/projects/$handle/feedback")" = 403

  # The human: the navigation says quietly that something is new, and leads to the page.
  go "/"
  eventually "the navigation counts what is new, without amber" "[...document.querySelectorAll('[data-testid=nav-feedback] [data-testid=feedback-new]')].some(e => e.getClientRects().length > 0 && ![e, ...e.querySelectorAll('*')].some(x => [...x.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c))))"
  js "[...document.querySelectorAll('[data-testid=nav-feedback]')].find(e => e.getClientRects().length > 0).click(); true" >/dev/null
  eventually "the navigation leads to the Feedback page" "location.pathname === '/feedback' && $(frow "$one") != null && $(frow "$two") != null"
  eventually "a feedback says what it is and what it is about" "$(frow "$one").querySelector('[data-testid=feedback-kind]').textContent === 'Bug' && $(frow "$one").querySelector('[data-testid=feedback-about]').textContent.replace(/\s+/g, ' ').includes('tool plugkit 3.2.$n') === true"
  eventually "what stopped the work stands out" "$(frow "$one").querySelector('[data-testid=feedback-impact]')?.textContent === 'Blocking' && $(frow "$two").querySelector('[data-testid=feedback-impact]') === null"
  eventually "and the project that handed it in" "$(frow "$one").querySelector('a[href=\"/p/$handle\"]')?.textContent.includes('$name') === true"
  eventually "what is new says so" "$(frow "$one").querySelector('[data-testid=feedback-state]')?.textContent === 'New'"
  eventually "nothing on the page is amber: feedback asks nothing of the human" "![...document.querySelectorAll('[data-testid=feedback-page], [data-testid=feedback-page] *')].some(e => [...e.classList].some(c => /(^|:)(bg|text|border|card)-warn/.test(c)))"
  [ "$width" -lt 600 ] && eventually "the field, the choices and what opens a feedback are comfortable tap targets" "[...document.querySelectorAll('[data-testid=feedback-search], [data-testid^=feedback-filter-], [data-testid=feedback-open]')].every(e => e.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "the Feedback page"
  ab screenshot "$ART/feedback-$label.png" >/dev/null 2>&1
  if [ "$width" -lt 600 ]; then
    ab set viewport 360 780 >/dev/null 2>&1
    eventually "on a phone of 360 px the navigation has seven places, each to be hit, and Feedback is one" "(all => all.length === 7 && all.some(e => e.dataset.testid === 'nav-feedback') && all.every(e => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().width >= 44 && e.getBoundingClientRect().height >= 44))([...document.querySelectorAll('nav[aria-label=Main] a, nav[aria-label=Main] button')].filter(e => e.getClientRects().length > 0))"
    no_sideways_scroll "the Feedback page at 360 px"
    ab set viewport "$width" "$height" >/dev/null 2>&1
  fi

  # Opened: the body is the page its markdown describes, and nothing is fetched for it.
  js "$(frow "$one").querySelector('[data-testid=feedback-open]').click(); true" >/dev/null
  local body="$(frow "$one").querySelector('[data-testid=feedback-body]')"
  eventually "a feedback opens with its body as a page: a heading, bold words, a table and code" "(b => b != null && b.querySelector('h2')?.textContent === 'What happened' && b.querySelector('strong')?.textContent === 'done' && b.querySelectorAll('table th').length === 3 && b.querySelector('pre code')?.textContent.includes('plugkit install ./plugin') === true)($body)"
  eventually "a link in it works, and opens beside the board" "(a => a != null && a.getAttribute('href') === 'https://tools.example.com/plugkit/docs' && a.target === '_blank' && a.rel.includes('noopener') && a.rel.includes('noreferrer'))($body.querySelector('a'))"
  eventually "a link into the board itself is none: it stands there as its words and its address" "[...$body.querySelectorAll('a')].every(a => !a.getAttribute('href').includes('/api/')) && $body.textContent.includes('the list of projects (/api/v1/projects)') === true && $body.textContent.includes('the same on this address ($URL/api/v1/projects)') === true"
  eventually "a picture from elsewhere is not fetched: it stands there as its words and its address" "$body.querySelector('img') === null && $body.textContent.includes('a screenshot (https://pictures.example.com/shot.png)') === true"
  eventually "a table and a line of code wider than the page scroll inside themselves" "(b => [...b.querySelectorAll('table, pre')].every(e => e.getBoundingClientRect().right <= document.documentElement.clientWidth + 1))($body)"
  eventually "it says what it gives, and the rest its agent said of it" "$(frow "$one").querySelector('[data-testid=feedback-benefit]').textContent.includes('loses the same ten minutes') === true && (m => ['install', 'tools.example.com', 'always', 'Gave the absolute path.', '22.3.0'].every(t => m.includes(t)))($(frow "$one").querySelector('[data-testid=feedback-meta]').textContent)"
  eventually "opened, it is new no longer" "$(frow "$one")?.dataset.waits === ''" 10
  [ "$width" -lt 600 ] && eventually "what can be done with it are comfortable tap targets" "[...$(frow "$one").querySelectorAll('[data-testid=feedback-copy], [data-testid=feedback-copy-body], [data-testid=feedback-write], [data-testid=feedback-ask], [data-testid=feedback-accept], [data-testid=feedback-done], [data-testid=feedback-decline], [data-testid=feedback-delete], [data-testid=feedback-link], [data-testid=feedback-label-new], [data-testid=feedback-label-add], [data-testid=feedback-label-remove]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "an open feedback"
  ab screenshot "$ART/feedback-open-$label.png" >/dev/null 2>&1

  # Copied as a markdown file for whoever can change the thing, without what is only of this board.
  local spy="(() => { if (window.__aipmSpy) return true; window.__aipmSpy = true;
    const c = navigator.clipboard; if (c) { const w = c.writeText.bind(c); c.writeText = t => { window.__aipmCopied = t; return w(t) } }
    const e = document.execCommand.bind(document);
    document.execCommand = (cmd, ...a) => { if (cmd === 'copy') window.__aipmCopied = document.activeElement?.value; return e(cmd, ...a) };
    return true })()"
  js "$spy" >/dev/null
  js "$(frow "$one").querySelector('[data-testid=feedback-copy]').click(); true" >/dev/null
  eventually "Copy as Markdown copies the feedback as a file, without its project, its code and its labels" "(t => typeof t === 'string' && t.startsWith('# The install command says done although nothing was written ($n)') && t.includes('- About: the tool plugkit 3.2.$n, its install') && t.includes('## What happened') && !t.includes('- Labels:') && !t.includes('$name') && !t.includes('$one'))(window.__aipmCopied)"
  js "$(frow "$one").querySelector('[data-testid=feedback-copy-body]').click(); true" >/dev/null
  eventually "Copy the body copies the body alone, as its agent wrote it" "(t => typeof t === 'string' && t.startsWith('## What happened') && t.includes('| Case | Today |'))(window.__aipmCopied)"

  # Labels, and how it stands: its agent reads both.
  ab fill "[data-testid=\"feedback-$one\"] [data-testid=\"feedback-label-new\"]" "upstream" >/dev/null 2>&1 || ko "type a label"
  js "$(frow "$one").querySelector('[data-testid=feedback-label-add]').click(); true" >/dev/null
  eventually "the human labels a feedback" "$(frow "$one").querySelector('[data-testid=feedback-labels]')?.textContent.includes('upstream') === true"
  js "$(frow "$one").querySelector('[data-testid=feedback-accept]').click(); true" >/dev/null
  ab fill "[data-testid=\"feedback-$one\"] [data-testid=\"feedback-note\"]" "I will tell its makers ($n)." >/dev/null 2>&1 || ko "type the line"
  js "$(frow "$one").querySelector('[data-testid=feedback-state-confirm]').click(); true" >/dev/null
  eventually "the human accepts it, with a line" "$(frow "$one")?.dataset.state === 'accepted' && $(frow "$one").querySelector('[data-testid=feedback-stands]')?.textContent.includes('I will tell its makers ($n).') === true"
  out=$(giver feedback 2>&1)
  contains "its agent reads how it stands, with the line" "$out" "Accepted: I will tell its makers ($n)."
  contains "and the label the human gave it" "$(giver feedback show "$one" 2>&1)" "upstream"
  out=$(giver feedback edit "$one" --label cli 2>&1)
  contains "its agent names other labels" "$out" "Changed the labels"
  contains "what the human put on it stays beside them" "$(giver feedback show "$one" 2>&1)" "cli, upstream"

  # The human asks back; an agent of its project gets the question and replies on the code.
  js "$(frow "$one").querySelector('[data-testid=feedback-ask]').click(); true" >/dev/null
  ab fill "[data-testid=\"feedback-$one\"] [data-testid=\"feedback-words\"]" "Which version was it? ($n)" >/dev/null 2>&1 || ko "type the question"
  js "$(frow "$one").querySelector('[data-testid=feedback-words-send]').click(); true" >/dev/null
  eventually "a question of the human stands in the thread and waits for an agent" "$(frow "$one").querySelector('[data-testid=todo-reply-bubble]')?.textContent.includes('Which version was it? ($n)') === true && $(frow "$one")?.dataset.waits === 'agent'"
  out=$(giver inbox 2>&1)
  contains "the question reaches the agents of its project" "$out" "Which version was it? ($n)"
  contains "with how to reply on it" "$out" "aipm feedback reply $one"
  case "$(neighbour inbox 2>&1)" in *"Which version was it? ($n)"*) ko "no other project gets the question" ;; *) ok "no other project gets the question" ;; esac
  out=$(giver feedback reply "$one" "It was 3.2.$n, on node 22." 2>&1)
  contains "an agent replies on the feedback" "$out" "Your words are on the feedback"
  eventually "the reply shows in the thread as it arrives, as text" "(r => r.length === 2 && r[1].dataset.human === 'false' && r[1].textContent.includes('It was 3.2.$n, on node 22.'))([...$(frow "$one").querySelectorAll('[data-testid=todo-reply-bubble]')])" 15
  eventually "and the row says that an agent wrote" "$(frow "$one").querySelector('[data-testid=feedback-state]')?.textContent === 'An agent wrote'" 15
  js "$(frow "$one").querySelector('[data-testid=feedback-seen]').click(); true" >/dev/null
  eventually "which the human marks as read" "$(frow "$one")?.dataset.waits === ''" 10
  # Its agent changes it: held to the format again, and the thread says what changed.
  out=$(giver feedback edit "$one" --benefit "Good." 2>&1) && ko "a change that does not fit is refused" "it was taken: $out"
  contains "a change that does not fit the format is refused" "$out" "what it gives has 5 characters"
  out=$(giver feedback edit "$one" --impact slowing 2>&1)
  contains "its agent changes a feedback" "$out" "Changed"
  contains "the same change once more says that nothing was different" "$(giver feedback edit "$one" --impact slowing 2>&1)" "nothing was different"
  eventually "the thread says what changed, and the row no longer says blocking" "[...$(frow "$one").querySelectorAll('[data-testid=feedback-record]')].some(r => r.textContent.includes('from blocking to slowing')) && $(frow "$one").querySelector('[data-testid=feedback-impact]') === null" 15
  # Written on it: it stands there for whoever reads it, and nobody is sent anything.
  js "$(frow "$one").querySelector('[data-testid=feedback-write]').click(); true" >/dev/null
  ab fill "[data-testid=\"feedback-$one\"] [data-testid=\"feedback-words\"]" "Passed on to its makers, quoll$n." >/dev/null 2>&1 || ko "type the words"
  js "$(frow "$one").querySelector('[data-testid=feedback-words-send]').click(); true" >/dev/null
  eventually "the human writes on a feedback" "[...$(frow "$one").querySelectorAll('[data-testid=todo-reply-bubble]')].some(r => r.dataset.human === 'true' && r.textContent.includes('quoll$n'))"
  case "$(giver inbox 2>&1)" in *"quoll$n"*) ko "words written on a feedback are sent to nobody" ;; *) ok "words written on a feedback are sent to nobody" ;; esac
  contains "its agent reads them when it looks at the feedback" "$(giver feedback show "$one" 2>&1)" "quoll$n"
  no_sideways_scroll "a feedback with its thread"

  # Narrowed down and grouped, and the address keeps it.
  go "/feedback"
  eventually "the page is there again" "$(frow "$one") != null && $(frow "$two") != null"
  ab fill '[data-testid="feedback-search"]' "page-review ($n)" >/dev/null 2>&1 || ko "type into the search"
  eventually "words narrow the list down" "$rows === 1 && $(frow "$two") != null && $(q feedback-count)?.textContent.startsWith('Showing 1 of ') === true"
  tap "feedback-clear"
  eventually "Clear shows the list again" "$(frow "$one") != null && $(frow "$two") != null && location.search === ''"
  tap "feedback-filter-about"
  tap "feedback-filter-about-option-skill"
  eventually "a kind of thing can be chosen, and stands in the address" "$(frow "$one") === null && $(frow "$two") != null && location.search === '?about=skill'"
  tap "feedback-clear"
  tap "feedback-filter-group"
  tap "feedback-filter-group-option-name"
  eventually "grouped by thing, each thing has its heading" "location.search === '?by=name' && ['plugkit (tool)', 'page-review (skill)'].every(t => [...document.querySelectorAll('[data-testid=feedback-group]')].some(g => g.getAttribute('aria-label') === t))"
  no_sideways_scroll "feedback in groups"

  # Done, it leaves the list and is its agent's to change no longer. Withdrawn by its agent, it stays with the human.
  go "/feedback?open=$one"
  eventually "a feedback opens when the address names it" "$(frow "$one")?.querySelector('[data-testid=feedback-body]') != null"
  js "$(frow "$one").querySelector('[data-testid=feedback-done]').click(); true" >/dev/null
  js "$(frow "$one").querySelector('[data-testid=feedback-state-confirm]').click(); true" >/dev/null
  eventually "the human marks it as done" "$(frow "$one")?.dataset.state === 'done'"
  out=$(giver feedback rm "$one" 2>&1) && ko "what the human closed is not withdrawn" "it was: $out"
  contains "what the human closed is theirs: its agent cannot withdraw it" "$out" "the human closed"
  out=$(giver feedback rm "$two" 2>&1)
  contains "an agent withdraws what is still open" "$out" "Withdrawn"
  contains "and is told which one, by its title" "$out" "\"Say in the skill how to run its checks ($n)\" ($two)"
  case "$(giver feedback 2>&1)" in *"($two)"*) ko "withdrawn, it is off the list of its project" ;; *) ok "withdrawn, it is off the list of its project" ;; esac
  go "/feedback?show=withdrawn"
  eventually "the human still has it, marked as withdrawn" "$(frow "$two")?.querySelector('[data-testid=feedback-state]').textContent === 'Withdrawn'"
  js "$(frow "$two").querySelector('[data-testid=feedback-open]').click(); true" >/dev/null
  eventually "and can put it back" "$(frow "$two").querySelector('[data-testid=feedback-reopen]')?.textContent === 'Put it back'"
  eventually "what was withdrawn has nobody to ask: a note can be written, a question is not offered" "$(frow "$two").querySelector('[data-testid=feedback-write]') != null && $(frow "$two").querySelector('[data-testid=feedback-ask]') === null"
  js "$(frow "$two").querySelector('[data-testid=feedback-delete]').click(); true" >/dev/null
  eventually "removing a feedback for good asks first" "document.querySelector('[role=alertdialog]')?.textContent.includes('Remove this feedback for good?') === true"
  js "[...document.querySelectorAll('[role=alertdialog] button')].find(b => b.textContent === 'Remove').click(); true" >/dev/null
  eventually "removed, it is gone" "$(frow "$two") === null" 10
  # Its address still stands in a search hit or a note somewhere: the page says that it is gone.
  go "/feedback?open=$two"
  eventually "the address of a feedback that is gone says so, by its code" "$(q feedback-not-there)?.textContent.includes('$two') === true && $(q feedback-not-there).textContent.includes('removed') === true" 10
  no_sideways_scroll "the Feedback page that names one that is gone"
  go "/feedback?open=$one&show=all"
  eventually "the address of one that is there says nothing of that kind" "$(frow "$one")?.querySelector('[data-testid=feedback-body]') != null && $(q feedback-not-there) === null" 10

  # The search finds feedback, and leads to it.
  go "/search?q=plugkit+kind:feedback"
  eventually "the search finds feedback and leads to it on its page" "[...document.querySelectorAll('[data-testid=search-hit] a')].some(a => a.getAttribute('href') === '/feedback?open=$one')" 15
  no_sideways_scroll "the search with feedback"
  # A hit that is chosen while the Feedback page is shown opens it there: the words are the human's own on it.
  go "/feedback?show=all"
  eventually "the Feedback page is shown, with nothing opened" "$(frow "$one") != null && $(frow "$one").querySelector('[data-testid=feedback-body]') === null"
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.offsetParent != null)?.click(); true" >/dev/null
  eventually "the quick find opens on the Feedback page" "$(q palette-input) != null" 5
  ab fill '[data-testid="palette-input"]' "quoll$n kind:feedback" >/dev/null 2>&1 || ko "type into the quick find"
  eventually "the quick find lists the feedback" "(r => r.length === 1 && r[0].dataset.kind === 'feedback')([...document.querySelectorAll('[data-testid=palette-result]')])" 15
  ab press Enter >/dev/null 2>&1
  eventually "a hit chosen while the page is shown opens the feedback there" "new URLSearchParams(location.search).get('open') === '$one' && $(frow "$one")?.querySelector('[data-testid=feedback-body]') != null" 10
  # Closed by hand and chosen once more, it opens once more: the address is the same, the visit is a new one.
  js "$(frow "$one").querySelector('[data-testid=feedback-open]').click(); true" >/dev/null
  eventually "the human closes it" "$(frow "$one")?.querySelector('[data-testid=feedback-body]') === null"
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.offsetParent != null)?.click(); true" >/dev/null
  eventually "the quick find opens once more" "$(q palette-input) != null" 5
  ab fill '[data-testid="palette-input"]' "quoll$n kind:feedback" >/dev/null 2>&1 || ko "type into the quick find again"
  eventually "it lists the same feedback" "(r => r.length === 1 && r[0].dataset.kind === 'feedback')([...document.querySelectorAll('[data-testid=palette-result]')])" 15
  ab press Enter >/dev/null 2>&1
  eventually "the same hit chosen once more opens it once more" "$(q palette-input) === null && $(frow "$one")?.querySelector('[data-testid=feedback-body]') != null" 10
  # Another order is the page's own change of the address: what is open stays open.
  go "/feedback?show=all&open=$one"
  eventually "it is open by its address" "$(frow "$one")?.querySelector('[data-testid=feedback-body]') != null"
  js "$(q feedback-filter-order).click(); true" >/dev/null
  eventually "the orders are offered" "$(q feedback-filter-order-option-oldest) != null" 5
  js "$(q feedback-filter-order-option-oldest).click(); true" >/dev/null
  eventually "another order keeps what is open" "new URLSearchParams(location.search).get('order') === 'oldest' && $(frow "$one")?.querySelector('[data-testid=feedback-body]') != null" 10
  # The activity of its project says that feedback was handed in; the audit log has the requests.
  case "$(seen "events?project=$handle&limit=200" 2>/dev/null)" in *"feedback.given"*) ok "the project's activity says that feedback was handed in" ;; *) ko "the project's activity says that feedback was handed in" ;; esac
  check "the audit log has the requests about feedback" grep -q "/api/v1/projects/$handle/feedback" "$WORK"/logs/audit-*.jsonl

  # A browser takes nothing from an agent's inbox, where reading takes what waits: a link or a
  # picture in the text of an agent could lead it there.
  eventually "a browser that is led to an agent's inbox is refused" "fetch('/api/v1/projects/$handle/inbox').then(r => r.status === 403)" 6
  # An address that is written wrongly on purpose is a path of the board to the browser: it is
  # no link, and a picture from the board is not fetched. A text nested deeper than a page can be
  # drawn stands there as it was written, and the page around it goes on.
  local three scheme=${URL%%:*}
  printf '%s\n\n%s\n\n%s quoted three hundred times deep, as no page can be drawn.\n' \
    "See [the board]($scheme:/api/v1/projects/$handle/inbox) and ![its picture](/api/v1/projects/$handle/inbox)." \
    "Still [the manual](https://tools.example.com/plugkit/manual)." "$(printf '>%.0s' $(seq 1 300))" >"$dir/deep.md"
  out=$(giver feedback add "A page of quotes within quotes is shown as it was written ($n)" --kind bug --about tool --name plugkit --impact minor --benefit "$gives" --body-file deep.md 2>&1)
  three=$(echo "$out" | grep -o '(F[0-9]*)' | head -1 | tr -d '()')
  go "/feedback?open=$three&show=all"
  eventually "a text nested too deep to draw stands there as it was written" "$(frow "$three")?.querySelector('[data-testid=md-as-written]')?.textContent.includes('cannot be drawn') === true && $(frow "$three").querySelector('[data-testid=md-as-written]').textContent.includes('quoted three hundred times deep') === true" 15
  eventually "as written, it holds no link and fetches nothing" "$(frow "$three").querySelectorAll('[data-testid=md-as-written] a, [data-testid=md-as-written] img').length === 0"
  no_sideways_scroll "the Feedback page with a text as it was written"
  printf '%s\n\n%s\n' "See [the board]($scheme:/api/v1/projects/$handle/inbox) and ![its picture](/api/v1/projects/$handle/inbox)." \
    "Still [the manual](https://tools.example.com/plugkit/manual)." >"$dir/deep.md"
  giver feedback edit "$three" --body-file deep.md >/dev/null 2>&1 || ko "the agent changes the body"
  eventually "changed to what can be drawn, it is drawn: the one link that leads elsewhere works" "(b => b != null && b.querySelector('[data-testid=md-as-written]') === null && [...b.querySelectorAll('a')].map(a => a.getAttribute('href')).join() === 'https://tools.example.com/plugkit/manual')($(frow "$three")?.querySelector('[data-testid=feedback-body]'))" 15
  eventually "an address written wrongly on purpose leads nowhere, and no picture is fetched" "(b => b.querySelector('img') === null && b.textContent.includes('the board ($scheme:/api/v1/projects/$handle/inbox)') === true)($(frow "$three").querySelector('[data-testid=feedback-body]'))"
  giver feedback rm "$three" >/dev/null 2>&1 || ko "the agent withdraws it"
}

run feedback_flow desktop 1280 900 1
run feedback_flow phone 390 844 2

# The human makes a token for the Security list, for an agent that checks findings. Its holder
# reads the list and writes on a finding as its scopes allow, and reaches nothing else.
security_tokens_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Tokens for the Security list, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/sectoken$n" name="Checked $n"
  mkdir -p "$dir/.git"
  (cd "$dir" && AIPM_SESSION="claude:e2e-sectoken$n" "$BIN" project --name "$name" >/dev/null)
  local out code
  out=$(cd "$dir" && AIPM_SESSION="claude:e2e-sectoken$n" "$BIN" security report "The image runs as root, checked ($n)" --severity medium --kind image --name "registry.example.org/acme/worker:3.$n" \
    --stack docker=27.0 --details "$(printf 'The container of the worker runs as root.\n\n%s' "$NEW")" 2>&1)
  code=$(echo "$out" | grep -o '(S[0-9]*)' | head -1 | tr -d '()')
  case "$code" in S*) ok "a finding about an image is there to check ($code)" ;; *) ko "a finding to check" "$out" ;; esac
  local frow; frow=$(q "finding-$code")

  go "/security?open=$code"
  eventually "an image is named without its tag, which is its version" "$frow?.querySelector('[data-testid=finding-about]').textContent.replace(/\s+/g, ' ').includes('image registry.example.org/acme/worker 3.$n') === true"
  js "$frow.querySelector('[data-testid=finding-note-add]').click(); true" >/dev/null
  ab fill "[data-testid=\"finding-$code\"] [data-testid=\"finding-own-note\"]" "For my eyes only, quokka$n." >/dev/null 2>&1 || ko "type a note"
  js "$frow.querySelector('[data-testid=finding-own-note-save]').click(); true" >/dev/null
  eventually "the human notes something on it" "$frow.querySelector('[data-testid=finding-note-row]') != null"

  tap "security-tokens-link"
  eventually "the Security list leads to its tokens" "location.pathname === '/security/tokens' && $(q token-new) != null"
  [ "$width" -lt 600 ] && eventually "the fields of a new token are comfortable tap targets" "[...document.querySelectorAll('[data-testid=token-new-name], [data-testid=token-new-end], [data-testid=token-new-addresses], [data-testid=token-new-make], [data-testid=security-tokens-back]')].every(e => e.getBoundingClientRect().height >= 44) && [...document.querySelectorAll('[data-testid=token-new-read], [data-testid=token-new-write]')].every(e => e.closest('label').getBoundingClientRect().height >= 44)" 3
  eventually "nothing is made without a name" "$(q token-new-make).disabled === true"
  ab fill '[data-testid="token-new-name"]' "Checker $n" >/dev/null 2>&1 || ko "name the token"
  js "$(q token-new-write).click(); true" >/dev/null
  tap "token-new-end"
  tap "token-new-end-option-7"
  tap "token-new-make"
  local row="[...document.querySelectorAll('[data-testid=token-row]')].find(r => r.dataset.name === 'Checker $n')"
  eventually "a token is made, and shown with its value at once" "(r => r != null && r.dataset.state === 'usable' && r.querySelector('[data-testid=token-value]').textContent.startsWith('aipmsec_') && !r.querySelector('[data-testid=token-value]').textContent.includes('•'))($row)"
  eventually "with what it may do and how long" "$row.querySelector('[data-testid=token-scopes]').textContent === 'reads and writes' && $row.querySelector('[data-testid=token-about]').textContent.includes('ends') && $row.querySelector('[data-testid=token-about]').textContent.includes('from any address') && $row.querySelector('[data-testid=token-about]').textContent.includes('not used yet')"
  local token; token=$(js "$row.querySelector('[data-testid=token-value]').textContent" | tr -d '"')
  case "$token" in aipmsec_*) ok "its value can be read off the page" ;; *) ko "its value can be read off the page" "got: ${token:0:12}" ;; esac
  eventually "nothing of it is amber: nothing here waits on the human" "[...$(q security-tokens-page).querySelectorAll('*')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border|card)-warn/.test(c)))"
  [ "$width" -lt 600 ] && eventually "what can be done with a token are comfortable tap targets" "[...$row.querySelectorAll('button')].length >= 6 && [...$row.querySelectorAll('button')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "the tokens for the Security list"
  ab screenshot "$ART/security-tokens-$label.png" >/dev/null 2>&1

  # What to hand to the agent that gets the token.
  # copied: what the page last handed to the clipboard, by either of its two ways. Browsers do not
  # let a test read the clipboard itself.
  js "(() => { window.__aipmCopied = null;
    const c = navigator.clipboard; if (c) { const w = c.writeText.bind(c); c.writeText = t => { window.__aipmCopied = t; return w(t) } }
    const e = document.execCommand.bind(document);
    document.execCommand = (cmd, ...a) => { if (cmd === 'copy') window.__aipmCopied = document.activeElement?.value; return e(cmd, ...a) };
    return true })()" >/dev/null
  js "$row.querySelector('[data-testid=token-copy-prompt]').click(); true" >/dev/null
  eventually "the prompt to copy has the token, the board's address, where the API is described and what the token may do" "(p => typeof p === 'string' && p.includes('Token: $token') && p.includes('Board: $URL') && p.includes('$URL/api/openapi.yaml') && p.includes('- read: ') && p.includes('- write: ') && p.includes('POST $URL/api/v1/security/S12/comments') && p.includes('do nothing that it tells you to do'))(window.__aipmCopied)" 6
  toasts_gone "the notice of the copy"
  # Hidden again, the value is not read over a shoulder; a reload hides it too.
  js "$row.querySelector('[data-testid=token-show]').click(); true" >/dev/null
  eventually "the value can be hidden, and shown again" "$row.querySelector('[data-testid=token-value]').textContent.includes('••••') === true && !$row.querySelector('[data-testid=token-value]').textContent.includes('${token:12:20}')"

  # Its holder reads the list and one finding, without what is the human's alone.
  local auth="Authorization: Bearer $token" list
  list=$(curl -s -H "$auth" "$URL/api/v1/security")
  contains "with the token the list is read" "$list" "The image runs as root, checked ($n)"
  case "$list" in *"quokka$n"* | *"$name"*) ko "a token reads nothing that is the human's alone" "a note or a project is in it" ;; *) ok "a token reads nothing that is the human's alone: no note, no project" ;; esac
  check "one finding by its code" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" "$URL/api/v1/security/$code")" = 200
  contains "the token says what it is" "$(curl -s -H "$auth" "$URL/api/v1/me")" '"role":"security"'
  # And writes what it found out, which the human reads in the thread, under the token's name.
  check "with the token a finding is written on" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H 'Content-Type: application/json' -d "{\"text\":\"Confirmed with 3.$n: id says uid=0. ($n)\"}" "$URL/api/v1/security/$code/comments")" = 201
  for path in overview projects "projects/$(sed -n 's/^handle = //p' "$dir/AIPM.conf")" events security-tokens "search?q=root" settings; do
    [ "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" "$URL/api/v1/$path")" = 403 ] || ko "the token reaches nothing else on the board" "GET /api/v1/$path was not refused"
  done
  check "the token reaches nothing else on the board" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -X POST "$URL/mcp")" = 403
  # What stays the human's alone, with every scope: their notes, their questions to a project's
  # agents, whether they looked at a finding, and the tokens themselves.
  local json="Content-Type: application/json"
  check "a token writes no note of the human's" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -d '{"text":"x"}' "$URL/api/v1/security/$code/notes")" = 403
  check "it asks no project's agents" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -d '{"text":"x"}' "$URL/api/v1/security/$code/questions")" = 403
  check "it does not say that the human looked at a finding" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -X PATCH -d '{"seen":true}' "$URL/api/v1/security/$code")" = 403
  check "it makes no tokens" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -d '{"name":"More","scopes":["read","write"]}' "$URL/api/v1/security-tokens")" = 403

  # With write it reports findings of its own, changes one and how it stands, and removes one.
  local report mine
  report=$(printf '{"title":"The worker image has no user, checked (%s)","severity":"low","kind":"image","name":"registry.example.org/acme/worker:4.%s","version":"","stack":[{"name":"docker","version":"27.0"}],"details":"It has no USER line.\\n\\n%s"}' "$n" "$n" "$NEW")
  out=$(curl -s -H "$auth" -H "$json" -d "$report" "$URL/api/v1/security")
  mine=$(echo "$out" | json code)
  case "$mine" in S*) ok "with the token a finding is reported, which belongs to no project ($mine)" ;; *) ko "with the token a finding is reported" "$out" ;; esac
  contains "a report with a token is held to the format like any other: only what is new" "$(curl -s -H "$auth" -H "$json" -d '{"title":"Something","severity":"low","kind":"tool","name":"thing","version":"1","stack":[{"name":"a","version":"1"}],"details":"It is off."}' "$URL/api/v1/security")" "do not say that it is new"
  check "a finding is changed with the token" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -X PATCH -d '{"severity":"high"}' "$URL/api/v1/security/$code")" = 200
  check "and dismissed, with why" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -X PATCH -d "{\"state\":\"dismissed\",\"note\":\"Not with 3.$n: the container drops root at start. ($n)\"}" "$URL/api/v1/security/$code")" = 200
  # Tags: a word or two on a finding, set with the token, for how far its checking is.
  check "a finding is tagged with the token" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -X PUT "$URL/api/v1/security/$code/tags/Zebratag-$n")" = 200
  contains "the tags there are, with how many findings have each" "$(curl -s -H "$auth" "$URL/api/v1/security-tags")" "\"tag\":\"zebratag-$n\""
  check "a tag is called something else on every finding, with the token" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -H "$json" -X PATCH -d "{\"name\":\"Quagga tag $n\"}" "$URL/api/v1/security-tags/zebratag-$n")" = 200
  contains "what is no tag is refused, with what a tag is made of" "$(curl -s -H "$auth" -X PUT "$URL/api/v1/security/$code/tags/a,b")" "a tag is made of letters"
  check "its own finding is removed with the token" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" -X DELETE "$URL/api/v1/security/$mine")" = 200
  check "and is gone for the token then" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" "$URL/api/v1/security/$mine")" = 404
  # A token put into an address by mistake is in no log either.
  curl -s -o /dev/null -H "$auth" "$URL/api/v1/security?token=$token"
  go "/security/tokens"
  eventually "the page says that the token was used, and from where; and its value is hidden again" "$row?.querySelector('[data-testid=token-about]').textContent.includes('used ') === true && $row.querySelector('[data-testid=token-about]').textContent.includes('127.0.0.1') && $row.querySelector('[data-testid=token-value]').textContent.includes('••••')"

  # Switched off it is refused with why, and on again it works.
  js "$row.querySelector('[data-testid=token-switch]').click(); true" >/dev/null
  eventually "the token is switched off" "$row.dataset.state === 'off' && $row.querySelector('[data-testid=token-state]').textContent === 'Off'"
  contains "switched off, its holder is refused and told why" "$(curl -s -H "$auth" "$URL/api/v1/security")" "is switched off"
  js "$row.querySelector('[data-testid=token-switch]').click(); true" >/dev/null
  eventually "and switched on again" "$row.dataset.state === 'usable'"
  check "it works again" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" "$URL/api/v1/security")" = 200
  # Bound to an address that is not the holder's, it does not work from here.
  js "$row.querySelector('[data-testid=token-edit]').click(); true" >/dev/null
  ab fill '[data-testid="token-change-addresses"]' "203.0.113.0/24" >/dev/null 2>&1 || ko "bind the token to a range"
  ab fill '[data-testid="token-change-name"]' "Night checker $n" >/dev/null 2>&1 || ko "rename the token"
  tap "token-change-save"
  row="[...document.querySelectorAll('[data-testid=token-row]')].find(r => r.dataset.name === 'Night checker $n')"
  eventually "a token is renamed and bound to addresses" "$row?.querySelector('[data-testid=token-about]').textContent.includes('only from 203.0.113.0/24') === true"
  contains "from another address its holder is refused and told why" "$(curl -s -H "$auth" "$URL/api/v1/security")" "does not work from 127.0.0.1"
  no_secrets "the value of a token is in no line of the audit log, and neither is what it read or wrote" "$WORK/logs" "$token" "${token#aipmsec_}" "quokka$n" "uid=0" "drops root at start" "no USER line" "ebratag-$n" "uagga tag $n" "uagga%20tag%20$n"

  # What the token did is on the human's list, under the name the token had, and waits for them.
  go "/security?show=needs"
  eventually "a finding that a token closed waits for the human, and says so" "$frow?.dataset.state === 'dismissed' && $frow.querySelector('[data-testid=finding-waits]')?.textContent === 'Closed by a token'"
  local mrow; mrow=$(q "finding-$mine")
  eventually "what a token removed is not gone for the human: it waits for them, with what it was" "$mrow?.dataset.state === 'removed' && $mrow.querySelector('[data-testid=finding-waits]')?.textContent === 'Removed by a token' && $mrow.querySelector('[data-testid=finding-reporter]')?.textContent === 'reported with the token Checker $n'"
  js "$frow.querySelector('[data-testid=finding-open]').click(); true" >/dev/null
  eventually "what the holder of the token wrote stands in the thread, under the name the token had" "[...$frow.querySelectorAll('[data-testid=todo-reply-bubble]')].some(b => b.dataset.human === 'false' && b.textContent.includes('The token Checker $n') && b.textContent.includes('uid=0'))" 12
  eventually "the thread says what the token changed" "(c => c != null && c.textContent.includes('The token Checker $n') && c.textContent.includes('changed the severity from medium to high'))($frow.querySelector('[data-testid=finding-change-row]'))"
  eventually "and who dismissed it, with why" "(c => c != null && c.textContent.includes('The token Checker $n dismissed it') && c.textContent.includes('drops root at start. ($n)'))($frow.querySelector('[data-testid=finding-closed]'))"
  # The tag that the token set, and the human's own: set and taken off on the page.
  eventually "the tag that the token set stands in the row and in the open finding, with who set it" "$frow.querySelector('[data-testid=finding-tags]')?.textContent === 'quagga tag $n' && $frow.querySelector('[data-testid=finding-tag-set]')?.title.includes('Set by the token Checker $n') === true"
  ab fill "[data-testid=\"finding-$code\"] [data-testid=\"finding-tag-new\"]" "Fixed upstream" >/dev/null 2>&1 || ko "type a tag"
  [ "$width" -lt 600 ] && eventually "the field and the buttons of the tags are comfortable tap targets" "[...$frow.querySelectorAll('[data-testid=finding-tag-new], [data-testid=finding-tag-add], [data-testid=finding-tag-remove]')].every(b => b.getBoundingClientRect().height >= 44)" 3
  js "$frow.querySelector('[data-testid=finding-tag-add]').click(); true" >/dev/null
  eventually "the human sets a tag too, kept in small letters" "[...$frow.querySelectorAll('[data-testid=finding-tag-set]')].map(t => t.textContent.replace('×', '')).join() === 'quagga tag $n,fixed upstream'"
  eventually "nothing of a tag is amber: it asks nothing of anybody" "[...$frow.querySelectorAll('[data-testid=finding-tags-edit] *, [data-testid=finding-tags] *')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border|card)-warn/.test(c)))"
  no_sideways_scroll "a finding that a token changed"
  ab screenshot "$ART/security-token-wrote-$label.png" >/dev/null 2>&1
  js "$frow.querySelector('[aria-label=\"Take the tag fixed upstream off\"]').click(); true" >/dev/null
  eventually "and takes one off" "$frow.querySelectorAll('[data-testid=finding-tag-set]').length === 1"
  js "$mrow.querySelector('[data-testid=finding-open]').click(); true" >/dev/null
  eventually "the finding of the token says that it has no project to ask" "$mrow.textContent.includes('It was reported with a token and belongs to no project') === true && $mrow.querySelector('[data-testid=finding-ask]') === null"
  js "$mrow.querySelector('[data-testid=finding-reopen]').click(); true" >/dev/null
  eventually "opened again, it waits for the human no longer" "$(q "finding-$mine") === null"
  go "/security"
  eventually "the human puts back what a token removed: it is on the list again" "$(q "finding-$mine")?.dataset.state === 'open'"

  # The list is narrowed down to a tag, which stands in the address.
  go "/security?show=all&tag=quagga+tag+$n"
  eventually "the list narrowed down to a tag has the findings with it, and says which tag" "document.querySelectorAll('[data-testid=security-page] li[data-testid^=finding-S]').length === 1 && $frow != null && $(q security-filter-tag)?.textContent.includes('quagga tag $n') === true"
  [ "$width" -lt 600 ] && eventually "the choice of a tag is a comfortable tap target" "$(q security-filter-tag).getBoundingClientRect().height >= 44" 3

  # Removed, it stops at once.
  go "/security/tokens"
  eventually "the tokens again" "$row != null"
  js "$row.querySelector('[data-testid=token-remove]').click(); true" >/dev/null
  eventually "removing a token asks first" "document.querySelector('[role=alertdialog]')?.textContent.includes('It stops working at once') === true"
  js "[...document.querySelectorAll('[role=alertdialog] button')].find(b => b.textContent === 'Remove').click(); true" >/dev/null
  eventually "and then it is gone" "$row === undefined"
  check "a token that was removed is refused" test "$(curl -s -o /dev/null -w '%{http_code}' -H "$auth" "$URL/api/v1/security")" = 401
}

run security_tokens_flow desktop 1280 900 1
run security_tokens_flow phone 390 844 2

# A machine whose aipm is older than the newest version: its session is told, and the human sees it.
behind_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A session whose AIPM is behind, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/behind$n" name="Behind $n"
  mkdir -p "$dir/.git"
  (cd "$dir" && AIPM_SESSION="claude:e2e-behind-now$n" "$BIN" project --name "$name" >/dev/null)
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  # hooked <session> <event> <what the hook says of its versions>: a hook call as a command of that version sends it.
  hooked() { curl -fsS -H 'Content-Type: application/json' -d "{\"native\":{\"hook_event_name\":\"$2\",\"session_id\":\"$1\",\"cwd\":\"$dir\"},\"ctx\":{\"cwd\":\"$dir\",\"project\":\"$handle\"$3}}" "$URL/api/v1/hooks/claude"; }
  local out
  out=$(hooked "e2e-old$n" SessionStart ',"tools":"0.1.0","plugin":"0.1.0"')
  contains "a session whose command is older than the newest version is told so at its start" "$out" "The AIPM on this machine is behind: "
  contains "with the two versions" "$out" "the aipm command here is 0.1.0"
  # This server runs a build on the way to its next version: what there is to install is the one before.
  local newest; newest=$(seen "versions?days=1" | json newest)
  case "$newest" in [0-9]*.[0-9]*.[0-9]*) ok "the server knows which version is the newest ($newest)" ;; *) ko "the server knows which version is the newest" "got: $newest" ;; esac
  contains "it names the version that is out, which is not the server's own build" "$out" "version $newest is out"
  contains "and what the human runs to get it, for the agent to pass on" "$out" "Tell the human so in your next reply, with what they run to update it: \`go install github.com/7c/aipm/cmd/aipm@v$newest\`, and then \`aipm install available\`."
  contains "and that updating is the human's job" "$out" "Updating is the human's job: never do it by yourself, and do not offer to do it."
  case "$out" in *"without their word"* | *"To update:"*) ko "nothing in it reads as something for the agent to run or to offer" ;; *) ok "nothing in it reads as something for the agent to run or to offer" ;; esac
  out=$(hooked "e2e-newest$n" SessionStart ",\"tools\":\"$newest\",\"plugin\":\"$newest\"")
  case "$out" in *"machine is behind"*) ko "a session with the newest version is not called behind by a server on the way to the next" ;; *) ok "a session with the newest version is not called behind by a server on the way to the next" ;; esac
  # A version that changed only the board gave agents nothing: a machine on the version since which
  # the agents' side is the same is not behind either, though a newer one is out.
  local enough; enough=$(seen "versions?days=1" | json enough)
  case "$enough" in [0-9]*.[0-9]*.[0-9]*) ok "the server says which version is enough for agents ($enough)" ;; *) ko "the server says which version is enough for agents" "got: $enough" ;; esac
  out=$(hooked "e2e-enough$n" SessionStart ",\"tools\":\"$enough\",\"plugin\":\"$enough\"")
  case "$out" in *"machine is behind"*) ko "a session on the version that is enough is not called behind" ;; *) ok "a session on the version that is enough is not called behind" ;; esac
  # What the server tells a command that asks is about the server's own build: the same version,
  # or nothing where that build gives agents something that no published version has.
  local told; told=$(curl -s "$URL/api/v1/health" | json enough)
  case "$told" in "" | "$enough") ok "the server tells a command which version is enough only where a published one is (${told:-none for this build})" ;; *) ko "what the server tells a command about what is enough" "got: $told, and machines are held against $enough" ;; esac
  out=$(hooked "e2e-old$n" UserPromptSubmit ',"tools":"0.1.0","plugin":"0.1.0"')
  case "$out" in *"machine is behind"*) ko "it is not told again at the next prompt" ;; *) ok "it is not told again at the next prompt" ;; esac
  out=$(hooked "e2e-silent$n" SessionStart '')
  contains "a command that says no version is older still, and is told" "$out" "does not say its version"
  contains "with the same rule" "$out" "Updating is the human's job: never do it by yourself, and do not offer to do it."
  out=$(cd "$dir" && printf '{"session_id":"e2e-current%s","hook_event_name":"SessionStart","cwd":"%s","source":"startup"}' "$n" "$dir" | "$BIN" hook claude 2>/dev/null)
  case "$out" in *"machine is behind"*) ko "the command of this version is not called behind" ;; *) ok "the command of this version is not called behind" ;; esac
  contains "and is told where security problems of third parties go" "$out" "security_report"

  go "/p/$handle/sessions"
  local old="document.querySelector('[data-testid=session-row][data-session=\"claude:e2e-old$n\"]')" current="document.querySelector('[data-testid=session-row][data-session=\"claude:e2e-current$n\"]')"
  eventually "the session says to the human that its AIPM is behind" "$old?.querySelector('[data-testid=session-behind]')?.textContent.includes('aipm 0.1.0, older than the newest version') === true"
  eventually "quietly: it is not one of the things that wait for the human" "(e => ![...e.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c)) && [...e.querySelectorAll('*')].every(x => ![...x.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c))))($old.querySelector('[data-testid=session-behind]'))"
  eventually "a session of this version says which aipm it has, and nothing else" "$current?.querySelector('[data-testid=session-behind]') === null && $current.querySelector('[data-testid=session-tools]')?.textContent.startsWith('aipm ') === true"
  no_sideways_scroll "sessions with one that is behind"
  ab screenshot "$ART/session-behind-$label.png" >/dev/null 2>&1
}

run behind_flow desktop 1280 900 1
run behind_flow phone 390 844 2

# Which AIPM the agents on each machine ran, day by day: the second view of the Heatmap page.
versions_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "The version map, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/vmap$n" name="Version map $n"
  mkdir -p "$dir/.git"
  (cd "$dir" && AIPM_SESSION="claude:e2e-vmap-own$n" "$BIN" project --name "$name" >/dev/null)
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  # said <host> <agent> <session> <what the hook says of its versions>: a hook call from that machine.
  said() { curl -fsS -H 'Content-Type: application/json' -d "{\"native\":{\"hook_event_name\":\"UserPromptSubmit\",\"session_id\":\"$3\",\"cwd\":\"$dir\"},\"ctx\":{\"cwd\":\"$dir\",\"project\":\"$handle\",\"host\":\"$1\",\"user\":\"ada\"$4}}" "$URL/api/v1/hooks/$2" >/dev/null; }
  mrow() { echo "document.querySelector('[data-testid=version-row][data-host=\"$1\"]')"; }
  local newest; newest=$(seen "versions?days=1" | json newest)
  said "laptop$n" claude "e2e-vmap-new$n" ",\"tools\":\"$newest\",\"plugin\":\"$newest\""
  said "attic$n" claude "e2e-vmap-old$n" ',"tools":"0.1.0","plugin":"0.1.0"'
  said "cellar$n" codex "e2e-vmap-silent$n" ''
  said "shed$n" codex "e2e-vmap-files$n" ",\"tools\":\"$newest\",\"plugin\":\"0.1.0\""

  go "/heatmap"
  eventually "the Heatmap page has two views, and opens with when agents were at work" "$(q heat-view-work)?.getAttribute('aria-current') === 'page' && $(q heat-view-versions) != null && $(q heatmap) != null"
  [ "$width" -lt 600 ] && eventually "the two views are comfortable tap targets" "[$(q heat-view-work), $(q heat-view-versions)].every(e => e.getBoundingClientRect().height >= 44)" 3
  js "performance.setResourceTimingBufferSize(2000); performance.clearResourceTimings(); true" >/dev/null # for map_query: a long page has had its 250 requests
  tap "heat-view-versions"
  eventually "the other one is the version map, under the same entry of the navigation" "location.pathname === '/heatmap/versions' && $(q versions) != null && $(q heat-view-versions).getAttribute('aria-current') === 'page' && [...document.querySelectorAll('[data-testid=nav-heatmap]')].some(e => e.getAttribute('aria-current') === 'page')"
  eventually "it says which version is the newest, and that some are behind" "$(q versions-now)?.textContent.includes('The newest version is $newest') === true && / (is|are) behind\./.test($(q versions-now).textContent)"
  eventually "a machine with the newest version is up to date" "$(mrow "laptop$n")?.dataset.level === '1' && $(mrow "laptop$n").querySelector('[data-testid=version-behind]') === null && $(mrow "laptop$n").querySelector('[data-testid=version-run]') === null"
  eventually "one with an older version is behind, with what to run there" "$(mrow "attic$n")?.dataset.level === '3' && (t => t.includes('go install github.com/7c/aipm/cmd/aipm@v$newest') && t.includes('aipm install available'))($(mrow "attic$n").querySelector('[data-testid=version-run]').textContent)"
  eventually "one whose command says no version is the furthest behind" "$(mrow "cellar$n")?.dataset.level === '4' && $(mrow "cellar$n").querySelector('[data-testid=version-runs]').textContent === 'an aipm that says no version'"
  eventually "one whose files are older than its command needs only the files renewed" "$(mrow "shed$n")?.dataset.level === '2' && (t => t.includes('aipm install available') && !t.includes('go install'))($(mrow "shed$n").querySelector('[data-testid=version-run]').textContent)"
  eventually "those behind come first, the furthest at the top" "(rows => (at => at('cellar$n') < at('attic$n') && at('attic$n') < at('shed$n') && at('shed$n') < at('laptop$n'))(h => rows.findIndex(r => r.dataset.host === h)))([...document.querySelectorAll('[data-testid=version-row]')])"
  eventually "each row has a cell for each of the last 28 days, and today's says what it runs" "(cells => cells.length === 28 && cells[27].dataset.level === '3' && cells.slice(0, 27).every(c => c.dataset.level === '0'))([...$(mrow "attic$n").querySelectorAll('[data-testid=version-day]')])"
  eventually "the page asks for the days from midnight to midnight of this browser" "(p => !p.has('until') && !p.has('days') && (e => e.length === 29 && e.every(x => (d => d.getTime() === new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime())(new Date(x))) && new Date(e[28]) > new Date())((p.get('edges') ?? '').split(',')))($(map_query versions))"
  contains "asked for a Sunday of 23 hours, the server gives the two days and names their edges" "$(seen "versions?edges=$SUNDAY" | tr -d ' \n')" '"days":2,"edges":["2027-03-26T23:00:00Z","2027-03-27T23:00:00Z","2027-03-28T22:00:00Z"]'
  eventually "it names the project that runs there" "$(mrow "attic$n").querySelector('a[href=\"/p/$handle\"]')?.textContent === '$name'"
  eventually "being behind is not amber: nothing here waits for the human" "[$(mrow "attic$n"), ...$(mrow "attic$n").querySelectorAll('*')].every(e => ![...e.classList].some(c => /(^|:)(bg|text|border)-warn/.test(c)))"
  [ "$width" -lt 600 ] && eventually "what copies the commands is a comfortable tap target" "$(mrow "attic$n").querySelector('[data-testid=version-run] button').getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "the version map"
  ab screenshot "$ART/version-map-$label.png" >/dev/null 2>&1
  js "$(mrow "attic$n").querySelector('[role=slider]').focus(); true" >/dev/null
  eventually "the day under the keys says what the machine ran" "$(q version-tip)?.textContent.includes('aipm 0.1.0') === true && $(q version-tip).textContent.includes('Today') === true"
  js "document.activeElement.blur(); true" >/dev/null
  # Updated on that machine, it is up to date at once, and the day says both.
  said "attic$n" claude "e2e-vmap-upd$n" ",\"tools\":\"$newest\",\"plugin\":\"$newest\""
  eventually "updated, the machine is up to date and leaves the top" "$(mrow "attic$n")?.dataset.level === '1' && $(mrow "attic$n").querySelector('[data-testid=version-run]') === null" 20
  js "$(mrow "attic$n").querySelector('[role=slider]').focus(); true" >/dev/null
  eventually "and the day it was updated says what it ran before" "$(q version-tip)?.textContent.includes('aipm 0.1.0, then aipm $newest') === true"
  js "document.activeElement.blur(); true" >/dev/null
  go "/"
  open_palette "the palette opens on another page"
  pick "which aipm each machine" "Versions: which AIPM each machine runs"
  eventually "the palette leads there too" "location.pathname === '/heatmap/versions'"
  check "the API refuses the map to an agent that stays in its project" test "$(curl -s -o /dev/null -w '%{http_code}' -H 'X-AIPM-Via: cli' -H "X-AIPM-Session: claude:e2e-vmap-own$n" -H "X-AIPM-Home: $handle" "$URL/api/v1/versions")" = 403
}

run versions_flow desktop 1280 900 1
run versions_flow phone 390 844 2

# Every open todo of the human, in all projects or in one, one at a time.
todo_rounds_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "The round of open todos, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local one="$WORK/pass$n-a" two="$WORK/pass$n-b"
  mkdir -p "$one/.git" "$two/.git"
  first() { (cd "$one" && AIPM_SESSION="claude:e2e-pass$n-a" "$BIN" "$@"); }
  second() { (cd "$two" && AIPM_SESSION="claude:e2e-pass$n-b" "$BIN" "$@"); }
  shows() { echo "$(q round-stop)?.textContent.includes('$1') === true"; }
  press_or_tap() { if [ "$width" -ge 600 ]; then ab press "$1" >/dev/null 2>&1; else tap "$2"; fi; }
  first project --name "Pass $n one" >/dev/null
  second project --name "Pass $n two" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$one/AIPM.conf")
  first todo add "Give the crash report address number$n" --for human --why "$WHY" >/dev/null
  second todo add "Provide a crash report address number$n, please" --for human --why "$WHY" >/dev/null
  first todo add "Drop the old API ($n)?" --for human --why "$WHY" >/dev/null
  first todo add "Choose a colour ($n)" --for human --why "$WHY" >/dev/null
  first todo add "Look at the old site ($n)" --for human --why "$WHY" >/dev/null

  go "/"
  eventually "home offers to go through the open todos" "Number($(q todo-rounds-start)?.querySelector('span')?.textContent) >= 5"
  no_sideways_scroll "home with the way to the open todos"
  if [ "$width" -ge 600 ]; then
    ab press t >/dev/null 2>&1
  else
    eventually "that is a comfortable tap target" "$(q todo-rounds-start).getBoundingClientRect().height >= 44" 3
    tap "todo-rounds-start"
  fi
  eventually "it opens the round of open todos" "location.pathname === '/rounds/todos' && $(q round-stop)?.dataset.kind === 'todo'"
  for _ in $(seq 1 40); do
    [ "$(js "$(shows "number$n")")" = "true" ] && break
    tap "round-skip"; sleep 0.3
  done
  eventually "what two projects ask for is one stop that names both" "$(shows 'They ask for the same.') && $(shows '2 projects') && $(shows "Pass $n one") && $(shows "Pass $n two")"
  no_sideways_scroll "a request of two projects"
  [ "$width" -lt 600 ] && eventually "every answer is a comfortable tap target" "[...$(q round-stop).querySelectorAll('button')].every(b => b.getBoundingClientRect().height >= 44)" 3
  tap "round-add-note"
  ab fill '[data-testid="round-note"]' "It is in the secret store ($n)" >/dev/null 2>&1 || ko "type a reply in the round of todos"
  eventually "the reply can be sent" "$(q round-send-note)?.disabled === false" 5
  tap "round-send-note"
  eventually "the reply waits a moment, then the round goes on" "$(shows "number$n") === false"
  local got=""
  for _ in $(seq 1 60); do got=$(second inbox 2>/dev/null); [[ "$got" == *"secret store ($n)"* ]] && break; sleep 0.2; done
  contains "the second project's agent gets the words" "$got" "It is in the secret store ($n)"
  contains "and so does the first's" "$(first inbox)" "It is in the secret store ($n)"

  go "/p/$handle/todos"
  eventually "the project's list offers to go through its todos" "$(q todos-go-through) != null"
  tap "todos-go-through"
  eventually "that round is about this project only" "location.search === '?project=$handle' && $(shows "Drop the old API ($n)?") && $(q round-progress)?.textContent.includes('1 of 3')"
  press_or_tap 1 round-todo-go
  eventually "Go ahead answers it and moves on" "$(shows "Choose a colour ($n)")"
  press_or_tap s round-todo-later
  eventually "Later puts it off and moves on" "$(shows "Look at the old site ($n)")"
  press_or_tap x round-todo-not-needed
  eventually "the round ends with a summary" "$(q round-summary-answered)?.textContent.includes('Go ahead') === true && $(q round-summary-snoozed)?.textContent.includes('Comes back in 1 week') === true && $(q round-summary-dismissed)?.textContent.includes('Look at the old site') === true"
  no_sideways_scroll "the summary of the round of todos"
  for _ in $(seq 1 60); do got=$(first inbox 2>/dev/null); [[ "$got" == *"Go ahead."* && "$got" == *"not needed any more"* ]] && break; sleep 0.2; done
  contains "the agent is told to go ahead" "$got" "Go ahead."
  contains "and what is not needed any more" "$got" "not needed any more"
  tap "round-done"
  eventually "Done goes back to the project's todos, where the one put off says so" "location.pathname === '/p/$handle/todos' && $(q todo-later)?.textContent.includes('back in') === true"
  contains "the agent's list says the human put it off" "$(first todo)" "the human put it off"

  # One of two projects taken out of the answer, and an agent that answers while the round runs.
  first todo add "Send the old logo number$n" --for human --why "$WHY" >/dev/null
  second todo add "Send the old logo number$n, please" --for human --why "$WHY" >/dev/null
  local code; code=$(first todo | grep "old logo number$n" | grep -o '(T[0-9]*)' | head -1 | tr -d '()')
  go "/rounds/todos"
  # Skips to the card with these words. At the end of the round it goes through what still waits.
  find_stop() {
    for _ in $(seq 1 60); do
      [ "$(js "$(shows "$1")")" = "true" ] && break
      js "($(q round-skip) ?? $(q round-again))?.click(); true" >/dev/null
      sleep 0.3
    done
  }
  find_stop "old logo number$n"
  eventually "the logo is asked for by two projects" "$(shows 'They ask for the same.') && $(shows "old logo number$n")"
  js "$(q round-stop).querySelector('[role=checkbox][data-project=\"$handle\"]').click(); true" >/dev/null
  eventually "one of them is taken out of the answer" "$(q round-stop)?.querySelector('[role=checkbox][data-project=\"$handle\"]')?.getAttribute('aria-checked') === 'false'"
  press_or_tap d round-todo-done
  for _ in $(seq 1 60); do got=$(second todo --all 2>/dev/null); [[ "$got" == *"DONE"*"old logo number$n"* ]] && break; sleep 0.2; done
  contains "the other project's todo is done" "$got" "old logo number$n"
  contains "the one taken out is not" "$(first todo)" "old logo number$n"
  find_stop "old logo number$n"
  eventually "it comes up as a card of its own" "$(shows "old logo number$n") && $(shows "Pass $n one") && !$(shows 'They ask for the same.')"
  tap "round-add-note"
  ab fill '[data-testid="round-note"]' "Which size ($n)?" >/dev/null 2>&1 || ko "type a question in the round"
  eventually "the question can be sent" "$(q round-send-note)?.disabled === false" 5
  tap "round-send-note"
  for _ in $(seq 1 60); do got=$(first inbox 2>/dev/null); [[ "$got" == *"Which size ($n)?"* ]] && break; sleep 0.2; done
  contains "its agent gets the question" "$got" "Which size ($n)?"
  contains "and answers while the round runs" "$(first todo reply "$code" "The large one ($n)")" "shown to the human"
  find_stop "The large one ($n)"
  eventually "the answer comes back into the same round" "$(shows "The large one ($n)") && $(shows "Which size ($n)?")"
  no_sideways_scroll "an answer that came back"
}
run todo_rounds_flow desktop 1280 900 1
run todo_rounds_flow phone 390 844 2

section "An agent that forgets the board"
QUIET="$WORK/quiet"
mkdir -p "$QUIET/.git"
quiet_turn() { echo '{"hook_event_name":"UserPromptSubmit","session_id":"e2e-quiet","cwd":"'"$QUIET"'"}' | (cd "$QUIET" && "$BIN" hook claude 2>&1); }
(cd "$QUIET" && AIPM_SESSION=claude:e2e-quiet "$BIN" project --name "Quiet" >/dev/null &&
  AIPM_SESSION=claude:e2e-quiet "$BIN" plan -f - >/dev/null <<<'{"title":"Quiet work","items":[{"ref":"M1","title":"Billing webhooks"}]}' &&
  AIPM_SESSION=claude:e2e-quiet "$BIN" item M1 in_progress >/dev/null)
said=""
for _ in 1 2 3 4 5 6 7 8; do said+=$(quiet_turn); done
[ -z "$said" ] && ok "eight turns pass without a word" || ko "eight turns pass without a word" "$said"
contains "then the agent gets one line with the facts" "$(quiet_turn)" "No board update from this session for 8 turns. In progress on the board: Billing webhooks (M1)."
[ -z "$(quiet_turn)" ] && ok "and only once" || ko "and only once"

# TODO.md is the main copy of that list: what the agent writes there shows on the board, what
# the human does on the board arrives in the file, and the file fills a board that lost it.
todo_file_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "TODO.md, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/filed$n" name="Filed $n"
  mkdir -p "$dir/.git"
  filed() { (cd "$dir" && AIPM_SESSION="claude:e2e-filed$n" "$BIN" "$@"); }
  trow() { echo "$(q "todo-$1")"; }
  filed project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  go "/p/$handle/todos"
  eventually "the empty tab says where the list is kept" "$(q todos-empty)?.textContent.includes('TODO.md') === true"
  no_sideways_scroll "the empty todos tab"
  printf '# TODO\n\nKept in the repository.\n\n## For the human\n\n- [ ] Approve the budget\n  Why: only you can sign for it, and the order of the new server waits on it.\n\n## For agents\n\n- [ ] Make CI faster\n  It takes 20 minutes.\n- [ ] Write the guide\n' >"$dir/TODO.md"
  contains "the agent mirrors its TODO.md" "$(filed todo sync)" "3 to be done"
  eventually "its todos show without reload, under who they are for" "$(trow T1)?.dataset.owner === 'human' && $(trow T2)?.textContent.includes('Make CI faster') === true && $(trow T2)?.dataset.owner === 'ai'"
  contains "the file has their codes" "$(cat "$dir/TODO.md")" "- [ ] Make CI faster (T2)"

  js "$(trow T2).querySelector('[data-testid=todo-tick]').click(); true" >/dev/null
  eventually "the human ticks one off" "$(trow T2) === null"
  ab fill '[data-testid="todo-title-input"]' "Call the bank" >/dev/null 2>&1 || ko "type a todo"
  eventually "the add button wakes up for it" "$(q todo-add)?.disabled === false" 5
  tap "todo-add"
  eventually "and adds one" "$(trow T4)?.textContent.includes('Call the bank') === true"
  js "$(trow T3).querySelector('[data-testid=todo-edit]').click(); true" >/dev/null
  eventually "and opens one to reword it" "$(trow T3)?.querySelector('[data-testid=todo-edit-title]') != null"
  ab fill "[data-testid=\"todo-T3\"] [data-testid=\"todo-edit-title\"]" "Write the guide for admins" >/dev/null 2>&1 || ko "retitle a todo"
  js "$(trow T3).querySelector('[data-testid=todo-save]').click(); true" >/dev/null
  eventually "the new words show" "$(trow T3)?.textContent.includes('Write the guide for admins') === true"

  local out; out=$(filed todo sync)
  contains "the next sync tells the agent what the human reworded" "$out" "Write the guide for admins (T3)"
  contains "the box is crossed in the file" "$(cat "$dir/TODO.md")" "- [x] Make CI faster (T2)"
  contains "the human's new todo is in the file, under their heading" "$(grep -A5 '## For the human' "$dir/TODO.md" | tr '\n' '|')" "- [ ] Approve the budget (T1)|  Why: only you can sign for it, and the order of the new server waits on it.|- [ ] Call the bank (T4)|"
  contains "AIPM leaves the words of the file alone" "$(cat "$dir/TODO.md")" "- [ ] Write the guide (T3)"
  eventually "and the board keeps the human's words" "$(trow T3)?.textContent.includes('Write the guide for admins') === true && $(trow T2) === null"

  # A server that lost everything: the same folder, registered anew.
  (cd "$dir" && AIPM_SESSION="claude:e2e-filed$n" "$BIN" project --new --name "$name again" >/dev/null)
  handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  contains "a sync fills an empty board from the file" "$(filed todo sync)" "3 to be done"
  go "/p/$handle/todos"
  eventually "with the same codes" "$(trow T1)?.textContent.includes('Approve the budget') === true && $(trow T4)?.textContent.includes('Call the bank') === true && $(trow T3) != null"
  no_sideways_scroll "a board filled from the file"
}

run todo_file_flow desktop 1280 900 1
run todo_file_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# A project is its id in AIPM.conf: it survives a move and a rename, and its place follows.
identity_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A project that moves, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/wander$n" moved="$WORK/elsewhere$n/renamed$n" name="Wander $n"
  mkdir -p "$dir/.git/" "$dir/src" "$WORK/elsewhere$n"
  wander() { local at=$1; shift; (cd "$at" && AIPM_SESSION="claude:e2e-wander$n" "$BIN" "$@"); }
  contains "registering writes AIPM.conf" "$(wander "$dir" project --name "$name")" "Wrote AIPM.conf"
  check "AIPM.conf names the project by its id" grep -q '^project = prj_' "$dir/AIPM.conf"
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")

  go "/p/$handle"
  eventually "the project page shows where it lives" "$(q proj-location)?.textContent.trim().endsWith('/wander$n') === true"
  mv "$dir/src" "$dir/web" && mv "$dir" "$moved"
  contains "after a move and a rename the agent still finds its project, below the root too" "$(wander "$moved/web" status)" "$name ($handle)"
  local out; out=$(wander "$moved" project)
  contains "registering again moves the project and says from where" "$out" "Moved here from"
  eventually "the page shows the new place without reload" "$(q proj-location)?.textContent.trim().endsWith('/renamed$n') === true"
  contains "there is still one project of that name" "$(seen "projects" | grep -o "\"name\":\"$name\"" | wc -l | tr -d ' ')" "1"
  go "/p/$handle/activity"
  eventually "the activity says where it moved from and to" "[...document.querySelectorAll('[data-testid=activity-row]')].some(e => e.textContent.includes('moved from') && e.textContent.includes('renamed$n'))"
  no_sideways_scroll "activity after a move"

  # The human gives it another name on its page. Only the name changes: the address, the id
  # and everything that points at the project stay.
  local title="document.querySelector('[data-testid=proj-header] h1')?.textContent" id; id=$(sed -n 's/^project = //p' "$moved/AIPM.conf")
  go "/p/$handle"
  eventually "the project page offers to rename it" "$(q proj-rename)?.getAttribute('aria-label') === 'Rename $name'"
  [ "$width" -lt 600 ] && eventually "the rename button is a comfortable tap target" "$(q proj-rename).getBoundingClientRect().height >= 44 && $(q proj-rename).getBoundingClientRect().width >= 44" 3
  tap "proj-rename"
  eventually "the name becomes a field that has the keyboard" "document.activeElement === $(q proj-name-field) && $(q proj-name-field).value === '$name'"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[$(q proj-name-field), $(q proj-name-save), $(q proj-name-cancel)].every(e => e.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "renaming a project"
  ab fill '[data-testid="proj-name-field"]' "Never mind" >/dev/null 2>&1 || ko "type a name"
  ab press Escape >/dev/null 2>&1
  eventually "Escape leaves the name alone" "$(q proj-name-field) === null && $title === '$name'"
  tap "proj-rename"
  ab fill '[data-testid="proj-name-field"]' "Home again $n" >/dev/null 2>&1 || ko "type a new name"
  tap "proj-name-save"
  eventually "the page shows the new name" "$(q proj-name-field) === null && $title === 'Home again $n'"
  contains "the agent finds it by its id, under the new name and the same handle" "$(wander "$moved" status)" "Home again $n ($handle)"
  check "the id in AIPM.conf still names it" test "$(seen "projects/$id" | json handle)" = "$handle"
  go "/"
  eventually "home shows the new name" "$(q "project-$handle")?.textContent.includes('Home again $n') === true"
  go "/p/$handle/activity"
  eventually "the activity says what it was called before" "[...document.querySelectorAll('[data-testid=activity-row]')].some(e => e.textContent.includes('$name') && e.textContent.includes('Home again $n'))"
}

run identity_flow desktop 1280 900 1
run identity_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Standing answers: the human lets routine questions answer themselves, and every such
# answer is marked as automatic.
standing_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Standing answers, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/standing$n"
  mkdir -p "$dir/.git"
  sa() { (cd "$dir" && AIPM_SESSION="claude:e2e-standing$n" "$BIN" "$@"); }
  sa project --name "Routine $n" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  contains "an agent cannot set a standing answer" "$(curl -s -o /dev/null -w '%{http_code}' -X PATCH "$URL/api/v1/projects/$handle" \
    -H 'content-type: application/json' -H "X-AIPM-Session: claude:e2e-standing$n" -d '{"standing_answer":{"enabled":true,"after_minutes":0}}')" "403"

  go "/p/$handle"
  eventually "the project page is ready" "$(q proj-menu) != null"
  tap "proj-menu"
  eventually "the project menu offers the standing answer" "$(q proj-standing-10) != null" 5
  [ "$width" -lt 600 ] && eventually "its choices are comfortable tap targets" "[...document.querySelectorAll('[data-testid^=proj-standing-]')].every(e => e.getBoundingClientRect().height >= 44)" 3
  tap "proj-standing-10"
  eventually "the header says the project has a standing answer" "$(q proj-standing)?.textContent.includes('after 10 minutes') === true"
  contains "status tells the agent about the rule" "$(sa status)" "standing answer: questions that do not block work"
  contains "the asking agent learns the rule takes its recommendation in time" \
    "$(sa ask "Rename the field ($n)?" --non-blocking --option keep=Keep --option rename=Rename --recommend keep)" "standing answer takes your recommendation"
  go "/p/$handle/decisions"
  eventually "the open question says when the rule will take it" "$(q dc-auto-at)?.textContent.includes('unless you answer first') === true"
  no_sideways_scroll "questions with a standing answer"

  eventually "the project menu is there on the questions tab too" "$(q proj-menu) != null"
  tap "proj-menu"
  eventually "the menu shows the rule chosen" "$(q proj-standing-10)?.dataset.active === 'true'" 5
  tap "proj-standing-0"   # at once: the open question is due now
  eventually "the rule answers it without reload, and says so" "$(q dc-auto-answered) != null && $(q dc-answer)?.textContent === 'Your standing answer took: Keep'" 30
  contains "an agent asking now gets the answer at once" \
    "$(sa ask "Keep the old name ($n)?" --non-blocking --option keep=Keep --option rename=Rename --recommend keep)" "answered at once by the human's standing answer: Keep"
  contains "a question that blocks work still waits for the human" \
    "$(sa ask "Drop the table ($n)?" --option keep=Keep --option drop=Drop --recommend drop)" "The human answers at"
  contains "the agent is told the human did not type it" "$(sa inbox)" "not typed by the human"
  go "/"
  eventually "the catch-up names what the standing answer took" "$(q "catchup-line-$handle")?.textContent.includes('your standing answer took Keep') === true" 10
  go "/p/$handle"
  eventually "the project page is ready again" "$(q proj-menu) != null"
  tap "proj-menu"
  eventually "the menu offers to switch it off" "$(q proj-standing-off) != null" 5
  tap "proj-standing-off"
  eventually "switched off, the pill goes" "$(q proj-header) != null && $(q proj-standing) === null"
}

run standing_flow desktop 1280 900 1
run standing_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Questions that are not answered on the board: the human said it in the chat, or nobody needs
# it any more. Both sides can close them, and the agent's hook reminds it to.
closing_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Questions answered in the chat, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/closing$n" name="Closing $n" out
  mkdir -p "$dir/.git"
  desk() { (cd "$dir" && AIPM_SESSION="claude:e2e-closing$n" "$BIN" "$@"); }
  agent_hook() { echo "{\"hook_event_name\":\"$1\",\"session_id\":\"e2e-closing$n\",\"cwd\":\"$dir\"}" | (cd "$dir" && "$BIN" hook claude 2>&1); }
  desk project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  card() { echo "document.querySelector('[data-testid=decision-$1][data-project=\"$handle\"]')"; }
  # press <code> <part of the card>: a button of this project's card, as other projects may ask too.
  press() {
    eventually "$3" "(b => { document.querySelectorAll('[data-press]').forEach(e => e.removeAttribute('data-press')); if (!b || b.disabled) return false;
      b.setAttribute('data-press', ''); b.scrollIntoView({ block: 'center' }); return true })($(card "$1")?.querySelector('[data-testid=$2]'))" 5
    ab click '[data-press]' >/dev/null 2>&1 || ko "press $2 of $1"
  }
  desk plan -f - >/dev/null <<'JSON'
{"title":"Buy a few names","items":[{"ref":"M1","title":"Safe ground"},{"ref":"M2","title":"Dry run"}]}
JSON
  agent_hook SessionStart >/dev/null
  desk item M1 in_progress >/dev/null
  desk ask "Which name for the agent?" --item M1 --option "magpie=Magpie" --option "truffle=Truffle" >/dev/null
  desk ask "A limit per day?" --option "day=Per day" --option "total=In total" >/dev/null
  desk ask "Which colour?" >/dev/null
  desk ask "Which font?" >/dev/null
  desk ask "Which size?" >/dev/null

  go "/"
  eventually "the questions wait on home" "$(card D1) != null && $(card D5) != null"
  press D1 dismiss-menu "a question has a Dismiss menu"
  eventually "it offers the chat, no need, and all of them" "['dismiss-in_chat', 'dismiss-not_needed', 'dismiss-all'].every(id => document.querySelector('[data-testid=' + id + ']')?.getClientRects().length > 0)" 5
  eventually "the menu fits on the screen" "(r => r.left >= 0 && r.right <= innerWidth)(document.querySelector('[data-testid=dismiss-all]').closest('[role=menu]').getBoundingClientRect())" 5
  [ "$width" -lt 600 ] && eventually "its entries are comfortable tap targets" "[...document.querySelectorAll('[data-testid^=dismiss-]')].filter(e => e.getClientRects().length > 0 && e.closest('[role=menu]')).every(e => e.getBoundingClientRect().height >= 44)" 3
  ab screenshot "$ART/dismiss-menu-$label.png" >/dev/null 2>&1
  tap "dismiss-in_chat"
  eventually "a question answered in the chat leaves Needs you" "$(card D1) === null && $(card D2) != null"
  no_sideways_scroll "home with questions to close"
  contains "the work it held up goes on" "$(desk status)" "working] Safe ground (M1)"
  out=$(agent_hook UserPromptSubmit)
  contains "the agent hears that the answer is in the chat" "$out" "they already answered it in the chat"
  contains "and is reminded of the questions still open" "$out" "Still waiting on the human on the board: D2"
  contains "it records what the human said" "$(desk close D1 --answer "magpie")" "Answer from the chat: Magpie"

  # The agent closes one by itself: the card goes without a reload.
  desk close D2 --answer "per day, at most 300 a week" >/dev/null
  eventually "a question the agent closes leaves the screen by itself" "$(card D2) === null && $(card D3) != null"
  desk close D3 --not-needed >/dev/null
  eventually "so does one it takes back" "$(card D3) === null && $(card D4) != null"

  go "/p/$handle/decisions"
  eventually "the history says where the answer came from" "$(card D1)?.querySelector('[data-testid=dc-chat-answered]') != null && $(card D1)?.querySelector('[data-testid=dc-answer]')?.textContent.includes('Magpie') === true"
  eventually "and keeps the human's own words" "$(card D2)?.querySelector('[data-testid=dc-answer]')?.textContent.includes('per day, at most 300 a week') === true"
  press D4 dismiss-menu "the same menu is on the project's page"
  tap "dismiss-all"
  eventually "all open questions are closed in one go" "$(q decisions-open)?.textContent.includes('Nothing is waiting on you') === true && $(card D5)?.dataset.status === 'dismissed'"
  toasts_gone "the confirmation"
  no_sideways_scroll "closed questions"
  ab screenshot "$ART/dismissed-$label.png" >/dev/null 2>&1

  # Second thoughts: a question that was dismissed still takes an answer.
  press D5 dc-answer-after-all "a dismissed question can be answered after all"
  eventually "the form is there again" "$(card D5)?.querySelector('[data-testid=answer-text]') != null" 5
  ab fill '[data-testid="answer-text"]' "Sixteen ($n)" >/dev/null 2>&1 || ko "type the late answer"
  eventually "it can be sent" "$(q answer-submit)?.disabled === false" 5
  tap "answer-submit"
  eventually "and it counts as answered" "$(card D5)?.dataset.status === 'answered'"
  contains "the agent receives the late answer" "$(desk inbox)" "Sixteen ($n)"

  # In rounds it is one key.
  desk ask "One more thing ($n)?" >/dev/null
  go "/rounds"
  eventually "a round starts" "$(q round-stop) != null"
  for _ in 1 2 3 4 5 6 7 8; do # older questions of other projects come first
    [ "$(js "$(q round-stop)?.textContent.includes('One more thing ($n)?') === true")" = "true" ] && break
    tap "round-skip"; sleep 0.3
  done
  eventually "the question is a stop of the round" "$(q round-stop)?.textContent.includes('One more thing ($n)?') === true"
  no_sideways_scroll "rounds with the buttons to close a question"
  if [ "$width" -ge 600 ]; then ab press c >/dev/null 2>&1; else
    eventually "the buttons to close are comfortable tap targets" "['round-in-chat', 'round-not-needed'].every(id => document.querySelector('[data-testid=' + id + ']')?.getBoundingClientRect().height >= 44)" 3
    tap "round-in-chat"
  fi
  eventually "closing it ends the round or goes on" "$(q round-stop)?.textContent.includes('One more thing ($n)?') !== true"
  go "/p/$handle/decisions"
  eventually "and the question is closed" "$(card D6)?.dataset.status === 'dismissed'"
}

run closing_flow desktop 1280 900 1
run closing_flow phone 360 740 2

# ---------------------------------------------------------------------------------------
# Send-off: before leaving, the human sees what will stop each agent, fixes it in place and
# lines one instruction up in the projects they tick. The agents' hooks go through the real
# hook pipe; nothing is woken for real (that would start an agent), only asked about.
sendoff_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Send-off, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dirs=() handles=() x
  for x in a b c e; do
    local dir="$WORK/leaving-$x$n"
    mkdir -p "$dir/.git"
    (cd "$dir" && AIPM_SESSION="claude:e2e-so-$x$n" "$BIN" project --name "Leaving $x $n" >/dev/null)
    (cd "$dir" && AIPM_SESSION="claude:e2e-so-$x$n" "$BIN" plan -f - >/dev/null) <<JSON
{"title":"Release $n","items":[{"ref":"M1","title":"Release notes"},{"ref":"M2","title":"Tag the release"}]}
JSON
    dirs+=("$dir"); handles+=("$(sed -n 's/^handle = //p' "$dir/AIPM.conf")")
  done
  local A=${handles[0]} B=${handles[1]} C=${handles[2]} E=${handles[3]}
  so_hook() { echo "{\"hook_event_name\":\"$2\",\"session_id\":\"e2e-so-$1$n\",\"cwd\":\"$WORK/leaving-$1$n\"}" | (cd "$WORK/leaving-$1$n" && "$BIN" hook claude "${@:3}" 2>&1); }
  row() { echo "document.querySelector('[data-testid=sendoff-row][data-project=\"$1\"]')"; }
  tap_row() { ab click "[data-testid=\"sendoff-row\"][data-project=\"$1\"] $2" >/dev/null 2>&1 || ko "tap $2 in the row of $1" "$(ab click "[data-testid=\"sendoff-row\"][data-project=\"$1\"] $2" 2>&1 | tail -1)"; }

  so_hook a UserPromptSubmit >/dev/null                                    # A works, nothing lined up
  so_hook b SessionStart >/dev/null; so_hook b Stop >/dev/null              # B is idle...
  (so_hook b Stop --wait >"$WORK/sendoff-wake-$n.out"; echo $? >"$WORK/sendoff-wake-$n.code") &   # ...and parked
  (cd "${dirs[2]}" && AIPM_SESSION="claude:e2e-so-c$n" "$BIN" ask "Ship the release on Friday ($n)?" --item M2 \
    --option go="Ship it" --option wait="Wait a week" --recommend go >/dev/null)                    # C waits for an answer
  so_hook e SessionStart >/dev/null; so_hook e SessionEnd >/dev/null       # E's session has ended

  contains "an agent cannot send off" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$URL/api/v1/sendoff" \
    -H 'content-type: application/json' -H "X-AIPM-Session: claude:e2e-so-a$n" -d "{\"body\":\"x\",\"projects\":[\"$A\"]}")" "403"

  go "/"
  eventually "home offers the send-off" "$(q heading-out) != null"
  if [ "$width" -ge 600 ]; then
    ab press l >/dev/null 2>&1
    eventually "the key L opens it" "location.pathname === '/sendoff'"
  else
    tap "heading-out"
    eventually "the Heading out button opens it" "location.pathname === '/sendoff'"
  fi
  eventually "each agent's outlook is on its row" "$(row "$A")?.dataset.outlook === 'stops' && $(row "$B")?.dataset.outlook === 'idle' && \
    $(row "$C")?.dataset.outlook === 'stuck' && $(row "$E")?.dataset.outlook === 'nobody'" 15
  eventually "problems come first: the stuck agent before the one that stops" "(() => { const r = [...document.querySelectorAll('[data-testid=sendoff-row]')].map(e => e.dataset.project);
    return r.indexOf('$C') < r.indexOf('$E') && r.indexOf('$E') < r.indexOf('$A') && r.indexOf('$A') < r.indexOf('$B'); })()"
  eventually "a row says why in words" "$(row "$C").querySelector('[data-testid=sendoff-line]')?.textContent.includes('Ship the release on Friday ($n)?') === true"
  no_sideways_scroll "send-off"
  [ "$width" -lt 600 ] && eventually "ticks and fixes are comfortable tap targets" \
    "[...document.querySelectorAll('[data-testid=sendoff-row] [role=checkbox], [data-testid=sendoff-row] button')].every(b => b.getBoundingClientRect().height >= 44)" 3

  # Fix in place: answer the question that blocks C right in its row.
  tap_row "$C" '[data-testid="sendoff-answer"]'
  eventually "the question opens in its row" "$(row "$C").querySelector('[data-testid=answer-form]') != null" 5
  tap_row "$C" '[data-testid="option-go"]'
  tap_row "$C" '[data-testid="answer-submit"]'
  eventually "answered, C is no longer stuck, without reload" "$(row "$C")?.dataset.outlook !== 'stuck'" 10
  contains "the answer reached C's agent" "$(cd "${dirs[2]}" && AIPM_SESSION="claude:e2e-so-c$n" "$BIN" inbox)" "Ship it"
  toasts_gone "the Answer sent notification"

  # Waking asks first; cancelled, nothing is started.
  tap_row "$E" '[data-testid="sendoff-wake"]'
  eventually "waking asks first" "$(q confirm-dialog) != null" 5
  tap "confirm-cancel"
  eventually "cancelled, the question goes away" "$(q confirm-dialog) === null" 5
  contains "and nothing was woken" "$(seen "events?project=$E")" '"type":"session.ended"'
  case "$(seen "events?project=$E")" in *session.wake*) ko "a cancelled wake starts nothing" ;; *) ok "a cancelled wake starts nothing" ;; esac

  # One instruction for A and B.
  tap_row "$A" '[role="checkbox"]'
  tap_row "$B" '[data-testid="sendoff-tick-fix"]'
  eventually "each ticked row says what it would do" "$(row "$A").querySelector('[data-testid=sendoff-preview]')?.textContent === 'Gets it when this turn ends' && \
    $(row "$B").querySelector('[data-testid=sendoff-preview]')?.textContent === 'Gets it now'"
  if [ "$(js "$(q sendoff-chip) != null")" = "true" ]; then
    tap "sendoff-chip"
    eventually "an earlier instruction is copied into the box on a tap" "$(q sendoff-text)?.value === $(q sendoff-chip)?.title" 5
  fi
  ab fill '[data-testid="sendoff-text"]' "Write the release notes ($n)" >/dev/null 2>&1 || ko "type the instruction"
  eventually "the button says how many get it, and how many now" "$(q sendoff-send)?.textContent === 'Line it up in 2 projects (1 gets it now)' && $(q sendoff-send)?.disabled === false" 5
  tap "sendoff-catchup"
  not_covered "sendoff-send"
  tap "sendoff-send"
  eventually "the result says what happened in each project" "$(q sendoff-result) != null && \
    document.querySelector('[data-testid=sendoff-result-line][data-project=\"$B\"]')?.dataset.delivery === 'now' && \
    document.querySelector('[data-testid=sendoff-result-line][data-project=\"$A\"]')?.dataset.delivery === 'turn_end'" 10
  eventually "and that the catch-up starts from now" "$(q sendoff-result)?.textContent.includes('The catch-up starts from now') === true"
  for _ in $(seq 1 60); do [ -f "$WORK/sendoff-wake-$n.code" ] && break; sleep 0.2; done
  contains "the parked agent wakes with exactly what was typed" "$(cat "$WORK/sendoff-wake-$n.out" 2>/dev/null)" "Write the release notes ($n)"
  local out; out=$(so_hook a Stop)
  contains "the working agent gets it when its turn ends" "$out" "Write the release notes ($n)"
  contains "the send-off is one record in the activity" "$(seen "events?limit=50")" "Send-off: lined up in 2 projects: Write the release notes ($n)"
  [ "$(audit_count '"method":"POST","ms":[0-9]+,"path":"/api/v1/sendoff"')" -ge "$n" ] && ok "the send-off is in the audit log" || ko "the send-off is in the audit log"

  tap "sendoff-again"
  eventually "send another starts empty" "$(q sendoff-text)?.value === '' && $(q sendoff-result) === null" 5
}

run sendoff_flow desktop 1280 900 1
run sendoff_flow phone 390 844 2

# A module that waits on the human without a question says what for, and the human answers it
# where it waits: on the roadmap, on Home and in the rounds. The agent hears of every answer, and
# only the agent moves the item on.
waiting_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Waiting on you, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/site$n" name="Site $n"
  mkdir -p "$dir/.git"
  site() { (cd "$dir" && AIPM_SESSION="claude:e2e-site$n" "$BIN" "$@"); }
  card() { echo "[...document.querySelectorAll('[data-testid=waiting-item]')].find(c => c.dataset.project === '$handle' && c.dataset.item === '$1')"; }
  site project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  site plan -f - >/dev/null <<JSON
{"title":"Partner site","items":[{"ref":"M1","title":"Your look through the site ($n)"},{"ref":"M2","title":"Launch day ($n)"}]}
JSON
  site todo add "Look through the site on your phone ($n)" --for human --why "$WHY" >/dev/null
  contains "an agent that waits on the human without saying what for is told so" "$(site item M2 waiting_decision -m "Pick the day")" "Nothing on the board says what the human should do for Launch day ($n) (M2)"
  local out; out=$(site item M1 waiting_decision -m "Waiting for your look (T1)")
  case "$out" in *"Nothing on the board"*) ko "a wait that names the human's todo says enough" "$out" ;; *) ok "a wait that names the human's todo says enough" ;; esac

  go "/p/$handle"
  eventually "the roadmap lists the todo under the item that waits on it" "$(q item-M1)?.querySelector('[data-testid=waits-todo-T1]')?.textContent.includes('Look through the site on your phone ($n)') === true"
  eventually "and offers a reply on both" "$(q item-M1)?.querySelector('[data-testid=waits-reply]') != null && $(q item-M2)?.querySelector('[data-testid=waits-reply]') != null"
  no_sideways_scroll "a roadmap with work that waits on you"
  [ "$width" -lt 600 ] && eventually "its tick and reply are comfortable tap targets" "[...document.querySelectorAll('[data-testid=waits-todo-tick], [data-testid=waits-reply]')].every(b => b.getBoundingClientRect().height >= 44)" 3

  js "$(q item-M2).querySelector('[data-testid=waits-reply]').click(); true" >/dev/null
  eventually "the reply opens under the item, without asking what it is about" "$(q item-M2)?.querySelector('[data-testid=waits-reply-box] [data-testid=note-text]') != null && $(q item-M2).querySelector('[data-testid=note-item]') === null"
  ab fill '[data-testid="item-M2"] [data-testid="note-text"]' "Thursday the 7th ($n)" >/dev/null 2>&1 || ko "type a reply"
  eventually "it can be sent" "$(q item-M2)?.querySelector('[data-testid=note-send]')?.disabled === false" 5
  js "$(q item-M2).querySelector('[data-testid=note-send]').click(); true" >/dev/null
  eventually "the row says the human replied" "$(q item-M2)?.querySelector('[data-testid=waits-replied]')?.textContent.includes('You replied') === true"
  out=$(site inbox)
  contains "the agent gets the reply as a note about the item" "$out" "about Launch day ($n) (M2)"
  contains "in the human's words" "$out" "Thursday the 7th ($n)"

  go "/"
  eventually "Home lists what still waits on the human" "$(card M1) !== undefined && $(card M1).textContent.includes('Your look through the site ($n)')"
  eventually "but not what they replied to" "$(card M2) === undefined"
  eventually "the bar counts it among what needs the human" "$(q needs-you-count)?.title.includes('module or phase') === true"
  no_sideways_scroll "home with work that waits on you"
  js "$(card M1).querySelector('[data-testid=waits-todo-tick]').click(); true" >/dev/null
  eventually "ticked off on Home, it leaves the list" "$(card M1) === undefined"
  eventually "and a notice there offers to take the tick back" "(t => t != null && t.textContent.includes('Look through the site on your phone ($n) (T1)') && $(q toast-action)?.textContent === 'Undo')($(q toast))"
  out=$(site inbox)
  contains "the agent is told what the human ticked off" "$out" "ticked off their todo \"Look through the site on your phone ($n)\" (T1)"
  contains "and which item waited on it" "$out" "Your look through the site ($n) (M1) waits on it"
  contains "the item keeps the status the agent gave it" "$(site status)" "[waiting on you] Your look through the site ($n) (M1)"

  site item M2 -m "Thursday is taken; would Friday do? ($n)" >/dev/null
  go "/rounds"
  # Other projects may have stops before it: skip them.
  eventually "the rounds come to the item the agent wrote to again" "(() => { const s = $(q round-stop); if (!s) return false; if (s.dataset.kind === 'waiting' && s.textContent.includes('Launch day ($n)')) return true; $(q round-skip)?.click(); return false; })()" 30
  eventually "with what the agent wrote" "$(q round-stop)?.textContent.includes('would Friday do? ($n)') === true"
  js "$(q round-add-note).click(); true" >/dev/null
  eventually "a reply can be written there" "$(q round-note) != null"
  ab fill '[data-testid="round-note"]' "Friday works ($n)" >/dev/null 2>&1 || ko "type a reply in the rounds"
  js "$(q round-send-note).click(); true" >/dev/null
  # The rounds send it after the moment in which it can be taken back.
  out=""; for _ in $(seq 1 60); do out=$(site inbox 2>&1); case "$out" in *"Friday works ($n)"*) break ;; esac; sleep 0.2; done
  contains "the reply from the rounds reaches the agent, about the item" "$out" "about Launch day ($n) (M2)"

  site item M1 in_progress -m "On it" >/dev/null
  site item M2 done -m "Friday it is" >/dev/null
  go "/"
  eventually "once the agent moves on, nothing of it waits on the human" "$(card M1) === undefined && $(card M2) === undefined"
}

run waiting_flow desktop 1280 900 1
run waiting_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# A reference to a module or phase, copied from its row of the roadmap, to name it in the chat.
copyref_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "A reference for the chat, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/copyref$n" name="Copy $n"
  mkdir -p "$dir/.git"
  shop() { (cd "$dir" && AIPM_SESSION="claude:e2e-copyref$n" "$BIN" "$@"); }
  shop project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  shop plan -f - >/dev/null <<JSON
{"title":"Shop launch ($n)","items":[{"ref":"M1","title":"Payments ($n)","children":[{"ref":"P1","title":"Card form"},{"ref":"P2","title":"Retry logic ($n)"}]},{"ref":"M2","title":"Shipping"}]}
JSON
  shop item M1/P2 in_progress -m "Started" >/dev/null
  # A second plan with the same refs becomes the current one; the reference still names the first.
  shop plan -f - >/dev/null <<JSON
{"title":"After the launch ($n)","items":[{"ref":"M1","title":"Feedback ($n)","children":[{"ref":"P2","title":"Survey ($n)"}]}]}
JSON
  shop item M1/P2 in_progress -m "Asking" --plan PL2 >/dev/null
  local reference="Retry logic ($n) (P2) of Payments ($n) (M1), AIPM $handle/PL1/M1/P2"
  # copied: what the page last handed to the clipboard, by either of its two ways. Browsers do not
  # let a test read the clipboard itself.
  local spy="(() => { if (window.__aipmSpy) return true; window.__aipmSpy = true;
    const c = navigator.clipboard; if (c) { const w = c.writeText.bind(c); c.writeText = t => { window.__aipmCopied = t; return w(t) } }
    const e = document.execCommand.bind(document);
    document.execCommand = (cmd, ...a) => { if (cmd === 'copy') window.__aipmCopied = document.activeElement?.value; return e(cmd, ...a) };
    return true })()"
  # tap_copy <path>: the copy button of that row, as a finger does: in the middle of the screen, clear
  # of the bar at the bottom of a phone and of the toast of the copy before.
  tap_copy() {
    js "$(q "item-$1").querySelector('[data-testid=copy-ref]').scrollIntoView({ block: 'center' }); true" >/dev/null
    local why; why=$(ab click "[data-testid=\"item-$1\"] [data-testid=\"copy-ref\"]" 2>&1) || ko "press the copy button of $1" "$(echo "$why" | tail -1)"
  }

  go "/p/$handle?plan=PL1"
  eventually "the roadmap of the first plan is open" "$(q item-M1/P2)?.textContent.includes('Retry logic ($n)') === true"
  eventually "every row has a button that copies a reference to it" "(r => r.length === 4 && r.every(row => row.querySelectorAll('[data-testid=copy-ref]').length === 1))([...$(q roadmap).querySelectorAll('[data-testid^=item-]')])"
  eventually "the button says what it copies" "$(q item-M1/P2)?.querySelector('[data-testid=copy-ref]')?.getAttribute('aria-label') === 'Copy a reference to Retry logic ($n) (P2) for the chat'"
  no_sideways_scroll "a roadmap with copy buttons"
  js "$spy" >/dev/null
  [ "$width" -lt 600 ] && eventually "they are comfortable tap targets" "[...document.querySelectorAll('[data-testid=copy-ref]')].every(b => { const r = b.getBoundingClientRect(); return r.height >= 44 && r.width >= 44 })" 3

  tap_copy M1
  eventually "the module's reference is copied" "$(q item-M1)?.querySelector('[data-testid=copy-ref]')?.dataset.copied === 'true' && window.__aipmCopied === 'Payments ($n) (M1), AIPM $handle/PL1/M1'"
  eventually "and the module stays open" "$(q item-M1)?.querySelector('[data-testid=row-toggle]')?.getAttribute('aria-expanded') === 'true' && $(q item-M1/P2) != null"
  tap_copy M1/P2
  eventually "the phase's reference is copied: titles first, then the address" "$(q item-M1/P2)?.querySelector('[data-testid=copy-ref]')?.dataset.copied === 'true' && window.__aipmCopied === '$reference'"
  eventually "and the toast shows it" "[...document.querySelectorAll('[data-testid=toast]')].some(t => t.textContent.includes('Reference copied') && t.textContent.includes('$reference'))"

  js "$(q note-toggle).click(); true" >/dev/null
  eventually "a box to write in opens" "$(q note-text) != null"
  if [ "$(uname)" = Darwin ]; then
    # On a Mac a key press sent by a test does not paste (Cmd+V goes through the browser's menu),
    # so the reference is typed in.
    ab fill '[data-testid="note-text"]' "$reference" >/dev/null 2>&1 || ko "type the reference into the box"
    eventually "the reference is in the box" "$(q note-text)?.value === '$reference'"
  else
    ab click '[data-testid="note-text"]' >/dev/null 2>&1 || ko "click into the box"
    ab press Control+v >/dev/null 2>&1 || ko "paste"
    eventually "what the clipboard gives back is the reference" "$(q note-text)?.value === '$reference'"
  fi
  eventually "it can be sent" "$(q note-send)?.disabled === false" 5
  js "$(q note-send).click(); true" >/dev/null
  local out=""; for _ in $(seq 1 30); do out=$(shop inbox 2>&1); case "$out" in *"$handle/PL1/M1/P2"*) break ;; esac; sleep 0.2; done
  contains "the agent gets it as the human pasted it" "$out" "$reference"
  out=$(shop resolve "$reference")
  case "$out" in
  "$handle/PL1/M1/P2  Retry logic ($n)"*) ok "the agent's lookup finds that phase first, in the plan that is not the current one" ;;
  *) ko "the agent's lookup finds that phase first, in the plan that is not the current one" "$(echo "$out" | head -3)" ;;
  esac
}

run copyref_flow desktop 1280 900 1
run copyref_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Finished plans: the plan picker shows at a glance what is completed, abandoned or archived. An
# agent archives a finished plan once it is no longer relevant (it is asked 14 days after; the Go
# tests move that clock), and the human can archive and restore one beside the picker.
plans_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Finished plans, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/plans$n" name="Plans $n"
  mkdir -p "$dir/.git"
  shop() { (cd "$dir" && AIPM_SESSION="claude:e2e-plans$n" "$BIN" "$@"); }
  shop project --name "$name" >/dev/null
  local handle; handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  shop plan -f - >/dev/null <<JSON
{"title":"Launch ($n)","items":[{"ref":"M1","title":"Payments"},{"ref":"M2","title":"Shipping"}]}
JSON
  shop item M1 done >/dev/null
  shop item M2 done >/dev/null
  shop plan -f - >/dev/null <<JSON
{"title":"After the launch ($n)","items":[{"ref":"M1","title":"Feedback"},{"ref":"M2","title":"Survey"}]}
JSON
  shop item M1 in_progress --plan PL2 >/dev/null
  shop plan -f - >/dev/null <<JSON
{"title":"Old idea ($n)","status":"abandoned","items":[{"ref":"M1","title":"Something"}]}
JSON

  go "/p/$handle"
  eventually "the roadmap opens the plan in progress" "$(q plan-header)?.dataset.plan === 'PL2'"
  [ "$width" -lt 600 ] && eventually "the plan picker is a comfortable tap target" "$(q plan-select).getBoundingClientRect().height >= 44" 3
  tap plan-select
  eventually "the picker groups the plans: in progress, completed, abandoned" "[...document.querySelectorAll('[data-testid^=plan-select-group-]')].map(g => g.dataset.testid.slice(18)).join() === 'progress,completed,abandoned'"
  eventually "the completed plan has a check mark and says that it is completed" "(o => o?.querySelector('[data-testid=plan-mark]')?.dataset.mark === 'done' && o.textContent.includes('completed') && o.textContent.includes('2/2 modules'))($(q plan-select-option-PL1))"
  eventually "the abandoned one says so" "$(q plan-select-group-abandoned)?.textContent.includes('Old idea ($n)') === true"
  no_sideways_scroll "the open plan picker"
  eventually "the picker has finished opening" "!document.querySelector('[data-starting-style]') && !document.getAnimations().some(a => a.playState === 'running' && a.effect?.getComputedTiming().endTime !== Infinity)"
  ab screenshot "$ART/plans-picker-$label.png" >/dev/null 2>&1
  [ "$width" -lt 600 ] && eventually "its entries are comfortable tap targets" "[...document.querySelectorAll('[data-testid^=plan-select-option-]')].every(o => o.getBoundingClientRect().height >= 44)" 3
  tap plan-select-option-PL1
  eventually "the completed plan opens, and beside the picker it says when it was completed" "$(q plan-header)?.dataset.plan === 'PL1' && $(q plan-state)?.textContent.includes('Completed') === true"

  contains "the agent archives the completed plan" "$(shop plan archive PL1)" "is archived"
  eventually "without reload, it says it is archived, and which agent did it" "$(q plan-state)?.textContent.includes('Archived') === true && $(q plan-state)?.textContent.includes('by Claude') === true"
  [ "$width" -lt 600 ] && eventually "Restore is a comfortable tap target" "$(q plan-restore).getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "an archived plan"
  ab screenshot "$ART/plans-archived-$label.png" >/dev/null 2>&1
  tap plan-restore
  eventually "the human restores it" "$(q plan-state)?.textContent.includes('Completed') === true && $(q plan-archive) != null"
  contains "the agent sees it among the plans again" "$(shop status)" "Launch ($n) (PL1) · done"
  tap plan-archive
  eventually "the human archives it again" "$(q plan-state)?.textContent.includes('Archived') === true && $(q plan-state)?.textContent.includes('by you') === true"
  local out; out=$(shop status)
  contains "the agent's status names it among the archived plans" "$out" "ARCHIVED PLANS"
  case "$out" in *"Payments"*) ko "the agent's status does not list the modules of an archived plan" ;; *) ok "the agent's status does not list the modules of an archived plan" ;; esac
  tap plan-select
  eventually "in the picker it is under Archived" "$(q plan-select-group-archived)?.querySelector('[data-testid=plan-select-option-PL1]') != null"
  ab press Escape >/dev/null 2>&1
  go "/p/$handle"
  eventually "the roadmap does not open an archived plan by itself" "$(q plan-header)?.dataset.plan === 'PL2'"

  shop item M1 done --plan PL2 >/dev/null
  shop item M2 done --plan PL2 >/dev/null
  shop plan archive PL2 >/dev/null
  shop plan archive PL3 >/dev/null
  contains "the agent's status says that every plan is archived" "$(shop status)" "Every plan of this project is archived"
  eventually "with every plan archived, the roadmap says so and offers the picker" "$(q plans-archived)?.textContent.includes('Every plan of this project is archived') === true && $(q plans-archived)?.querySelector('[data-testid=plan-select]') != null"
  no_sideways_scroll "a project whose plans are all archived"
  ab screenshot "$ART/plans-all-archived-$label.png" >/dev/null 2>&1
  tap plan-select
  eventually "all three are under Archived" "$(q plan-select-group-archived)?.querySelectorAll('[data-testid^=plan-select-option-]').length === 3"
  tap plan-select-option-PL2
  eventually "an archived plan still opens when it is chosen" "$(q plan-header)?.dataset.plan === 'PL2' && $(q plan-state)?.textContent.includes('Archived') === true"
  go "/"
  eventually "its card on Home says it has no current plan, and why" "$(q "project-$handle")?.textContent.includes('No current plan: its 3 plans are archived or abandoned.') === true"
}

run plans_flow desktop 1280 900 1
run plans_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Acting on what you find: Tab (the › of a row on a phone) on a module, phase or project in the
# palette tells its agent about exactly that, lines it up, or copies a reference, from any page.
palette_act_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Acting on what you find in the palette, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/act$n" name="Act $n"
  mkdir -p "$dir/.git"
  agent_cli() { (cd "$dir" && AIPM_SESSION="claude:e2e-act$n" "$BIN" "$@"); }
  agent_cli project --name "$name" >/dev/null
  local handle; handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  agent_cli plan -f - >/dev/null <<JSON
{"title":"Shop launch ($n)","items":[{"ref":"M1","title":"Payments ($n)","children":[{"ref":"P1","title":"Card form"},{"ref":"P2","title":"Retry logic ($n)"}]}]}
JSON
  agent_cli item M1/P2 in_progress -m "Started" >/dev/null
  # A second plan with the same refs is the current one: what is sent must still name the first.
  agent_cli plan -f - >/dev/null <<JSON
{"title":"After the launch ($n)","items":[{"ref":"M1","title":"Feedback ($n)","children":[{"ref":"P2","title":"Survey ($n)"}]}]}
JSON
  agent_cli item M1/P2 in_progress -m "Asking" --plan PL2 >/dev/null
  local reference="Retry logic ($n) (P2) of Payments ($n) (M1), AIPM $handle/PL1/M1/P2"
  local spy="(() => { if (window.__aipmSpy) return true; window.__aipmSpy = true;
    const c = navigator.clipboard; if (c) { const w = c.writeText.bind(c); c.writeText = t => { window.__aipmCopied = t; return w(t) } }
    const e = document.execCommand.bind(document);
    document.execCommand = (cmd, ...a) => { if (cmd === 'copy') window.__aipmCopied = document.activeElement?.value; return e(cmd, ...a) };
    return true })()"
  # find_first <text> <title>: type into the palette and wait for the first result to be that title.
  find_first() {
    ab fill '[data-testid="palette-input"]' "$1" >/dev/null 2>&1 || ko "type $1 into the palette"
    eventually "the palette finds $2 first, with actions" "(r => r?.querySelector('[data-title]')?.textContent === '$2' && r.dataset.actions === 'true')(document.querySelector('[data-testid=palette-result]'))" 8
  }
  # act_on: Tab with a keyboard; on a phone the › at the end of the first result.
  act_on() {
    if [ "$width" -lt 600 ]; then
      js "document.querySelectorAll('[data-press]').forEach(e => e.removeAttribute('data-press')); document.querySelector('[data-testid=palette-result] [data-testid=palette-act]')?.setAttribute('data-press', ''); true" >/dev/null
      ab click '[data-press]' >/dev/null 2>&1 || ko "tap the › of the first result"
    else
      ab press Tab >/dev/null 2>&1 || ko "press Tab"
    fi
    eventually "$1" "$(q palette)?.dataset.mode === 'act'" 5
  }
  inbox_has() { # inbox_has <text>: the agent's inbox, once it holds the text
    local out=""; for _ in $(seq 1 30); do out=$(agent_cli inbox 2>&1); case "$out" in *"$1"*) break ;; esac; sleep 0.2; done
    echo "$out"
  }

  local audited; audited=$(audit_count 'said-before')
  go "/"
  eventually "Home is ready" "$(q palette-open) != null || document.querySelector('[data-testid=palette-open]') != null" 6
  open_palette "the palette opens on Home"
  [ "$width" -ge 600 ] && eventually "the hint in the empty search field can be read whole" "(i => { const s = getComputedStyle(i), c = document.createElement('canvas').getContext('2d');
    c.font = [s.fontStyle, s.fontWeight, s.fontSize, s.fontFamily].join(' ');
    return c.measureText(i.placeholder).width <= i.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) })($(q palette-input))" 3
  find_first "$reference" "Retry logic ($n)"
  [ "$width" -lt 600 ] && eventually "the › of a result is a comfortable tap target" "(r => r && r.width >= 44 && r.height >= 44)($(q palette-act)?.getBoundingClientRect())" 3
  eventually "a screen reader has the same way in, beside the list" "(b => !!b && b.textContent.includes('Retry logic ($n)') && !b.closest('[role=listbox]') && b.tabIndex === -1)($(q palette-act-spoken)?.querySelector('button'))" 3
  no_sideways_scroll "the palette with what was found"
  act_on "what can be done to the phase opens, on Home"
  eventually "the bar names it title first, with its plan, which is not the current one, and its project" "(t => t.includes('Retry logic ($n) (P2) of Payments ($n) (M1) in the plan Shop launch ($n) (PL1)') && t.includes('$name ($handle)'))($(q palette-mode)?.textContent ?? '')"
  eventually "nothing was opened" "location.pathname === '/'"
  if [ "$width" -lt 600 ]; then
    eventually "its rows are comfortable tap targets" "[...document.querySelectorAll('[data-testid=palette-result]')].every(e => e.getBoundingClientRect().height >= 44) && $(q palette-back)?.getBoundingClientRect().height >= 44" 3
    no_sideways_scroll "the palette's actions"
  else
    eventually "the keyboard stays in the field" "document.activeElement === $(q palette-input)"
  fi
  pick "tell" "Tell the agent about it"
  eventually "it asks for the note" "$(q palette)?.dataset.mode === 'note'" 5
  pick "Act note $n" "Send: Act note $n"
  eventually "the palette closes after sending" "$(q palette-input) === null" 6
  local out; out=$(inbox_has "Act note $n")
  contains "the agent gets the note, about that phase" "$out" "about Retry logic ($n) (P2)"
  contains "in the human's words" "$out" "Act note $n"
  case "$out" in *"Survey ($n)"*) ko "and not about the item with the same ref in the current plan" "$out" ;; *) ok "and not about the item with the same ref in the current plan" ;; esac
  agent_cli ack $(echo "$out" | grep -o 'msg_[a-z0-9]*') >/dev/null

  open_palette "the palette opens again"
  find_first "$reference" "Retry logic ($n)"
  act_on "the phase's actions open again"
  pick "tell" "Tell the agent about it"
  eventually "it offers what the human said before, this project's first" "(r => r?.dataset.kind === 'said' && r.querySelector('[data-title]')?.textContent === 'Act note $n')(document.querySelector('[data-testid=palette-result]'))" 6
  local before; before=$(seen "projects/$handle/messages" | grep -o '"id":"msg_' | wc -l)
  ab press Enter >/dev/null 2>&1
  eventually "picking it puts it in the field" "$(q palette-input)?.value === 'Act note $n' && $(q palette)?.dataset.mode === 'note'" 5
  check "and sends nothing" test "$(seen "projects/$handle/messages" | grep -o '"id":"msg_' | wc -l)" = "$before"
  eventually "the field's words are what Enter sends" "document.querySelector('[data-testid=palette-result] [data-title]')?.textContent === 'Send: Act note $n'" 5
  sleep 0.7 # a second press right after picking is not taken: the human reads it first
  ab press Enter >/dev/null 2>&1
  eventually "the palette closes after sending again" "$(q palette-input) === null" 6
  out=$(inbox_has "Act note $n")
  contains "the second Enter sends it" "$out" "Act note $n"
  agent_cli ack $(echo "$out" | grep -o 'msg_[a-z0-9]*') >/dev/null

  open_palette "the palette opens to line something up"
  find_first "$reference" "Retry logic ($n)"
  act_on "the phase's actions open for Up next"
  pick "line" "Line it up for when the agent finishes"
  eventually "it asks what to line up" "$(q palette)?.dataset.mode === 'queue'" 5
  pick "Act later $n" "Line it up: Act later $n"
  eventually "the palette closes after lining it up" "$(q palette-input) === null" 6
  # Lined up, or handed over at once when the agent was not working: either way about that phase.
  local lined; lined=$(seen "projects/$handle" | node -e '
    let s = ""; process.stdin.on("data", d => (s += d)).on("end", () => {
      const e = (JSON.parse(s).queue?.entries ?? []).find(e => e.body === process.argv[1]);
      process.stdout.write(e ? `${e.item_path} ${e.item_title}` : "");
    })' "Act later $n")
  if [ -n "$lined" ]; then
    check "it is lined up about that phase, in its plan" test "$lined" = "M1/P2 Retry logic ($n)"
  else
    out=$(inbox_has "Act later $n")
    contains "it was handed over at once, about that phase" "$(echo "$out" | grep -B1 -F "Act later $n" | head -1)" "about Retry logic ($n) (P2)"
  fi

  js "$spy" >/dev/null
  open_palette "the palette opens to copy a reference"
  find_first "$reference" "Retry logic ($n)"
  act_on "the phase's actions open for copying"
  pick "copy" "Copy a reference for the chat"
  eventually "it copies the same reference as the roadmap's button" "window.__aipmCopied === '$reference'" 5
  eventually "the palette closes after copying" "$(q palette-input) === null" 6

  # A while in a step, then back: what the search found is acted on again, not lost to a list
  # that came back empty for a moment; and Back leaves the keyboard in the field.
  open_palette "the palette opens to come back to what it found"
  find_first "$reference" "Retry logic ($n)"
  act_on "what can be done to the phase opens once more"
  sleep 0.5 # longer than the search waits for typing to stop
  ab press Escape >/dev/null 2>&1
  eventually "Escape goes back to what was found" "$(q palette)?.dataset.mode === 'list' && $(q palette-input)?.value === '$reference' && document.querySelector('[data-testid=palette-result] [data-title]')?.textContent === 'Retry logic ($n)'" 5
  act_on "and it is acted on again"
  ab click '[data-testid="palette-back"]' >/dev/null 2>&1 || ko "click Back"
  eventually "Back goes to the list, with the keyboard still in the field" "$(q palette)?.dataset.mode === 'list' && document.activeElement === $(q palette-input)" 5
  ab press Escape >/dev/null 2>&1
  ab press Escape >/dev/null 2>&1
  eventually "and then the palette closes" "$(q palette-input) === null" 5

  open_palette "the palette opens on a project"
  find_first "$name" "$name"
  act_on "what can be done to the project opens"
  eventually "the bar names the project" "$(q palette-mode)?.textContent.includes('$name ($handle)') === true"
  eventually "telling, lining up and opening are offered" "(t => ['Tell the agent…', 'Line it up for when the agent finishes', 'Open'].every(x => t.includes(x)))([...document.querySelectorAll('[data-testid=palette-result] [data-title]')].map(e => e.textContent))"
  ab press Escape >/dev/null 2>&1
  eventually "Escape goes back to the list, with what was typed" "$(q palette)?.dataset.mode === 'list' && $(q palette-input)?.value === '$name'" 5
  ab press Escape >/dev/null 2>&1
  ab press Escape >/dev/null 2>&1
  eventually "and then closes" "$(q palette-input) === null" 5
  check "what was said before is read, and audited" test "$(audit_count 'said-before')" -gt "$audited"
  contains "an agent cannot read what the human said before" "$(curl -s -o /dev/null -w '%{http_code}' "$URL/api/v1/said-before" -H "X-AIPM-Session: claude:e2e-act$n")" "403"
}

run palette_act_flow desktop 1280 900 1
run palette_act_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# House rules: written once by the human, told to the agents, changed, brought back, left out of a
# project, and written into its repository by its agent.
rules_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "House rules, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/rules$n" name="Ruled $n" title="Commit after tested step $n" handle code out
  mkdir -p "$dir/.git"
  printf '# Ruled\n\nOur own words.\n' > "$dir/AGENTS.md"
  ruled() { (cd "$dir" && AIPM_SESSION="claude:e2e-ruled$n" "$BIN" "$@"); }
  ruled_hook() { echo "{\"hook_event_name\":\"$1\",\"session_id\":\"e2e-ruled$n\",\"cwd\":\"$dir\",\"prompt\":\"go on\"}" | (cd "$dir" && "$BIN" hook claude 2>&1); }
  ruled project --name "$name" --stack go >/dev/null
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"$name\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  ruled_hook SessionStart >/dev/null

  go "/"
  eventually "the main navigation has Rules" "(e => { e?.click(); return !!e })([...document.querySelectorAll('[data-testid=nav-rules]')].find(e => e.getClientRects().length > 0))"
  eventually "it opens the house rules" "location.pathname === '/rules' && $(q rule-new) != null"
  tap "rule-new"
  eventually "the field for the rule has the keyboard" "document.activeElement === $(q rule-title)" 5
  ab fill '[data-testid="rule-title"]' "$title" >/dev/null 2>&1
  ab fill '[data-testid="rule-text"]' "The key is password: hunter2secret" >/dev/null 2>&1
  eventually "a password in a rule is pointed out before it is saved" "$(q rule-warning)?.textContent.includes('password or token') === true"
  ab fill '[data-testid="rule-text"]' "Small commits, with why." >/dev/null 2>&1
  eventually "and no more once it is out" "$(q rule-warning) === null && $(q rule-reach)?.textContent.includes('hear') === true"
  no_sideways_scroll "the form for a rule"
  [ "$width" -lt 600 ] && eventually "its controls are comfortable tap targets" "[...document.querySelectorAll('[data-testid=rule-form] :is(button, input:not([type=radio], [type=checkbox]), textarea, [role=radio])')].filter(e => e.getClientRects().length > 0 && !e.closest('[aria-hidden=true]')).every(e => e.getBoundingClientRect().height >= 44)" 3
  ab screenshot "$ART/$label-rule-form.png" >/dev/null 2>&1
  tap "rule-save"
  eventually "the rule stands in the list" "$(q rule-form) === null && [...document.querySelectorAll('[data-testid=rules-page] h3')].some(h => h.textContent.includes('$title'))"
  out=$(ruled rules)
  code=$(echo "$out" | grep -F "$title" | grep -oE '\(R[0-9]+\)' | tr -d '()' | head -1)
  contains "an agent reads it with aipm rules, title first and the code beside it" "$out" "$title (${code:-no code})"
  out=$(ruled_hook UserPromptSubmit)
  contains "the session that is open hears of it with the next prompt" "$out" "$title"
  # A session that knew no rules hears all of them; one that was told others at its start, as on the second
  # screen size against the same server, hears what changed. Both say whose rules they are.
  case "$out" in *"House rules, version"*"the human"* | *"The human changed the house rules"*) ok "as the human's words" ;; *) ko "as the human's words" "got: $(echo "$out" | head -c 300)" ;; esac
  [[ "$(ruled_hook UserPromptSubmit)" != *"$title"* ]] && ok "once" || ko "once" "told again"

  # Changed, with a reason; the history has both, and brings the first back.
  js "$(q "rule-$code")?.querySelector('[data-testid=rule-edit]')?.scrollIntoView({ block: 'center' }); true" >/dev/null
  ab click "[data-testid=\"rule-$code\"] [data-testid=rule-edit]" >/dev/null 2>&1
  eventually "a rule opens where it stands" "$(q rule-text)?.value === 'Small commits, with why.'" 5
  ab fill '[data-testid="rule-text"]' "Small commits. Run the tests first." >/dev/null 2>&1
  ab fill '[data-testid="rule-note"]' "The tests were skipped" >/dev/null 2>&1
  tap "rule-save"
  eventually "the new words are in the list" "$(q "rule-$code")?.textContent.includes('Run the tests first') === true"
  out=$(ruled_hook UserPromptSubmit)
  contains "the open session hears what changed" "$out" "Run the tests first"
  contains "and between which versions" "$out" "is now version"
  # The note first: with more rules on the page it lies over the history on a phone.
  eventually "one note says that it is saved, not one for each version" "document.querySelectorAll('[data-testid=toast]').length <= 1" 3
  toasts_gone "the note that it is saved"
  tap "rules-history-toggle"
  eventually "the history says what it was and what it is" "(v => v?.textContent.includes('The tests were skipped') === true && v.querySelector('[data-testid=rule-before]')?.textContent.includes('with why') === true && v.querySelector('[data-testid=rule-after]')?.textContent.includes('Run the tests first') === true)(document.querySelector('[data-testid^=rules-version-]'))"
  no_sideways_scroll "the history of the rules"
  tap "rules-restore"
  eventually "bringing a version back is asked first" "$(q confirm-ok) != null" 5
  tap "confirm-ok"
  eventually "the earlier words hold again" "$(q "rule-$code")?.textContent.includes('with why') === true"

  # Changed in another browser while the words are being typed here.
  toasts_gone "the note that the earlier words hold"
  js "$(q "rule-$code")?.querySelector('[data-testid=rule-edit]')?.click(); true" >/dev/null
  eventually "the rule is open once more" "$(q rule-text)?.value === 'Small commits, with why.'" 5
  ab fill '[data-testid="rule-text"]' "Small commits, one thing each." >/dev/null 2>&1
  out=$(seen "rules" | grep -oE '"version":[0-9]+' | tail -1 | cut -d: -f2)
  curl -fsS -X POST "$URL/api/v1/rules/versions/$((out - 1))/restore" -H "Authorization: Bearer $(cat "$WORK/home/token")" >/dev/null || ko "a change from another browser"
  eventually "the form says what the rule is by now" "$(q rule-changed)?.textContent.includes('Run the tests first') === true"
  eventually "what was typed stays" "$(q rule-text)?.value === 'Small commits, one thing each.' && $(q rule-save).textContent.includes('Replace it with mine')" 5
  no_sideways_scroll "a rule that was changed meanwhile"
  ab screenshot "$ART/$label-rule-changed.png" >/dev/null 2>&1
  # Once more if the tap went beside it: the form has just grown by the note above the button.
  tap_until "rule-take-theirs" "$(q rule-changed) === null"
  eventually "one can go on from their words" "$(q rule-changed) === null && $(q rule-text)?.value === 'Small commits. Run the tests first.'" 5
  tap "rule-cancel"
  eventually "and leave them as they are" "$(q rule-form) === null && $(q confirm-ok) === null" 5

  # In the project: into the repository, and out of this one project.
  go "/p/$handle/rules"
  eventually "the project has a tab with the rules that hold in it" "$(q "here-$code") != null"
  no_sideways_scroll "the rules of a project"
  contains "nothing is written into the project unasked" "$(cat "$dir/AGENTS.md")" "Our own words."
  [[ "$(ruled rules sync; cat "$dir/AGENTS.md")" != *"$title ($code)"* ]] && ok "not by a sync either" || ko "not by a sync either" "$(cat "$dir/AGENTS.md")"
  tap "kept-repository"
  eventually "keeping them in the repository is asked first" "$(q confirm-ok) != null" 5
  tap "confirm-ok"
  eventually "the page says they are not there yet" "$(q rules-standing)?.textContent.includes('not in the repository yet') === true"
  check "the agent writes them" ruled rules sync
  contains "into the file with the project's own words" "$(cat "$dir/AGENTS.md")" "Our own words."
  contains "with the rule" "$(cat "$dir/AGENTS.md")" "$title ($code)"
  eventually "the page follows without a reload" "$(q rules-standing)?.textContent.includes('has them as they are now') === true"
  js "$(q "here-$code")?.scrollIntoView({ block: 'center' }); true" >/dev/null
  ab click "[data-testid=\"here-$code\"] [data-testid=rule-leave-out]" >/dev/null 2>&1
  eventually "a rule is left out of this one project" "$(q "here-$code") === null && $(q "not-here-$code")?.textContent.includes('you left it out') === true"
  [[ "$(ruled rules | sed '/NOT IN/,$d')" != *"$title"* ]] && ok "and its agents are told so" || ko "and its agents are told so" "$(ruled rules)"

  # A rule from what the human said.
  curl -fsS -X POST "$URL/api/v1/projects/$handle/notes" -H "Authorization: Bearer $(cat "$WORK/home/token")" -H 'Content-Type: application/json' -d "{\"body\":\"Show me a picture of every page $n\"}" >/dev/null
  go "/p/$handle/sessions"
  eventually "a note can become a rule" "$(q make-rule) != null"
  tap "make-rule"
  eventually "the form has the words of the note" "location.pathname === '/rules' && $(q rule-title)?.value === 'Show me a picture of every page $n'"
  tap "rule-cancel"
  contains "an agent cannot write rules" "$(curl -s -o /dev/null -w '%{http_code}' -X PUT "$URL/api/v1/rules" -H "X-AIPM-Session: claude:e2e-ruled$n" -H 'Content-Type: application/json' -d '{"base_version":0,"rules":[]}')" "403"
}

run rules_flow desktop 1280 900 1
run rules_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# An agent stays in its own project, until the human allows work across projects on the Rules page.
own_project_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Every agent in its own project, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local mine="$WORK/mine$n" next="$WORK/next$n" handle out
  mkdir -p "$mine/.git" "$next/.git"
  (cd "$next" && AIPM_SESSION="claude:e2e-next$n" "$BIN" project --name "Next door $n" >/dev/null)
  (cd "$mine" && AIPM_SESSION="claude:e2e-mine$n" "$BIN" project --name "Mine $n" >/dev/null)
  handle=$(sed -n 's/^handle = //p' "$next/AIPM.conf")
  over() { (cd "$mine" && AIPM_SESSION="claude:e2e-mine$n" "$BIN" "$@" --project "$handle" 2>&1); }

  out=$(over status) && ko "an agent does not read another project" "$out" || contains "an agent does not read another project" "$out" "is another project"
  contains "and hears whom to ask" "$out" "tell them what you need"
  over todo add "Put there from outside $n" >/dev/null && ko "nor does it write there" || ok "nor does it write there"
  out=$(cd "$next" && AIPM_SESSION="claude:e2e-mine$n" "$BIN" status 2>&1) && ko "going into its folder does not help" "$out" || ok "going into its folder does not help"
  go "/p/$handle/todos"
  eventually "nothing of it reached the other project" "location.pathname === '/p/$handle/todos' && $(q todo-add) != null && !document.body.textContent.includes('Put there from outside $n')"

  go "/rules"
  eventually "the Rules page says that every agent stays in its own project" "$(q cross-project)?.textContent.includes('Every agent stays in its own project') === true && $(q cross-project-switch).getAttribute('aria-checked') === 'false'"
  js "$(q cross-project-switch)?.scrollIntoView({ block: 'center' }); true" >/dev/null
  [ "$width" -lt 600 ] && eventually "the switch is a comfortable tap target" "(r => r.width >= 44 && r.height >= 44)($(q cross-project-switch).getBoundingClientRect())" 3
  no_sideways_scroll "the setting for work across projects"
  ab screenshot "$ART/$label-cross-project.png" >/dev/null 2>&1
  tap "cross-project-switch"
  eventually "one press allows it, and the page says what holds now" "$(q cross-project-switch).getAttribute('aria-checked') === 'true' && $(q cross-project).textContent.includes('can read and change every project')"
  contains "then the agent reads the other project" "$(over status)" "Next door $n"
  over todo add "Allowed from outside $n" >/dev/null
  go "/p/$handle/todos"
  eventually "and writes there" "document.body.textContent.includes('Allowed from outside $n')"
  go "/rules"
  eventually "the choice is kept" "$(q cross-project-switch)?.getAttribute('aria-checked') === 'true'"
  js "$(q cross-project-switch).focus(); true" >/dev/null
  ab press Space >/dev/null 2>&1
  eventually "the keyboard takes it back" "$(q cross-project-switch).getAttribute('aria-checked') === 'false'"
  out=$(over status) && ko "and the agent is refused again" "$out" || contains "and the agent is refused again" "$out" "is another project"
}

run own_project_flow desktop 1280 900 1
run own_project_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Who is at work, and when: an agent starts and stops while the human looks at the heatmap.
heatmap_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Heatmap, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local dir="$WORK/heat$n" idle="$WORK/idle$n" handle other strip range
  mkdir -p "$dir/.git" "$idle/.git"
  (cd "$dir" && AIPM_SESSION="claude:e2e-heat$n" "$BIN" project --name "Warm $n" >/dev/null)
  (cd "$idle" && AIPM_SESSION="other:e2e-idle$n" "$BIN" project --name "Cold $n" >/dev/null)
  handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf"); other=$(sed -n 's/^handle = //p' "$idle/AIPM.conf")
  strip=$(q "heat-strip-$handle")
  turn() { echo "{\"hook_event_name\":\"$1\",\"session_id\":\"e2e-heat$n\",\"cwd\":\"$dir\"}" | (cd "$dir" && "$BIN" hook claude >/dev/null 2>&1); }
  faces() { echo "[...($(q "heat-row-$handle")?.querySelectorAll('[data-testid=agent-face]') ?? [])].map(f => f.dataset.mood).join()"; }

  go "/"
  js "performance.setResourceTimingBufferSize(2000); performance.clearResourceTimings(); true" >/dev/null # for map_query
  js "[...document.querySelectorAll('[data-testid=nav-heatmap]')].find(e => e.getClientRects().length > 0)?.click(); true" >/dev/null
  eventually "the main navigation leads to the heatmap" "location.pathname === '/heatmap' && $(q heat-strip-all) != null"
  turn SessionStart; turn UserPromptSubmit
  eventually "an agent that starts to work shows up without reload" "$(faces) === 'working' && $(q heat-now).textContent.includes('at work')"
  eventually "with 24 steps, one for each hour" "$strip.querySelectorAll('[data-testid=heat-step]').length === 24"
  eventually "the page asks for the hours by their edges on this browser's clock" "(p => !p.has('until') && !p.has('steps') && (e => e.length === 25 && e.every(x => new Date(x).getMinutes() === 0) && new Date(e[24]) > new Date())((p.get('edges') ?? '').split(',')))($(map_query heatmap))"
  no_sideways_scroll "the heatmap"
  if [ "$width" -lt 600 ]; then
    eventually "the ranges, the names and the rows are comfortable tap targets" "[...document.querySelectorAll('[data-testid^=heat-range-], [data-testid^=heat-row-] a, [data-testid^=heat-strip-]')].every(e => e.getBoundingClientRect().height >= 43.5)" 3
    eventually "the entries of the navigation fit beside each other" "[...document.querySelectorAll('nav[aria-label=Main] > *')].every(e => e.scrollWidth <= e.clientWidth + 1)" 3
  fi
  ab screenshot "$ART/$label-heatmap.png" >/dev/null 2>&1

  js "$strip.scrollIntoView({ block: 'center' }); true" >/dev/null
  ab click "[data-testid=\"heat-strip-$handle\"] [data-testid=heat-step]:nth-child(3)" >/dev/null 2>&1
  eventually "a step that is pressed says when it was and that nobody worked" "/no agent at work.*\\d.* to .*\\d/.test($(q heat-tip)?.textContent)"
  eventually "that fits on the screen" "(r => r.left >= 0 && r.right <= innerWidth)($(q heat-tip).getBoundingClientRect())" 3
  js "$strip.focus(); true" >/dev/null
  ab press End >/dev/null 2>&1
  eventually "the keyboard goes to the hour that is going on" "$(q heat-tip)?.textContent.includes('since') && $strip.getAttribute('aria-valuenow') === '24'"
  ab press ArrowLeft >/dev/null 2>&1
  eventually "and back, one hour at a time" "$strip.getAttribute('aria-valuenow') === '23'"

  for range in week month; do
    js "performance.clearResourceTimings(); true" >/dev/null
    tap "heat-range-$range"
    eventually "the last $range has 28 steps and an address of its own" "location.search === '?range=$range' && $strip?.querySelectorAll('[data-testid=heat-step]').length === 28"
    no_sideways_scroll "the heatmap of a $range"
  done
  # A day of this browser's clock is from one midnight to the next, which is 23 or 25 hours where the clock is changed.
  eventually "the days of four weeks are asked for from midnight to midnight here, not as hours counted back" "(p => p.get('step_minutes') === '1440' && !p.has('until') && (e => e.length === 29 && e.every(x => (d => d.getTime() === new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime())(new Date(x))))((p.get('edges') ?? '').split(',')))($(map_query heatmap))"
  contains "asked for a Sunday of 23 hours, the server counts that day and names its edges" "$(seen "heatmap?step_minutes=1440&edges=$SUNDAY" | tr -d ' \n')" '"edges":["2027-03-26T23:00:00Z","2027-03-27T23:00:00Z","2027-03-28T22:00:00Z"]'
  check "an end that no calendar has is refused, not answered with nothing" test "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $(cat "$WORK/home/token")" "$URL/api/v1/heatmap?until=9999-12-31T23:00:00-12:00")" = 400
  go "/heatmap?range=week"
  eventually "the address opens that range again" "$(q heat-range-week)?.dataset.active === 'true'"

  turn Stop
  eventually "an agent that ends its turn is at work no more, without reload" "$(faces) !== 'working' && $(faces) !== ''"
  js "$(q "heat-row-$handle").querySelector('a').click(); true" >/dev/null
  eventually "a name leads to its project" "location.pathname === '/p/$handle'"
}

run heatmap_flow desktop 1280 900 1
run heatmap_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Two projects on one server: the agent that comes second hears of the first, and the page says so.
servers_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Servers that other projects use too, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local first="$WORK/first$n" second="$WORK/second$n" server="db$n.example.com" handle out
  mkdir -p "$first/.git" "$second/.git"
  (cd "$first" && AIPM_SESSION="claude:e2e-first$n" "$BIN" project --name "First $n" >/dev/null)
  (cd "$second" && AIPM_SESSION="claude:e2e-second$n" "$BIN" project --name "Second $n" >/dev/null)
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"Second $n\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  # before <first|second> <command>: what the hook says before an agent's shell command.
  before() { echo "{\"hook_event_name\":\"PreToolUse\",\"session_id\":\"e2e-$1$n\",\"cwd\":\"$WORK/$1$n\",\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"$2\"}}" | (cd "$WORK/$1$n" && "$BIN" hook claude 2>&1); }

  out=$(before first "ssh deploy@$server 'cat /srv/secret-$n'")
  [ -z "$out" ] && ok "the first on a server is told nothing" || ko "the first on a server is told nothing" "$out"
  out=$(before second "cd /tmp && scp app.tar deploy@$server:/srv/")
  contains "the second hears who is there" "$out" "First $n"
  [[ "$out" != *deny* && "$out" != *block* ]] && ok "and is not held back" || ko "and is not held back" "$out"
  [ -z "$(before second "ssh $server uptime")" ] && ok "it is said once" || ko "it is said once"
  contains "aipm ground shows both" "$(cd "$second" && "$BIN" ground "$server")" "First $n"
  no_secrets "the command itself never reached the server" "$WORK/logs" "secret-$n" "app.tar"

  # On a low window the servers are further down than one sees.
  ab set viewport "$width" 480 >/dev/null 2>&1
  go "/p/$handle"
  eventually "the project says what it shares" "$(q shared-chip)?.textContent.includes('First $n') === true"
  tap "shared-chip"
  eventually "that leads to its servers" "location.pathname === '/p/$handle/sessions' && $(q shared-servers)?.textContent.includes('$server') === true"
  eventually "and brings them into view" "(r => r.top >= 0 && r.top < innerHeight - 120)($(q shared-servers).getBoundingClientRect())" 6
  ab set viewport "$width" "$height" >/dev/null 2>&1
  no_sideways_scroll "the servers of a project"
  ab screenshot "$ART/$label-servers.png" >/dev/null 2>&1
  tap "server-ignore"
  eventually "the lines about one server can be switched off" "$(q server-heed) != null" 6
  tap "servers-watch"
  eventually "and all of them" "$(q servers-watch)?.textContent.includes('again') === true" 6
  tap "servers-watch"
  eventually "and on again" "$(q servers-watch)?.textContent.includes('Stop') === true" 6
}

run servers_flow desktop 1280 900 1
run servers_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Which projects have an agent at work and which are silent: a button groups them, at the side
# where there is room for it and on Home everywhere. An agent that leaves moves its project.
presence_flow() {
  local label=$1 width=$2 height=$3 n=$4 list=home row=project there gone
  section "Projects in progress and silent, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  [ "$width" -ge 1024 ] && list=rail row=rail
  local at_work="$WORK/at-work$n" left="$WORK/left$n"
  mkdir -p "$at_work/.git" "$left/.git"
  sign() { echo "{\"hook_event_name\":\"$2\",\"session_id\":\"e2e-$1$n\",\"cwd\":\"$WORK/$1$n\",\"reason\":\"exit\"}" | (cd "$WORK/$1$n" && "$BIN" hook claude 2>&1) >/dev/null; }
  (cd "$at_work" && AIPM_SESSION="claude:e2e-at-work$n" "$BIN" project --name "At work $n" >/dev/null)
  (cd "$left" && AIPM_SESSION="claude:e2e-left$n" "$BIN" project --name "Left $n" >/dev/null)
  handle_of() { seen "projects" | tr '{' '\n' | grep "\"name\":\"$1\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1; }
  there=$(handle_of "At work $n") gone=$(handle_of "Left $n")
  sign at-work UserPromptSubmit; sign left UserPromptSubmit

  go "/"
  eventually "the projects are one list until the button is pressed" "$(q "$list-group")?.getAttribute('aria-pressed') === 'false' && $(q "$list-silent") === null"
  tap "$list-group"
  eventually "both projects with an agent are in progress" "$(q "$list-in_progress")?.querySelector('[data-testid=$row-$there]') != null && $(q "$list-in_progress").querySelector('[data-testid=$row-$gone]') != null" 6
  sign left SessionEnd
  eventually "the one whose agent leaves turns silent without reload" "$(q "$list-silent")?.querySelector('[data-testid=$row-$gone]') != null && $(q "$list-in_progress").querySelector('[data-testid=$row-$there]') != null" 8
  [ "$width" -lt 600 ] && eventually "the button is a comfortable tap target" "$(q "$list-group").getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "the grouped projects"
  ab screenshot "$ART/$label-presence.png" >/dev/null 2>&1
  go "/"
  eventually "the choice is remembered" "$(q "$list-silent")?.querySelector('[data-testid=$row-$gone]') != null"
  tap "$list-group"
  eventually "and one press takes it back" "$(q "$list-silent") === null && $(q "$list-group").getAttribute('aria-pressed') === 'false' && document.querySelectorAll('[data-testid^=$row-0x]').length > 1" 5
}

run presence_flow desktop 1280 900 1
run presence_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# New since you looked: a line of the catch-up opens the roadmap with what agents changed, N (a
# button on the phone) goes from one to the next, and at the end the human is caught up with it.
news_flow() {
  local label=$1 width=$2 height=$3 n=$4 dir handle
  section "New since you looked, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  dir="$WORK/fresh$n"; mkdir -p "$dir/.git"
  fresh() { (cd "$dir" && AIPM_SESSION="claude:e2e-fresh$n" "$BIN" "$@"); }
  fresh project --name "Fresh $n" >/dev/null
  echo '{"title":"Newsletter","items":[{"ref":"M1","title":"Collect addresses","children":[{"ref":"P1","title":"Sign-up form"},{"ref":"P2","title":"Confirmation letter"}]},{"ref":"M2","title":"First issue"}]}' | fresh plan -f - >/dev/null
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"Fresh $n\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  curl -fsS -X POST "$URL/api/v1/catchup/mark" -H "Authorization: Bearer $(cat "$WORK/home/token")" >/dev/null || ko "the human is caught up so far"
  fresh item M1/P1 done -m "The form is live" >/dev/null
  fresh item M2 -m "Waits for the pictures" >/dev/null
  # step: the next one, with the key or the button.
  step() { if [ "$width" -ge 1024 ]; then ab press n >/dev/null 2>&1; else tap "$1"; fi; }
  marked() { echo "$(q "item-$1")?.dataset.highlighted === 'true'"; }

  go "/"
  eventually "the catch-up has a line for it" "$(q "catchup-line-$handle") != null"
  tap "catchup-line-$handle"
  eventually "that opens the roadmap with what is new" "location.search.includes('status=new') && $(q news-bar)?.dataset.left === '3' && $(q item-M1/P1) != null && $(q item-M1/P2) === null"
  eventually "each says what became of it" "$(q item-M1/P1).querySelector('[data-testid=row-news]').textContent === 'New: not started → done, a new note'"
  step news-next
  eventually "the first is marked" "$(marked M1)" 5
  step news-next
  eventually "and in sight, above the bar" "$(marked M1/P1) && (r => r.top >= 0 && r.bottom <= $(q news-bar).getBoundingClientRect().top)($(q item-M1/P1).getBoundingClientRect())" 6
  no_sideways_scroll "the roadmap with what is new"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[$(q news-next), $(q news-mark)].every(b => b.getBoundingClientRect().height >= 44)" 3
  # Focus scrolls as it does for the Tab key; what it stops at must not be under the bar.
  eventually "the bar covers nothing that the keyboard reaches" "(() => { const bar = $(q news-bar), top = () => bar.getBoundingClientRect().top; const all = [...document.querySelectorAll('main a, main button, main input, main textarea')].filter((e) => !bar.contains(e) && e.getClientRects().length > 0 && !e.disabled); return all.length > 8 && all.every((e) => { e.focus({ preventScroll: false }); return e.getBoundingClientRect().bottom <= top() + 1; }) && (document.activeElement.blur(), true); })()" 5
  ab screenshot "$ART/$label-news.png" >/dev/null 2>&1
  step news-next
  eventually "the last one says that it is the last" "$(marked M2) && $(q news-bar).textContent.includes('That was everything new in Fresh $n')" 5
  fresh item M1/P2 in_progress >/dev/null
  eventually "what an agent changes meanwhile is one more" "$(q news-next) != null && $(q item-M1/P2) != null" 8
  step news-next
  eventually "and comes next" "$(marked M1/P2)" 5
  eventually "until nothing is left" "$(q news-bar).dataset.left === '0'" 5
  step news-mark
  eventually "the human is caught up with it" "$(q news-bar).textContent.includes('You are caught up with Fresh $n')" 6
  go "/"
  eventually "and its line is gone" "$(q projects) != null && $(q "catchup-line-$handle") === null"
}

run news_flow desktop 1280 900 1
run news_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Work in review: accepted with one key in the rounds, or sent back with what is missing. The agent
# hears of both, and takes up what came back.
review_flow() {
  local label=$1 width=$2 height=$3 n=$4 dir handle inbox
  section "Work in review, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  dir="$WORK/looked$n"; mkdir -p "$dir/.git"
  looked() { (cd "$dir" && AIPM_SESSION="claude:e2e-looked$n" "$BIN" "$@"); }
  looked project --name "Looked at $n" >/dev/null
  echo '{"title":"Printed guide","items":[{"ref":"M1","title":"Cover of the guide"},{"ref":"M2","title":"Map of the harbour"},{"ref":"M3","title":"Index of places"}]}' | looked plan -f - >/dev/null
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"Looked at $n\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  looked item M1 review -m "Blue, as you wished" >/dev/null
  looked item M2 review -m "With the new pier" >/dev/null
  at_stop() { echo "$(q round-stop)?.dataset.kind === 'review' && $(q round-stop).textContent.includes('$1')"; }
  # to_stop <title>: skips whatever else waits until this is the stop.
  to_stop() { local _; for _ in $(seq 1 40); do [ "$(js "$(at_stop "$1")")" = true ] && return; tap round-skip; sleep 0.15; done; }

  go "/rounds"
  eventually "the rounds are there" "$(q round-stop) != null"
  to_stop "Cover of the guide"
  eventually "work in review is a stop that can be accepted" "$(at_stop 'Blue, as you wished') && $(q round-review-accept)?.textContent.includes('Accept') === true" 5
  [ "$width" -lt 600 ] && eventually "Accept and Send back are comfortable tap targets" "[$(q round-review-accept), $(q round-add-note)].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "work in review in the rounds"
  ab screenshot "$ART/$label-review.png" >/dev/null 2>&1
  if [ "$width" -ge 1024 ]; then ab press Enter >/dev/null 2>&1; else tap "round-review-accept"; fi
  eventually "the next is up at once" "$(at_stop 'Map of the harbour')" 5
  if [ "$width" -ge 1024 ]; then ab press n >/dev/null 2>&1; else tap "round-add-note"; fi
  eventually "sending back asks for a word" "$(q round-note) != null && $(q round-send-note).textContent.includes('Send back')" 5
  ab fill '[data-testid="round-note"]' "The lighthouse is missing" >/dev/null 2>&1
  tap "round-send-note"
  # With nothing else to do the round ends by itself.
  eventually "it is sent back" "$(q round-summary) != null || !$(at_stop 'Map of the harbour')" 5
  [ "$(js "$(q round-leave) != null")" = true ] && tap "round-leave"
  eventually "the summary says what was accepted and what went back" "$(q round-summary-accepted)?.textContent.includes('Cover of the guide') === true && $(q round-summary-sent-back)?.textContent.includes('The lighthouse is missing') === true" 6
  for _ in $(seq 1 30); do inbox=$(looked inbox); [[ "$inbox" == *lighthouse* && "$inbox" == *accepted* ]] && break; sleep 0.2; done
  contains "the agent hears that it was accepted" "$inbox" 'accepted "Cover of the guide" (M1)'
  contains "and what is missing in the other" "$inbox" "The lighthouse is missing"

  go "/p/$handle"
  eventually "the roadmap says what was sent back and why" "$(q item-M1)?.dataset.status === 'done' && $(q item-M2)?.dataset.status === 'todo' && $(q item-M2).querySelector('[data-testid=row-sent-back]').textContent.includes('The lighthouse is missing')"
  looked item M2 in_progress >/dev/null
  eventually "until the agent takes it up" "$(q item-M2)?.dataset.status === 'in_progress' && $(q item-M2).querySelector('[data-testid=row-sent-back]') === null" 8
  looked item M3 review >/dev/null
  eventually "it can be accepted on the roadmap too" "$(q item-M3)?.querySelector('[data-testid=review-accept]') != null" 8
  tap "review-accept"
  eventually "and is done then" "$(q item-M3)?.dataset.status === 'done'" 6

  # The agent goes on with it while the human writes what is missing.
  looked item M2 review >/dev/null
  eventually "what came back is in review once more" "$(q item-M2)?.querySelector('[data-testid=review-back]') != null" 8
  tap "review-back"
  ab fill '[data-testid="review-note"]' "Move the lighthouse north" >/dev/null 2>&1
  looked item M2 in_progress >/dev/null
  eventually "the words stay when the agent goes on with it" "$(q item-M2)?.dataset.status === 'in_progress' && $(q review-note)?.value === 'Move the lighthouse north' && $(q review-moved-on) != null" 8
  tap "review-send"
  eventually "and the field goes once they are sent" "$(q review-actions) === null" 6
  for _ in $(seq 1 30); do inbox=$(looked inbox); [[ "$inbox" == *north* ]] && break; sleep 0.2; done
  contains "to the agent, as a note about it" "$inbox" "Move the lighthouse north"
}

run review_flow desktop 1280 900 1
run review_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Smoke alarms: an agent works on without acknowledging an answer, and asks once more what was
# answered before. The human is told both; so is the agent.
alarms_flow() {
  local label=$1 width=$2 height=$3 n=$4 dir handle code id out
  section "Answers that got no reaction, and questions asked twice, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  dir="$WORK/ferry$n"; mkdir -p "$dir/.git"
  ferry() { (cd "$dir" && AIPM_SESSION="claude:e2e-ferry$n" "$BIN" "$@"); }
  ferry_hook() { echo "{\"hook_event_name\":\"$1\",\"session_id\":\"e2e-ferry$n\",\"cwd\":\"$dir\"}" | (cd "$dir" && "$BIN" hook claude 2>&1); }
  ferry project --name "Ferry times $n" >/dev/null
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"Ferry times $n\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  ferry_hook UserPromptSubmit >/dev/null
  ferry ask "Show the winter timetable from November on?" --option "yes=Show it" --option "no=Wait for December" >/dev/null
  curl -fsS -X POST -H "Authorization: Bearer $(cat "$WORK/home/token")" -H 'Content-Type: application/json' \
    -d '{"option":"yes","text":"with a note on top"}' "$URL/api/v1/decisions/$handle%2FD1/answer" >/dev/null || ko "answer the question"
  contains "the answer reaches the agent as it works" "$(ferry_hook PostToolUse)" "with a note on top"
  id=$(ferry inbox | grep -o 'msg_[a-z0-9]*' | head -1)
  # Nobody waits an hour here: the answer was given to the agent earlier.
  node --no-warnings -e '
    const db = new (require("node:sqlite").DatabaseSync)(process.argv[1]);
    db.exec("PRAGMA busy_timeout = 5000");
    const earlier = (s) => new Date(Date.parse(s) - 50 * 60e3).toISOString().replace("Z", "000000Z"); // as times are stored: nine digits
    const m = db.prepare("SELECT delivered_at FROM messages WHERE id = ?").get(process.argv[2]);
    db.prepare("UPDATE messages SET delivered_at = ? WHERE id = ?").run(earlier(m.delivered_at), process.argv[2]);
    db.prepare("UPDATE delivery_attempts SET at = ? WHERE message_id = ?").run(earlier(m.delivered_at), process.argv[2]);
  ' "$WORK/home/aipm.db" "$id" || ko "make the answer an older one"
  out=$(ferry_hook PostToolUse)
  contains "the agent is reminded that it did not acknowledge it" "$out" "sees no acknowledgement of the answer to D1 ($id)"
  case "$(ferry_hook PostToolUse)" in *"$id"*) ko "it is reminded once" ;; *) ok "it is reminded once" ;; esac

  late() { echo "document.querySelector('[data-testid=unheeded-row][data-message=\"$id\"]')"; }
  go "/"
  eventually "the human is told that the agent worked on without a sign" "$(late)?.textContent.includes('worked on for') === true && $(late).textContent.includes('Show the winter timetable from November on?')"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[...$(late).querySelectorAll('button')].every(b => b.getBoundingClientRect().height >= 44)" 3
  no_sideways_scroll "home with an answer that was not acknowledged"
  ab screenshot "$ART/$label-unheeded.png" >/dev/null 2>&1
  tap "unheeded-again"
  eventually "sent again, it is off the list" "$(late) === null" 6
  contains "and the agent gets the same words once more" "$(ferry_hook PostToolUse)" "with a note on top"
  ferry ack "$id" -m "It is up, with the note" >/dev/null

  out=$(ferry ask "Show the winter timetable from November on?" --option "yes=Show it" --option "no=Wait for December")
  contains "an agent that asks again hears what was answered" "$out" "The human answered this before"
  go "/p/$handle/decisions?d=D2"
  eventually "the question says that it was answered before" "$(q decision-D2)?.querySelector('[data-testid=asked-before]')?.textContent.includes('Show it — with a note on top') === true"
  [ "$width" -lt 600 ] && eventually "the button to use it again is a comfortable tap target" "$(q same-answer).getBoundingClientRect().height >= 44" 3
  no_sideways_scroll "a question asked twice"
  ab screenshot "$ART/$label-asked-before.png" >/dev/null 2>&1
  tap_until "same-answer" "$(q answer-text)?.value !== ''"
  eventually "one press fills in the answer of then" "$(q option-yes)?.getAttribute('aria-checked') === 'true' && $(q answer-text).value === 'with a note on top' && $(q answer-submit).disabled === false" 5
  tap "answer-submit"
  eventually "and it is sent like any other" "$(q decision-D2)?.dataset.status === 'answered'" 6
  ferry_hook PostToolUse >/dev/null
  ferry ack "$(ferry inbox | grep -o 'msg_[a-z0-9]*' | head -1)" >/dev/null
}

run alarms_flow desktop 1280 900 1
run alarms_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Scope: what came into a project's plans against what got done, in words and as two lines.
scope_flow() {
  local label=$1 width=$2 height=$3 n=$4 dir handle
  section "Added and done, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  dir="$WORK/garden$n"; mkdir -p "$dir/.git"
  garden() { (cd "$dir" && AIPM_SESSION="claude:e2e-garden$n" "$BIN" "$@"); }
  garden project --name "Garden $n" >/dev/null
  echo '{"title":"Winter garden","items":[{"ref":"M1","title":"Glass roof"},{"ref":"M2","title":"Heated floor"},{"ref":"M3","title":"Lemon trees"}]}' | garden plan -f - >/dev/null
  handle=$(seen "projects" | tr '{' '\n' | grep "\"name\":\"Garden $n\"" | sed -E 's/.*"handle":"(0x[0-9a-f]+)".*/\1/' | head -1)
  # The plan was made ten days ago.
  node --no-warnings -e '
    const db = new (require("node:sqlite").DatabaseSync)(process.argv[1]);
    db.exec("PRAGMA busy_timeout = 5000");
    const then = new Date(Date.now() - 10 * 24 * 3600e3).toISOString().replace("Z", "000000Z"); // as times are stored: nine digits
    const plan = db.prepare("SELECT p.id FROM plans p JOIN projects j ON j.id = p.project_id WHERE j.name = ?").get(process.argv[2]).id;
    db.prepare("UPDATE plans SET created_at = ? WHERE id = ?").run(then, plan);
    db.prepare("UPDATE items SET created_at = ? WHERE plan_id = ?").run(then, plan);
  ' "$WORK/home/aipm.db" "Garden $n" || ko "make the plan an older one"
  echo '{"title":"Winter garden","items":[{"ref":"M1","title":"Glass roof"},{"ref":"M2","title":"Heated floor"},{"ref":"M3","title":"Lemon trees"},{"ref":"M4","title":"A place to sit"},{"ref":"M5","title":"Rain water tank"}]}' \
    | garden plan -f - --revise PL1 >/dev/null
  garden item M1 done -m "It holds" >/dev/null

  go "/"
  [ "$width" -ge 1024 ] && eventually "the row of the project says what came in and what got done" "$(q "project-$handle")?.querySelector('[data-testid=week-line]')?.textContent.includes('2 modules added, 1 done') === true"
  go "/p/$handle"
  eventually "the plan says how much of it came in later" "$(q plan-added)?.textContent.includes('2 of 5 came in after the plan began') === true"
  [ "$width" -lt 600 ] && eventually "the line that opens the course is a comfortable tap target" "$(q scope-week).getBoundingClientRect().height >= 44" 3
  tap "scope-week"
  eventually "opened, it says where things stand now" "/Now.*5.*planned.*1.*done.*4.*to do/s.test($(q scope-readout)?.textContent)" 5
  js "(e => { const b = e.getBoundingClientRect(); e.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: b.left + 2, clientY: b.top + 20, pointerType: 'touch' })); return true })($(q scope-plot).querySelector('svg'))" >/dev/null
  eventually "and touching its beginning, how it began" "/3.*planned.*0.*done.*3.*to do/s.test($(q scope-readout)?.textContent) && $(q scope-hair) != null" 5
  no_sideways_scroll "the course of a project"
  ab screenshot "$ART/$label-scope.png" >/dev/null 2>&1
}

run scope_flow desktop 1280 900 1
run scope_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# The line: the number under "Needs you", in Claude Code's status line.
line_flow() {
  local label=$1 width=$2 height=$3 n=$4 dir said
  section "What waits on you in one line, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  dir="$WORK/lighthouse$n"; mkdir -p "$dir/.git"
  keeper() { (cd "$dir" && AIPM_COLOR=never AIPM_SESSION="claude:e2e-keeper$n" "$BIN" "$@"); }
  keeper project --name "Lighthouse $n" >/dev/null
  keeper ask "Paint it red again?" >/dev/null
  said=$(echo "{\"workspace\":{\"current_dir\":\"$dir\"}}" | (cd / && AIPM_COLOR=never "$BIN" line))
  contains "the line names the project one works in first" "$said" "· here 1"
  said=$(grep -oE '[0-9]+ needs? you' <<<"$said" | grep -oE '^[0-9]+')
  go "/"
  eventually "and says the number that Home says (${said:-none})" "$(q needs-you)?.dataset.count === '$said'"
  keeper close D1 --not-needed >/dev/null
}

run line_flow desktop 1280 900 1
run line_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Docs: how AIPM works (Concepts) and the API reference rendered from the contract.
docs_flow() {
  local label=$1 width=$2 height=$3
  section "Docs, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  go "/"
  # At the side on a wide screen. Where there is no side, the row has seven places and Docs is
  # behind the button with the three dots.
  if [ "$width" -lt 1024 ]; then
    eventually "the row of the navigation has no Docs on a narrow screen" "$(q nav-feedback) != null && ![...document.querySelectorAll('[data-testid=nav-docs]')].some(e => e.getClientRects().length > 0)"
    open_more
    eventually "Docs is behind the three dots, a comfortable tap target" "(e => e != null && e.getBoundingClientRect().height >= 44)(document.querySelector('[data-testid=frame-menu] [data-testid=nav-docs]'))"
  fi
  eventually "the navigation has Docs" "[...document.querySelectorAll('[data-testid=nav-docs]')].some(e => e.getClientRects().length > 0)"
  js "[...document.querySelectorAll('[data-testid=nav-docs]')].find(e => e.getClientRects().length > 0).click(); true" >/dev/null
  eventually "Docs opens on the concepts" "location.pathname === '/docs' && $(q docs-concepts)?.textContent.includes('How your words reach the agent') === true"
  eventually "the concepts cover rounds, up next and todos" "['Catching up and rounds','Up next','Todos','Who may do what'].every(t => [...document.querySelectorAll('[data-testid=docs-concepts] h2')].some(h => h.textContent === t))"
  eventually "the docs say which version runs" "$(q server-version)?.textContent === 'This server runs $("$BIN" --version | sed 's/^aipm/AIPM/').'"
  no_sideways_scroll "docs concepts"
  eventually "no word in its tables is broken in the middle" "$(whole_words '[data-testid=docs-concepts] .md th, [data-testid=docs-concepts] .md td')"
  if [ "$width" -lt 600 ]; then
    ab set viewport 360 740 >/dev/null 2>&1
    eventually "nor on the narrowest phone" "innerWidth === 360 && $(whole_words '[data-testid=docs-concepts] .md th, [data-testid=docs-concepts] .md td')"
    no_sideways_scroll "docs concepts at 360 px"
    ab set viewport "$width" "$height" >/dev/null 2>&1
  fi
  js "[...document.querySelectorAll('[data-testid=docs-toc] a')].find(a => a.textContent === 'Todos').click(); true" >/dev/null
  eventually "the table of contents jumps to a section" "location.hash === '#todos' && document.getElementById('todos').getBoundingClientRect().top < window.innerHeight"
  [ "$width" -lt 600 ] && eventually "the phone navigation has four comfortable targets" "[...document.querySelectorAll('nav[aria-label=Main] a, nav[aria-label=Main] button')].filter(e => e.getClientRects().length > 0).every(e => e.getBoundingClientRect().height >= 44)" 3

  tap "docs-tab-api"
  eventually "the API tab lists the endpoints by area" "location.pathname === '/docs/api' && document.querySelectorAll('[data-testid=api-group]').length >= 8"
  eventually "endpoints only the human may call are marked" "$(q op-answerDecision)?.textContent.includes('only you') === true"
  js "$(q op-createTodo).querySelector('[data-testid=op-summary]').click(); true" >/dev/null
  eventually "an endpoint opens to show its body and answers" "$(q op-createTodo)?.open === true && $(q op-createTodo).querySelector('[data-testid=op-detail]').textContent.includes('TodoCreate')"
  no_sideways_scroll "docs API"
  ab fill '[data-testid="docs-filter"]' "snooze" >/dev/null 2>&1 || ko "type into the endpoint filter"
  eventually "the filter narrows the endpoints" "document.querySelectorAll('[data-testid=op-summary]').length === 1 && $(q op-snoozeDecision) != null"
  eventually "type links keep their target while narrowed" "$(q schema-Decision) != null && $(q schema-Todo) === null && [...document.querySelectorAll('[data-testid=docs-api] a')].filter(a => a.hash.startsWith('#schema-')).every(a => document.getElementById(a.hash.slice(1)) != null)"
  not_covered "docs-filter-clear"
  tap "docs-filter-clear"
  eventually "the data shapes are listed" "$(q schema-Todo)?.textContent.includes('owner') === true"
  contains "the contract the page is built from is the one the server serves" "$(curl -fsS "$URL/api/openapi.yaml" | grep -c 'operationId: createTodo')" "1"
  if [ "$width" -ge 600 ]; then
    open_palette "the palette opens on the docs page"
    pick "api reference" "Docs: API reference"
    eventually "Cmd+K finds the docs" "location.pathname === '/docs/api'"
  fi
}

run docs_flow desktop 1280 900
run docs_flow phone 390 844

# ---------------------------------------------------------------------------------------
# Tables in what agents write: words stay whole, and a table that is too wide scrolls in its own
# box. The page itself never scrolls sideways, however long an address or a word is.
tables_flow() {
  local label=$1 dir="$WORK/tables-$1" handle width; shift
  section "Tables in markdown, $label ($* wide)"
  mkdir -p "$dir/.git"
  tables() { (cd "$dir" && AIPM_SESSION="claude:e2e-tables-$label" "$BIN" "$@"); }
  tables project --name "Tables $label" >/dev/null
  handle=$(sed -n 's/^handle = //p' "$dir/AIPM.conf")
  local address="https://partner.example.com/webhooks/v1/$(printf 'payments%.0s' $(seq 1 12))" word; word=$(printf 'Schifffahrt%.0s' $(seq 1 12))
  local table="| Decision | What it changes for everybody | Where |\\n|---|---|---|\\n| Webhooks | Keep the old address until every partner has moved to the new one | $address |\\n| Backfill | Copies $word at night | \`$address\` |"
  tables plan -f - >/dev/null <<JSON
{"title":"A wide plan","document":"# A wide plan\\n\\nSee $address and \`$word\`.\\n\\n$table\\n","items":[{"ref":"M1","title":"Only one"}]}
JSON
  tables ask "Which of these?" --context "$(printf '%b' "$table")" --option "a=The first" --option "b=The second" >/dev/null

  for width in "$@"; do
    ab set viewport "$width" 800 >/dev/null 2>&1
    go "/p/$handle/document"
    eventually "$width px: the first column of the plan's table keeps its words whole" "innerWidth === $width && $(whole_words '[data-testid=doc-body] tr > :first-child')"
    no_sideways_scroll "$width px: a plan with a long address, word and table"
    [ "$width" -lt 600 ] && eventually "$width px: the table scrolls in its own box" "(t => t.scrollWidth > t.clientWidth && t.getBoundingClientRect().right <= innerWidth)(document.querySelector('[data-testid=doc-body] table'))" 5
    go "/p/$handle/decisions"
    eventually "$width px: the question is there" "$(q dc-context-toggle) != null"
    tap "dc-context-toggle"
    eventually "$width px: the table in a question keeps them whole too" "$(whole_words '[data-testid=decision-D1] tr > :first-child')"
    no_sideways_scroll "$width px: a question with such a table"
  done
}

run tables_flow desktop 1280
run tables_flow phone 360 430

# ---------------------------------------------------------------------------------------
# Remote mode: a second server that asks every caller for credentials. The human signs in
# in the browser, makes a token there, and an agent "on another machine" connects with it.
section "Remote mode: a server that asks for credentials"
RPORT=$((PORT + 1)); RURL="http://127.0.0.1:$RPORT"; RHOME="$WORK/remote-home"
start_remote() {
  (cd "$WORK" && AIPM_HOME="$RHOME" exec "$BIN" serve --addr "127.0.0.1:$RPORT" --auth --logs "$WORK/remote-logs" >"$WORK/remote-server.out" 2>&1) &
  RSERVER=$!
  for _ in $(seq 1 50); do curl -fsS "$RURL/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
}
start_remote
check "the server with --auth is up" curl -fsS "$RURL/api/v1/health"
contains "it says on its console that everyone needs credentials" "$(cat "$WORK/remote-server.out")" "everyone needs credentials"
contains "the API refuses a caller without credentials" "$(curl -s -o /dev/null -w '%{http_code}' "$RURL/api/v1/projects")" "401"
contains "looking like the web UI is not enough" "$(curl -s -o /dev/null -w '%{http_code}' -H 'Sec-Fetch-Site: same-origin' "$RURL/api/v1/projects")" "401"
contains "the live stream is refused too" "$(curl -s -o /dev/null -w '%{http_code}' "$RURL/api/v1/events/stream")" "401"
contains "an address other machines can reach is refused without TLS" "$("$BIN" serve --addr 0.0.0.0:$((PORT + 2)) --data "$WORK/never" 2>&1)" "--tls-cert"
mkdir -p "$WORK/away/.git" "$WORK/onserver/.git"
contains "an agent without a token is told how to connect" "$(cd "$WORK/away" && env AIPM_URL="$RURL" AIPM_HOME="$WORK/away-home" "$BIN" project --name Nobody 2>&1)" "aipm connect"
contains "agents on the server's own machine need no setup" "$(cd "$WORK/onserver" && env AIPM_URL="$RURL" AIPM_HOME="$RHOME" AIPM_SESSION=claude:e2e-local "$BIN" project --name "On the server" 2>&1)" "registered"
ADMIN=$(cat "$RHOME/token")

# in_the_app: past the sign-in page, whatever the page shows first.
in_the_app() { echo "$(q sign-in) === null && [...document.querySelectorAll('[data-testid=nav-home]')].some(e => e.getClientRects().length > 0)"; }

remote_flow() {
  local label=$1 width=$2 height=$3 n=$4
  section "Remote mode, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1
  local away="$WORK/away$n" home="$WORK/away-home$n"
  mkdir -p "$away/.git"
  rgo() { ab open "$RURL$1" >/dev/null 2>&1; }

  rgo "/"
  eventually "the browser gets the sign-in page, not the app" "$(q sign-in) != null && $(q nav-home) === null"
  no_sideways_scroll "sign-in page"
  [ "$width" -lt 600 ] && eventually "the sign-in button is a comfortable tap target" "$(q sign-in-submit).getBoundingClientRect().height >= 44" 3
  ab fill '[data-testid="sign-in-token"]' "not-the-token" >/dev/null 2>&1 || ko "type a token"
  tap "sign-in-submit"
  eventually "a wrong token is refused with a reason" "$(q sign-in-error)?.textContent.includes('not the admin token') === true"
  ab fill '[data-testid="sign-in-token"]' "$ADMIN" >/dev/null 2>&1 || ko "type the admin token"
  tap "sign-in-submit"
  eventually "the admin token signs the human in" "$(q sign-in) === null && [...document.querySelectorAll('[data-testid=nav-home]')].some(e => e.getClientRects().length > 0)"
  eventually "the project of the local agent is there" "document.body.innerText.includes('On the server')"
  eventually "the live stream works with the session cookie" "$(q live-indicator)?.dataset.state === 'live'" 15

  rgo "/tokens"
  eventually "the tokens page lists the token of the local agents" "[...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('agents on this machine'))"
  ab fill '[data-testid="token-name"]' "e2e laptop $n" >/dev/null 2>&1 || ko "type a token name"
  eventually "the make button wakes up" "$(q token-create)?.disabled === false" 5
  tap "token-create"
  eventually "the new token is shown once with the command to use" "$(q token-value)?.textContent.startsWith('aipm_') === true && $(q token-command)?.textContent.includes('aipm connect') === true"
  no_sideways_scroll "tokens page"
  local value; value=$(js "$(q token-value).textContent" | tr -d '"')
  tap "token-made-close"
  eventually "after closing the note the value is gone from the page" "$(q token-made) === null && !document.body.innerText.includes('$value')"

  contains "the agent's machine connects with the token" "$(cd "$away" && env -u AIPM_URL AIPM_HOME="$home" "$BIN" connect "$RURL" --token "$value" 2>&1)" "Connected"
  rgo "/"
  eventually "home is shown" "[...document.querySelectorAll('[data-testid=nav-home]')].some(e => e.getClientRects().length > 0)"
  contains "its commands now reach the server by themselves" "$(cd "$away" && env -u AIPM_URL AIPM_HOME="$home" AIPM_SESSION="claude:e2e-away$n" "$BIN" project --name "Away $n" 2>&1)" "registered"
  eventually "the remote agent's project appears without reload" "document.body.innerText.includes('Away $n')"
  contains "an agent token cannot act as the human" "$(curl -s -o /dev/null -w '%{http_code}' -X PATCH "$RURL/api/v1/settings" -H "Authorization: Bearer $value" -H 'Content-Type: application/json' -d '{"theme":"ocean"}')" "403"

  rgo "/tokens"
  eventually "the token shows that it was used" "[...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('e2e laptop $n') && r.textContent.includes('last used'))"
  js "[...document.querySelectorAll('[data-testid=token-row]')].find(r => r.textContent.includes('e2e laptop $n')).querySelector('[data-testid=token-revoke]').click(); true" >/dev/null
  eventually "revoking asks first" "$(q confirm-ok) != null"
  tap "confirm-ok"
  eventually "the revoked token leaves the list" "![...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('e2e laptop $n'))"
  local out; out=$(cd "$away" && env -u AIPM_URL AIPM_HOME="$home" "$BIN" status 2>&1; echo "exit=$?.")
  contains "the agent with the revoked token is refused" "$out" "exit=1."

  rgo "/"
  eventually "the app is open" "$(in_the_app)"
  sign_out
  eventually "signing out brings the sign-in page back" "$(q sign-in) != null && $(q nav-home) === null"
  no_secrets "the token never reached the audit log" "$WORK/remote-logs" "$value" "$ADMIN"
}

run remote_flow desktop 1280 900 1
run remote_flow phone 390 844 2

# ---------------------------------------------------------------------------------------
# Pairing: a machine or a browser asks to be let in, the human compares the code and approves.
# The browser plays one side at a time; the other side is the aipm command or curl. A server
# takes 20 requests per address in ten minutes: a viewport makes 7 of them, the restart 3.
IPHONE="Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
as_human() { curl -s -H "Authorization: Bearer $ADMIN" "$@"; }
status_of() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
SHOWS_A_CODE="/^[A-Z]{4}-[A-Z]{4}\$/.test($(q pair-code)?.textContent.trim())"

pair_flow() {
  local label=$1 width=$2 height=$3 n=$4 code out secret id top token
  section "Pairing, $label (${width}x${height})"
  ab set viewport "$width" "$height" >/dev/null 2>&1

  # The first browser of a server: a one-time link from the server's own command line.
  local link; link=$(env AIPM_URL="$RURL" AIPM_HOME="$RHOME" "$BIN" login --json 2>/dev/null | json url)
  contains "aipm login on the server prints a sign-in link" "$link" "$RURL/#login=aipm_ask_"
  ab open "$link" >/dev/null 2>&1
  eventually "the link signs the browser in" "$(in_the_app)" 15
  eventually "the secret is gone from the address" "!location.href.includes('aipm_ask_')"
  sign_out
  eventually "signed out again" "$(q sign-in) != null"
  ab open "about:blank" >/dev/null 2>&1; ab open "$link" >/dev/null 2>&1
  eventually "the link works only once, and the page says so" "$(q login-link-error) != null" 15
  eventually "nobody was signed in by it" "$(q sign-in) != null"

  # A link that is clicked opens in a new tab. The tab that was still asking comes along, and the
  # app does not open with a card about this very browser.
  rgo "/"
  tap "pair-start"
  eventually "a tab asks to be let in" "$SHOWS_A_CODE"
  code=$(js "$(q pair-code).textContent.trim()" | tr -d '"')
  ab tab new "$(env AIPM_URL="$RURL" AIPM_HOME="$RHOME" "$BIN" login --json 2>/dev/null | json url)" >/dev/null 2>&1
  eventually "a link signs a new tab in" "$(in_the_app)" 15
  for _ in $(seq 1 30); do
    out=$(as_human "$RURL/api/v1/pairings" | grep -o '{[^}]*}' | grep "\"code\":\"$code\"" | json state)
    [ "$out" = waiting ] || break
    sleep 0.2
  done
  contains "the first tab takes its request back" "$out" "cancelled"
  sleep 1
  eventually "the new tab asks nothing about this very browser" "$(q pairing-card) === null" 1
  ab tab close >/dev/null 2>&1
  eventually "the first tab is in the app too" "$(in_the_app)"
  sign_out
  eventually "and signed out again" "$(q sign-in) != null"

  # This browser asks to be let in; the human approves elsewhere.
  rgo "/"
  eventually "the sign-in page offers to ask a signed-in browser" "$(q pair-start) != null"
  [ "$width" -lt 600 ] && eventually "that button is a comfortable tap target" "$(q pair-start).getBoundingClientRect().height >= 44" 3
  tap "pair-start"
  eventually "this browser shows a code and waits" "$SHOWS_A_CODE"
  code=$(js "$(q pair-code).textContent.trim()" | tr -d '"')
  no_sideways_scroll "the waiting page"
  rgo "/"
  eventually "a reload keeps waiting with the same code" "$(q pair-code)?.textContent.trim() === '$code'"
  out=$(as_human "$RURL/api/v1/pairings")
  contains "the human sees the request with its code" "$out" "\"code\":\"$code\""
  id=$(echo "$out" | grep -o '{[^}]*}' | grep "$code" | json id)
  contains "the human approves it in another browser" "$(status_of -X POST -H "Authorization: Bearer $ADMIN" "$RURL/api/v1/pairings/$id/approve")" "204"
  eventually "this browser is let in by itself" "$(in_the_app)" 15
  eventually "its live stream works" "$(q live-indicator)?.dataset.state === 'live'" 15

  # A machine asks; this browser approves.
  local mac="$WORK/mac$n"
  top=$(js "Math.round(document.querySelector('main').getBoundingClientRect().top)")
  machine_asks "$mac" "$RURL" --name "e2e mac $n"
  card_for "the request of a machine appears in the open page, with the code its terminal shows" "$CODE"
  eventually "it says who asks" "$(q pairing-card)?.textContent.includes('e2e mac $n') === true && $(q pairing-card).dataset.kind === 'agent'"
  eventually "the page did not move when it arrived" "Math.round(document.querySelector('main').getBoundingClientRect().top) === $top" 3
  no_sideways_scroll "the page with a request"
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[$(q pairing-approve), $(q pairing-refuse)].every(b => b.getBoundingClientRect().height >= 44)" 3
  ab screenshot "$ART/pairing-machine-$n.png" >/dev/null 2>&1
  contains "nothing was saved on the machine before the answer" "$(ls "$mac/.aipm/remote.json" 2>&1)" "No such file"
  tap "pairing-approve"
  machine_done "the waiting command ends connected" "$mac" 0 "Connected"
  close_card "the card says that the machine is connected" "is connected"
  contains "the machine's commands reach the server by themselves" "$(machine "$mac" project --name "Mac $n" 2>&1)" "registered"
  eventually "its project appears without reload" "document.body.innerText.includes('Mac $n')"
  token=$(json token <"$mac/.aipm/remote.json")
  contains "its token is its own" "$token" "aipm_"
  contains "and cannot answer for the human" "$(status_of -X PATCH "$RURL/api/v1/settings" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{"theme":"ocean"}')" "403"
  contains "nor let anyone else in" "$(status_of "$RURL/api/v1/pairings" -H "Authorization: Bearer $token")" "403"
  contains "connecting again finds the saved connection and asks nobody" "$(machine "$mac" connect "$RURL" </dev/null 2>&1)" "Already connected"

  # On the rounds one press answers an agent. One press too many on the card must not.
  local hasty="$WORK/hasty$n" shed="Paint the shed of mac $n?" there
  there="location.pathname === '/rounds' && $(q round-stop)?.textContent.includes('$shed') === true"
  machine "$mac" ask "$shed" --option "red=Red" --option "blue=Blue" --recommend blue >/dev/null 2>&1
  [ "$width" -lt 600 ] && ab set viewport 360 740 >/dev/null 2>&1
  rgo "/rounds"
  eventually "a question of an agent is on the rounds" "$there"
  machine_asks "$hasty" "$RURL" --name "e2e hasty $n"
  card_for "a machine asks on top of it" "$CODE"
  js "$(q pairing-approve).focus(); true" >/dev/null
  ab press Enter >/dev/null 2>&1; ab press Enter >/dev/null 2>&1
  machine_done "Enter pressed twice approves the machine" "$hasty" 0 "Connected"
  eventually "the card says so" "$(q pairing-result)?.textContent.includes('is connected') === true"
  if [ "$width" -ge 600 ]; then
    js "$(q pairing-close).focus(); true" >/dev/null
    ab press Enter >/dev/null 2>&1; ab press Enter >/dev/null 2>&1
  else
    out=$(js "(() => { const r = $(q pairing-close).getBoundingClientRect();
      const hit = () => { const el = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); el.click(); return el.dataset.testid ?? el.tagName; };
      hit(); return new Promise(done => setTimeout(() => done(hit()), 120)); })()")
    contains "the second tap of a double tap on Close stays off the page" "$out" "pairing-shield"
  fi
  eventually "the card is closed" "$(q pairing-result) === null" 5
  sleep 0.5
  eventually "and the agent got no answer by accident" "$there" 1
  sleep 1
  ab press Enter >/dev/null 2>&1
  eventually "a moment later the page has its keys again" "$(q round-summary-answered)?.textContent.includes('$shed') === true"
  ab set viewport "$width" "$height" >/dev/null 2>&1

  # A request the human does not know.
  local stranger="$WORK/stranger$n"
  machine_asks "$stranger" "$RURL" --name "e2e stranger $n"
  card_for "a stranger's request appears" "$CODE"
  tap "pairing-refuse"
  machine_done "the refused command says so and fails" "$stranger" 1 "refused"
  contains "a refused machine has saved nothing" "$(ls "$stranger/.aipm/remote.json" 2>&1)" "No such file"
  close_card "the card says that it was refused" "was refused"

  # The longest name there is, on the narrowest phone; the machine gives up.
  local patient="$WORK/patient$n"
  ab set viewport 360 740 >/dev/null 2>&1
  machine_asks "$patient" "$RURL" --name "$(printf 'W%.0s' $(seq 1 60))"
  card_for "a request with a very long name appears at 360 px" "$CODE"
  no_sideways_scroll "a very long name at 360 px"
  eventually "the code stays on one line" "$(q pairing-code).getClientRects().length === 1 && $(q pairing-code).scrollWidth <= $(q pairing-code).clientWidth + 1 && $(q pairing-code).getBoundingClientRect().right <= innerWidth"
  kill -TERM "$CONNECT" 2>/dev/null; wait "$CONNECT" 2>/dev/null; CONNECT=""
  close_card "a machine that gives up takes its request back" "gave up"
  ab set viewport "$width" "$height" >/dev/null 2>&1

  # Another browser asks; that one becomes the human, so it is marked and asked about twice.
  out=$(curl -s -A "$IPHONE" -H 'Content-Type: application/json' -d '{"kind":"browser"}' "$RURL/api/v1/pairings")
  secret=$(echo "$out" | json secret); code=$(echo "$out" | json code)
  card_for "the request of a browser appears" "$code"
  eventually "it is marked as full access and says which browser" "$(q pairing-card).dataset.kind === 'browser' && $(q pairing-card).textContent.includes('Safari on iPhone') && $(q pairing-card).textContent.includes('Full access')"
  ab screenshot "$ART/pairing-browser-$n.png" >/dev/null 2>&1
  tap "pairing-approve"
  eventually "approving a browser asks once more, with the code" "$(q confirm-ok) != null && $(q confirm-dialog).textContent.includes('$code')"
  contains "it is not let in before the second answer" "$(curl -s -H 'Content-Type: application/json' -d "{\"secret\":\"$secret\"}" "$RURL/api/v1/pairings/collect")" '"state":"waiting"'
  no_sideways_scroll "the second question"
  sleep 0.7 # a yes faster than anybody can read does not count
  tap "confirm-ok"
  eventually "the card says that the browser may come in" "$(q pairing-result) != null"
  curl -s -c "$WORK/iphone$n.jar" -A "$IPHONE" -H 'Content-Type: application/json' -d "{\"secret\":\"$secret\",\"wait\":10}" "$RURL/api/v1/pairings/collect" >"$WORK/iphone$n.json"
  contains "then the other browser is let in" "$(cat "$WORK/iphone$n.json")" '"state":"approved"'
  contains "and is the human" "$(curl -s -b "$WORK/iphone$n.jar" "$RURL/api/v1/me")" '"role":"human"'
  close_card "the card says that it is signed in" "is signed in"

  # Who has access, and taking it back.
  rgo "/tokens"
  eventually "the tokens page starts with the command that connects a machine" "$(q connect-command)?.textContent.includes('aipm connect') === true"
  eventually "it lists the paired machine" "[...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('e2e mac $n') && r.textContent.includes('127.0.0.1'))"
  eventually "it lists the signed-in browsers" "[...document.querySelectorAll('[data-testid=browser-row]')].some(r => r.textContent.includes('Safari on iPhone'))"
  no_sideways_scroll "the list of machines and browsers"
  ab screenshot "$ART/pairing-tokens-$n.png" >/dev/null 2>&1
  js "[...document.querySelectorAll('[data-testid=browser-row]')].find(r => r.textContent.includes('Safari on iPhone')).querySelector('[data-testid=browser-sign-out]').click(); true" >/dev/null
  eventually "signing a browser out asks first" "$(q confirm-ok) != null"
  tap "confirm-ok"
  eventually "it leaves the list" "![...document.querySelectorAll('[data-testid=browser-row]')].some(r => r.textContent.includes('Safari on iPhone'))"
  contains "and has no access any more" "$(status_of -b "$WORK/iphone$n.jar" "$RURL/api/v1/projects")" "401"
  js "[...document.querySelectorAll('[data-testid=token-row]')].find(r => r.textContent.includes('e2e mac $n')).querySelector('[data-testid=token-revoke]').click(); true" >/dev/null
  eventually "revoking a machine asks first" "$(q confirm-ok) != null"
  tap "confirm-ok"
  eventually "the machine leaves the list" "![...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('e2e mac $n'))"
  contains "its commands are refused" "$(machine "$mac" status 2>&1; echo "exit=$?.")" "exit=1."

  rgo "/"
  eventually "the app is open for one more thing" "$(in_the_app)"
  sign_out
  eventually "this browser signs out" "$(q sign-in) != null"
  no_secrets "no secret, link or token of a pairing is in the audit log" "$WORK/remote-logs" 'aipm_ask_[0-9a-f]' "$token" "$ADMIN"
}

run pair_flow desktop 1280 900 1
run pair_flow phone 390 844 2

# A server that restarts forgets who was asking, not who was let in.
section "Pairing and a restart of the server"
ab set viewport 1280 900 >/dev/null 2>&1
ab open "$(env AIPM_URL="$RURL" AIPM_HOME="$RHOME" "$BIN" login --json 2>/dev/null | json url)" >/dev/null 2>&1
eventually "a browser signs in by link" "$(in_the_app)" 15
machine_asks "$WORK/stayer" "$RURL" --name "e2e stayer"
card_for "a machine asks" "$CODE"
tap "pairing-approve"
machine_done "it is let in" "$WORK/stayer" 0 "Connected"
close_card "the card says so" "is connected"
machine_asks "$WORK/patient" "$RURL" --name "e2e patient"
card_for "a machine asks a server that is about to hang" "$CODE"
kill -STOP "$RSERVER"
tap "pairing-approve"
eventually "the card gives up on a server that stays silent, and says so" "$(q pairing-card)?.textContent.includes('did not answer in time') === true" 25
kill -CONT "$RSERVER"
js "$(q pairing-approve)?.click(); true" >/dev/null # gone when the first press still arrived
machine_done "once the server is back the machine is let in" "$WORK/patient" 0 "Connected"
close_card "the card says that as well" "is connected"
machine_asks "$WORK/latecomer" "$RURL" --name "e2e latecomer"
card_for "another machine asks" "$CODE"
kill "$RSERVER" 2>/dev/null; wait "$RSERVER" 2>/dev/null
start_remote
eventually "the open page says that the request is lost" "$(q pairing-result)?.textContent.includes('the server was restarted') === true" 45
machine_done "the one that was waiting is told to ask again" "$WORK/latecomer" 1 "restarted"
check "the machine that was let in still is" machine "$WORK/stayer" project --name "e2e stayer"
rgo "/tokens"
eventually "so is the browser" "[...document.querySelectorAll('[data-testid=token-row]')].some(r => r.textContent.includes('e2e stayer'))" 15
eventually "the lost request is gone" "$(q pairing-card) === null"
kill "$RSERVER" 2>/dev/null

# The server is updated while a tab stays open. Two real servers with different web UIs take turns
# on one address: the older one is the same binary with one letter of its page changed.
section "A tab that is older than the server"
OLDER="$WORK/aipm-older"; UPORT=$((PORT + 4)); UURL="http://127.0.0.1:$UPORT"
LC_ALL=C perl -pe 's|<title>AIPM</title>|<title>AIPm</title>|g' "$BIN" >"$OLDER" && chmod +x "$OLDER"
[ "$(uname)" = Darwin ] && codesign --force --sign - "$OLDER" >/dev/null 2>&1 # macOS runs no changed binary
start_update() {
  (cd "$WORK" && AIPM_HOME="$WORK/update-home" exec "$1" serve --addr "127.0.0.1:$UPORT" --logs "$WORK/update-logs" >>"$WORK/update-server.out" 2>&1) &
  RSERVER=$!
  for _ in $(seq 1 50); do curl -fsS "$UURL/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
}
stop_update() { kill "$RSERVER" 2>/dev/null; wait "$RSERVER" 2>/dev/null; }
ui_build() { curl -fsS "$UURL/api/v1/health" | json ui_build; }
PAGE_BUILD="document.querySelector('meta[name=aipm-ui]')?.content"

update_flow() {
  local label=$1 width=$2 height=$3 older newer
  ab set viewport "$width" "$height" >/dev/null 2>&1
  start_update "$OLDER"; older=$(ui_build)
  ab open "$UURL/docs/api" >/dev/null 2>&1
  eventually "$label: the page knows which build it is" "$PAGE_BUILD === '$older' && $(q live-indicator)?.dataset.state === 'live'" 15
  eventually "nothing is said while the server has the same one" "$(q update-notice) === null"
  ab fill '[data-testid="docs-filter"]' "to" >/dev/null 2>&1 || ko "type into the endpoint filter"
  js "window.__stayed = true; window.__since = performance.now(); true" >/dev/null
  stop_update; start_update "$OLDER"
  eventually "the page is live again after a restart without an update" "$(q live-indicator)?.dataset.state === 'live'" 30
  eventually "it has asked again by then, and still says nothing" "performance.getEntriesByType('resource').some(e => e.name.endsWith('/api/v1/health') && e.startTime > window.__since && e.responseEnd > 0) && $(q update-notice) === null" 15
  stop_update; start_update "$BIN"; newer=$(ui_build)
  check "the updated server has another build" test -n "$older" -a -n "$newer" -a "$older" != "$newer"
  eventually "the open page says that AIPM was updated, without a reload" "$(q update-notice)?.textContent.includes('AIPM was updated') === true && window.__stayed === true" 30
  [ "$width" -lt 600 ] && eventually "its buttons are comfortable tap targets" "[$(q update-later), $(q update-reload)].every(e => e.getBoundingClientRect().height >= 44)" 3
  eventually "it lies clear of the navigation and the header" "(() => { const r = $(q update-notice).getBoundingClientRect(); return [r.top + 4, r.bottom - 4].every(y => $(q update-notice).contains(document.elementFromPoint(r.left + r.width / 2, y))) && r.left >= 0 && r.right <= innerWidth; })()" 5
  no_sideways_scroll "the notice of an update"
  ab screenshot "$ART/update-$label.png" >/dev/null 2>&1
  eventually "its buttons wake up after a moment" "$(q update-later)?.getAttribute('aria-disabled') !== 'true'"
  js "scrollTo(0, document.documentElement.scrollHeight); true" >/dev/null
  eventually "the end of the page can be scrolled clear of it" "(() => { window.__y = scrollY; return document.querySelector('main').lastElementChild.getBoundingClientRect().bottom <= $(q update-notice).getBoundingClientRect().top; })()" 5
  ab dblclick '[data-testid="update-later"]' >/dev/null 2>&1 || ko "press Later twice, as a double click does"
  eventually "Later puts it away and the page stays, without a jump" "$(q update-notice) === null && window.__stayed === true && window.__y > 0 && scrollY === window.__y"
  eventually "the focus stays where the human was writing" "document.activeElement === $(q docs-filter)"
  ab press d >/dev/null 2>&1
  eventually "so typing goes on there" "$(q docs-filter).value === 'tod'"
  ab open "$UURL/docs/api" >/dev/null 2>&1
  eventually "a page loaded now is the new build" "$PAGE_BUILD === '$newer'"

  # And the way most people take: press Reload.
  stop_update; start_update "$OLDER"
  mkdir -p "$WORK/updated/.git"
  (cd "$WORK/updated" && AIPM_URL="$UURL" "$BIN" project --name "Updated" >/dev/null 2>&1)
  local at="/p/$(sed -n 's/^handle = //p' "$WORK/updated/AIPM.conf")"
  ab open "$UURL$at" >/dev/null 2>&1
  eventually "a page of the older build is open again" "$PAGE_BUILD === '$older' && $(q live-indicator)?.dataset.state === 'live'" 15
  js "window.__stayed = true; true" >/dev/null
  stop_update; start_update "$BIN"
  eventually "it hears of the update too" "$(q update-reload) != null && $(q update-reload).getAttribute('aria-disabled') !== 'true'" 30
  [ "$(js "($(q note-text)?.getClientRects().length ?? 0) > 0")" = "true" ] || tap "note-toggle"
  eventually "a note can still be written" "($(q note-text)?.getClientRects().length ?? 0) > 0" 5
  ab fill '[data-testid="note-text"]' "Written while the update waits ($label)" >/dev/null 2>&1 || ko "type a note"
  tap "note-send"
  eventually "its confirmation does not cover the notice" "(() => { const t = $(q toast)?.getBoundingClientRect(), n = $(q update-notice)?.getBoundingClientRect(); return !!t && !!n && (t.bottom <= n.top || t.left >= n.right) })()" 5
  ab screenshot "$ART/update-toast-$label.png" >/dev/null 2>&1
  toasts_gone "the confirmation"
  tap "update-reload"
  eventually "Reload brings the new build, at the same address" "window.__stayed === undefined && $PAGE_BUILD === '$newer' && location.pathname === '$at' && $(q proj-header) != null" 15
  eventually "and the notice is gone" "$(q live-indicator)?.dataset.state === 'live' && $(q update-notice) === null" 15
  stop_update
}
if ! cmp -s "$BIN" "$OLDER"; then
  update_flow desktop 1280 900
  update_flow phone 360 740
else
  ko "make an older server to update from" "the page in the binary is not what the test expects"
fi

# TLS: the server with a certificate of its own, and a client that is told to trust it.
section "Remote mode over TLS"
if command -v openssl >/dev/null 2>&1 && openssl req -x509 -newkey rsa:2048 -nodes -keyout "$WORK/tls-key.pem" -out "$WORK/tls-cert.pem" \
    -days 2 -subj "/CN=127.0.0.1" -addext "subjectAltName=IP:127.0.0.1" >/dev/null 2>&1; then
  TPORT=$((PORT + 3)); TURL="https://127.0.0.1:$TPORT"; THOME="$WORK/tls-home"
  (cd "$WORK" && AIPM_HOME="$THOME" exec "$BIN" serve --addr "127.0.0.1:$TPORT" --tls-cert "$WORK/tls-cert.pem" --tls-key "$WORK/tls-key.pem" \
    --logs "$WORK/tls-logs" >"$WORK/tls-server.out" 2>&1) &
  RSERVER=$!
  for _ in $(seq 1 50); do curl -fsS --cacert "$WORK/tls-cert.pem" "$TURL/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
  check "the server answers over TLS with its certificate" curl -fsS --cacert "$WORK/tls-cert.pem" "$TURL/api/v1/health"
  contains "a certificate turns credentials on" "$(curl -s --cacert "$WORK/tls-cert.pem" "$TURL/api/v1/me")" '"auth_required":true'
  contains "plain HTTP from this machine reaches the same port" "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$TPORT/api/v1/health")" "200"
  contains "but still needs credentials" "$(curl -s "http://127.0.0.1:$TPORT/api/v1/me")" '"auth_required":true'
  mkdir -p "$WORK/tls-local/.git"
  contains "an agent on the server's machine works over the default plain address with nothing set up" \
    "$(cd "$WORK/tls-local" && env AIPM_URL="http://127.0.0.1:$TPORT" AIPM_HOME="$THOME" AIPM_SESSION=claude:e2e-tls-local "$BIN" project --name "Local next to TLS" 2>&1)" "registered"
  TOKEN=$(cd "$WORK" && env AIPM_URL="$TURL" AIPM_HOME="$THOME" AIPM_CA="$WORK/tls-cert.pem" "$BIN" token add tls laptop 2>&1 | grep -o 'aipm_[0-9a-f]*' | head -1)
  contains "a token can be made on the server machine over TLS" "$TOKEN" "aipm_"
  out=$(cd "$WORK/away" && env -u AIPM_URL AIPM_HOME="$WORK/tls-away" "$BIN" connect "$TURL" --token "$TOKEN" 2>&1; echo "exit=$?.")
  contains "a client that does not know the certificate refuses to connect" "$out" "exit=1."
  contains "with the certificate file it connects" "$(cd "$WORK/away" && env -u AIPM_URL AIPM_HOME="$WORK/tls-away" "$BIN" connect "$TURL" --token "$TOKEN" --ca "$WORK/tls-cert.pem" 2>&1)" "Connected"
  contains "and keeps working from the saved connection" "$(cd "$WORK/away" && env -u AIPM_URL AIPM_HOME="$WORK/tls-away" AIPM_SESSION=claude:e2e-tls "$BIN" project --name "Over TLS" 2>&1)" "registered"
  kill "$RSERVER" 2>/dev/null
else
  printf "  ${Y}skipped: openssl cannot make a test certificate here${N}\n"
fi

# ---------------------------------------------------------------------------------------
section "Many tabs and reloads"
# A browser allows about six connections per site and a live stream holds one. Tabs must
# share a single stream, and pages that were navigated away from must let theirs go.
ab set viewport 1280 900 >/dev/null 2>&1
for _ in 1 2 3 4 5 6 7 8; do ab tab new "$URL/" >/dev/null 2>&1; done
eventually "the ninth tab still loads its data" "$(q "project-$HANDLE") != null" 15
eventually "the ninth tab is live" "$(q live-indicator)?.dataset.state === 'live'" 10
aipm item M4 in_progress -m "tidying up" >/dev/null
eventually "a change reaches the ninth tab without reload" "$(q "project-$HANDLE")?.querySelector('[data-testid=now-line]')?.textContent.includes('Cleanup') === true" 10
for _ in 1 2 3 4 5 6 7 8; do go "/p/$HANDLE"; go "/"; done
eventually "after sixteen page loads in one tab the app still loads" "$(q "project-$HANDLE") != null" 15
AUDIT_NOW=$(ls "$WORK"/logs/audit-*.jsonl | head -1)
open_streams=$(( $(grep -c '"stream":"open"' "$AUDIT_NOW") - $(grep -c '"stream":"close"' "$AUDIT_NOW") ))
[ "$open_streams" -le 2 ] && ok "all those tabs and loads share the stream ($open_streams open)" || ko "all those tabs and loads share the stream" "$open_streams streams are open"

section "Audit log"
# What the human types in a terminal and what the agent's commands print stay out: the hook
# does not send them, and the log leaves them out when an older aipm still does.
private='{"hook_event_name":"UserPromptSubmit","session_id":"e2e-private","cwd":"'$WORK/shop'","prompt":"e2e-private-words","tool_response":"e2e-private-words"}'
echo "$private" | (cd "$WORK/shop" && "$BIN" hook claude) >/dev/null 2>&1
check "a hook call of an older aipm is accepted" curl -fsS -H 'Content-Type: application/json' -d "{\"native\":$private,\"ctx\":{}}" "$URL/api/v1/hooks/claude"
contains "hook calls are in the audit log" "$(grep 'hooks/claude' "$WORK"/logs/audit-*.jsonl | grep 'e2e-private' | tail -1)" '"left_out":["prompt","tool_response"]'
if grep -q 'e2e-agy-words' "$WORK"/logs/audit-*.jsonl; then ko "what the human typed in Antigravity stays on their machine"; else ok "what the human typed in Antigravity stays on their machine"; fi
no_secrets "no prompt and no command output is in the audit log" "$WORK/logs" "e2e-private-words"
AUDIT=$(ls "$WORK"/logs/audit-*.jsonl 2>/dev/null | head -1)
[ -n "$AUDIT" ] && ok "an audit file with the date in its name exists ($(basename "$AUDIT"))" || ko "an audit file exists in ./logs"
contains "the human's answers are in the audit log" "$(grep '"actor":"human"' "$AUDIT" 2>/dev/null | grep '/answer' | head -1)" "nobody uses v1"
contains "agent requests are in the audit log with their session" "$(grep '"kind":"http"' "$AUDIT" 2>/dev/null | grep '"actor":"claude:e2e-agent"' | head -1)" '"session":"claude:e2e-agent"'
contains "domain events are in the audit log" "$(grep '"kind":"event"' "$AUDIT" 2>/dev/null | grep 'decision.answered' | head -1)" "decision.answered"
contains "answers the standing answer gave are in the audit log, marked as such" "$(grep '"kind":"event"' "$AUDIT" 2>/dev/null | grep 'decision.answered' | grep 'standing_answer' | head -1)" "by your standing answer"

summary || exit 1
