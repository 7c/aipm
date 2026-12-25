import { useState } from "react";
import { errorMessage, type Todo } from "../api/client";
import { useTodoActions } from "../api/queries";
import { Ago } from "../lib/time";
import { toast } from "./kit";
import { NoteBox } from "./NoteBox";
import { Exchange, lastWord } from "./TodoAnswer";
import { Button, Titled } from "./ui";

/**
 * The todos of the human that a module or phase waits on, each with its tick. Ticking one off
 * tells the agent; the item keeps its status until the agent moves it on. `onTick` takes the
 * tick over, as the rounds do to send it a moment later.
 */
export function TodoTicks({ handle, todos, onTick }: { handle: string; todos: Todo[]; onTick?: (todo: Todo) => void }) {
  const actions = useTodoActions(handle);
  if (todos.length === 0) return null;
  return (
    <div className="space-y-1" data-testid="waits-todos">
      <p className="font-display text-xs font-semibold text-warn">Yours to do</p>
      <ul className="space-y-1">
        {todos.map((todo) => (
          <li key={todo.id} data-testid={`waits-todo-${todo.code}`} className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              role="checkbox"
              aria-checked={false}
              aria-label={`Tick off ${todo.title}`}
              title={`Tick off ${todo.title}; the agent is told`}
              data-testid="waits-todo-tick"
              disabled={actions.change.isPending}
              onClick={() =>
                onTick
                  ? onTick(todo)
                  : actions.change.mutate(
                      { id: todo.id, done: true },
                      {
                        onSuccess: () => toast.success("Ticked off", { description: "The agent is told at its next checkpoint." }),
                        onError: (err) => toast.error(`Not ticked off: ${todo.title}`, { description: errorMessage(err) }),
                      },
                    )
              }
              className="pressable grid size-7 shrink-0 place-items-center rounded-lg border-2 border-ink bg-panel font-bold text-transparent hover:text-faint max-md:size-11"
            >
              ✓
            </button>
            <Titled title={todo.title} code={todo.code} className="min-w-0 flex-1 text-sm font-medium" />
            {lastWord(todo) && (
              <div className="w-full">
                <Exchange replies={todo.replies.slice(-2)} />
              </div>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * What a module or phase that waits on the human needs from them, and the way to answer it where
 * it waits: tick off a todo, or reply about the item. Either reaches the agent as a note.
 */
export function WaitsOnYou({
  handle,
  planCode,
  itemPath,
  todos,
  repliedAt,
}: {
  handle: string;
  planCode?: string | null;
  itemPath: string;
  todos: Todo[];
  repliedAt?: string | null;
}) {
  const [replying, setReplying] = useState(false);
  return (
    <div className="space-y-2" data-testid="waits-on-you" data-item={itemPath}>
      <TodoTicks handle={handle} todos={todos} />
      {replying ? (
        <div className="pop-in rounded-xl border-2 border-dashed border-line p-2.5" data-testid="waits-reply-box">
          <NoteBox
            handle={handle}
            fixedItem={itemPath}
            planCode={planCode ?? undefined}
            autoFocus
            placeholder="Reply about this: what you decided, did or need. The agent gets it as a note."
            onSent={() => setReplying(false)}
          />
          <Button small kind="ghost" className="mt-1 max-md:min-h-11" data-testid="waits-reply-cancel" onClick={() => setReplying(false)}>
            Cancel
          </Button>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <Button small kind="answer" className="max-md:min-h-11" data-testid="waits-reply" onClick={() => setReplying(true)}>
            Reply
          </Button>
          {repliedAt ? (
            <span className="text-xs text-muted" data-testid="waits-replied">
              You replied <Ago iso={repliedAt} />. The agent moves it on.
            </span>
          ) : (
            <span className="text-xs text-muted">Answer here instead of in the chat.</span>
          )}
        </div>
      )}
    </div>
  );
}
