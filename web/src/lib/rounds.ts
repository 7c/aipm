import type { CatchupProject, Decision, DecisionOption, RoundStop, Schemas } from "../api/client";
import type { DismissReason } from "./dismiss";
import { fmtDuration } from "./time";

/** The human's one-key answers to a todo. */
export type TodoAnswer = "go" | "dont" | "done" | "not_needed" | "later" | "revise";

/** How long a todo is put off for. */
export const LATER_DAYS = 7;

export const TODO_ANSWERS: { how: "go" | "dont"; label: string; hint: string }[] = [
  { how: "go", label: "Go ahead", hint: "The agent may do it. Closes the todo." },
  { how: "dont", label: "Don't", hint: "The agent is not to do it. Closes the todo." },
];

/** What an answer changes on the todo, with the words the human wrote for it. */
export function todoAnswer(how: TodoAnswer, words: string): Schemas["TodoPatch"] {
  const say = (lead: string) => {
    const reply = [lead, words].filter(Boolean).join(" ");
    return reply ? { reply } : {};
  };
  switch (how) {
    case "go":
      return { done: true, ...say("Go ahead.") };
    case "dont":
      return { done: true, ...say("Don't do it.") };
    case "done":
      return { done: true, ...say("") };
    case "not_needed":
      return { not_needed: true, ...say("") };
    case "later":
      return { later_days: LATER_DAYS, ...say("") };
    case "revise":
      return { revise: true, ...say("") };
  }
}

/** Whether the todos of a stop can be sent back for a revised version: agents wrote them, and they are still to be done. */
export function revisable(stop: RoundStop | undefined): boolean {
  const about = todosOf(stop);
  return about.length > 0 && about.every((t) => t.state === "open" && t.created_by !== "human");
}

/** The todo or todos a stop is about, when it is one the human answers as a todo. */
export function todosOf(stop: RoundStop | undefined): Schemas["Todo"][] {
  return stop?.kind === "todo" || stop?.kind === "todo_answered" ? (stop.todos ?? []) : [];
}

/**
 * Whether a stop that was answered is the human's again, though the server calls it the same: work
 * they accepted or sent back was put in review once more; or, of todos, all
 * that is left of it are todos the answer did not go to, or an agent answered on one that stayed
 * open (`stays`: the human wrote about it, or put it off). `then` is the stop as it was answered.
 */
export function isBack(then: RoundStop, now: RoundStop, stays: "noted" | "snoozed" | null): boolean {
  if (now.kind === "review") return Date.parse(now.since ?? "") > Date.parse(then.since ?? "");
  const read = new Map(todosOf(then).map((t) => [t.id, new Set(t.replies.map((r) => r.id))]));
  const todos = todosOf(now);
  const answered = todos.filter((t) => read.has(t.id));
  if (answered.length === 0) return todos.length > 0;
  return (
    stays !== null &&
    answered.some((t) => {
      const since = t.replies.filter((r) => !read.get(t.id)!.has(r.id));
      const last = since.at(-1);
      // An agent's words from before the human's arrived are no answer to them.
      return last !== undefined && !last.human && last.kind === "reply" && (stays === "snoozed" || since.some((r) => r.human));
    })
  );
}

/** What a key press or a swipe asks for at one stop of the rounds. */
export type RoundAction =
  | { type: "choose"; option: string }
  | { type: "note" }
  | { type: "accept" }
  | { type: "dismiss"; reason: DismissReason }
  | { type: "snooze" }
  | { type: "todo"; how: TodoAnswer }
  | { type: "skip" }
  | { type: "back" }
  | { type: "undo" }
  | { type: "leave" };

export function recommendedOption(decision: Decision | undefined): DecisionOption | undefined {
  return decision?.options.find((o) => o.recommended);
}

/**
 * One key, one action. Numbers choose an option, Enter takes the agent's recommendation.
 * Keys that mean nothing at this stop return null, so a slip of the finger does nothing.
 */
export function keyAction(key: string, stop: RoundStop): RoundAction | null {
  const decision = stop.kind === "question" ? stop.decision : undefined;
  const todo = todosOf(stop).length > 0;
  if (/^[1-9]$/.test(key)) {
    if (todo) {
      const how = TODO_ANSWERS[Number(key) - 1]?.how;
      return how ? { type: "todo", how } : null;
    }
    const option = decision?.options[Number(key) - 1];
    return option ? { type: "choose", option: option.key } : null;
  }
  switch (key.length === 1 ? key.toLowerCase() : key) {
    case "Enter": {
      if (stop.kind === "review") return { type: "accept" };
      const option = recommendedOption(decision);
      return option ? { type: "choose", option: option.key } : null;
    }
    case "n":
      return decision && !decision.allow_text ? null : { type: "note" };
    case "c":
      return decision ? { type: "dismiss", reason: "in_chat" } : null;
    case "x":
      if (todo) return { type: "todo", how: "not_needed" };
      return decision ? { type: "dismiss", reason: "not_needed" } : null;
    case "d":
      return todo ? { type: "todo", how: "done" } : null;
    // Not R: that key starts the rounds from Home, and pressed twice it would send the first todo back.
    case "v":
      return revisable(stop) ? { type: "todo", how: "revise" } : null;
    case "s":
      if (todo) return { type: "todo", how: "later" };
      return decision ? { type: "snooze" } : null;
    case "ArrowRight":
      return { type: "skip" };
    case "ArrowLeft":
      return { type: "back" };
    case "z":
      return { type: "undo" };
    case "Escape":
      return { type: "leave" };
  }
  return null;
}

/** How far a finger must travel sideways before a swipe counts. */
export const SWIPE_DISTANCE = 80;

/** On a phone: right takes the agent's recommendation or accepts its work, left skips for now. */
export function swipeAction(dx: number, stop: RoundStop): RoundAction | null {
  if (dx <= -SWIPE_DISTANCE) return { type: "skip" };
  if (dx >= SWIPE_DISTANCE) {
    if (stop.kind === "review") return { type: "accept" };
    const option = recommendedOption(stop.kind === "question" ? stop.decision : undefined);
    return option ? { type: "choose", option: option.key } : null;
  }
  return null;
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

function listed(names: string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

/** What happened in one project since the human last looked, as short phrases. */
export function catchupParts(p: CatchupProject): string[] {
  const parts: string[] = [];
  if (p.modules_done.length > 0) parts.push(`Finished ${listed(p.modules_done.map((m) => `${m.title} (${m.path})`))}`);
  if (p.phases_done > 0) parts.push(`${plural(p.phases_done, "phase")} done`);
  if (p.worked_seconds >= 60) parts.push(`worked ${fmtDuration(p.worked_seconds)}`);
  if (p.waited_seconds >= 60) parts.push(`waited on you ${fmtDuration(p.waited_seconds)}`);
  if (p.questions_asked > 0) {
    // Not open any more is answered, withdrawn or dismissed; the count does not say which.
    const open = p.questions_open > 0 ? `${p.questions_open} still open` : "none still open";
    parts.push(`asked ${plural(p.questions_asked, "question")}, ${open}`);
  }
  if (p.auto_answered.length > 0) {
    parts.push(`your standing answer took ${listed(p.auto_answered.map((a) => `${a.answer} for ${a.question} (${a.code})`))}`);
  }
  if (parts.length === 0) parts.push(plural(p.events, "update"));
  return parts;
}
