import type { SaidBefore, SendoffHandover, SendoffOutlook, SendoffProject } from "../api/client";
import type { Tone } from "./status";

/** The one thing that fixes a row: answer its question, resume, wake, tick it, or go to its terminal. */
export type Fix = "answer" | "terminal" | "resume" | "wake" | "tick" | "none";

interface OutlookMeta {
  label: string;
  tone: Tone;
  fix: Fix;
}

/** What each outlook is called on its row, its colour, and its fix. */
export const OUTLOOK: Record<SendoffOutlook, OutlookMeta> = {
  stuck: { label: "Stuck on your answer", tone: "warn", fix: "answer" },
  terminal: { label: "Waiting in its terminal", tone: "warn", fix: "terminal" },
  paused: { label: "Paused", tone: "bad", fix: "resume" },
  nobody: { label: "Nobody home", tone: "faint", fix: "wake" },
  stops: { label: "Stops when this turn ends", tone: "info", fix: "tick" },
  idle: { label: "Idle now", tone: "neutral", fix: "tick" },
  keeps: { label: "Keeps working", tone: "ok", fix: "none" },
  finished: { label: "Plan finished", tone: "faint", fix: "none" },
};

/** Whether an agent with this outlook stops while the human is away. */
export function stopsWithoutYou(outlook: SendoffOutlook): boolean {
  return outlook !== "keeps" && outlook !== "finished";
}

/** The rows whose only fix is to give the agent something to do. */
export function wouldStop(rows: readonly SendoffProject[]): string[] {
  return rows.filter((r) => OUTLOOK[r.outlook].fix === "tick").map((r) => r.handle);
}

function count(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** "Line it up in 3 projects (1 gets it now)". */
export function buttonLabel(rows: readonly SendoffProject[], ticked: ReadonlySet<string>): string {
  const chosen = rows.filter((r) => ticked.has(r.handle));
  if (chosen.length === 0) return "Line it up";
  const base = `Line it up in ${count(chosen.length, "project")}`;
  const now = chosen.filter((r) => r.next.delivery === "now").length;
  if (now === 0) return base;
  if (chosen.length === 1) return `${base} (it gets it now)`;
  if (now === 2 && chosen.length === 2) return `${base} (both get it now)`;
  return `${base} (${now} ${now === 1 ? "gets" : "get"} it now)`;
}

/** What happened to an instruction in one project, in a few words. */
export function handoverWords(h: SendoffHandover): string {
  const held = h.holding ? `Held: ${h.holding}` : "";
  switch (h.delivery) {
    case "now":
      return "Handed over now";
    case "turn_end":
      return "Lined up for when this turn ends";
    case "behind": {
      const behind = `Lined up behind ${count(h.ahead, "other")}`;
      return held ? `${behind}. ${held}` : behind;
    }
    case "held":
      return held || "Held";
  }
}

/** What an instruction lined up now would do in one project, said on its ticked row. */
export function previewWords(h: SendoffHandover): string {
  const held = h.holding ? `Held: ${h.holding}` : "";
  switch (h.delivery) {
    case "now":
      return "Gets it now";
    case "turn_end":
      return "Gets it when this turn ends";
    case "behind": {
      const after = `Gets it after the ${h.ahead} lined up before it`;
      return held ? `${after}. ${held}` : after;
    }
    case "held":
      return held || "Held";
  }
}

/** "once", "2 times", "5 times in 3 projects". */
export function saidBeforeWords(s: SaidBefore): string {
  const times = s.times === 1 ? "once" : `${s.times} times`;
  // Asked about one project: how often it was said there.
  const here = s.here ?? 0;
  if (here > 0) return here >= s.times ? `${times} here` : `${times}, ${here} here`;
  return s.projects > 1 ? `${times} in ${s.projects} projects` : times;
}
