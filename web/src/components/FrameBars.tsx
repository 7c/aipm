import { useState } from "react";
import { Link, NavLink, useMatch } from "react-router-dom";
import { DialogTrigger } from "@ui-sdk/react/dialog";
import { Popover, PopoverContent, PopoverTrigger } from "@ui-sdk/react/popover";
import { Toggle } from "@ui-sdk/react/toggle";
import { cx } from "../lib/cx";
import { useGrouped } from "../lib/prefs";
import { byPresence } from "../lib/projects";
import { ATTENTION } from "../lib/status";
import { THEMES as COLOUR_THEMES } from "../lib/themes";
import { fmtAgo, useNow } from "../lib/time";
import { useScrolled } from "../lib/viewport";
import { AgentFace, moodOfAttention } from "./Bot";
import { GroupToggle } from "./GroupToggle";
import { COMMAND_KEY, FIND_ICON, LIVE_META, NAV, NOTIFY_META, THEMES, type FrameProps } from "./frameParts";
import { Picker } from "./kit";
import { PairingCard } from "./PairingCard";
import { Dot, Ref } from "./ui";

/** So many projects are listed at the side at once; the others are one press away. */
const SHOWN = 16;
/** And at least so many of the silent ones, however many are in progress. */
const SILENT_SHOWN = 5;

function Icon({ d, className = "size-5" }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 20 20" className={cx("shrink-0", className)} fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  );
}

/** How many findings of the Security list wait for the human, beside its entry in the navigation. */
function SecurityWaiting({ count, className }: { count: number; className?: string }) {
  if (count <= 0) return null;
  return (
    <span data-testid="security-waiting" title={`${count} security ${count === 1 ? "finding waits" : "findings wait"} for you`} className={className}>
      <Needs count={count} />
      <span className="sr-only">wait for you</span>
    </span>
  );
}

/**
 * How much feedback is new to the human, beside its entry in the navigation. Feedback asks
 * nothing of them, so the number is quiet: never amber, and no part of what needs them.
 */
function FeedbackNew({ count, onRail, className }: { count: number; onRail?: boolean; className?: string }) {
  if (count <= 0) return null;
  return (
    <span data-testid="feedback-new" title={`${count} new in Feedback: handed in or written on since you looked`} className={className}>
      {/* The shape of the number of what needs the human, so that it fits its place on a phone of 360 px; only the colour is quiet. */}
      <span className={cx("min-w-5 rounded-full px-1.5 text-center text-2xs leading-5 font-semibold tabular-nums", onRail ? "bg-white/15 text-white" : "bg-neutral-fill text-fg")}>
        {count}
      </span>
      <span className="sr-only">new</span>
    </span>
  );
}

/** How many things wait on the human. Amber means this and nothing else, everywhere. */
function Needs({ count, className }: { count: number; className?: string }) {
  return (
    <span className={cx("min-w-5 rounded-full bg-warn-fill px-1.5 text-center text-2xs leading-5 font-semibold text-onfill tabular-nums", className)}>
      {count}
    </span>
  );
}

function Live({ live, onRail }: { live: FrameProps["live"]; onRail?: boolean }) {
  const meta = LIVE_META[live];
  // Not connected yet is nothing that needs the human.
  const tone = meta.tone === "warn" ? "neutral" : meta.tone;
  return (
    <span
      title={meta.title}
      data-testid="live-indicator"
      data-state={live}
      role="status"
      className={cx("flex items-center gap-1.5 text-xs", onRail ? "text-rail-muted" : "text-muted")}
    >
      <Dot tone={tone} pulse={live !== "live"} onRail={onRail} />
      <span className={cx(!onRail && live === "live" && "max-sm:sr-only")}>{meta.label}</span>
    </span>
  );
}

type RowClass = (state: { isActive: boolean }) => string;

/** One project at the side: how its agent is doing, and how much of it waits on the human. */
function RailProject({ project, needs, className }: FrameProps["projects"][number] & { className: RowClass }) {
  const now = useNow();
  const heard = project.presence === "silent" && project.last_sign_at ? `, last sign of an agent ${fmtAgo(project.last_sign_at, now)}` : "";
  return (
    <li>
      <NavLink
        to={`/p/${project.handle}`}
        data-testid={`rail-${project.handle}`}
        title={`${project.name} (${project.handle}): ${ATTENTION[project.attention].label}${heard}`}
        className={className}
      >
        <AgentFace mood={moodOfAttention(project.attention)} size={20} still={project.attention !== "working"} title={`Agent ${ATTENTION[project.attention].label}`} />
        <span className="min-w-0 flex-1 truncate">{project.name}</span>
        {needs > 0 && (
          <>
            <Needs count={needs} />
            <span className="sr-only">need you</span>
          </>
        )}
      </NavLink>
    </li>
  );
}

/** The bar at the side: where to go, every project with what waits in it, and how the page is drawn. */
export function Rail(p: FrameProps) {
  const here = useMatch("/p/:handle/*")?.params.handle;
  const [all, setAll] = useState(false);
  const { grouped } = useGrouped();
  const groups = grouped ? byPresence(p.projects, (x) => x.project, ({ project, needs }) => needs > 0 || project.attention === "needs_you") : undefined;
  // What needs the human, the project being looked at, and in the groups where an agent is at
  // work, are never behind the button; and of the silent ones the first few.
  const inOrder = groups?.flatMap((g) => g.items) ?? p.projects;
  const room = groups ? Math.max(SHOWN, groups[0]!.items.length + SILENT_SHOWN) : SHOWN;
  const listed = inOrder.filter(({ project, needs }, i) => all || i < room || needs > 0 || project.handle === here);
  const inSight = new Set(listed);
  const row = "flex min-h-8 items-center gap-2.5 rounded-lg px-2 text-sm";
  const rowClass = ({ isActive }: { isActive: boolean }) =>
    cx(row, isActive ? "bg-rail-on font-semibold text-white" : "text-rail-muted hover:bg-rail-on hover:text-white");
  const small = "rounded-lg px-2 py-1 text-xs text-rail-muted hover:bg-rail-on hover:text-white";
  return (
    <aside data-testid="rail" className="sticky top-0 flex h-dvh flex-col bg-rail text-white">
      <div className="flex items-center justify-between py-3 pr-4 pl-3">
        <Link to="/" data-testid="nav-logo" aria-label="AIPM home" className="flex items-center gap-2 rounded-lg px-1 text-lg font-bold">
          <AgentFace mood={p.calling > 0 ? "asking" : "working"} size={28} still title="AIPM" />
          AIPM
        </Link>
        <Live live={p.live} onRail />
      </div>
      <div className="px-3">
        <DialogTrigger
          shortcut="mod+k"
          data-testid="palette-open"
          aria-label="Quick actions: switch, find or act"
          className="flex min-h-9 w-full items-center gap-2 rounded-lg bg-rail-on px-2 text-left text-sm text-rail-muted hover:text-white"
        >
          <Icon d={FIND_ICON} className="size-4" />
          <span className="flex-1">Find or act</span>
          <kbd className="font-mono text-2xs">{COMMAND_KEY}</kbd>
        </DialogTrigger>
      </div>
      <nav aria-label="Main" className="space-y-0.5 px-3 pt-3">
        {NAV.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.to === "/"} className={rowClass} data-testid={n.testId}>
            <Icon d={n.icon} className="size-4.5" />
            <span className="flex-1">{n.label}</span>
            {n.to === "/" && p.needsYou.count > 0 && (
              <span data-testid="needs-you-count" title={p.needsYou.words}>
                <Needs count={p.needsYou.count} />
                <span className="sr-only">need you</span>
              </span>
            )}
            {n.to === "/security" && <SecurityWaiting count={p.security} />}
            {n.to === "/feedback" && <FeedbackNew count={p.feedback} onRail />}
          </NavLink>
        ))}
      </nav>
      <nav aria-label="Projects" className="mt-4 min-h-0 flex-1 overflow-y-auto px-3 pb-3 [scrollbar-color:var(--rail-on)_transparent] [scrollbar-width:thin]">
        {p.projects.length > 0 && (
          <div className={cx("flex items-center justify-between pl-2", groups ? "pb-2" : "pb-1")}>
            <h2 className="text-xs font-normal text-rail-muted">Projects</h2>
            <GroupToggle testId="rail-group" className={cx(small, "flex items-center gap-1.5 data-pressed:bg-rail-on data-pressed:text-white")} />
          </div>
        )}
        {groups && p.projects.length > 0 ? (
          groups.map((g) => (
            <div key={g.presence} data-testid={`rail-${g.presence}`} className="pb-3">
              <h3 className="px-2 pb-1 text-xs font-semibold text-white">
                {g.label} <span className="font-normal text-rail-muted tabular-nums">{g.items.length}</span>
              </h3>
              {g.items.length === 0 ? (
                <p className="px-2 text-xs text-rail-muted">{g.none}</p>
              ) : (
                <ul aria-label={g.label} className="space-y-0.5">
                  {g.items.filter((x) => inSight.has(x)).map((x) => (
                    <RailProject key={x.project.id} {...x} className={rowClass} />
                  ))}
                </ul>
              )}
            </div>
          ))
        ) : (
          <ul className="space-y-0.5">
            {listed.map((x) => (
              <RailProject key={x.project.id} {...x} className={rowClass} />
            ))}
          </ul>
        )}
        {p.projects.length > SHOWN && (all || listed.length < p.projects.length) && (
          <button type="button" data-testid="rail-all" aria-expanded={all} onClick={() => setAll(!all)} className={cx(small, "mt-1")}>
            {all ? "Show fewer" : `Show all ${p.projects.length}`}
          </button>
        )}
      </nav>
      <div className="space-y-2 border-t border-rail-on px-3 py-3">
        <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-1.5">
          <Picker small onRail label="Light or dark" testId="mode-toggle" value={p.theme} onChange={p.setTheme} options={THEMES} />
          <Picker small onRail label="Colour theme" testId="colour-theme" value={p.colour} onChange={p.setColour} options={COLOUR_THEMES.map((t) => ({ value: t.name, label: t.label }))} />
        </div>
        <Account {...p} className={small} />
      </div>
    </aside>
  );
}

/** Alerts, the vault, and on a server with a sign-in the tokens and the way out. */
function Account({ notify, account, className }: Pick<FrameProps, "notify" | "account"> & { className: string }) {
  return (
    <div className="-mx-1 flex flex-wrap gap-x-0.5">
      {notify.state !== "unsupported" && (
        <Toggle
          pressed={notify.state === "on"}
          onPressedChange={() => void notify.toggle()}
          title={NOTIFY_META[notify.state].title}
          aria-label="Browser alerts for new decisions"
          data-testid="notify-toggle"
          data-state={notify.state}
          className={className}
        >
          {NOTIFY_META[notify.state].label}
        </Toggle>
      )}
      <Link to="/vault" data-testid="account-vault" title="Temporary accounts for projects on your databases and services" className={className}>
        Vault
      </Link>
      {account && (
        <>
          <Link to="/tokens" data-testid="account-tokens" title="Tokens for agents on other machines" className={className}>
            Tokens
          </Link>
          <button type="button" data-testid="sign-out" title="Sign out of this server" disabled={account.leaving} onClick={account.signOut} className={className}>
            Sign out
          </button>
        </>
      )}
    </div>
  );
}

/** Where there is no room at the side: a bar across the top, and on a phone the navigation at the bottom. */
export function Bar(p: FrameProps) {
  const here = useMatch("/p/:handle/*")?.params.handle;
  // Once the heading of a project's page is out of sight, the bar says on a phone whose page it is.
  const scrolled = useScrolled(120);
  const project = scrolled ? p.projects.find((x) => x.project.handle === here)?.project : undefined;
  // Seven of them stand side by side on a phone of 360 px, the last of them the search; what is
  // one more than that (Docs) is behind the button with the three dots. They share the row
  // evenly, and one whose name is wider than its share ("Feedback") takes what its name needs
  // from the others. The letters stand a little closer there, and a name stays on one line. The entry of the open page is told by its colour and the line
  // above it; heavier letters would make the longest name ("Heatmap") wider than its place.
  const cell = "flex items-center justify-center max-sm:h-14 max-sm:flex-1 max-sm:flex-col max-sm:gap-0.5 max-sm:text-xs max-sm:tracking-tight max-sm:whitespace-nowrap";
  const navClass = ({ isActive }: { isActive: boolean }) =>
    cx(
      cell,
      "sm:min-h-9 sm:rounded-lg sm:px-3 sm:text-sm",
      isActive ? "text-accent max-sm:font-medium max-sm:shadow-[inset_0_2px_0_var(--accent)] sm:bg-accent-soft sm:font-semibold" : "text-muted hover:text-fg",
    );
  const item = "flex min-h-11 items-center rounded-lg px-3 text-sm text-fg hover:bg-neutral-fill";
  // A number beside an entry: above its icon on a phone, after its name otherwise.
  const beside = "max-sm:absolute max-sm:top-1 max-sm:left-1/2 max-sm:ml-1.5 sm:ml-1.5";
  const row = "flex items-center justify-between gap-3 px-3 text-sm text-muted";
  return (
    /* No backdrop filter here: it would trap the phone nav's fixed position inside the header. */
    <header className="sticky top-0 z-30 border-b border-line bg-panel">
      <div className="flex h-13 items-center gap-1.5 px-3 sm:px-5">
        <Link to="/" data-testid="nav-logo" aria-label="AIPM home" className="flex min-h-11 min-w-0 items-center gap-2 text-lg font-bold">
          <AgentFace mood={p.calling > 0 ? "asking" : "working"} size={28} still title="AIPM" />
          <span className={cx(project && "max-sm:hidden")}>AIPM</span>
        </Link>
        {project && (
          <Link to={`/p/${project.handle}`} className="flex min-h-11 min-w-0 items-center gap-1.5 text-sm font-semibold sm:hidden">
            <span className="truncate">{project.name}</span>
            <Ref className="shrink-0">{project.handle}</Ref>
          </Link>
        )}
        <nav
          aria-label="Main"
          className="max-sm:fixed max-sm:inset-x-0 max-sm:bottom-0 max-sm:z-30 max-sm:flex max-sm:border-t max-sm:border-line max-sm:bg-panel max-sm:pb-[env(safe-area-inset-bottom)] sm:ml-3 sm:flex sm:min-w-0 sm:flex-1 sm:items-center sm:gap-1"
        >
          {NAV.filter((n) => !n.menu).map((n) => (
            <NavLink key={n.to} to={n.to} end={n.to === "/"} className={(state) => cx(navClass(state), "relative")} data-testid={n.testId}>
              <Icon d={n.icon} className="size-5 sm:hidden" />
              {n.label}
              {n.to === "/security" && <SecurityWaiting count={p.security} className={beside} />}
              {n.to === "/feedback" && <FeedbackNew count={p.feedback} className={beside} />}
            </NavLink>
          ))}
          <DialogTrigger
            shortcut="mod+k"
            data-testid="palette-open"
            aria-label="Quick actions: switch, find or act"
            className={cx(cell, "text-muted hover:text-fg sm:ml-2 sm:min-h-9 sm:max-w-xs sm:min-w-0 sm:flex-1 sm:justify-start sm:gap-2 sm:rounded-lg sm:border sm:border-ink sm:px-2.5 sm:text-sm")}
          >
            <Icon d={FIND_ICON} className="size-5 sm:size-4" />
            <span className="sm:hidden">Find</span>
            <span className="truncate max-sm:hidden">Find or act</span>
          </DialogTrigger>
        </nav>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          {p.needsYou.count > 0 && (
            <Link to="/" data-testid="needs-you-count" title={p.needsYou.words} className="flex min-h-11 items-center gap-1.5 px-1 text-xs font-semibold whitespace-nowrap">
              <Needs count={p.needsYou.count} />
              <span>need you</span>
            </Link>
          )}
          <Live live={p.live} />
          <Popover>
            <PopoverTrigger data-testid="frame-more" aria-label="Colours, alerts and account" className="-mr-2 grid size-11 place-items-center rounded-lg text-muted hover:text-fg">
              <Icon d="M4 10h.01M10 10h.01M16 10h.01" className="size-6 [stroke-width:3]" />
            </PopoverTrigger>
            <PopoverContent align="end" sideOffset={4} aria-label="Colours, alerts and account" className="popup w-64 space-y-1 p-2" data-testid="frame-menu">
              <div className={row}>
                Light or dark
                <Picker label="Light or dark" testId="mode-toggle" value={p.theme} onChange={p.setTheme} options={THEMES} />
              </div>
              <div className={row}>
                Colour
                <Picker label="Colour theme" testId="colour-theme" value={p.colour} onChange={p.setColour} options={COLOUR_THEMES.map((t) => ({ value: t.name, label: t.label }))} />
              </div>
              <div className="border-t border-line pt-1">
                {/* What has no place in the row of seven. */}
                {NAV.filter((n) => n.menu).map((n) => (
                  <NavLink key={n.to} to={n.to} data-testid={n.testId} className={({ isActive }) => cx(item, "gap-2.5", isActive && "font-semibold text-accent")}>
                    <Icon d={n.icon} className="size-4.5 text-muted" />
                    {n.label}
                  </NavLink>
                ))}
                <Account {...p} className={item} />
              </div>
            </PopoverContent>
          </Popover>
        </div>
      </div>
      {p.account && <PairingCard pairings={p.pairings} />}
    </header>
  );
}
