import type { Decision } from "../api/client";
import { fmtClock } from "./time";

/** A wait the human can choose for a standing answer; null switches the rule off. */
export interface StandingChoice {
  minutes: number | null;
  label: string;
}

export const STANDING_CHOICES: readonly StandingChoice[] = [
  { minutes: null, label: "Off: every question waits for you" },
  { minutes: 0, label: "At once" },
  { minutes: 10, label: "After 10 minutes" },
  { minutes: 30, label: "After 30 minutes" },
  { minutes: 60, label: "After 1 hour" },
  { minutes: 240, label: "After 4 hours" },
];

/** What the standing answer does, in one sentence, for tooltips and the menu. */
export const STANDING_EXPLAINED =
  "A question that does not block work gets the agent's recommended option when you have not answered it in time. Each such answer is marked as automatic.";

function unit(n: number, one: string): string {
  return `${n} ${n === 1 ? one : `${one}s`}`;
}

/** "at once", "after 10 minutes", "after 1 hour". */
export function standingLabel(minutes: number): string {
  if (minutes === 0) return "at once";
  if (minutes % 60 === 0) return `after ${unit(minutes / 60, "hour")}`;
  return `after ${unit(minutes, "minute")}`;
}

/** The line under an open question that the project's standing answer will take. */
export function autoAnswerLine(decision: Decision): string | null {
  if (decision.status !== "open" || !decision.auto_answer_at) return null;
  const pick = decision.options.find((o) => o.recommended);
  if (!pick) return null;
  return `Your standing answer takes “${pick.label}” at ${fmtClock(decision.auto_answer_at)} unless you answer first.`;
}
