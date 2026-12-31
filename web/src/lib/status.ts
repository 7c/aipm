import type { Attention, ItemStatus, PlanStatus, Session, SessionState } from "../api/client";

export type Tone = "neutral" | "warn" | "info" | "ok" | "bad" | "rev" | "faint";

interface Meta {
  label: string;
  tone: Tone;
  pulse?: boolean;
}

export const ITEM_STATUS: Record<ItemStatus, Meta> = {
  // Not "todo": that is the word for an entry on the todo list.
  todo: { label: "not started", tone: "neutral" },
  in_progress: { label: "working", tone: "info", pulse: true },
  waiting_decision: { label: "waiting on you", tone: "warn" },
  blocked: { label: "blocked", tone: "bad" },
  review: { label: "review", tone: "rev" },
  done: { label: "done", tone: "ok" },
  skipped: { label: "skipped", tone: "faint" },
};

export const ATTENTION: Record<Attention, Meta> = {
  needs_you: { label: "needs you", tone: "warn" },
  working: { label: "working", tone: "info", pulse: true },
  idle: { label: "idle", tone: "neutral" },
  offline: { label: "agent offline", tone: "faint" },
  done: { label: "done", tone: "ok" },
  empty: { label: "no plan yet", tone: "faint" },
};

export const ATTENTION_ORDER: Record<Attention, number> = {
  needs_you: 0,
  working: 1,
  idle: 2,
  offline: 3,
  empty: 4,
  done: 5,
};

export const PLAN_STATUS: Record<PlanStatus, Meta> = {
  planning: { label: "planning", tone: "rev" },
  planned: { label: "planned", tone: "neutral" },
  active: { label: "active", tone: "info" },
  paused: { label: "paused", tone: "faint" },
  done: { label: "done", tone: "ok" },
  abandoned: { label: "abandoned", tone: "faint" },
};

export const SESSION_STATE: Record<SessionState, Meta> = {
  working: { label: "working", tone: "info", pulse: true },
  idle: { label: "idle", tone: "neutral" },
  attention: { label: "waiting in terminal", tone: "warn" },
  ended: { label: "ended", tone: "faint" },
};

/** Statuses during which the item is waiting on the human or otherwise stuck. */
export function isWaiting(s: ItemStatus): boolean {
  return s === "waiting_decision" || s === "blocked";
}

const AGENT_LABEL: Record<string, string> = { claude: "Claude", codex: "Codex", antigravity: "Antigravity" };

export function agentLabel(agent: string): string {
  return AGENT_LABEL[agent] ?? agent;
}

/** "Claude 3f9a1c2e" – enough of the native id to tell two sessions apart. */
export function sessionLabel(s: Pick<Session, "agent" | "native_id">): string {
  return `${agentLabel(s.agent)} ${s.native_id.slice(0, 8)}`;
}

/** Label for a session id of the form `<agent>:<native id>`. */
export function sessionIdLabel(id: string | null | undefined): string {
  if (!id) return "";
  if (id === "human") return "you";
  if (id === "system") return "AIPM";
  // A token for the Security list wrote it: by its whole name, which the human gave it.
  if (id.startsWith("token:")) return `the token ${id.slice(6)}`;
  const i = id.indexOf(":");
  if (i < 0) return id;
  return `${agentLabel(id.slice(0, i))} ${id.slice(i + 1, i + 9)}`;
}

const MECHANISM: Record<string, string> = {
  pull: "inbox check",
  inbox: "inbox check",
  gate: "turn-end gate",
  stop: "turn-end gate",
  stop_gate: "turn-end gate",
  inject: "checkpoint injection",
  context: "checkpoint injection",
  checkpoint: "checkpoint injection",
  session_start: "session start",
  prompt: "next prompt",
  mid_turn: "during the turn",
  codex_queue: "Codex queue",
  waiter: "idle wake",
  wake: "idle wake",
  idle_wake: "idle wake",
  wait: "wait tool",
  wait_tool: "wait tool",
  queue: "queued message",
  resume: "headless resume",
};

/** Plain words for the delivery mechanism names the server records. */
export function mechanismLabel(via: string | null | undefined): string {
  if (!via) return "";
  // The server marks a second delivery of the same message with " (repeat)".
  const repeated = /\s*\(repeat\)$/.test(via);
  const name = via.replace(/\s*\(repeat\)$/, "");
  const key = name.toLowerCase().replace(/[-\s]/g, "_");
  const label = MECHANISM[key] ?? name.replace(/[_-]/g, " ");
  return repeated ? `${label}, repeated` : label;
}

const DECISION_WORDS: Record<string, string> = { open: "waiting on you", answered: "answered", withdrawn: "withdrawn", dismissed: "dismissed" };

/** Plain words for any status string the resolver returns (item, plan, project or decision). */
export function statusWords(status: string): string {
  return (
    (ITEM_STATUS as Record<string, Meta | undefined>)[status]?.label ??
    (ATTENTION as Record<string, Meta | undefined>)[status]?.label ??
    (PLAN_STATUS as Record<string, Meta | undefined>)[status]?.label ??
    DECISION_WORDS[status] ??
    status.replace(/_/g, " ")
  );
}
