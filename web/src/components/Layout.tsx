import { useEffect, useState } from "react";
import { Link, NavLink, Outlet, useMatch, useNavigate } from "react-router-dom";
import { Dialog, DialogTrigger } from "@ui-sdk/react/dialog";
import { Toggle } from "@ui-sdk/react/toggle";
import { isLockedOut, useMe, useOverview, usePairings, usePatchSettings, useSettings, useSignOut } from "../api/queries";
import { SignIn } from "../pages/SignIn";
import { dropAsked } from "../lib/askIn";
import { cx } from "../lib/cx";
import { takeLoginLink } from "../lib/loginLink";
import { useNotifyToggle, useTheme, type NotifyState, type ThemeChoice } from "../lib/prefs";
import { openOtherTabs } from "../lib/tabs";
import { applyPageTheme, isThemeName, rememberThemes, THEMES as COLOUR_THEMES } from "../lib/themes";
import { NAVIGATE_EVENT, useLiveState, type LiveState } from "../live";
import { AgentFace } from "./Bot";
import { ConfirmHost, Picker, Toasts } from "./kit";
import { PairingCard } from "./PairingCard";
import { Palette } from "./Palette";
import { Dot } from "./ui";
import { UpdateNotice } from "./UpdateNotice";

const LIVE_META: Record<LiveState, { label: string; tone: "ok" | "warn" | "bad"; title: string }> = {
  live: { label: "live", tone: "ok", title: "Connected: changes appear as they happen" },
  connecting: { label: "connecting", tone: "warn", title: "Connecting to the live stream…" },
  offline: {
    label: "reconnecting",
    tone: "bad",
    title: "The live stream dropped. Retrying; data refreshes every 30 seconds meanwhile.",
  },
};

const THEMES: Array<{ value: ThemeChoice; label: string; hint: string }> = [
  { value: "system", label: "Auto", hint: "Follow the system" },
  { value: "light", label: "Light", hint: "Paper" },
  { value: "dark", label: "Dark", hint: "Night" },
];

const NOTIFY_META: Record<NotifyState, { label: string; title: string }> = {
  on: { label: "Alerts on", title: "Browser notifications are on: for new decisions, and when somebody asks to be let in. Press to turn off." },
  off: { label: "Alerts off", title: "Get a browser notification when an agent asks for a decision, or somebody asks to be let in." },
  blocked: { label: "Alerts blocked", title: "Notifications are blocked for this site in the browser settings." },
  unsupported: { label: "", title: "" },
};

/*
 * One nav element for both layouts: inline in the top bar from 640px up, and a fixed
 * thumb-reach bar along the bottom edge on phones.
 */
const NAV_CELL =
  "flex items-center justify-center font-display font-semibold max-sm:h-14 max-sm:flex-col max-sm:gap-0.5 max-sm:text-xs";

function navClass({ isActive }: { isActive: boolean }) {
  return cx(
    NAV_CELL,
    "sm:rounded-xl sm:border-2 sm:px-3 sm:py-0.5 sm:text-sm",
    isActive
      ? "text-fg max-sm:bg-warn-fill max-sm:text-onfill sm:border-ink sm:bg-warn-fill sm:text-onfill"
      : "text-muted hover:text-fg sm:border-transparent",
  );
}

function Icon({ d }: { d: string }) {
  return (
    <svg
      viewBox="0 0 20 20"
      className="size-5 sm:hidden"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d={d} />
    </svg>
  );
}

/**
 * The frame of the app. When the server asks who the browser is (remote mode) and the human
 * has not signed in, the sign-in page takes its place and nothing else is requested.
 */
export function Layout() {
  const me = useMe();
  const inside = me.data !== undefined && !isLockedOut(me.data);
  // The app asks who wants to be let in only after this page took its own request back, and so
  // did the other tabs: it would otherwise open with a card about this very browser.
  const [tookBack, setTookBack] = useState(false);
  useEffect(() => {
    if (!inside) return;
    let here = true;
    // Signed in: a request to be signed in is of no use any more, and neither is a sign-in link
    // that is followed here. The link is not used up, it may be meant for another browser.
    void dropAsked()
      .then(openOtherTabs)
      .then(() => here && setTookBack(true));
    const drop = () => void takeLoginLink();
    drop();
    window.addEventListener("hashchange", drop);
    return () => {
      here = false;
      setTookBack(false);
      window.removeEventListener("hashchange", drop);
    };
  }, [inside]);
  if (me.isPending) return null;
  if (isLockedOut(me.data)) return <SignIn />;
  return <Shell remote={me.data?.auth_required === true} listRequests={tookBack} />;
}

function Shell({ remote, listRequests }: { remote: boolean; listRequests: boolean }) {
  const navigate = useNavigate();
  const signOut = useSignOut();
  const live = useLiveState();
  const overview = useOverview();
  const { theme, setTheme } = useTheme();
  const notify = useNotifyToggle();
  const [paletteOpen, setPaletteOpen] = useState(false);
  // Counts openings, so the palette starts fresh each time: no leftover text or half-done step.
  const [paletteRun, setPaletteRun] = useState(0);

  // Colours: the global theme, unless the project being looked at has one of its own. The
  // whole page takes the project's colours, so it is recognised at a glance.
  const settings = useSettings();
  const patchSettings = usePatchSettings();
  const here = useMatch("/p/:handle/*")?.params.handle;
  const globalTheme = settings.data?.theme;
  const projects = overview.data?.projects;
  const projectTheme = projects?.find((p) => p.handle === here)?.theme ?? null;
  useEffect(() => {
    if (here && isThemeName(projectTheme)) applyPageTheme(projectTheme, here);
    else if (globalTheme) applyPageTheme(globalTheme);
  }, [here, projectTheme, globalTheme]);
  useEffect(() => {
    if (globalTheme && projects) rememberThemes(globalTheme, projects);
  }, [globalTheme, projects]);
  const setGlobalTheme = (next: string) => {
    if (isThemeName(next)) patchSettings.mutate({ theme: next });
  };

  const questions = overview.data?.decisions.length ?? 0;
  const waiting = overview.data?.waiting ?? [];
  const answeredTodos = waiting.filter((w) => w.kind === "todo_answered").length;
  const waitingItems = waiting.length - answeredTodos;
  const needsYou = questions + waiting.length;
  // Who asks to be let in. A server in local mode lets nobody in and is not asked.
  const pairings = usePairings(remote && listRequests);
  const wantIn = pairings.data?.filter((p) => p.state === "waiting").length ?? 0;
  const calling = needsYou + wantIn;
  const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

  useEffect(() => {
    document.title = calling > 0 ? `(${calling}) AIPM` : "AIPM";
  }, [calling]);

  useEffect(() => {
    const onNavigate = (e: Event) => {
      const url = (e as CustomEvent<string>).detail;
      if (typeof url === "string") navigate(url);
    };
    window.addEventListener(NAVIGATE_EVENT, onNavigate);
    return () => window.removeEventListener(NAVIGATE_EVENT, onNavigate);
  }, [navigate]);

  const liveMeta = LIVE_META[live];

  return (
    <Dialog
      open={paletteOpen}
      onOpenChange={(open) => {
        setPaletteOpen(open);
        if (open) setPaletteRun((n) => n + 1);
      }}
    >
      <div className="flex min-h-screen flex-col">
        {/* No backdrop filter here: it would trap the phone nav's fixed position inside the header. */}
        <header className="sticky top-0 z-30 border-b-2 border-ink bg-bg">
          <div className="mx-auto flex h-13 w-full max-w-[1320px] items-center gap-2 px-3 sm:px-5">
            <Link
              to="/"
              data-testid="nav-logo"
              aria-label="AIPM home"
              className="mr-1 flex min-h-11 items-center gap-1.5 font-display text-lg font-bold tracking-tight"
            >
              <AgentFace mood={calling > 0 ? "asking" : "working"} size={28} still title="AIPM" />
              <span>AIPM</span>
            </Link>

            <nav
              aria-label="Main"
              className="max-sm:fixed max-sm:inset-x-0 max-sm:bottom-0 max-sm:z-30 max-sm:grid max-sm:grid-cols-4 max-sm:border-t-2 max-sm:border-ink max-sm:bg-panel max-sm:pb-[env(safe-area-inset-bottom)] sm:flex sm:min-w-0 sm:flex-1 sm:items-center sm:gap-1"
            >
              <NavLink to="/" end className={navClass} data-testid="nav-home">
                <Icon d="M3 9.5 10 3l7 6.5V17h-4.5v-4.5h-5V17H3z" />
                Home
              </NavLink>
              <NavLink to="/board" className={navClass} data-testid="nav-board">
                <Icon d="M3 4h4v12H3zM8 4h4v8H8zM13 4h4v5h-4z" />
                Board
              </NavLink>
              <NavLink to="/docs" className={navClass} data-testid="nav-docs">
                <Icon d="M5 3h7l3 3v11H5zM12 3v3h3M8 10h4M8 13h4" />
                Docs
              </NavLink>
              <DialogTrigger
                shortcut="mod+k"
                data-testid="palette-open"
                aria-label="Quick actions: switch, find or act"
                className={cx(
                  NAV_CELL,
                  "text-muted",
                  "sm:ml-2 sm:min-w-0 sm:flex-1 sm:justify-start sm:gap-2 sm:rounded-xl sm:border-2 sm:border-ink sm:bg-panel sm:px-3 sm:py-1 sm:text-left sm:font-sans sm:text-sm sm:font-normal md:max-w-xs",
                )}
              >
                <Icon d="M8.5 14a5.5 5.5 0 1 1 0-11 5.5 5.5 0 0 1 0 11zM13 13l4 4" />
                <span className="sm:hidden">Find</span>
                <span className="truncate max-sm:hidden">Switch, find or act…</span>
                <kbd className="ml-auto rounded-md border-[1.5px] border-ink px-1 font-mono text-[10px] whitespace-nowrap text-fg max-lg:hidden">
                  {isMac ? "⌘K" : "Ctrl K"}
                </kbd>
              </DialogTrigger>
            </nav>

            <div className="ml-auto flex items-center gap-1.5">
              {needsYou > 0 && (
                <Link
                  to="/"
                  data-testid="needs-you-count"
                  title={[
                    questions > 0 && `${questions} open ${questions === 1 ? "decision" : "decisions"}`,
                    waitingItems > 0 && `${waitingItems} ${waitingItems === 1 ? "module or phase" : "modules or phases"}`,
                    answeredTodos > 0 && `${answeredTodos} answered ${answeredTodos === 1 ? "todo" : "todos"}`,
                  ]
                    .filter(Boolean)
                    .join(" and ") + " waiting for you"}
                  className="flex min-h-11 items-center"
                >
                  <span className="hop flex items-center gap-1 rounded-full border-2 border-ink bg-warn-fill px-2 font-display text-xs font-bold text-onfill">
                    <span className="tabular-nums">{needsYou}</span>
                    <span>need you</span>
                  </span>
                </Link>
              )}
              <span
                title={liveMeta.title}
                data-testid="live-indicator"
                data-state={live}
                role="status"
                className="flex items-center gap-1.5 px-1 font-display text-xs font-medium text-muted"
              >
                <Dot tone={liveMeta.tone} pulse={live !== "live"} />
                <span className="max-[400px]:sr-only">{liveMeta.label}</span>
              </span>
              {notify.state !== "unsupported" && (
                <Toggle
                  pressed={notify.state === "on"}
                  onPressedChange={() => void notify.toggle()}
                  title={NOTIFY_META[notify.state].title}
                  aria-label="Browser alerts for new decisions"
                  data-testid="notify-toggle"
                  data-state={notify.state}
                  className="rounded-xl border-2 border-transparent px-2 py-0.5 font-display text-xs font-medium text-muted hover:border-ink data-pressed:border-ink data-pressed:bg-ok-fill data-pressed:text-onfill max-md:hidden"
                >
                  {NOTIFY_META[notify.state].label}
                </Toggle>
              )}
              {remote && (
                <>
                  <Link
                    to="/tokens"
                    data-testid="account-tokens"
                    title="Tokens for agents on other machines"
                    className="rounded-xl border-2 border-transparent px-2 py-0.5 font-display text-xs font-medium text-muted hover:border-ink max-md:hidden"
                  >
                    Tokens
                  </Link>
                  <button
                    type="button"
                    data-testid="sign-out"
                    title="Sign out of this server"
                    disabled={signOut.isPending}
                    onClick={() => signOut.mutate()}
                    className="rounded-xl border-2 border-transparent px-2 py-0.5 font-display text-xs font-medium whitespace-nowrap text-muted hover:border-ink max-md:min-h-11"
                  >
                    Sign out
                  </button>
                </>
              )}
              <span className="max-sm:hidden">
                <Picker
                  small
                  label="Colour theme"
                  testId="colour-theme"
                  value={globalTheme ?? "sunny"}
                  onChange={setGlobalTheme}
                  options={COLOUR_THEMES.map((t) => ({ value: t.name, label: t.label }))}
                />
              </span>
              <Picker
                small
                label="Light or dark"
                testId="mode-toggle"
                value={theme}
                onChange={(next) => setTheme(next as ThemeChoice)}
                options={THEMES}
              />
            </div>
          </div>
          {remote && <PairingCard pairings={pairings.data} />}
        </header>

        <main className="mx-auto w-full max-w-[1320px] flex-1 px-3 pt-4 pb-24 sm:px-5 sm:pt-5 sm:pb-8">
          <Outlet />
        </main>
      </div>

      <Palette
        key={paletteRun}
        onDone={() => setPaletteOpen(false)}
        prefs={{
          theme,
          setTheme,
          alerts: notify.state,
          toggleAlerts: notify.toggle,
          palette: globalTheme ?? "sunny",
          setPalette: setGlobalTheme,
        }}
      />
      <UpdateNotice />
      <ConfirmHost />
      <Toasts />
    </Dialog>
  );
}
