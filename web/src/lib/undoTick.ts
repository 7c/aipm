import { toast } from "@ui-sdk/react/toast";
import { errorMessage, type Todo } from "../api/client";

/**
 * Taking a tick back. A todo that is ticked off or closed leaves the list, so a tick by mistake is
 * gone before one sees what it was. A notice says what it was and offers Undo; the row keeps its
 * own Undo for as long as the server allows, because a notice that has gone is no way back.
 */

/** How long the notice stays, in ms. Pointing at it or tabbing into it holds it. */
const SHOWN = 8_000;

const noticeOf = (id: string) => `undo-${id}`;

/** Whether the human can still take back that they ticked this todo off or closed it. */
export function undoable(todo: Pick<Todo, "state" | "done_by" | "undo_until">, now: number): boolean {
  return todo.state !== "open" && todo.done_by === "human" && !!todo.undo_until && Date.parse(todo.undo_until) > now;
}

/** What happened to it, in the words of the list. */
function whatWasDone(todo: Todo): string {
  if (todo.resolution === "not_needed") return "Closed as not needed";
  return todo.state === "resting" ? "Ticked off for now" : "Ticked off";
}

/** Says what was just ticked off or closed, and offers to take it back. */
export function offerUndo(todo: Todo, undo: (id: string) => Promise<unknown>): void {
  if (!undoable(todo, Date.now())) return;
  toast({
    id: noticeOf(todo.id),
    title: whatWasDone(todo),
    description: `${todo.title} (${todo.code})`,
    duration: SHOWN,
    action: {
      label: "Undo",
      onAction: () =>
        undo(todo.id).catch((err: unknown) => {
          toast.error("Could not take it back", { description: errorMessage(err) });
        }),
    },
  });
}

/** It was taken back, or is no longer the last word: the notice goes. */
export function forgetUndo(id: string): void {
  toast.dismiss(noticeOf(id));
}
