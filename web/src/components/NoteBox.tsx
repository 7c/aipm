import { useMemo, useRef, useState } from "react";
import { Textarea } from "@ui-sdk/react/textarea";
import { errorMessage, type Plan } from "../api/client";
import { useCreateNote, useQueueActions } from "../api/queries";
import { flatten } from "../lib/items";
import { Picker, toast, type PickerOption } from "./kit";
import { SaidBeforeMenu, withSaidBefore } from "./SaidBeforeMenu";
import { Button, ErrorNote, formatTitled } from "./ui";

const WHOLE_PROJECT = "@project";

/**
 * "Tell the agent": a note from the human that lands in the project's agent inbox and is
 * delivered through the same push-back ladder as a decision answer.
 *
 * With `fixedItem` it is a reply about that module or phase, of the plan `planCode`, and
 * offers no other.
 */
export function NoteBox({
  handle,
  plan,
  defaultItem,
  fixedItem,
  planCode,
  placeholder,
  autoFocus,
  onSent,
}: {
  handle: string;
  plan?: Plan;
  defaultItem?: string;
  fixedItem?: string;
  planCode?: string;
  placeholder?: string;
  autoFocus?: boolean;
  onSent?: () => void;
}) {
  const create = useCreateNote(handle);
  const queue = useQueueActions(handle).add;
  const [body, setBody] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  const [picked, setItem] = useState(defaultItem ?? WHOLE_PROJECT);
  const item = fixedItem ?? picked;
  const [sent, setSent] = useState(false);
  const trimmed = body.trim();

  const options = useMemo<PickerOption[]>(() => {
    const items = plan ? flatten(plan.items) : [];
    return [
      { value: WHOLE_PROJECT, label: "the whole project" },
      ...items.map((it) => ({
        value: it.path,
        label: formatTitled(it.title, it.path),
        hint: it.depth > 1 ? "phase" : "module",
      })),
    ];
  }, [plan]);
  const known = fixedItem !== undefined || options.some((o) => o.value === item);
  // The item in the plan it belongs to, which need not be the current one.
  const about = () =>
    item === WHOLE_PROJECT || !known ? {} : { item, plan: planCode ?? plan?.code };

  const send = () => {
    if (!trimmed || create.isPending) return;
    create.mutate(
      { body: trimmed, ...about() },
      {
        onSuccess: () => {
          setBody("");
          setSent(true);
          toast.success("Note sent", { description: "Delivered at the agent's next checkpoint." });
          onSent?.();
        },
      },
    );
  };

  // The same words, but for later: handed over when the agent finishes what it is doing.
  const lineUp = () => {
    if (!trimmed || queue.isPending) return;
    queue.mutate(
      { body: trimmed, ...about() },
      {
        onSuccess: () => {
          setBody("");
          toast.success("Lined up", { description: "The agent gets it when it finishes its current work." });
          onSent?.();
        },
      },
    );
  };

  return (
    <div className="space-y-2" data-testid="note-box">
      <Textarea
        ref={field}
        value={body}
        onValueChange={(next) => {
          setBody(next);
          setSent(false);
        }}
        submitShortcut="mod+enter"
        onSubmit={send}
        autoResize
        rows={3}
        autoFocus={autoFocus}
        placeholder={placeholder ?? "Tell the agent something: a change of priority, a constraint, a correction…"}
        aria-label="Note for the agent"
        data-testid="note-text"
        className="max-h-64 w-full resize-y rounded-xl edge border-ink bg-panel px-2.5 py-2 text-sm text-fg placeholder:text-faint clear:max-md:text-[1rem]"
      />
      {fixedItem === undefined && (
        <SaidBeforeMenu
          handle={handle}
          field={field}
          onPick={(words) => {
            setBody((written) => withSaidBefore(written, words));
            setSent(false);
          }}
        />
      )}
      <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
        {fixedItem === undefined && options.length > 1 && (
          <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted">
            <span className="shrink-0">About</span>
            <Picker
              small
              label="What the note is about"
              testId="note-item"
              value={known ? item : WHOLE_PROJECT}
              onChange={setItem}
              options={options}
              className="max-sm:flex-1 clear:justify-between"
            />
          </div>
        )}
        <span className="text-xs text-muted">Delivered to the agent at its next checkpoint.</span>
        <Button
          className="max-sm:w-full sm:ml-auto"
          disabled={!trimmed || queue.isPending}
          onClick={lineUp}
          data-testid="note-queue"
          title="Hand it over when the agent finishes what it is doing (Up next)"
        >
          {queue.isPending ? "Adding…" : "Queue it for later"}
        </Button>
        <Button
          kind="primary"
          className="max-sm:w-full"
          disabled={!trimmed || create.isPending}
          onClick={send}
          data-testid="note-send"
        >
          {create.isPending ? "Sending…" : "Send to agent"}
        </Button>
      </div>
      {sent && (
        <p className="text-xs font-medium text-ok" data-testid="note-sent">
          Sent. Track its delivery under Sessions.
        </p>
      )}
      {create.isError && <ErrorNote>{errorMessage(create.error)}</ErrorNote>}
      {queue.isError && <ErrorNote>{errorMessage(queue.error)}</ErrorNote>}
    </div>
  );
}
