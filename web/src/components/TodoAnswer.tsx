import { useState } from "react";
import type { Todo } from "../api/client";
import type { useTodoActions } from "../api/queries";
import { cx } from "../lib/cx";
import { agentLabel, sessionIdLabel } from "../lib/status";
import { Ago } from "../lib/time";
import { usePictures, wordsFor } from "../lib/pictures";
import { Markdown } from "./Markdown";
import { PictureTray, SentPictures } from "./Pictures";
import { Button, Ref } from "./ui";

const FIELD = "w-full rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";

type Actions = ReturnType<typeof useTodoActions>;

export type AnswerMode = "reply" | "not_needed" | "revise";

/** Whether the human can send a todo back for a revised version: an agent wrote it, and it is still to be done. */
export const canRevise = (todo: Todo) => todo.state === "open" && todo.created_by !== "human";

/**
 * Why a todo is whose it is, and what waits on it: read without a click, because that is what is
 * forgotten weeks later. An agent's words, shown as markdown, never as markup of its own.
 */
export function TodoWhy({ todo, className }: { todo: Todo; className?: string }) {
  if (todo.state !== "open" || !todo.why) return null;
  return (
    <div data-testid="todo-why" className={cx("max-w-[75ch] text-sm", className)}>
      <span className="mr-1.5 text-xs font-semibold tracking-wide text-muted uppercase">Why</span>
      <Markdown className="inline [&>p]:inline">{todo.why}</Markdown>
    </div>
  );
}

/** The notes of a todo below its why: how to do it. All of them when it says no why, or is finished. */
export const todoDetails = (todo: Todo) => (todo.state === "open" && todo.why ? (todo.how ?? "") : todo.notes);

/**
 * Words about a todo: a question back, why it is not needed, or what a revised version is to
 * say. They go to the project's agents as the human's words, with the tick, the close or the
 * request for a revision they come with.
 */
export function AnswerBox({ todo, mode, actions, onClose }: { todo: Todo; mode: AnswerMode; actions: Actions; onClose: () => void }) {
  const [words, setWords] = useState("");
  // Screenshots that go with the words. A picture alone says enough: it goes with a word that says so.
  const pictures = usePictures(todo.project_handle);
  const trimmed = words.trim() || (pictures.ids.length > 0 ? wordsFor(pictures.ids.length) : "");
  const busy = actions.change.isPending || pictures.busy;
  const send = (extra: { done?: true; not_needed?: true; revise?: true }) => {
    // A close and a request for a revision say enough without a word.
    if (busy || (!trimmed && !extra.not_needed && !extra.revise)) return;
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
  const revising = mode === "revise";
  return (
    <div className="space-y-2" data-testid="todo-answer" data-mode={mode} onPaste={pictures.onPaste} onDrop={pictures.onDrop}>
      {revising && (
        <p className="text-xs text-muted" data-testid="todo-revise-how">
          Its agent rewords this todo and comes back with it. It keeps its code, <Ref strong>{todo.code}</Ref>, and waits on the agent until then. {todo.owner === "human" ? "Without a word the agent is asked to say why it is yours and how to do it." : "Without a word the agent is asked to say what is to be done, and how."}
        </p>
      )}
      <textarea
        value={words}
        autoFocus
        onChange={(e) => setWords(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            send(closing ? { not_needed: true } : revising ? { revise: true } : {});
          } else if (e.key === "Escape") {
            onClose();
          }
        }}
        rows={2}
        maxLength={4000}
        placeholder={closing ? "Why it is not needed (optional)" : revising ? "What is missing?" : "Ask back, or say more…"}
        aria-label={closing ? `Why ${todo.title} is not needed` : revising ? `What is missing in ${todo.title}` : `Reply about ${todo.title}`}
        data-testid="todo-answer-text"
        className={cx(FIELD, "resize-y")}
      />
      <PictureTray pictures={pictures} hint />
      <div className="flex flex-wrap gap-2">
        {closing ? (
          <Button small kind="primary" data-testid="todo-answer-close" className="max-md:min-h-11 max-md:px-3.5" disabled={busy} onClick={() => send({ not_needed: true })}>
            Close as not needed
          </Button>
        ) : revising ? (
          <Button small kind="primary" data-testid="todo-answer-revise" className="max-md:min-h-11 max-md:px-3.5" disabled={busy} onClick={() => send({ revise: true })}>
            Send it back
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
  if (i < 0) return "An agent";
  const name = sessionIdLabel(reply.by);
  return name.charAt(0).toUpperCase() + name.slice(1);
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
      {replies.map((r) => (
        <ExchangeItem key={r.id} reply={r} />
      ))}
    </ol>
  );
}

/** One turn of such an exchange: a bubble, on the human's side or on the agent's. */
export function ExchangeItem({ reply: r }: { reply: Reply }) {
  // Shown as text, never as markup: an agent's words are only to be read.
  const words = r.text || (r.kind === "not_needed" ? "closed it as not needed" : r.kind === "revised" ? "reworded the todo" : r.kind === "revise" ? "asked for a revised version" : "ticked it off");
  const lead = !r.text ? "" : r.kind === "not_needed" ? "Not needed: " : r.kind === "done" ? "Done: " : r.kind === "revise" ? "Revise: " : "";
  return (
    <li data-testid="todo-reply-bubble" data-human={r.human ? "true" : "false"} data-kind={r.kind} className={cx("flex flex-col gap-0.5", r.human ? "items-end" : "items-start")}>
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
        {/* The notes before can be long: behind a click, as text. */}
        {r.kind === "revised" && r.before_notes && (
          <details data-testid="todo-reply-before" className="text-xs text-muted">
            <summary className="cursor-pointer py-1 max-md:min-h-11 max-md:content-center">What it said before</summary>
            <p className="break-words whitespace-pre-wrap">{r.before_notes}</p>
          </details>
        )}
      </div>
      {r.human && r.delivery && <Became delivery={r.delivery} />}
    </li>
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
