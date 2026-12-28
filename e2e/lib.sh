# Shared by the real-browser tests: the colours, the checks and the browser behind `ab`.
# Source it after setting ROOT, WORK, ART, BROWSER, SESSION and, for Firefox and Safari, WDPORT.
# shellcheck shell=bash

AB_BIN="$ROOT/e2e/node_modules/.bin/agent-browser"
G=$'\033[32m'; R=$'\033[31m'; Y=$'\033[1;33m'; M=$'\033[1;35m'; D=$'\033[2m'; N=$'\033[0m'
pass=0; fail=0; failed=()

# firefox_profile <dir>: a profile whose window can be as narrow as a phone. Firefox keeps
# browser windows at least 500 px wide; its own stylesheet can lift that.
firefox_profile() {
  mkdir -p "$1/chrome"
  printf ':root, #main-window, window, body { min-width: 0 !important; min-height: 0 !important; }\n' >"$1/chrome/userChrome.css"
  printf 'user_pref("toolkit.legacyUserProfileCustomizations.stylesheets", true);\n' >"$1/user.js"
}

# start_webdriver: the driver for Firefox or Safari, and a first session to prove the browser
# starts. ab then speaks the agent-browser commands through e2e/wd.mjs. With AIPM_E2E_WD_URL the
# driver runs already, on another machine perhaps, and AIPM_E2E_WD_PROFILE is a profile there.
start_webdriver() {
  export AIPM_WD_URL="${AIPM_E2E_WD_URL:-http://127.0.0.1:$WDPORT}" AIPM_WD_BROWSER="$BROWSER" AIPM_WD_STATE="$WORK/wd"
  [ -n "${AIPM_E2E_HEADED:-}" ] && export AIPM_WD_HEADED=1
  if [ -n "${AIPM_E2E_WD_URL:-}" ]; then
    [ -n "${AIPM_E2E_WD_PROFILE:-}" ] && export AIPM_WD_PROFILE="$AIPM_E2E_WD_PROFILE"
  elif [ "$BROWSER" = firefox ]; then
    command -v geckodriver >/dev/null || { echo "${R}geckodriver is missing (brew install geckodriver)${N}"; exit 2; }
    firefox_profile "$WORK/firefox"
    export AIPM_WD_PROFILE="$WORK/firefox"
    geckodriver --port "$WDPORT" >"$WORK/driver.out" 2>&1 &
  else
    safaridriver -p "$WDPORT" >"$WORK/driver.out" 2>&1 &
  fi
  [ -n "${AIPM_E2E_WD_URL:-}" ] || DRIVER=$!
  for _ in $(seq 1 50); do curl -fsS "$AIPM_WD_URL/status" >/dev/null 2>&1 && break; sleep 0.1; done
  local why
  why=$(ab eval "navigator.userAgent" 2>&1) || { echo "${R}$BROWSER does not start: $why${N}"; exit 2; }
  printf "${D}%s through WebDriver: %s${N}\n" "$BROWSER" "$why"
}

case "$BROWSER" in
  chrome)
    [ -x "$AB_BIN" ] || (cd "$ROOT/e2e" && npm install --no-audit --no-fund >/dev/null 2>&1) || { echo "${R}agent-browser is not installed (cd e2e && npm install)${N}"; exit 2; }
    if [ -z "${AGENT_BROWSER_EXECUTABLE_PATH:-}" ]; then
      for chrome in "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" /usr/bin/google-chrome "$HOME"/.cache/ms-playwright/chromium-*/chrome-linux/chrome; do
        [ -x "$chrome" ] && { export AGENT_BROWSER_EXECUTABLE_PATH="$chrome"; break; }
      done
    fi
    # Chrome refuses to start its sandbox as root on Linux.
    [ "$(uname)" = Linux ] && [ "$(id -u)" = 0 ] && export AGENT_BROWSER_ARGS="${AGENT_BROWSER_ARGS:---no-sandbox}"
    [ -n "${AIPM_E2E_HEADED:-}" ] && export AGENT_BROWSER_HEADED=1
    # fill empties the field and types. A field that the page draws anew in between keeps its old
    # words, and the new ones are put behind them: so look, and do it again.
    ab() {
      local _
      if [ "$1" != fill ]; then "$AB_BIN" --session "$SESSION" "$@"; return; fi
      for _ in 1 2 3; do
        "$AB_BIN" --session "$SESSION" "$@" || return
        [ "$("$AB_BIN" --session "$SESSION" eval "document.querySelector($(quoted "$2"))?.value === $(quoted "$3")" 2>/dev/null | tail -1)" = true ] && return 0
      done
      ko "fill $2" "the field does not hold what was typed"
      return 1
    }
    ;;
  firefox | safari)
    ab() { node "$ROOT/e2e/wd.mjs" --session "$SESSION" "$@"; }
    start_webdriver
    ;;
  *) echo "${R}AIPM_E2E_BROWSER must be chrome, firefox or safari, not $BROWSER${N}"; exit 2 ;;
esac

# quoted <text>: the text as a string of JavaScript.
quoted() { node -p 'JSON.stringify(process.argv[1])' -- "$1"; }

ok() { pass=$((pass + 1)); printf "  ${G}✔${N} %s\n" "$1"; }
ko() { fail=$((fail + 1)); failed+=("$1"); printf "  ${R}✘ %s${N}\n" "$1"; [ -n "${2:-}" ] && printf "      ${D}%s${N}\n" "$2"; }
section() { printf "\n${M}%s${N}\n" "$1"; }

# js <expression>: evaluate in the page and print the result.
js() { ab eval "$1" 2>&1 | tail -1; }

# eventually <name> <boolean js expression> [seconds]: poll until true. Live updates arrive
# over the event stream, so nothing here reloads the page.
eventually() {
  local name=$1 expr=$2 deadline=$((SECONDS + ${3:-10})) out=""
  while [ "$SECONDS" -lt "$deadline" ]; do
    out=$(js "$expr")
    [ "$out" = "true" ] && { ok "$name"; return 0; }
    sleep 0.3
  done
  ko "$name" "still: $out"
  ab screenshot "$ART/fail-$(echo "$name" | tr -c 'a-zA-Z0-9' '-').png" >/dev/null 2>&1
  return 1
}

# check <name> <command...>: the command must succeed.
check() {
  local name=$1 out; shift
  if out=$("$@" 2>&1); then ok "$name"; else ko "$name" "$(echo "$out" | tail -3)"; fi
}

# contains <name> <haystack> <needle>
contains() { case "$2" in *"$3"*) ok "$1" ;; *) ko "$1" "expected to find: $3 — got: $(echo "$2" | head -c 300)" ;; esac; }

# tap <testid>: scrolls it to the middle of the screen first, as a person does with a control that
# is under the navigation at the bottom of a phone, and presses it once it stands still. A menu
# opens small and grows to its size (its library marks it data-starting-style until that begins);
# pressed before it is open, the entry beside the one that was meant is hit.
tap() { tap_at "[data-testid=\"$1\"]" "tap $1"; }
# tap_at <css selector> <name of the step>: the same for a control without a testid.
tap_at() {
  local place="document.querySelector('$1')" now last try _
  # Twice: a list above it that is filled at that moment pushes it away, under a bar perhaps. A
  # person scrolls after it. What stays covered fails the second time too.
  for try in 1 2; do
    now="" last=none
    js "$place?.scrollIntoView({ block: 'center' }); true" >/dev/null
    for _ in $(seq 1 25); do
      now=$(js "(el => {
        if (!el) return 'gone';
        const moving = el.closest('[data-starting-style], [data-ending-style]') || document.getAnimations().some(a =>
          a.playState === 'running' && a.effect?.target?.contains(el) && a.effect.getComputedTiming().endTime !== Infinity);
        const r = el.getBoundingClientRect();
        return moving ? 'moving' : [r.left, r.top, r.width].map(Math.round).join();
      })($place)")
      case "$now" in *moving*) ;; "$last") break ;; esac
      last=$now
    done
    now=$(ab click "$1" 2>&1) && return 0
  done
  ko "$2" "$(tail -1 <<<"$now")"
  return 1
}
# tap_until <testid> <boolean js expression>: taps, and once more when the tap went beside it, as it
# may while the page glides to the question of its link. Only for what may be pressed twice.
tap_until() {
  local _
  tap "$1" || return 1
  for _ in 1 2 3 4 5; do [ "$(js "$2")" = true ] && return 0; sleep 0.3; done
  tap "$1"
}
go() { ab open "$URL$1" >/dev/null 2>&1; }
q() { echo "document.querySelector('[data-testid=\"$1\"]')"; }

# open_more: opens the … menu of the bar at the top, which holds on a narrow screen what stands at
# the side on a wide one (how the pages are drawn, tokens, signing out).
open_more() {
  [ "$(js "[...document.querySelectorAll('[data-testid=frame-more]')].some(e => e.getClientRects().length > 0) && $(q frame-menu) === null")" = true ] && tap "frame-more"
  return 0
}

# sign_out: from wherever the page offers it.
sign_out() {
  open_more
  eventually "the page offers to sign out" "$(q sign-out) != null" 5
  tap "sign-out"
}

# not_covered <testid>: scrolled into view the way a browser does for keyboard focus, at the
# bottom edge and at the top edge, the control is not hidden behind the sticky header or the
# navigation fixed at the bottom of a phone (WCAG 2.4.11, focus not obscured).
not_covered() {
  eventually "$1 scrolled into view is not hidden behind the header or the phone navigation" "(() => {
    const el = $(q "$1"); if (!el) return 'missing';
    const seen = () => { const r = el.getBoundingClientRect(); return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)); };
    el.scrollIntoView({ block: 'end' }); const atBottom = seen();
    el.scrollIntoView({ block: 'start' }); const atTop = seen();
    return atBottom && atTop;
  })()" 5
}

# toasts_gone: a notification sits at the bottom of the screen until it times out. Its timer
# stops while the window has no focus (a test browser's window often has none) and while a
# mouse pointer rests on it (WebDriver leaves the pointer where it last clicked, where a
# notification may appear). Give the window focus as a person looking at it does, take the
# pointer off as a finger is lifted, and wait for the notifications to leave.
toasts_gone() {
  js "window.dispatchEvent(new Event('focus'));
    document.querySelectorAll('[data-slot=toast-region], [data-testid=toast]').forEach(el => el.dispatchEvent(new PointerEvent('pointerleave', { pointerType: 'mouse' })));
    true" >/dev/null
  eventually "$1 leaves by itself" "$(q toast) === null" 12
}

no_sideways_scroll() {
  eventually "$1: no sideways scroll" "document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1" 5
}

# no_secrets <name> <log directory> <pattern...>: there is an audit log, and no line of it matches.
no_secrets() {
  local name=$1 dir=$2 pattern lines hits patterns=(); shift 2
  for pattern in "$@"; do patterns+=(-e "$pattern"); done
  lines=$(cat "$dir"/audit-*.jsonl 2>/dev/null | wc -l)
  hits=$(cat "$dir"/audit-*.jsonl 2>/dev/null | grep -c "${patterns[@]}")
  if [ "$lines" -gt 0 ] && [ "$hits" = 0 ]; then ok "$name"; else ko "$name" "$hits of $lines lines match"; fi
}

# open_palette <check name>: opens the Cmd+K palette from whichever of its buttons is on screen.
open_palette() {
  js "[...document.querySelectorAll('[data-testid=palette-open]')].find(e => e.getClientRects().length > 0)?.click(); true" >/dev/null
  eventually "$1" "$(q palette-input) !== null" 5
}
# pick <text> <title>: types into the palette, waits for the first result to hold the title, chooses it.
pick() {
  ab fill '[data-testid="palette-input"]' "$1" >/dev/null 2>&1 || ko "type $1 into the palette"
  eventually "the palette offers: $2" "document.querySelector('[data-testid=palette-result] [data-title]')?.textContent.includes('$2') === true" 6
  ab press Enter >/dev/null 2>&1
}

# machine <dir> <aipm arguments>: the aipm command as on another machine: a home folder, data
# directory and project folder of its own under <dir>, and nothing of this machine's set-up.
machine() {
  local dir=$1; shift
  mkdir -p "$dir/project/.git"
  (cd "$dir/project" && exec env -u AIPM_URL -u AIPM_TOKEN -u AIPM_PROJECT -u AIPM_CA -u CLAUDE_CODE_SESSION_ID \
    HOME="$dir" AIPM_HOME="$dir/.aipm" AIPM_SESSION="claude:$(basename "$dir")" "$BIN" "$@")
}

# machine_asks <dir> <connect arguments>: `aipm connect` in the background, waiting to be let in.
# What it prints goes to <dir>/connect.out, its exit code to the last line. Sets CONNECT (the
# process) and CODE (the code it shows).
machine_asks() {
  local dir=$1; shift
  mkdir -p "$dir/project/.git"; : >"$dir/connect.out"
  (cd "$dir/project" && exec env -u AIPM_URL -u AIPM_TOKEN -u AIPM_PROJECT -u AIPM_CA -u CLAUDE_CODE_SESSION_ID \
    HOME="$dir" AIPM_HOME="$dir/.aipm" "$BIN" connect "$@" </dev/null >"$dir/connect.out" 2>&1) &
  CONNECT=$!; CODE=""
  for _ in $(seq 1 100); do
    CODE=$(grep -oE '\b[B-DF-HJ-NP-TV-XZ]{4}-[B-DF-HJ-NP-TV-XZ]{4}\b' "$dir/connect.out" | head -1)
    [ -n "$CODE" ] && return 0
    kill -0 "$CONNECT" 2>/dev/null || break
    sleep 0.1
  done
  ko "a machine asks to be let in" "$(head -c 400 "$dir/connect.out")"
  return 1
}

# machine_done <name> <dir> <exit code> <text>: the waiting `aipm connect` ended by itself, with
# this exit code and this text.
machine_done() {
  local name=$1 dir=$2 want=$3 text=$4 code
  for _ in $(seq 1 150); do kill -0 "$CONNECT" 2>/dev/null || break; sleep 0.1; done
  if kill -0 "$CONNECT" 2>/dev/null; then
    kill "$CONNECT"; wait "$CONNECT" 2>/dev/null
    ko "$name" "it still waits: $(tail -c 300 "$dir/connect.out")"
    return 1
  fi
  wait "$CONNECT"; code=$?
  CONNECT=""
  contains "$name" "$(cat "$dir/connect.out"; echo "exit=$code")" "$text"
  [ "$code" = "$want" ] || ko "$name: exit code $want" "it was $code"
}

# json <key>: the value of a string or number in the JSON on standard input.
json() { grep -oE "\"$1\": ?(\"[^\"]*\"|[0-9]+)" | head -1 | sed -E 's/^"[^"]*": ?//; s/^"//; s/"$//'; }

# close_card <name> <text>: the request on the card has ended with this text; closing takes it away.
# The card of the next request waits for that.
close_card() {
  # The second question takes clicks until it has faded out.
  eventually "$1" "$(q pairing-result)?.textContent.includes('$2') === true && $(q confirm-dialog) === null" 15
  tap pairing-close
  eventually "closing takes the card away" "$(q pairing-result) === null" 5
}

# card_for <name> <code>: the page shows a request to be let in with this code, ready to be answered.
card_for() {
  [ ${#2} = 9 ] || { ko "$1" "there is no code to look for: “$2”"; return 1; } # an empty one is in every card
  eventually "$1" "$(q pairing-code)?.textContent.replace(/\\s/g, '').includes('$2') === true" 15
  eventually "its buttons wake up after a moment, so nothing is approved by accident" "(b => b !== null && !b.disabled && b.getAttribute('aria-disabled') !== 'true')($(q pairing-approve))" 5
}

# summary: the last lines of a run; fails when a check failed.
summary() {
  printf "\n"
  if [ "$fail" -eq 0 ]; then
    printf "${G}All %d real-browser checks passed in %s.${N}\n" "$pass" "$BROWSER"
  else
    printf "${R}%d of %d checks failed in %s:${N}\n" "$fail" "$((pass + fail))" "$BROWSER"
    for f in "${failed[@]}"; do printf "  ${R}✘${N} %s\n" "$f"; done
    return 1
  fi
}
