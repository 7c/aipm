import type { Schemas } from "../api/client";

type Week = Schemas["WorkFlow"];
type Day = Schemas["ScopeDay"];

/** "12 modules added, 9 done": what a week brought. Null when it brought nothing. */
export function weekWords(week: Week | undefined): string | null {
  if (!week || (week.added === 0 && week.done === 0)) return null;
  if (week.added === 0) return `${week.done} ${week.done === 1 ? "module" : "modules"} done, none added`;
  return `${week.added} ${week.added === 1 ? "module" : "modules"} added, ${week.done === 0 ? "none" : week.done} done`;
}

/** Whether there is a course to draw: two days at least, and something changed on the way. */
export function hasCourse(days: Day[] | undefined): days is Day[] {
  if (!days || days.length < 3) return false;
  const first = days[0]!;
  return days.some((d) => d.planned !== first.planned || d.done !== first.done);
}

export interface Plot {
  width: number;
  height: number;
  /** x of each day. */
  x: number[];
  y: (count: number) => number;
  planned: string;
  done: string;
  /** The area under the done line. */
  area: string;
}

/** The two lines as paths. Counts change in steps, so the lines do too. */
export function plot(days: Day[], width: number, height: number, inset = 6): Plot {
  const max = Math.max(1, ...days.map((d) => d.planned));
  const step = (width - 2 * inset) / Math.max(1, days.length - 1);
  const x = days.map((_, i) => inset + i * step);
  const y = (count: number) => height - 1 - (count / max) * (height - 1 - inset);
  const line = (value: (d: Day) => number) =>
    days.map((d, i) => (i === 0 ? `M${r(x[0]!)} ${r(y(value(d)))}` : `H${r(x[i]!)}V${r(y(value(d)))}`)).join("");
  const done = line((d) => d.done);
  return { width, height, x, y, planned: line((d) => d.planned), done, area: `${done}V${r(y(0))}H${r(x[0]!)}Z` };
}

const r = (n: number) => Math.round(n * 100) / 100;

/** The day nearest to a place across the plot, from 0 to 1. */
export function dayAt(days: Day[], share: number): number {
  return Math.min(days.length - 1, Math.max(0, Math.round(share * (days.length - 1))));
}
