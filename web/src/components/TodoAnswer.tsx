import { useState } from "react";
import type { Todo } from "../api/client";
import type { useTodoActions } from "../api/queries";
import { cx } from "../lib/cx";
import { agentLabel, sessionIdLabel } from "../lib/status";
import { Ago } from "../lib/time";
import { usePictures, wordsFor } from "../lib/pictures";
import { PictureTray, SentPictures } from "./Pictures";
import { Button } from "./ui";

const FIELD = "w-full rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";

type Actions = ReturnType<typeof useTodoActions>;

export type AnswerMode = "reply" | "not_needed";

/**
 * Words about a todo: a question back, or why it is not needed. They go to the project's agents
 * as the human's words, with the tick or close they come with.
 */
export function AnswerBox({ todo, mode, actions, onClose }: { todo: Todo; mode: AnswerMode; actions: Actions; onClose: () => void }) {
  const [words, setWords] = useState("");
  // Screenshots that go with the words. A picture alone says enough: it goes with a word that says so.
  const pictures = usePictures(todo.project_handle);
  const trimmed = words.trim() || (pictures.ids.length > 0 ? wordsFor(pictures.ids.length) : "");
  const busy = actions.change.isPending || pictures.busy;
  const send = (extra: { done?: true; not_needed?: true }) => {
    if (busy || (!trimmed && !extra.not_needed)) return;
    actions.change.mutate(
      { id: todo.id, ...extra, ...(trimmed ? { reply: trimmed, ...(pictures.ids.length > 0 ? { pictures: pictures.ids } : {}) } : {}) },
      {
        onSuccess: () => {
          pictures.clear();
          onClose();
        },
      },
    );
  };
  const closing = mode === "not_needed";
  return (
    <div className="space-y-2" data-testid="todo-answer" data-mode={mode} onPaste={pictures.onPaste} onDrop={pictures.onDrop}>
      <textarea
        value={words}
        autoFocus
        onChange={(e) => setWords(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            send(closing ? { not_needed: true } : {});
          } else if (e.key === "Escape") {
            onClose();
          }
        }}
        rows={2}
        maxLength={4000}
        placeholder={closing ? "Why it is not needed (optional)" : "Ask back, or say more…"}
        aria-label={closing ? `Why ${todo.title} is not needed` : `Reply about ${todo.title}`}
        data-testid="todo-answer-text"
        className={cx(FIELD, "resize-y")}
      />
      <PictureTray pictures={pictures} hint />
      <div className="flex flex-wrap gap-2">
        {closing ? (
          <Button small kind="primary" data-testid="todo-answer-close" className="max-md:min-h-11 max-md:px-3.5" disabled={busy} onClick={() => send({ not_needed: true })}>
            Close as not needed
          </Button>
        ) : (
          <>
            <Button small kind="primary" data-testid="todo-answer-send" className="max-md:min-h-11 max-md:px-3.5" disabled={busy || !trimmed} onClick={() => send({})}>
              Send
            </Button>
            {todo.state === "open" && (
              <Button small data-testid="todo-answer-done" className="max-md:min-h-11 max-md:px-3.5" disabled={busy || !trimmed} onClick={() => send({ done: true })}>
                Send and tick off
              </Button>
            )}
          </>
        )}
        <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

function speaker(reply: Todo["replies"][number]): string {
  if (reply.human) return "You";
  const i = reply.by.indexOf(":");
  return i < 0 ? "An agent" : sessionIdLabel(reply.by);
}

type Reply = Todo["replies"][number];

/**
 * What became of the human's words: they go to the project's agents as a message, and an agent
 * says when it has read them and what it did. One quiet line under the words; none of it asks
 * anything of the human.
 */
function Became({ delivery }: { delivery: NonNullable<Reply["delivery"]> }) {
  const who = sessionIdLabel(delivery.session) || "an agent";
  return (
    <p data-testid="todo-reply-delivery" data-status={delivery.status} className="max-w-[85%] text-right text-xs break-words text-muted">
      {delivery.status === "queued" && "Waiting for an agent to read it"}
      {delivery.status === "delivered" && (
        <>
          Delivered to {who}
          {delivery.at && (
            <>
              {" "}
              <Ago iso={delivery.at} />
            </>
          )}
          , not acknowledged yet
        </>
      )}
      {delivery.status === "acked" && (
        <>
          <span className="font-semibold text-ok">Acknowledged</span> by {who}
          {delivery.at && (
            <>
              {" "}
              <Ago iso={delivery.at} />
            </>
          )}
          {/* An agent's words: shown as text, never as markup. */}
          {delivery.reply && (
            <>
              : <span className="text-fg">{delivery.reply}</span>
            </>
          )}
        </>
      )}
    </p>
  );
}

/** The words between the human and agents about a todo, oldest first, as speech bubbles. */
export function Exchange({ replies }: { replies: Todo["replies"] }) {
  return (
    <ol className="space-y-1.5 pt-0.5" aria-label="Replies" data-testid="todo-exchange">
      {replies.map((r) => {
        // Shown as text, never as markup: an agent's words are only to be read.
        const words = r.text || (r.kind === "not_needed" ? "closed it as not needed" : r.kind === "revised" ? "reworded the todo" : "ticked it off");
        const lead = r.kind === "not_needed" && r.text ? "Not needed: " : r.kind === "done" && r.text ? "Done: " : "";
        return (
          <li
            key={r.id}
            data-testid="todo-reply-bubble"
            data-human={r.human ? "true" : "false"}
            data-kind={r.kind}
            className={cx("flex flex-col gap-0.5", r.human ? "items-end" : "items-start")}
          >
            <div className={cx("bubble max-w-[85%] px-3 py-1.5 text-sm", r.human ? "bg-info-soft" : "control")}>
              <div className="flex flex-wrap items-baseline gap-x-1.5 text-2xs text-muted">
                <span className="font-semibold text-fg">{speaker(r)}</span>
                <Ago iso={r.created_at} />
              </div>
              <p className={cx("break-words whitespace-pre-wrap", !r.text && "text-muted italic")}>
                {lead}
                {words}
              </p>
              {r.human && <SentPictures pictures={r.pictures} className="pt-1" />}
              {/* A todo keeps its code when it is reworded: what it said before tells the two apart. */}
              {r.kind === "revised" && r.before && <p className="text-xs break-words text-muted">Before: {r.before}</p>}
            </div>
            {r.human && r.delivery && <Became delivery={r.delivery} />}
          </li>
        );
      })}
    </ol>
  );
}

/**
 * "Claude answered" when an agent had the last word on an open todo, after the human wrote.
 * Words about an earlier round of a chore do not count.
 */
export function lastWord(todo: Todo): string {
  const last = todo.replies.at(-1);
  if (!last || last.human || (last.kind !== "reply" && last.kind !== "revised") || todo.state !== "open") return "";
  if (todo.done_at && Date.parse(last.created_at) <= Date.parse(todo.done_at)) return "";
  const i = last.by.indexOf(":");
  const who = i < 0 ? "An agent" : agentLabel(last.by.slice(0, i));
  if (last.kind === "revised") return `${who} reworded it`;
  return todo.replies.some((r) => r.human) ? `${who} answered` : `${who} wrote`;
}
