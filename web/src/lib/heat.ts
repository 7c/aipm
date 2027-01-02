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
  // An hour ends an hour after it began: also the one that the clock goes through twice, whose
  // first pass would else end with the second.
  if (hours === 1) return new Date(now - (d.getMinutes() * 60_000 + d.getSeconds() * 1000 + d.getMilliseconds()) + 3_600_000);
  d.setHours((Math.floor(d.getHours() / hours) + 1) * hours, 0, 0, 0);
  return d;
}

/**
 * The edges of the steps up to that end, by the calendar of this browser: one more than there are
 * steps. Hours are all equally long. A day and a quarter of a day begin at their hour of the
 * clock, so where the clock is changed one of them is an hour shorter or longer: only the browser
 * knows that, so it is what tells the server where each step begins and ends.
 */
export function edgesBefore(range: HeatRange, until: Date): Date[] {
  const hours = range.stepMinutes / 60;
  return Array.from({ length: range.steps + 1 }, (_, i) => {
    const back = range.steps - i;
    if (hours === 1) return new Date(until.getTime() - back * 3_600_000);
    const edge = new Date(until);
    // By the clock on the wall: the same hour of an earlier day, however long the days between were.
    // Where the clock goes forward at midnight, a day begins at one: when the end is that hour,
    // the steps before it still begin at their own, so it is counted from the hour that was meant.
    edge.setHours(Math.floor(until.getHours() / hours) * hours - back * hours, 0, 0, 0);
    return edge;
  });
}

/** The edges of the steps that end with the one that is going on. */
export const edgesFor = (range: HeatRange, now: number): Date[] => edgesBefore(range, untilFor(range, now));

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

/** What a step is named after: one of equal steps counted back over a change of the clock begins an hour before or after its day. */
const middleOf = (start: Date, end: Date) => new Date((start.getTime() + end.getTime()) / 2);

const clock = (d: Date) => d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });

/** "Today, 14:00 to 15:00", "Fri, Dec 25", and for the step that is going on "Today, since 21:00". A step is from start up to end. */
export function stepWords(range: HeatRange, start: Date, end: Date, now: number): string {
  const goesOn = end.getTime() > now;
  if (range.stepMinutes === 1440) {
    const day = fmtDay(middleOf(start, end).toISOString(), now);
    return goesOn ? `${day} so far` : day;
  }
  const day = fmtDay(start.toISOString(), now);
  return goesOn ? `${day}, since ${clock(start)}` : `${day}, ${clock(start)} to ${clock(end)}`;
}

export function workedWords(minutes: number, most: number): string {
  if (minutes === 0) return "no agent at work";
  return `${hoursWords(minutes)} at work${most > 1 ? `, up to ${most} agents at once` : ""}`;
}

/** The steps that get a mark above them: every six hours, every day or every Monday. edges are those of the steps, one more than there are. */
export function ticks(range: HeatRange, edges: Date[]): { step: number; label: string }[] {
  const out: { step: number; label: string }[] = [];
  for (let step = 0; step + 1 < edges.length; step++) {
    const start = edges[step]!;
    const d = range.value === "day" ? start : middleOf(start, edges[step + 1]!);
    if (range.value === "day" && d.getHours() % 6 === 0) out.push({ step, label: d.toLocaleTimeString([], { hour: "numeric" }) });
    if (range.value === "week" && d.getHours() < 6) out.push({ step, label: d.toLocaleDateString([], { weekday: "short" }) });
    if (range.value === "month" && d.getDay() === 1) out.push({ step, label: d.toLocaleDateString([], { month: "short", day: "numeric" }) });
  }
  return out;
}
