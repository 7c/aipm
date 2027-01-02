import { useState, useSyncExternalStore } from "react";

/* One shared one-second clock so every "2m ago" and running timer ticks together. */
let now = Date.now();
const listeners = new Set<() => void>();
let timer: number | undefined;

function subscribe(cb: () => void) {
  listeners.add(cb);
  if (timer === undefined) {
    now = Date.now();
    timer = window.setInterval(() => {
      now = Date.now();
      listeners.forEach((l) => l());
    }, 1000);
  }
  return () => {
    listeners.delete(cb);
    if (listeners.size === 0 && timer !== undefined) {
      window.clearInterval(timer);
      timer = undefined;
    }
  };
}

export function useNow(): number {
  return useSyncExternalStore(subscribe, () => now);
}

const nanos = (iso: string) => Number((/\.(\d+)/.exec(iso)?.[1] ?? "").padEnd(9, "0").slice(0, 9));

/**
 * Compares two times of the API as times, the earlier first: for sort. Their text does not sort as
 * they do, as the zeros at the end of a fraction are cut: "…00.04Z" would stand behind "…00.049Z".
 * Exact to the last digit. What has no time comes before what has one.
 */
export function byTime(a: string | null | undefined, b: string | null | undefined): number {
  const [ma, mb] = [a ? Date.parse(a) : NaN, b ? Date.parse(b) : NaN];
  if (Number.isNaN(ma) || Number.isNaN(mb)) return Number(!Number.isNaN(ma)) - Number(!Number.isNaN(mb));
  return ma - mb || nanos(a!) - nanos(b!);
}

/**
 * The moment the answer on screen came. While the answer to the question before is still shown,
 * the library says 0 for the new one: the moment the shown one came is kept, so that "today",
 * "so far" and the colour of the step that is going on are not read as of the year 1970.
 */
export function useAnswerTime(query: { dataUpdatedAt: number }): number {
  const [came, setCame] = useState(query.dataUpdatedAt);
  if (query.dataUpdatedAt > 0 && query.dataUpdatedAt !== came) setCame(query.dataUpdatedAt);
  return query.dataUpdatedAt || came || now;
}

export function secondsSince(iso: string | null | undefined, at: number): number {
  if (!iso) return 0;
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return 0;
  return Math.max(0, Math.floor((at - t) / 1000));
}

/** 42s, 12m, 3h 12m, 2d 4h */
export function fmtDuration(totalSeconds: number): string {
  const s = Math.max(0, Math.floor(totalSeconds));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d}d ${h % 24}h` : `${d}d`;
}

/** Hours as people say them. */
export function span(hours: number): string {
  if (hours === 1) return "1 hour";
  return hours >= 48 && hours % 24 === 0 ? `${hours / 24} days` : `${hours} hours`;
}

/** Time left, to the second: 9:41. */
export function fmtCountdown(seconds: number): string {
  const s = Math.max(0, Math.ceil(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

export function fmtAgo(iso: string | null | undefined, at: number): string {
  if (!iso) return "never";
  const s = secondsSince(iso, at);
  if (s < 10) return "just now";
  return `${fmtDuration(s)} ago`;
}

export function fmtClock(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

export function fmtDateTime(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const today = new Date();
  const sameDay = d.toDateString() === today.toDateString();
  const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (sameDay) return time;
  return `${d.toLocaleDateString([], { month: "short", day: "numeric" })} ${time}`;
}

export function fmtDay(iso: string, now: number = Date.now()): string {
  const d = new Date(iso);
  const today = new Date(now);
  if (d.toDateString() === today.toDateString()) return "Today";
  const y = new Date(today);
  y.setDate(today.getDate() - 1);
  if (d.toDateString() === y.toDateString()) return "Yesterday";
  return d.toLocaleDateString([], { weekday: "short", month: "short", day: "numeric" });
}

/** "2m ago", ticking. */
export function Ago({ iso, className }: { iso: string | null | undefined; className?: string }) {
  const at = useNow();
  return (
    <time className={className} dateTime={iso ?? undefined} title={iso ? new Date(iso).toLocaleString() : undefined}>
      {fmtAgo(iso, at)}
    </time>
  );
}

/** "41m", ticking: how long since a moment, without "ago". */
export function Since({ iso, className }: { iso: string | null | undefined; className?: string }) {
  const at = useNow();
  if (!iso) return null;
  return (
    <time className={className} dateTime={iso} title={new Date(iso).toLocaleString()}>
      {fmtDuration(secondsSince(iso, at))}
    </time>
  );
}

/**
 * Accumulated seconds plus the current stretch when the clock is running.
 * Renders a dash when nothing has been spent yet.
 */
export function LiveDuration({
  base,
  since,
  running,
  className,
}: {
  base: number;
  since: string;
  running: boolean;
  className?: string;
}) {
  const at = useNow();
  const total = base + (running ? secondsSince(since, at) : 0);
  if (total <= 0 && !running) return <span className={className}>–</span>;
  return <span className={className}>{fmtDuration(total)}</span>;
}
