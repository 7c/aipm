import type { Schemas } from "../api/client";

export type DismissReason = Schemas["DismissReason"];

/** Closing a question without answering it here: what the human presses, and what it says later. */
export const DISMISS: Record<DismissReason, { label: string; hint: string; done: string }> = {
  in_chat: {
    label: "I answered in the chat",
    hint: "The agent goes by what you said there.",
    done: "You answered this in the chat.",
  },
  not_needed: {
    label: "Not needed any more",
    hint: "The agent goes on without an answer.",
    done: "You said that this needs no answer any more.",
  },
};
