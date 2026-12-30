import type { ComponentProps, HTMLAttributes, ReactNode } from "react";
import { Button as SdkButton } from "@ui-sdk/react/button";
import type { Tone } from "../lib/status";
import { cx } from "../lib/cx";
import { Doodle, type DoodleKind } from "./Bot";

export { cx };

/** Makes a link a comfortable touch target on phones without changing it on desktop. */
export const TAP = "max-md:inline-flex max-md:min-h-11 max-md:items-center";

/** A link among a few that stand side by side as the views of one page; the one that is open is underlined. */
export const TAB_LINK =
  "inline-flex shrink-0 items-center py-2 text-sm whitespace-nowrap text-muted hover:text-fg focus-visible:-outline-offset-3 max-md:min-h-11 max-md:min-w-11 " +
  "aria-[current=page]:font-semibold aria-[current=page]:text-fg aria-[current=page]:shadow-[inset_0_-2px_0_var(--accent)]";

/** Title first, then the ref: the one way AIPM writes an item in plain text. */
export function formatTitled(title: string, code: string): string {
  return `${title} · ${code}`;
}

/** Only what needs the human is filled, and what is under way has a tint; the rest is a quiet word. */
const PILL_TONE: Record<Tone, string> = {
  neutral: "text-muted",
  warn: "bg-warn-fill text-onfill",
  info: "bg-info-soft text-info",
  ok: "text-ok",
  bad: "bg-bad-soft text-bad",
  rev: "bg-rev-soft text-rev",
  faint: "text-muted",
};

/** A status of this tone is a word without a background, so it can stand at an edge (`flush`). */
export function quiet(tone: Tone): boolean {
  return tone === "neutral" || tone === "ok" || tone === "faint";
}

const DOT_TONE: Record<Tone, string> = {
  neutral: "bg-faint",
  warn: "bg-warn-line",
  info: "bg-info",
  ok: "bg-ok",
  bad: "bg-bad",
  rev: "bg-rev",
  faint: "bg-panel",
};
/** On the dark bar at the side. */
const DOT_ON_RAIL: Partial<Record<Tone, string>> = { ok: "bg-ok-fill", neutral: "bg-rail-muted", bad: "bg-bad-fill" };

/** A status bead; the faintest one is only an outline. */
export function Dot({ tone, pulse, onRail, className }: { tone: Tone; pulse?: boolean; onRail?: boolean; className?: string }) {
  return (
    <span
      aria-hidden
      className={cx(
        "inline-block size-2 shrink-0 rounded-full",
        tone === "faint" && "border border-ink",
        (onRail && DOT_ON_RAIL[tone]) || DOT_TONE[tone],
        pulse && "breathe",
        className,
      )}
    />
  );
}

export function Pill({
  tone,
  pulse,
  flush,
  children,
  className,
  ...rest
}: HTMLAttributes<HTMLSpanElement> & { tone: Tone; pulse?: boolean; /** Without room at its sides, for a quiet one that starts a line. */ flush?: boolean }) {
  return (
    <span
      {...rest}
      className={cx(
        "inline-flex items-center gap-1.5 rounded-pill py-px text-xs font-medium whitespace-nowrap",
        !flush && "px-2",
        PILL_TONE[tone],
        className,
      )}
    >
      {pulse && <span aria-hidden className="breathe inline-block size-1.5 rounded-full bg-current" />}
      {children}
    </span>
  );
}

/**
 * A handle, ref or code. Always monospace, and always shown beside a title. strong is for what a
 * person says to an agent, such as T4: it has to be found at a glance in a list. Handles and ids
 * only tell things apart, and stay quiet.
 */
export function Ref({ children, className, title, strong }: { children: ReactNode; className?: string; title?: string; strong?: boolean }) {
  return (
    <span
      title={title}
      className={cx(
        "font-mono leading-[inherit] whitespace-nowrap",
        strong ? "rounded bg-neutral-fill px-[0.35em] py-px text-[0.92em] font-semibold text-fg" : "text-[0.86em] font-normal text-muted",
        className,
      )}
    >
      {children}
    </span>
  );
}

/** Title first, ref beside it: "Webhook handlers · M6". Never a bare ref. */
export function Titled({
  title,
  code,
  className,
  codeTitle,
}: {
  title: string;
  code: string;
  className?: string;
  codeTitle?: string;
}) {
  return (
    <span
      className={cx("min-w-0", className)}
      data-titled={formatTitled(title, code)}
    >
      {/* A space and no margin: a ref that goes to the next line starts at its edge. */}
      <span className="min-w-0 break-words">{title}</span>{" "}
      <Ref strong={!code.startsWith("0x")} title={codeTitle} className="shrink-0">
        {code}
      </Ref>
    </span>
  );
}

export function ProgressBar({
  done,
  total,
  thin,
  className,
}: {
  done: number;
  total: number;
  /** For how far one is in a round, where it says less than the words beside it. */
  thin?: boolean;
  className?: string;
}) {
  const pct = total > 0 ? Math.round((Math.min(done, total) / total) * 100) : 0;
  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={total}
      aria-valuenow={done}
      aria-label={`${done} of ${total} done`}
      data-testid="progress-bar"
      data-done={done}
      data-total={total}
      className={cx("w-full overflow-hidden rounded-full bg-neutral-fill", thin ? "h-1" : "h-1.5", className)}
    >
      <div className={cx("h-full transition-[width] duration-500", thin ? "bg-accent" : "bg-progress")} style={{ width: `${pct}%` }} />
    </div>
  );
}

/** ghost: without an outline until the pointer is on it. quiet: the same for what is seldom chosen. remove: the same for taking something away. */
type ButtonKind = "primary" | "default" | "ghost" | "quiet" | "remove" | "danger";

const BUTTON_KIND: Record<ButtonKind, string> = {
  primary: "control pressable bg-primary text-onprimary",
  default: "control pressable bg-panel text-fg",
  danger: "control pressable bg-bad text-panel",
  ghost: "border border-transparent text-muted hover:bg-neutral-fill hover:text-fg",
  quiet: "border border-transparent text-muted hover:bg-neutral-fill hover:text-fg",
  remove: "border border-transparent text-bad hover:bg-bad-soft",
};

export function buttonClass(kind: ButtonKind = "default", small = false, className?: string): string {
  return cx(
    "inline-flex items-center justify-center gap-1.5 rounded-xl select-none",
    "disabled:opacity-55 data-disabled:opacity-55",
    kind === "quiet" ? "font-normal" : "font-semibold",
    small ? "px-2.5 py-0.5 text-xs" : cx("py-1.5 text-sm", kind === "quiet" ? "px-2.5" : "px-3.5"),
    BUTTON_KIND[kind],
    className,
  );
}

/** The behaviour library's Button (pending state, announcements), drawn as AIPM draws a control. */
export function Button({
  kind = "default",
  small,
  className,
  ...rest
}: ComponentProps<typeof SdkButton> & { kind?: ButtonKind; small?: boolean }) {
  return <SdkButton {...rest} className={buttonClass(kind, small, typeof className === "string" ? className : undefined)} />;
}

export function Panel({ children, className, ...rest }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={cx("card rounded-2xl bg-panel", className)}>
      {children}
    </div>
  );
}

/** A list to work through: rows with lines between them and no box around, so that they start where the heading does. */
export function Rows({ children, className, ...rest }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={cx("divide-y divide-line border-y border-line", className)}>
      {children}
    </div>
  );
}

export function SectionTitle({
  children,
  count,
  tone,
  aside,
}: {
  children: ReactNode;
  count?: number;
  /** The human is needed for these. */
  tone?: "warn";
  aside?: ReactNode;
}) {
  return (
    <div className="mb-2.5 flex flex-wrap items-center gap-2">
      <h2 className={cx("text-lg leading-none font-semibold", count === undefined && "mr-auto")}>{children}</h2>
      {count !== undefined && (
        <span
          data-testid="section-count"
          className={cx(
            "mr-auto text-xs leading-5 tabular-nums",
            tone === "warn" ? "rounded-full bg-warn-fill px-1.5 font-semibold text-onfill" : "font-normal text-muted",
          )}
        >
          {count}
        </span>
      )}
      {aside && <div className="flex items-center gap-2">{aside}</div>}
    </div>
  );
}

export function Empty({
  title,
  children,
  doodle = "empty",
}: {
  title: string;
  children?: ReactNode;
  doodle?: DoodleKind;
}) {
  return (
    <div data-testid="empty-state" className="px-4 py-7 text-center">
      <Doodle kind={doodle} />
      <p className="mt-3 text-base font-semibold text-fg">{title}</p>
      {children && <div className="mx-auto mt-1.5 max-w-xl text-sm text-muted">{children}</div>}
    </div>
  );
}

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <p
      role="alert"
      data-testid="error-note"
      className="rounded-xl bg-bad-soft px-3 py-2 text-sm font-medium text-bad"
    >
      {children}
    </p>
  );
}

export function Loading({ label = "Loading…" }: { label?: string }) {
  return (
    <p data-testid="loading" className="py-8 text-center text-sm text-muted">
      {label}
    </p>
  );
}

export function Code({ children }: { children: ReactNode }) {
  return (
    <code className="rounded-md bg-neutral-fill box-decoration-clone px-1 py-px font-mono text-code break-all text-fg">
      {children}
    </code>
  );
}

/** A command short enough to stay on one line, also on a phone. */
export function Command({ children }: { children: string }) {
  return (
    <span className="whitespace-nowrap">
      <Code>{children}</Code>
    </span>
  );
}

/**
 * The code of a request to be let in, for a person to compare with another screen. It never
 * wraps, and a screen reader spells it instead of trying to say it as a word.
 */
export function PairCode({ code, testId, className }: { code: string; testId: string; className?: string }) {
  return (
    <p>
      <span aria-hidden data-testid={testId} className={cx("block font-mono leading-none font-bold whitespace-nowrap text-fg", className)}>
        {code}
      </span>
      <span className="sr-only">{spellCode(code)}</span>
    </p>
  );
}

/** "WDJB-MJHT" letter by letter, with a pause in the middle. */
export function spellCode(code: string): string {
  return code
    .split("-")
    .map((half) => [...half].join(" "))
    .join(", ");
}

/** The dominant stacks a project is built with, as tagged by its agent. */
export function StackChips({ stacks, className }: { stacks: string[]; className?: string }) {
  if (stacks.length === 0) return null;
  return (
    <span className={cx("flex flex-wrap items-center gap-1", className)} data-testid="stacks" aria-label="Built with">
      {stacks.map((s) => (
        <span
          key={s}
          data-testid="stack-chip"
          className="rounded-md bg-neutral-fill px-1.5 text-2xs leading-5 font-normal whitespace-nowrap text-muted"
        >
          {s}
        </span>
      ))}
    </span>
  );
}
