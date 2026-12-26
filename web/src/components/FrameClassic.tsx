import { Link, NavLink } from "react-router-dom";
import { DialogTrigger } from "@ui-sdk/react/dialog";
import { Toggle } from "@ui-sdk/react/toggle";
import { cx } from "../lib/cx";
import { LOOKS, THEMES as COLOUR_THEMES } from "../lib/themes";
import { AgentFace } from "./Bot";
import { COMMAND_KEY, LIVE_META, NAV, NOTIFY_META, THEMES, type FrameProps } from "./frameParts";
import { Picker } from "./kit";
import { PairingCard } from "./PairingCard";
import { Dot } from "./ui";

/*
 * One nav element for both layouts: inline in the top bar from 640px up, and a fixed
 * thumb-reach bar along the bottom edge on phones.
 */
const NAV_CELL =
  "flex items-center justify-center font-display font-semibold max-sm:h-14 max-sm:flex-col max-sm:gap-0.5 max-sm:text-xs";

function navClass({ isActive }: { isActive: boolean }) {
  return cx(
    NAV_CELL,
    "sm:rounded-xl sm:edge sm:px-3 sm:py-0.5 sm:text-sm",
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

/** The bar of the classic look, across the top, with the navigation at the bottom of a phone. */
export function ClassicBar({ calling, needsYou, live, notify, account, colour, setColour, look, setLook, theme, setTheme, pairings }: FrameProps) {
  const liveMeta = LIVE_META[live];
  return (
    /* No backdrop filter here: it would trap the phone nav's fixed position inside the header. */
    <header className="sticky top-0 z-30 edge-b border-ink bg-bg">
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
          className="max-sm:fixed max-sm:inset-x-0 max-sm:bottom-0 max-sm:z-30 max-sm:grid max-sm:grid-cols-4 max-sm:edge-t max-sm:border-ink max-sm:bg-panel max-sm:pb-[env(safe-area-inset-bottom)] sm:flex sm:min-w-0 sm:flex-1 sm:items-center sm:gap-1"
        >
          {NAV.map((n) => (
            <NavLink key={n.to} to={n.to} end={n.to === "/"} className={navClass} data-testid={n.testId}>
              <Icon d={n.icon} />
              {n.label}
            </NavLink>
          ))}
          <DialogTrigger
            shortcut="mod+k"
            data-testid="palette-open"
            aria-label="Quick actions: switch, find or act"
            className={cx(
              NAV_CELL,
              "text-muted",
              "sm:ml-2 sm:min-w-0 sm:flex-1 sm:justify-start sm:gap-2 sm:rounded-xl sm:edge sm:border-ink sm:bg-panel sm:px-3 sm:py-1 sm:text-left sm:font-sans sm:text-sm sm:font-normal md:max-w-xs",
            )}
          >
            <Icon d="M8.5 14a5.5 5.5 0 1 1 0-11 5.5 5.5 0 0 1 0 11zM13 13l4 4" />
            <span className="sm:hidden">Find</span>
            <span className="truncate max-sm:hidden">Switch, find or act…</span>
            <kbd className="ml-auto rounded-md edge-thin border-ink px-1 font-mono text-3xs whitespace-nowrap text-fg max-lg:hidden">
              {COMMAND_KEY}
            </kbd>
          </DialogTrigger>
        </nav>

        <div className="ml-auto flex items-center gap-1.5">
          {needsYou.count > 0 && (
            <Link
              to="/"
              data-testid="needs-you-count"
              title={needsYou.words}
              className="flex min-h-11 items-center"
            >
              <span className="hop flex items-center gap-1 rounded-full edge border-ink bg-warn-fill px-2 font-display text-xs font-bold text-onfill">
                <span className="tabular-nums">{needsYou.count}</span>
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
              className="rounded-xl edge border-transparent px-2 py-0.5 font-display text-xs font-medium text-muted hover:border-ink data-pressed:border-ink data-pressed:bg-ok-fill data-pressed:text-onfill max-md:hidden"
            >
              {NOTIFY_META[notify.state].label}
            </Toggle>
          )}
          {account && (
            <>
              <Link
                to="/tokens"
                data-testid="account-tokens"
                title="Tokens for agents on other machines"
                className="rounded-xl edge border-transparent px-2 py-0.5 font-display text-xs font-medium text-muted hover:border-ink max-md:hidden"
              >
                Tokens
              </Link>
              <button
                type="button"
                data-testid="sign-out"
                title="Sign out of this server"
                disabled={account.leaving}
                onClick={account.signOut}
                className="rounded-xl edge border-transparent px-2 py-0.5 font-display text-xs font-medium whitespace-nowrap text-muted hover:border-ink max-md:min-h-11"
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
              value={colour}
              onChange={setColour}
              options={COLOUR_THEMES.map((t) => ({ value: t.name, label: t.label }))}
            />
          </span>
          <span className="max-lg:hidden">
            <Picker small label="Look" testId="look" value={look} onChange={setLook} options={LOOKS} />
          </span>
          <Picker
            small
            label="Light or dark"
            testId="mode-toggle"
            value={theme}
            onChange={setTheme}
            options={THEMES}
          />
        </div>
      </div>
      {account && <PairingCard pairings={pairings} />}
    </header>
  );
}
