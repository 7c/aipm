import { useRef, useState } from "react";
import { Textarea } from "@ui-sdk/react/textarea";
import { errorMessage, type Queue, type QueueEntry } from "../api/client";
import { useQueueActions } from "../api/queries";
import { cx } from "../lib/cx";
import { useLook } from "../lib/look";
import { toast } from "./kit";
import { SaidBeforeMenu, withSaidBefore } from "./SaidBeforeMenu";
import { Button, ErrorNote, Panel, SectionTitle, Titled } from "./ui";

const FIELD = "w-full resize-y rounded-xl edge border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint clear:max-md:text-[1rem]";

/** The text on one line, cut to at most `max` characters. */
function clip(text: string, max: number): string {
  const line = text.split(/\s+/).join(" ").trim();
  return line.length <= max ? line : `${line.slice(0, max - 1)}…`;
}

/**
 * After lining something up, say what went to an idle agent. The new instruction is the entry
 * the list did not have before; one that was there and is gone is what was handed over.
 */
function announce(before: readonly QueueEntry[], next: Queue): void {
  const known = new Set(before.map((e) => e.id));
  const stillListed = next.entries.some((e) => !known.has(e.id));
  const sent = before.find((e) => !next.entries.some((n) => n.id === e.id));
  if (!stillListed) {
    toast.success("Handed to the agent", { description: "It was idle, so it gets this now." });
  } else if (sent) {
    toast.success("Handed to the agent", { description: `It was idle, so it gets “${clip(sent.body, 80)}” now; yours is lined up behind it.` });
  }
}

/** A rewording in progress. The panel keeps it, so it outlives its entry leaving the list. */
interface Draft {
  id: string;
  position: number;
  original: string;
  text: string;
}

type QueueActions = ReturnType<typeof useQueueActions>;

interface EntryProps {
  entry: QueueEntry;
  total: number;
  actions: QueueActions;
  draft: Draft | undefined;
  onDraft: (draft: Draft | null) => void;
}

function Entry({ entry, total, actions, draft, onDraft }: EntryProps) {
  const editing = draft !== undefined;
  // The clear look has quiet buttons in a row, as the todos have.
  const kind = useLook() === "clear" ? "ghost" : "default";
  const text = draft?.text ?? entry.body;
  const busy = actions.change.isPending || actions.remove.isPending;
  const move = (position: number) => actions.change.mutate({ id: entry.id, position });
  const save = () => {
    const body = text.trim();
    if (!body) return;
    actions.change.mutate({ id: entry.id, body }, { onSuccess: () => onDraft(null) });
  };
  // An edit starts from the wording on the list now, which a live update may have changed.
  const startEditing = () => onDraft({ id: entry.id, position: entry.position, original: entry.body, text: entry.body });
  const setText = (next: string) => draft && onDraft({ ...draft, text: next });

  return (
    <li
      data-testid="up-next-entry"
      data-id={entry.id}
      data-position={entry.position}
      className="flex flex-col gap-2 px-3.5 py-2.5 sm:flex-row sm:items-start clear:grid clear:grid-cols-[1.25rem_minmax(0,1fr)] clear:gap-x-2 clear:gap-y-0 clear:px-0 clear:py-3 clear:md:grid-cols-[1.25rem_minmax(0,1fr)_auto]"
    >
      <span
        aria-hidden
        className="grid size-6 shrink-0 place-items-center rounded-md edge border-ink bg-info-fill font-mono text-xs font-bold text-onfill clear:block clear:size-auto clear:border-0 clear:bg-transparent clear:font-sans clear:text-sm clear:font-normal clear:text-muted clear:tabular-nums"
      >
        {entry.position}
      </span>
      <div className="min-w-0 flex-1 space-y-1">
        {editing ? (
          <Textarea
            value={text}
            onValueChange={(next) => setText(next)}
            submitShortcut="mod+enter"
            onSubmit={save}
            autoResize
            rows={2}
            aria-label={`Instruction ${entry.position}`}
            data-testid="up-next-edit-text"
            className={FIELD}
          />
        ) : (
          <p className="text-sm break-words whitespace-pre-wrap clear:max-w-[75ch]">{entry.body}</p>
        )}
        {entry.item_path && (
          <p className="text-xs text-muted">
            about{" "}
            {entry.item_title ? <Titled title={entry.item_title} code={entry.item_path} className="text-fg" /> : entry.item_path}
          </p>
        )}
      </div>
      <div
        className={cx(
          "flex shrink-0 flex-wrap items-center gap-1.5 clear:col-start-2 clear:gap-0 clear:md:col-start-3 clear:md:ml-4",
          // Without an outline the first button starts where the text does.
          editing ? "clear:pt-2 clear:md:pt-0" : "clear:-mb-2 clear:-ml-4 clear:md:-mt-px clear:md:mb-0",
        )}
      >
        {editing ? (
          <>
            <Button small kind="primary" data-testid="up-next-save" className="max-md:min-h-11 max-md:px-3.5" disabled={!text.trim() || busy} onClick={save}>
              Save
            </Button>
            <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" onClick={() => onDraft(null)}>
              Cancel
            </Button>
          </>
        ) : (
          <>
            <Button
              small
              kind={kind}
              aria-label={`Move instruction ${entry.position} up`}
              data-testid="up-next-up"
              className="max-md:min-h-11 max-md:min-w-11"
              disabled={entry.position === 1 || busy}
              onClick={() => move(entry.position - 1)}
            >
              ↑
            </Button>
            <Button
              small
              kind={kind}
              aria-label={`Move instruction ${entry.position} down`}
              data-testid="up-next-down"
              className="max-md:min-h-11 max-md:min-w-11"
              disabled={entry.position === total || busy}
              onClick={() => move(entry.position + 1)}
            >
              ↓
            </Button>
            <Button small kind={kind} data-testid="up-next-edit" className="max-md:min-h-11 max-md:px-3.5" onClick={startEditing}>
              Edit
            </Button>
            <Button
              small
              kind="ghost"
              aria-label={`Remove instruction ${entry.position}`}
              data-testid="up-next-remove"
              className="max-md:min-h-11 max-md:px-3.5"
              disabled={busy}
              onClick={() => actions.remove.mutate(entry.id)}
            >
              Remove
            </Button>
          </>
        )}
      </div>
    </li>
  );
}

/**
 * Up next: instructions the human lines up for a project. The agent gets the next one the
 * moment it finishes its turn, so work goes on while the human is away.
 */
export function UpNextPanel({ handle, queue }: { handle: string; queue: Queue }) {
  const actions = useQueueActions(handle);
  const look = useLook();
  const [text, setText] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  const [drafts, setDrafts] = useState<Readonly<Record<string, Draft>>>({});
  const body = text.trim();
  const failure = [actions.add, actions.pause, actions.change, actions.remove].find((m) => m.isError)?.error;

  const setDraft = (id: string, draft: Draft | null) =>
    setDrafts((all) => {
      const rest = Object.fromEntries(Object.entries(all).filter(([key]) => key !== id));
      return draft ? { ...rest, [id]: draft } : rest;
    });
  // A rewording whose instruction left the list (handed over, or removed elsewhere) before it
  // was saved is shown, not dropped. One that changed nothing has nothing to lose.
  const listed = new Set(queue.entries.map((e) => e.id));
  const lost = Object.values(drafts).filter((d) => !listed.has(d.id) && d.text.trim() !== d.original.trim());

  const lineUp = (words: string, onDone: () => void) => {
    const before = queue.entries;
    actions.add.mutate(
      { body: words },
      {
        onSuccess: (next) => {
          onDone();
          announce(before, next);
        },
      },
    );
  };
  const add = () => {
    if (!body || actions.add.isPending) return;
    lineUp(body, () => setText(""));
  };

  return (
    <section id="up-next" aria-label="Up next" data-testid="up-next" data-count={queue.entries.length} data-paused={queue.paused ? "true" : "false"}>
      <SectionTitle
        count={queue.entries.length}
        aside={
          (queue.entries.length > 0 || queue.paused) && (
            <Button
              small
              kind={!queue.paused ? "default" : look === "clear" ? "primary" : "answer"}
              data-testid="up-next-pause"
              className="max-md:min-h-11 max-md:px-3.5"
              disabled={actions.pause.isPending}
              onClick={() => actions.pause.mutate(!queue.paused)}
            >
              {queue.paused ? "Resume" : "Pause"}
            </Button>
          )
        }
      >
        Up next
      </SectionTitle>
      <Panel className="clear:rounded-none clear:border-0 clear:bg-transparent">
        <p className="px-3.5 pt-3 text-xs text-muted clear:max-w-[75ch] clear:px-0 clear:pt-0 clear:text-sm">
          Line up what the agent should do after its current work. It gets the next instruction the moment it finishes, one at a
          time and in this order, so work goes on while you are away.
        </p>
        {queue.holding && (
          <p data-testid="up-next-holding" className="mx-3.5 mt-2 rounded-xl edge border-ink bg-warn-soft px-2.5 py-1.5 text-sm clear:mx-0 clear:mt-3 clear:border-0 clear:bg-neutral-fill clear:px-3 clear:py-2">
            <span className="font-display font-semibold">Holding. </span>
            {queue.holding}
          </p>
        )}
        {lost.map((d) => (
          <div
            key={d.id}
            role="status"
            data-testid="up-next-lost-edit"
            className="mx-3.5 mt-2 space-y-2 rounded-xl edge border-ink bg-warn-soft px-2.5 py-1.5 text-sm clear:mx-0 clear:mt-3 clear:border-0 clear:px-3 clear:py-2.5"
          >
            <p>
              <span className="font-display font-semibold">Not saved. </span>
              Instruction {d.position} left the list before you saved it: it was handed to the agent, or removed. Your new wording was
              not sent:
            </p>
            <p className="break-words whitespace-pre-wrap">{d.text}</p>
            <div className="flex flex-wrap gap-1.5">
              <Button
                small
                kind="primary"
                data-testid="up-next-lost-line-up"
                className="max-md:min-h-11 max-md:px-3.5"
                disabled={!d.text.trim() || actions.add.isPending}
                onClick={() => lineUp(d.text.trim(), () => setDraft(d.id, null))}
              >
                Line it up
              </Button>
              <Button small kind="ghost" data-testid="up-next-lost-discard" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setDraft(d.id, null)}>
                Discard
              </Button>
            </div>
          </div>
        ))}
        {queue.entries.length === 0 ? (
          <p data-testid="up-next-empty" className="px-3.5 pt-2 text-sm text-muted clear:px-0">
            Nothing is lined up. When the agent finishes, it stops and waits for you.
          </p>
        ) : (
          <ol className="mt-1 divide-rows divide-line clear:mt-3 clear:border-y clear:border-line">
            {queue.entries.map((e) => (
              <Entry
                key={e.id}
                entry={e}
                total={queue.entries.length}
                actions={actions}
                draft={drafts[e.id]}
                onDraft={(draft) => setDraft(e.id, draft)}
              />
            ))}
          </ol>
        )}
        <div className="flex flex-col gap-2 px-3.5 py-3 sm:flex-row sm:items-end clear:px-0 clear:pb-0">
          <Textarea
            ref={field}
            value={text}
            onValueChange={(next) => setText(next)}
            submitShortcut="mod+enter"
            onSubmit={add}
            autoResize
            rows={1}
            placeholder="And after that…"
            aria-label="Instruction to line up"
            data-testid="up-next-text"
            className={`${FIELD} max-h-48 min-w-0 flex-1 md:min-h-[38px] clear:md:min-h-0`}
          />
          <Button kind="primary" data-testid="up-next-add" className="max-sm:w-full" disabled={!body || actions.add.isPending} onClick={add}>
            {actions.add.isPending ? "Adding…" : "Line it up"}
          </Button>
        </div>
        <div className="px-3.5 pb-2 empty:hidden clear:px-0 clear:pt-1 clear:pb-0">
          <SaidBeforeMenu handle={handle} field={field} onPick={(words) => setText((written) => withSaidBefore(written, words))} />
        </div>
        {failure ? (
          <div className="px-3.5 pb-3 clear:px-0 clear:pt-3 clear:pb-0">
            <ErrorNote>{errorMessage(failure)}</ErrorNote>
          </div>
        ) : null}
      </Panel>
    </section>
  );
}
