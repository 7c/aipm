import type { Attention, SessionState } from "../api/client";
import { cx } from "../lib/cx";

/** How the little agent character feels. One drawing, five expressions. */
export type Mood = "working" | "idle" | "asking" | "offline" | "happy";

export const MOOD_LABEL: Record<Mood, string> = {
  working: "working",
  idle: "idle",
  asking: "waiting on you",
  offline: "offline",
  happy: "done",
};

export function moodOfSession(state: SessionState): Mood {
  if (state === "working") return "working";
  if (state === "attention") return "asking";
  if (state === "ended") return "offline";
  return "idle";
}

export function moodOfAttention(attention: Attention): Mood {
  switch (attention) {
    case "needs_you":
      return "asking";
    case "working":
      return "working";
    case "done":
      return "happy";
    case "offline":
      return "offline";
    default:
      return "idle";
  }
}

const HEAD_FILL: Record<Mood, string> = {
  working: "var(--info-fill)",
  idle: "var(--neutral-fill)",
  asking: "var(--warn-fill)",
  offline: "var(--panel)",
  happy: "var(--ok-fill)",
};

/** Features sit on a bold fill (dark ink) except on the two quiet heads, which follow the theme. */
const FEATURE: Record<Mood, string> = {
  working: "var(--on-fill)",
  idle: "var(--fg)",
  asking: "var(--on-fill)",
  offline: "var(--draw)",
  happy: "var(--on-fill)",
};

/** The character on a 32 by 32 grid, without its <svg>, so doodles can place and scale it. */
function Face({ mood }: { mood: Mood }) {
  const ink = "var(--draw)";
  const f = FEATURE[mood];
  const line = { fill: "none", stroke: f, strokeWidth: 1.9, strokeLinecap: "round", strokeLinejoin: "round" } as const;
  return (
    <g>
      <line x1="16" y1="8" x2="16" y2="5" stroke={ink} strokeWidth="2" strokeLinecap="round" />
      <circle
        cx="16"
        cy="3.6"
        r="2"
        fill={mood === "working" ? "var(--at-work)" : mood === "offline" ? "var(--panel)" : "var(--bad-fill)"}
        stroke={ink}
        strokeWidth="1.8"
      />
      <rect x="2.2" y="13.5" width="3.4" height="7" rx="1.5" fill={HEAD_FILL[mood]} stroke={ink} strokeWidth="1.8" />
      <rect x="26.4" y="13.5" width="3.4" height="7" rx="1.5" fill={HEAD_FILL[mood]} stroke={ink} strokeWidth="1.8" />
      <rect
        x="5"
        y="8"
        width="22"
        height="18.5"
        rx="6.5"
        fill={HEAD_FILL[mood]}
        stroke={ink}
        strokeWidth="2"
        strokeDasharray={mood === "offline" ? "3 2.6" : undefined}
      />
      {mood === "working" && (
        <>
          <circle cx="12" cy="16" r="1.9" fill={f} />
          <circle cx="20" cy="16" r="1.9" fill={f} />
          <path d="M12.6 20.6q3.4 2.4 6.8 0" {...line} />
        </>
      )}
      {mood === "idle" && (
        <>
          <path d="M9.8 16.2q2.2 1.7 4.4 0M17.8 16.2q2.2 1.7 4.4 0" {...line} />
          <path d="M14 21.4h4" {...line} />
        </>
      )}
      {mood === "asking" && (
        <>
          <circle cx="11.8" cy="15.6" r="2.3" fill={f} />
          <circle cx="20.2" cy="15.6" r="2.3" fill={f} />
          <circle cx="12.5" cy="14.9" r="0.7" fill="#ffffff" />
          <circle cx="20.9" cy="14.9" r="0.7" fill="#ffffff" />
          <ellipse cx="16" cy="21.6" rx="1.7" ry="1.9" fill="none" stroke={f} strokeWidth="1.8" />
        </>
      )}
      {mood === "offline" && (
        <>
          <path d="M10.2 14.4l3.2 3.2m0-3.2l-3.2 3.2M18.6 14.4l3.2 3.2m0-3.2l-3.2 3.2" {...line} />
          <path d="M13 21.8q3-1.6 6 0" {...line} />
        </>
      )}
      {mood === "happy" && (
        <>
          <path d="M9.8 17l2.2-2.2 2.2 2.2M17.8 17l2.2-2.2 2.2 2.2" {...line} />
          <path d="M11.4 19.8q4.6 4.4 9.2 0" {...line} />
        </>
      )}
    </g>
  );
}

const MOTION: Partial<Record<Mood, string>> = { working: "bob", asking: "hop" };

/** The agent character, used for session chips, decision bubbles and project cards. */
export function AgentFace({
  mood,
  size = 24,
  className,
  still,
  title,
}: {
  mood: Mood;
  size?: number;
  className?: string;
  /** Turn the idle animation off, for dense lists. */
  still?: boolean;
  title?: string;
}) {
  return (
    <svg
      viewBox="0 0 32 32"
      width={size}
      height={size}
      role="img"
      aria-label={title ?? `Agent ${MOOD_LABEL[mood]}`}
      data-testid="agent-face"
      data-mood={mood}
      className={cx("shrink-0 overflow-visible", !still && MOTION[mood], className)}
    >
      <Face mood={mood} />
    </svg>
  );
}

const SPARKLE = "M0-6L1.5-1.5 6 0 1.5 1.5 0 6-1.5 1.5-6 0-1.5-1.5Z";

export type DoodleKind = "clear" | "empty" | "plan" | "lost" | "sleep" | "search";

const DOODLE_MOOD: Record<DoodleKind, Mood> = {
  clear: "happy",
  empty: "working",
  plan: "asking",
  lost: "offline",
  sleep: "idle",
  search: "working",
};

/** A small scene for empty states: the character plus a prop that says what is missing. */
export function Doodle({ kind, className }: { kind: DoodleKind; className?: string }) {
  const ink = "var(--draw)";
  const stroke = { stroke: ink, strokeWidth: 2.5, strokeLinecap: "round", strokeLinejoin: "round" } as const;
  return (
    <svg
      viewBox="0 0 170 104"
      width="170"
      height="104"
      aria-hidden
      data-testid="doodle"
      data-kind={kind}
      className={cx("mx-auto max-w-full overflow-visible", className)}
    >
      <ellipse cx="85" cy="96" rx="52" ry="5" fill="var(--line)" />
      <g transform="translate(47 14) scale(2.4)">
        <Face mood={DOODLE_MOOD[kind]} />
      </g>
      {kind === "clear" && (
        <>
          <path d={SPARKLE} transform="translate(28 30) scale(1.5)" fill="var(--warn-fill)" {...stroke} strokeWidth={1.6} />
          <path d={SPARKLE} transform="translate(146 22)" fill="var(--rev-fill)" {...stroke} strokeWidth={2.2} />
          <path d={SPARKLE} transform="translate(140 66) scale(0.8)" fill="var(--info-fill)" {...stroke} strokeWidth={2.6} />
          <circle cx="30" cy="70" r="12" fill="var(--ok-fill)" {...stroke} />
          <path d="M24 70l4.4 4.6 8-9" fill="none" {...stroke} stroke="var(--on-fill)" />
        </>
      )}
      {kind === "empty" && (
        <>
          <rect x="8" y="42" width="38" height="38" rx="9" fill="var(--panel)" {...stroke} strokeDasharray="6 6" />
          <path d="M27 52v18M18 61h18" fill="none" {...stroke} />
          <path d={SPARKLE} transform="translate(148 30) scale(1.2)" fill="var(--warn-fill)" {...stroke} strokeWidth={2} />
        </>
      )}
      {kind === "plan" && (
        <>
          <rect x="6" y="30" width="40" height="52" rx="7" fill="var(--panel)" {...stroke} />
          <rect x="17" y="24" width="18" height="11" rx="4" fill="var(--warn-fill)" {...stroke} />
          <path d="M14 48h24M14 58h24M14 68h14" fill="none" {...stroke} strokeDasharray="1 6" />
          <path d="M146 22q8-10 14 0t-7 13v5" fill="none" {...stroke} />
          <circle cx="153" cy="50" r="2.2" fill={ink} />
        </>
      )}
      {kind === "lost" && (
        <>
          <path d="M18 34q8-10 14 0t-7 13v5" fill="none" {...stroke} />
          <circle cx="25" cy="62" r="2.2" fill={ink} />
          <path d="M140 28q6-8 11 0t-5.5 10v4" fill="none" {...stroke} strokeWidth={2} />
          <circle cx="145.5" cy="49" r="1.8" fill={ink} />
        </>
      )}
      {kind === "sleep" && (
        <>
          <path d="M132 34h12l-12 14h12" fill="none" {...stroke} />
          <path d="M148 14h8l-8 10h8" fill="none" {...stroke} strokeWidth={2} />
          <path d="M20 80q10-14 22-4" fill="none" {...stroke} strokeDasharray="1 7" />
        </>
      )}
      {kind === "search" && (
        <>
          <circle cx="28" cy="52" r="14" fill="var(--panel)" {...stroke} />
          <path d="M38 63l11 12" fill="none" {...stroke} strokeWidth={4} />
          <path d={SPARKLE} transform="translate(146 30)" fill="var(--info-fill)" {...stroke} strokeWidth={2.2} />
        </>
      )}
    </svg>
  );
}
