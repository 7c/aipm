import type { Decision } from "../api/client";

/**
 * The answer the human gave when this was asked before, for the question as it is now: its option
 * of the same name, or the words. Null when it cannot be given again, because the option is gone
 * and words are not taken.
 */
export function sameAnswer(d: Decision): { option?: string; text: string } | null {
  const b = d.asked_before;
  if (!b) return null;
  if (b.answer_option) return { option: b.answer_option, text: d.allow_text ? (b.answer_text ?? "") : "" };
  return d.allow_text ? { text: b.answer } : null;
}
