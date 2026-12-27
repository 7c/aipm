import { fmtDay } from "./time";

/** A stretch of time the heatmap can show, in equal steps. */
export interface HeatRange {
  value: "day" | "week" | "month";
  label: string;
  /** "In the last 24 hours" */
  inWords: string;
  stepMinutes: 60 | 360 | 1440;
  steps: number;
  /** Minutes at work up to which a step has the first, second and third colour. The same every day, so that a colour always means the same. */
  limits: [number, number, number];
}

export const RANGES: HeatRange[] = [
  { value: "day", label: "24 hours", inWords: "In the last 24 hours", stepMinutes: 60, steps: 24, limits: [15, 30, 45] },
  { value: "week", label: "7 days", inWords: "In the last 7 days", stepMinutes: 360, steps: 28, limits: [30, 90, 180] },
  { value: "month", label: "4 weeks", inWords: "In the last 4 weeks", stepMinutes: 1440, steps: 28, limits: [60, 240, 480] },
];

export const heatRange = (value: string | null): HeatRange => RANGES.find((r) => r.value === value) ?? RANGES[0]!;

/** The end of the step that is going on, by the clock of this browser. */
export function untilFor(range: HeatRange, now: number): Date {
  const d = new Date(now);
  const hours = range.stepMinutes / 60;
  d.setHours((Math.floor(d.getHours() / hours) + 1) * hours, 0, 0, 0);
  return d;
}

/** How strong the colour of a step is, 0 to 4. over is the part of the step that has passed. */
export function heatLevel(range: HeatRange, minutes: number, over = 1): number {
  if (minutes <= 0) return 0;
  const past = range.limits.filter((limit) => minutes > limit * Math.min(1, Math.max(over, 0))).length;
  return Math.max(1, past + 1);
}

/** "45m", "9h 29m", "167h": never in days, as nobody knows how long a day of work is. */
export function hoursWords(minutes: number): string {
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (h === 0) return `${m}m`;
  return h >= 100 ? `${Math.round(minutes / 60)}h` : `${h}h${m > 0 ? ` ${m}m` : ""}`;
}

export const limitWords = (range: HeatRange): string[] => ["none", ...range.limits.map((l) => `up to ${hoursWords(l)}`), "more"];

/** What a step is named after: when the clocks were changed since, it begins an hour before or after its day. */
const middleOf = (range: HeatRange, start: Date) => new Date(start.getTime() + range.stepMinutes * 30_000);

const clock = (d: Date) => d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });

/** "Today, 14:00 to 15:00", "Fri, Dec 25", and for the step that is going on "Today, since 21:00". */
export function stepWords(range: HeatRange, start: Date, now: number): string {
  const end = new Date(start.getTime() + range.stepMinutes * 60_000);
  const goesOn = end.getTime() > now;
  if (range.stepMinutes === 1440) {
    const day = fmtDay(middleOf(range, start).toISOString(), now);
    return goesOn ? `${day} so far` : day;
  }
  const day = fmtDay(start.toISOString(), now);
  return goesOn ? `${day}, since ${clock(start)}` : `${day}, ${clock(start)} to ${clock(end)}`;
}

export function workedWords(minutes: number, most: number): string {
  if (minutes === 0) return "no agent at work";
  return `${hoursWords(minutes)} at work${most > 1 ? `, up to ${most} agents at once` : ""}`;
}

/** The steps that get a mark above them: every six hours, every day or every Monday. */
export function ticks(range: HeatRange, from: Date): { step: number; label: string }[] {
  const out: { step: number; label: string }[] = [];
  for (let step = 0; step < range.steps; step++) {
    const start = new Date(from.getTime() + step * range.stepMinutes * 60_000);
    const d = range.value === "day" ? start : middleOf(range, start);
    if (range.value === "day" && d.getHours() % 6 === 0) out.push({ step, label: d.toLocaleTimeString([], { hour: "numeric" }) });
    if (range.value === "week" && d.getHours() < 6) out.push({ step, label: d.toLocaleDateString([], { weekday: "short" }) });
    if (range.value === "month" && d.getDay() === 1) out.push({ step, label: d.toLocaleDateString([], { month: "short", day: "numeric" }) });
  }
  return out;
}
