import type { ComponentProps, HTMLAttributes, ReactNode } from "react";
import { Button as SdkButton } from "@ui-sdk/react/button";
import type { Tone } from "../lib/status";
import { cx } from "../lib/cx";
import { Doodle, type DoodleKind } from "./Bot";

export { cx };

/** Makes a link a comfortable touch target on phones without changing it on desktop. */
export const TAP = "max-md:inline-flex max-md:min-h-11 max-md:items-center";

/** Title first, then the ref: the one way AIPM writes an item in plain text. */
export function formatTitled(title: string, code: string): string {
  return `${title} · ${code}`;
}

/*
 * Bold flat fills keep dark text in both themes; the two quiet tones follow the theme. In the clear
 * look only what needs the human is filled and what is under way has a tint; the rest is a quiet word.
 */
const PILL_TONE: Record<Tone, string> = {
  neutral: "bg-neutral-fill text-fg border-ink clear:bg-transparent clear:text-muted",
  warn: "bg-warn-fill text-onfill border-ink",
  info: "bg-info-fill text-onfill border-ink clear:bg-info-soft clear:text-info",
  ok: "bg-ok-fill text-onfill border-ink clear:bg-transparent clear:text-ok",
  bad: "bg-bad-fill text-onfill border-ink clear:bg-bad-soft clear:text-bad",
  rev: "bg-rev-fill text-onfill border-ink clear:bg-rev-soft clear:text-rev",
  faint: "bg-transparent text-muted border-ink border-dashed",
};

/** In the clear look a status of this tone is a word without a background, so it can stand at an edge. */
export function quiet(tone: Tone): boolean {
  return tone === "neutral" || tone === "ok" || tone === "faint";
}

const DOT_TONE: Record<Tone, string> = {
  neutral: "bg-faint",
  warn: "bg-warn-fill clear:bg-warn-line",
  info: "bg-info-fill clear:bg-info",
  ok: "bg-ok-fill clear:bg-ok",
  bad: "bg-bad-fill clear:bg-bad",
  rev: "bg-rev-fill clear:bg-rev",
  faint: "bg-panel",
};

/** A status bead with its own outline, so it reads on any background. */
export function Dot({ tone, pulse, className }: { tone: Tone; pulse?: boolean; className?: string }) {
  return (
    <span
      aria-hidden
      className={cx(
        "inline-block size-2.5 shrink-0 rounded-full edge-thin border-ink clear:size-2",
        tone !== "faint" && "clear:border-0",
        DOT_TONE[tone],
        pulse && "breathe",
        className,
      )}
    />
  );
}

export function Pill({
  tone,
  pulse,
  children,
  className,
  ...rest
}: HTMLAttributes<HTMLSpanElement> & { tone: Tone; pulse?: boolean }) {
  return (
    <span
      {...rest}
      className={cx(
        "inline-flex items-center gap-1.5 rounded-pill edge px-2 py-px font-display text-xs font-semibold whitespace-nowrap clear:border-0 clear:font-medium",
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
        "rounded-md edge-thin border-ink bg-panel2 px-1 font-mono text-2xs leading-4 font-medium text-fg whitespace-nowrap",
        "clear:border-0 clear:leading-[inherit]",
        strong
          ? "clear:rounded clear:bg-neutral-fill clear:px-[0.35em] clear:py-px clear:text-[0.92em] clear:font-semibold"
          : "clear:bg-transparent clear:px-0 clear:text-[0.86em] clear:font-normal clear:text-muted",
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
      className={cx("inline-flex min-w-0 items-baseline gap-1.5 clear:inline", className)}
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
  tone = "ok",
  className,
}: {
  done: number;
  total: number;
  tone?: "ok" | "warn" | "info";
  className?: string;
}) {
  const pct = total > 0 ? Math.round((Math.min(done, total) / total) * 100) : 0;
  const fill = tone === "warn" ? "bg-warn-fill" : tone === "info" ? "bg-info-fill" : "bg-ok-fill clear:bg-progress";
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
      className={cx("h-3 w-full overflow-hidden rounded-full edge border-ink bg-panel clear:h-1.5 clear:border-0 clear:bg-neutral-fill", className)}
    >
      <div
        className={cx("h-full transition-[width] duration-500", fill, pct > 0 && pct < 100 && "border-ink classic:border-r-2")}
        style={{ width: `${pct}%` }}
      />
    </div>
  );
}

type ButtonKind = "primary" | "answer" | "default" | "ghost" | "danger";

const BUTTON_KIND: Record<ButtonKind, string> = {
  primary: "sticker-sm pressable bg-primary text-onprimary",
  answer: "sticker-sm pressable bg-warn-fill text-onfill clear:bg-primary clear:text-onprimary",
  default: "sticker-sm pressable bg-panel text-fg",
  danger: "sticker-sm pressable bg-bad-fill text-onfill clear:bg-bad clear:text-panel",
  ghost: "edge border-transparent bg-transparent text-muted hover:bg-neutral-fill hover:text-fg",
};

export function buttonClass(kind: ButtonKind = "default", small = false, className?: string): string {
  return cx(
    "inline-flex items-center justify-center gap-1.5 rounded-xl font-display font-semibold select-none",
    "disabled:opacity-55 data-disabled:opacity-55",
    small ? "px-2.5 py-0.5 text-xs" : "px-3.5 py-1.5 text-sm",
    BUTTON_KIND[kind],
    className,
  );
}

/** The behaviour library's Button (pending state, announcements) dressed as a sticker. */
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
    <div {...rest} className={cx("sticker rounded-2xl bg-panel", className)}>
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
  tone?: "warn";
  aside?: ReactNode;
}) {
  return (
    <div className="mb-2.5 flex flex-wrap items-center gap-2">
      <h2 className={cx("text-lg leading-none font-semibold", count === undefined && "clear:mr-auto")}>{children}</h2>
      {count !== undefined && (
        <span
          data-testid="section-count"
          className={cx(
            "rounded-full edge border-ink px-1.5 font-display text-xs leading-4 font-semibold tabular-nums clear:mr-auto clear:border-0 clear:leading-5",
            tone === "warn" ? "bg-warn-fill text-onfill" : "bg-panel text-fg clear:bg-transparent clear:px-0 clear:font-normal clear:text-muted",
          )}
        >
          {count}
        </span>
      )}
      {aside && <div className="ml-auto flex items-center gap-2 clear:ml-0">{aside}</div>}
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
    <div
      data-testid="empty-state"
      className="rounded-2xl edge border-dashed border-ink bg-panel2 px-4 py-7 text-center clear:border-0 clear:bg-transparent"
    >
      <Doodle kind={doodle} />
      <p className="mt-3 font-display text-base font-semibold text-fg">{title}</p>
      {children && <div className="mx-auto mt-1.5 max-w-xl text-sm text-muted">{children}</div>}
    </div>
  );
}

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <p
      role="alert"
      data-testid="error-note"
      className="rounded-xl edge border-ink bg-bad-fill px-3 py-2 text-sm font-medium text-onfill clear:border-0 clear:bg-bad-soft clear:text-bad"
    >
      {children}
    </p>
  );
}

export function Loading({ label = "Loading…" }: { label?: string }) {
  return (
    <p data-testid="loading" className="py-8 text-center font-display text-sm text-muted">
      {label}
    </p>
  );
}

export function Code({ children }: { children: ReactNode }) {
  return (
    <code className="rounded-md edge-thin border-line bg-panel px-1 py-px font-mono text-code break-all text-fg clear:border-0 clear:bg-neutral-fill clear:box-decoration-clone">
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
          className="rounded-full edge-thin border-ink bg-accent-soft px-1.5 font-display text-2xs leading-4 font-semibold whitespace-nowrap text-fg clear:rounded-md clear:border-0 clear:bg-neutral-fill clear:leading-5 clear:font-normal clear:text-muted"
        >
          {s}
        </span>
      ))}
    </span>
  );
}
