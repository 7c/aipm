import type { Message, Schemas } from "../api/client";
import { fmtDuration } from "./time";

/** "worked on for 45m" or "ended its turn": what an agent did since it got a message it has not acknowledged. */
export function wentOn(u: NonNullable<Schemas["Unheeded"]>): string {
  return u.turn_ended ? "ended its turn" : `worked on for ${fmtDuration(u.minutes * 60)}`;
}

/** What the human said, named so that they know which: title first, the code beside it. */
export function messageName(m: Message): { lead: string; title: string; code?: string } {
  const first = m.body.trim().split("\n")[0] ?? "";
  const words = first.length > 80 ? `${first.slice(0, 79).trimEnd()}…` : first;
  switch (m.kind) {
    case "answer":
      return { lead: "your answer to", title: m.decision_question ?? "a question", code: m.decision_code ?? undefined };
    case "closed":
      return { lead: "that you closed", title: m.decision_question ?? "a question", code: m.decision_code ?? undefined };
    case "reviewed":
      return { lead: "your word on", title: m.item_title ?? "work in review", code: m.item_path ?? undefined };
    case "todo":
      return { lead: "what you said on a todo:", title: words };
    case "feedback":
      return { lead: "your question about feedback:", title: words };
    case "security":
      return { lead: "your question about a security finding:", title: words };
    case "revision":
      return { lead: "your request to revise a question:", title: words };
    default:
      return { lead: "your note", title: words };
  }
}
