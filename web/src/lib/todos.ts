import type { Todo } from "../api/client";
import { fmtDuration } from "./time";

export type Recurrence = NonNullable<Todo["recurrence"]>;

const OWNER_ORDER: Record<string, number> = { human: 0, ai: 1, system: 2 };

/** How a section of the todo list is headed, by who its todos are for. */
export function ownerLabel(owner: string): string {
  switch (owner) {
    case "human":
      return "For you";
    case "ai":
      return "For the agents";
    case "system":
      return "For the system";
  }
  return `For ${owner}`;
}

export interface TodoGroups {
  /** What is to be done now, per owner: the human first, then agents, the system, others by name. */
  sections: { owner: string; label: string; todos: Todo[] }[];
  /** Recurring todos that are done for now and come back by themselves. */
  resting: Todo[];
  done: Todo[];
}

export function groupTodos(todos: Todo[]): TodoGroups {
  const byOwner = new Map<string, Todo[]>();
  const resting: Todo[] = [];
  const done: Todo[] = [];
  for (const t of todos) {
    if (t.state === "resting") resting.push(t);
    else if (t.state === "done") done.push(t);
    else byOwner.set(t.owner, [...(byOwner.get(t.owner) ?? []), t]);
  }
  const owners = [...byOwner.keys()].sort(
    (a, b) => (OWNER_ORDER[a] ?? 3) - (OWNER_ORDER[b] ?? 3) || a.localeCompare(b),
  );
  return { sections: owners.map((o) => ({ owner: o, label: ownerLabel(o), todos: byOwner.get(o)! })), resting, done };
}

/** "every week", "every 3 days" */
export function recurrenceWords(r: Recurrence | null | undefined): string {
  if (!r) return "";
  return r.every === 1 ? `every ${r.unit}` : `every ${r.every} ${r.unit}s`;
}

/** The calendar day of a time on the browser's clock, for a sentence: "today", "Nov 12", "Dec 22, 2025". */
export function dayWords(iso: string, now: number): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const today = new Date(now);
  const midnight = (t: Date) => new Date(t.getFullYear(), t.getMonth(), t.getDate()).getTime();
  // Rounded, as a day on which the clocks change has 23 or 25 hours.
  const away = Math.round((midnight(d) - midnight(today)) / 86_400_000);
  if (away === 0) return "today";
  if (away === -1) return "yesterday";
  if (away === 1) return "tomorrow";
  const sameYear = d.getFullYear() === today.getFullYear();
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric", ...(sameYear ? {} : { year: "numeric" }) });
}

/**
 * How long an open todo has been waiting since it was added. One that recurs and was done before
 * waits since it came back, which its due date says.
 */
export function waitingWords(todo: Todo, now: number): string {
  if (todo.state !== "open" || (todo.recurrence && todo.done_at)) return "";
  const seconds = Math.floor((now - Date.parse(todo.created_at)) / 1000);
  return seconds >= 60 ? `waiting ${fmtDuration(seconds)}` : "";
}

/** When a todo is due, in words, and whether that time has passed. */
export function dueWords(todo: Todo, now: number): { text: string; late: boolean } | null {
  if (!todo.due_at || todo.state === "done") return null;
  // A recurring todo that was never done is simply due; a date would say nothing.
  if (todo.state === "open" && todo.recurrence && !todo.done_at) return null;
  const seconds = Math.round((Date.parse(todo.due_at) - now) / 1000);
  const day = dayWords(todo.due_at, now);
  if (todo.state === "resting") return { text: `back ${day}, in ${fmtDuration(Math.max(seconds, 0))}`, late: false };
  if (seconds < 0) return { text: `due ${day}, ${fmtDuration(-seconds)} overdue`, late: true };
  return { text: seconds < 60 ? "due now" : `due ${day}, in ${fmtDuration(seconds)}`, late: false };
}

/** The rhythms offered in the form; anything else can be set by an agent or through the API. */
export const REPEATS: { value: string; label: string; recurrence: Recurrence | null }[] = [
  { value: "once", label: "Once", recurrence: null },
  { value: "1day", label: "Every day", recurrence: { every: 1, unit: "day" } },
  { value: "1week", label: "Every week", recurrence: { every: 1, unit: "week" } },
  { value: "2week", label: "Every 2 weeks", recurrence: { every: 2, unit: "week" } },
  { value: "1month", label: "Every month", recurrence: { every: 1, unit: "month" } },
  { value: "3month", label: "Every 3 months", recurrence: { every: 3, unit: "month" } },
];

export function repeatValue(r: Recurrence | null | undefined): string {
  return r ? `${r.every}${r.unit}` : "once";
}

/** The calendar day of a time on the browser's clock, as a date field wants it: "2026-11-21". */
export function localDay(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/**
 * What the edit form sends about the due date of a one-time todo, given the day in its date
 * field: nothing while the day is the one it had, a new day at nine in the morning, or clearing.
 */
export function dueChange(dueAt: string | null | undefined, day: string): { due_at?: string; clear_due?: true } {
  if (day === (dueAt ? localDay(dueAt) : "")) return {};
  if (!day) return { clear_due: true };
  return { due_at: new Date(`${day}T09:00:00`).toISOString() };
}

const metadataLine = (key: string, value: string) => `${key}=${value.replace(/\r?\n/g, "\\n")}`;

/** Metadata as text, one `key=value` per line, sorted; a line break in a value is written `\n`. */
export function metadataText(meta: Record<string, string>): string {
  return Object.keys(meta)
    .sort()
    .map((k) => metadataLine(k, meta[k]!))
    .join("\n");
}

/**
 * Reads metadata text back. Lines without a key are dropped. A line that is exactly as
 * `metadataText(before)` wrote it keeps its value from `before` as it was; any other line is
 * read as typed, trimmed, with `\n` as a line break.
 */
export function parseMetadata(text: string, before: Record<string, string> = {}): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const at = line.indexOf("=");
    const key = (at < 0 ? "" : line.slice(0, at)).trim();
    if (!key) continue;
    const kept = Object.hasOwn(before, key) ? before[key] : undefined;
    out[key] = kept !== undefined && line === metadataLine(key, kept) ? kept : line.slice(at + 1).trim().replaceAll("\\n", "\n");
  }
  return out;
}
