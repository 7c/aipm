import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Todo } from "../api/client";
import { useTodoActions } from "../api/queries";
import { Fold, Picker, type PickerOption } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { AnswerBox, Exchange, lastWord, type AnswerMode } from "../components/TodoAnswer";
import { Button, buttonClass, Code, Empty, ErrorNote, Panel, Pill, Ref, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { useLook } from "../lib/look";
import { sessionIdLabel } from "../lib/status";
import { fmtDuration, useNow } from "../lib/time";
import { dueChange, dueWords, groupTodos, localDay, metadataText, ownerLabel, parseMetadata, recurrenceWords, repeatValue, REPEATS } from "../lib/todos";
import { useProjectContext } from "./ProjectLayout";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "w-full rounded-xl edge border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint clear:max-md:text-[1rem]";
const OTHER = "@other";
/** A list to work through needs no box in the clear look: its rows have lines. */
const LIST = "clear:rounded-none clear:border-x-0 clear:bg-transparent";

const OWNER_OPTIONS: PickerOption[] = [
  { value: "human", label: "For me" },
  { value: "ai", label: "For the agents" },
  { value: "system", label: "For the system" },
  { value: OTHER, label: "For someone else…" },
];

/** Offers the usual rhythms, plus the todo's own when an agent set an unusual one. */
function repeatOptions(current?: Todo["recurrence"]): PickerOption[] {
  const options = REPEATS.map((r) => ({ value: r.value, label: r.label }));
  const value = repeatValue(current);
  if (!options.some((o) => o.value === value)) options.push({ value, label: `E${recurrenceWords(current).slice(1)}` });
  return options;
}

function ownerOptions(owner: string): PickerOption[] {
  return OWNER_OPTIONS.some((o) => o.value === owner) ? OWNER_OPTIONS : [...OWNER_OPTIONS, { value: owner, label: `For ${owner}` }];
}

type Actions = ReturnType<typeof useTodoActions>;

/**
 * A field of the edit form. In the clear look its name stands above it and stays while one writes.
 * The field is the same element in both, so that who is writing goes on when the look changes.
 */
function Labelled({ name, hint, children }: { name: string; hint?: string; children: ReactNode }) {
  const clear = useLook() === "clear";
  return (
    <label className={cx("block", clear && "space-y-1 text-xs")}>
      {clear && (
        <span className="block text-muted">
          <span className="font-medium text-fg">{name}</span>
          {hint && ` ${hint}`}
        </span>
      )}
      {children}
    </label>
  );
}

function EditTodo({ todo, actions, onClose }: { todo: Todo; actions: Actions; onClose: () => void }) {
  const look = useLook();
  const [title, setTitle] = useState(todo.title);
  const [notes, setNotes] = useState(todo.notes);
  const [owner, setOwner] = useState(todo.owner);
  const [ownerName, setOwnerName] = useState("");
  const [repeat, setRepeat] = useState(repeatValue(todo.recurrence));
  const [due, setDue] = useState(todo.due_at && !todo.recurrence ? localDay(todo.due_at) : "");
  const metaBefore = metadataText(todo.metadata);
  const [meta, setMeta] = useState(metaBefore);

  const save = () => {
    if (!title.trim()) return;
    const chosen = REPEATS.find((r) => r.value === repeat);
    const sameRhythm = repeat === repeatValue(todo.recurrence);
    // Only what was changed is sent, so a save never moves the due date or rewrites metadata.
    actions.change.mutate(
      {
        id: todo.id,
        title: title.trim(),
        notes,
        owner: owner === OTHER ? ownerName.trim() || todo.owner : owner,
        ...(meta === metaBefore ? {} : { metadata: parseMetadata(meta, todo.metadata) }),
        ...(sameRhythm ? {} : chosen?.recurrence ? { recurrence: chosen.recurrence } : { clear_recurrence: true }),
        ...(todo.recurrence || repeat !== "once" ? {} : dueChange(todo.due_at, due)),
      },
      { onSuccess: onClose },
    );
  };

  return (
    <div className="space-y-2 clear:max-w-2xl clear:space-y-3 clear:pb-1">
      <Labelled name="Title">
        <input
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          aria-label={`Title of ${todo.code}`}
          data-testid="todo-edit-title"
          className={cx(FIELD, "font-medium")}
        />
      </Labelled>
      <Labelled name="Details" hint="(markdown)">
        <textarea
          value={notes}
          onChange={(e) => setNotes(e.target.value)}
          rows={look === "classic" ? 2 : 3}
          placeholder={look === "classic" ? "Details (markdown)" : undefined}
          aria-label={`Details of ${todo.code}`}
          data-testid="todo-edit-notes"
          className={cx(FIELD, "resize-y")}
        />
      </Labelled>
      <div className="flex flex-wrap items-center gap-2">
        <Picker small label="Who it is for" testId="todo-edit-owner" value={owner} onChange={setOwner} options={ownerOptions(todo.owner)} />
        {owner === OTHER && (
          <input
            value={ownerName}
            onChange={(e) => setOwnerName(e.target.value)}
            placeholder="Name"
            aria-label="Who it is for"
            data-testid="todo-edit-owner-name"
            className={cx(FIELD, "w-36")}
          />
        )}
        <Picker small label="How often" testId="todo-edit-repeat" value={repeat} onChange={setRepeat} options={repeatOptions(todo.recurrence)} />
        {repeat === "once" && !todo.recurrence && (
          <label className="flex items-center gap-1.5 text-xs text-muted">
            Due
            <input type="date" value={due} onChange={(e) => setDue(e.target.value)} data-testid="todo-edit-due" className={cx(FIELD, "w-auto py-1")} />
          </label>
        )}
      </div>
      <Labelled name="Metadata" hint="one per line: file=README.md">
        <textarea
          value={meta}
          onChange={(e) => setMeta(e.target.value)}
          rows={2}
          placeholder={look === "classic" ? "Metadata, one per line: file=README.md" : undefined}
          aria-label={`Metadata of ${todo.code}`}
          data-testid="todo-edit-meta"
          className={cx(FIELD, "resize-y font-mono text-xs")}
        />
      </Labelled>
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="todo-save" className="max-md:min-h-11 max-md:px-3.5" disabled={!title.trim() || actions.change.isPending} onClick={save}>
          Save
        </Button>
        <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" onClick={onClose}>
          Cancel
        </Button>
        <Button
          small
          kind={look === "classic" ? "danger" : "ghost"}
          data-testid="todo-remove"
          className="ml-auto max-md:min-h-11 max-md:px-3.5 clear:text-bad clear:hover:bg-bad-soft clear:hover:text-bad"
          disabled={actions.remove.isPending}
          onClick={() => actions.remove.mutate(todo.id)}
        >
          Remove
        </Button>
      </div>
    </div>
  );
}

/** What the box of a todo shows in the clear look: a tick, a tick that shows under the pointer, or that it comes back. */
function TickMark({ state }: { state: Todo["state"] }) {
  return (
    <svg viewBox="0 0 20 20" className="size-4.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      {state === "resting" ? (
        <path d="M15.6 7A6.3 6.3 0 1 0 16.3 11M15.9 3.2V7H12.1" strokeWidth="1.9" />
      ) : (
        <path d="M4 10.5l4 4 8-9" className={state === "open" ? "opacity-0 group-hover:opacity-35" : undefined} />
      )}
    </svg>
  );
}

/** Under the title in the clear look: first when it is due and who said what, then the rest, on one quiet line. */
function TodoFacts({ todo, now, showOwner }: { todo: Todo; now: number; showOwner?: boolean }) {
  const due = dueWords(todo, now);
  const answered = lastWord(todo);
  const notNeeded = todo.resolution === "not_needed";
  const author = todo.created_by !== "human" ? sessionIdLabel(todo.created_by) : "";
  const facts = [
    // Amber says that the human is needed: what others are late with is red.
    due && (
      <span key="due" className={cx(due.late ? "font-semibold" : "text-fg", due.late && (todo.owner === "human" ? "rounded-pill bg-warn-fill px-2 text-onfill" : "text-bad"))}>
        {due.text}
      </span>
    ),
    answered && (
      <span key="answered" data-testid="todo-answered" className="rounded-pill bg-warn-fill px-2 font-semibold text-onfill">
        {answered}
      </span>
    ),
    todo.later_until && (
      <span key="later" data-testid="todo-later" title="Put off: the rounds leave it out until then">
        later, back in {fmtDuration(Math.max(0, (Date.parse(todo.later_until) - now) / 1000))}
      </span>
    ),
    notNeeded && (
      <span key="resolution" data-testid="todo-resolution">
        Not needed
      </span>
    ),
    todo.recurrence && <span key="rhythm">{recurrenceWords(todo.recurrence)}</span>,
    showOwner && <span key="owner">{ownerLabel(todo.owner).replace(/^For /, "for ")}</span>,
    todo.item_path && (
      <span key="item">
        about {todo.item_title ? <Titled title={todo.item_title} code={todo.item_path} className="text-fg" /> : <Ref strong>{todo.item_path}</Ref>}
      </span>
    ),
    ...Object.keys(todo.metadata)
      .sort()
      .map((k) => (
        <span key={`meta-${k}`} className="min-w-0">
          {k} <span className="font-mono text-[0.92em] break-all text-fg">{todo.metadata[k]}</span>
        </span>
      )),
    author && <span key="author">added by {author}</span>,
    todo.recurrence && todo.done_count > 0 && (
      <span key="count">
        done {todo.done_count} {todo.done_count === 1 ? "time" : "times"}
      </span>
    ),
    todo.state !== "open" && todo.done_by && (
      <span key="done-by">
        {notNeeded ? "closed" : "done"} by {sessionIdLabel(todo.done_by)}
      </span>
    ),
  ].filter(Boolean);
  if (facts.length === 0) return null;
  return <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-muted tabular-nums">{facts}</div>;
}

function TodoRow({ todo, actions, showOwner }: { todo: Todo; actions: Actions; showOwner?: boolean }) {
  const now = useNow();
  const look = useLook();
  const [editing, setEditing] = useState(false);
  const [answering, setAnswering] = useState<AnswerMode | null>(null);
  const notNeeded = todo.resolution === "not_needed";
  const answered = lastWord(todo);
  const open = todo.state === "open";
  const due = dueWords(todo, now);
  const metaKeys = Object.keys(todo.metadata).sort();
  const author = todo.created_by !== "human" ? sessionIdLabel(todo.created_by) : "";
  const tickLabel = open ? `Tick off ${todo.title}` : todo.state === "resting" ? `Do ${todo.title} again now` : `Open ${todo.title} again`;

  const buttons = (
    <>
      <Button small kind="ghost" data-testid="todo-reply" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAnswering("reply")}>
        Reply
      </Button>
      {todo.state !== "done" && (
        <Button small kind="ghost" data-testid="todo-not-needed" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAnswering("not_needed")}>
          Not needed
        </Button>
      )}
      <Button small kind="ghost" data-testid="todo-edit" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setEditing(true)}>
        Edit
      </Button>
    </>
  );

  if (look === "clear") {
    return (
      <li
        data-testid={`todo-${todo.code}`}
        data-state={todo.state}
        data-owner={todo.owner}
        className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-x-1 py-3 md:grid-cols-[auto_minmax(0,1fr)_auto] md:gap-x-2"
      >
        {/* The box is smaller than what can be hit: it stands on the line of the title, its edge under the heading's. */}
        <button
          type="button"
          role="checkbox"
          aria-checked={!open}
          aria-label={tickLabel}
          title={tickLabel}
          data-testid="todo-tick"
          disabled={actions.change.isPending}
          onClick={() => actions.change.mutate({ id: todo.id, done: open })}
          className="group -mt-[11px] -mb-2.5 -ml-2 grid size-11 place-items-center md:-mt-[5px] md:-mb-1 md:-ml-1 md:size-8"
        >
          <span
            className={cx(
              "pressable grid size-7 place-items-center rounded-lg edge-thick border-ink bg-panel md:size-6",
              todo.state === "done" ? "text-ok" : todo.state === "resting" ? "text-muted" : "text-fg",
            )}
          >
            <TickMark state={todo.state} />
          </span>
        </button>
        <div className="min-w-0 space-y-1">
          {editing ? (
            <EditTodo todo={todo} actions={actions} onClose={() => setEditing(false)} />
          ) : (
            <>
              <div className={cx("text-sm font-medium", !open && "text-muted")}>
                <Titled title={todo.title} code={todo.code} className={todo.state === "done" ? "line-through" : undefined} />
              </div>
              <TodoFacts todo={todo} now={now} showOwner={showOwner} />
              {todo.notes && (
                <Fold summary="Details" testId="todo-notes">
                  <Markdown className="mt-1 mb-2 max-w-[75ch] text-sm">{todo.notes}</Markdown>
                </Fold>
              )}
              {(todo.replies.length > 0 || answering) && (
                <div key="answers" className="max-w-2xl space-y-2.5 pt-1">
                  {todo.replies.length > 0 && <Exchange replies={todo.replies} />}
                  {answering && <AnswerBox todo={todo} mode={answering} actions={actions} onClose={() => setAnswering(null)} />}
                </div>
              )}
            </>
          )}
        </div>
        {!editing && (
          <div className="col-start-2 -mb-2 -ml-3.5 flex flex-wrap md:col-start-3 md:-mt-px md:mb-0 md:ml-4">{buttons}</div>
        )}
      </li>
    );
  }

  return (
    <li
      data-testid={`todo-${todo.code}`}
      data-state={todo.state}
      data-owner={todo.owner}
      className="flex gap-2.5 px-3.5 py-2.5"
    >
      <button
        type="button"
        role="checkbox"
        aria-checked={!open}
        aria-label={tickLabel}
        title={tickLabel}
        data-testid="todo-tick"
        disabled={actions.change.isPending}
        onClick={() => actions.change.mutate({ id: todo.id, done: open })}
        className={cx(
          "pressable mt-0.5 grid size-7 shrink-0 place-items-center rounded-lg edge border-ink font-bold max-md:size-11",
          open ? "bg-panel text-transparent" : todo.state === "resting" ? "bg-info-fill text-onfill" : "bg-ok-fill text-onfill",
        )}
      >
        {todo.state === "resting" ? "↻" : "✓"}
      </button>
      <div className="min-w-0 flex-1 space-y-1">
        {editing ? (
          <EditTodo todo={todo} actions={actions} onClose={() => setEditing(false)} />
        ) : (
          <>
            <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
              <Titled title={todo.title} code={todo.code} className={cx("text-sm font-medium", !open && "text-muted", todo.state === "done" && "line-through")} />
              {todo.recurrence && <Pill tone="info">{recurrenceWords(todo.recurrence)}</Pill>}
              {due && <Pill tone={due.late ? "warn" : "neutral"}>{due.text}</Pill>}
              {todo.later_until && (
                <span data-testid="todo-later" title="Put off: the rounds leave it out until then">
                  <Pill tone="neutral">later, back in {fmtDuration(Math.max(0, (Date.parse(todo.later_until) - now) / 1000))}</Pill>
                </span>
              )}
              {notNeeded && (
                <span data-testid="todo-resolution">
                  <Pill tone="neutral">Not needed</Pill>
                </span>
              )}
              {answered && (
                <span data-testid="todo-answered">
                  <Pill tone="warn">{answered}</Pill>
                </span>
              )}
              {showOwner && <span className="text-xs text-muted">{ownerLabel(todo.owner).replace(/^For /, "for ")}</span>}
              <span className="ml-auto flex flex-wrap gap-1">
                {buttons}
              </span>
            </div>
            {(todo.item_path || metaKeys.length > 0 || author || todo.done_count > 0) && (
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
                {todo.item_path && (
                  <span>
                    about{" "}
                    {todo.item_title ? <Titled title={todo.item_title} code={todo.item_path} className="text-fg" /> : <Ref strong>{todo.item_path}</Ref>}
                  </span>
                )}
                {metaKeys.map((k) => (
                  <span key={k} className="rounded-md edge-thin border-line px-1.5 py-px font-mono text-2xs">
                    <span className="text-muted">{k}</span> <span className="text-fg break-all">{todo.metadata[k]}</span>
                  </span>
                ))}
                {author && <span>added by {author}</span>}
                {todo.recurrence && todo.done_count > 0 && (
                  <span>
                    done {todo.done_count} {todo.done_count === 1 ? "time" : "times"}
                  </span>
                )}
                {todo.state !== "open" && todo.done_by && (
                  <span>
                    {notNeeded ? "closed" : "done"} by {sessionIdLabel(todo.done_by)}
                  </span>
                )}
              </div>
            )}
            {todo.notes && (
              <Fold summary="Details" testId="todo-notes">
                <Markdown className="mt-1 text-sm">{todo.notes}</Markdown>
              </Fold>
            )}
            {(todo.replies.length > 0 || answering) && (
              <div key="answers" className="space-y-1">
                {todo.replies.length > 0 && <Exchange replies={todo.replies} />}
                {answering && <AnswerBox todo={todo} mode={answering} actions={actions} onClose={() => setAnswering(null)} />}
              </div>
            )}
          </>
        )}
      </div>
    </li>
  );
}

function AddTodo({ actions }: { actions: Actions }) {
  const [title, setTitle] = useState("");
  const [owner, setOwner] = useState("human");
  const [ownerName, setOwnerName] = useState("");
  const [repeat, setRepeat] = useState("once");
  const trimmed = title.trim();
  const forWhom = owner === OTHER ? ownerName.trim() : owner;
  const ready = trimmed !== "" && forWhom !== "" && !actions.add.isPending;

  const add = () => {
    if (!ready) return;
    const recurrence = REPEATS.find((r) => r.value === repeat)?.recurrence;
    actions.add.mutate({ title: trimmed, owner: forWhom, ...(recurrence ? { recurrence } : {}) }, { onSuccess: () => setTitle("") });
  };

  return (
    <Panel className="flex flex-col gap-2 p-3 lg:flex-row lg:items-center clear:border-0 clear:bg-transparent clear:p-0" data-testid="todo-add-box">
      <input
        value={title}
        onChange={(e) => setTitle(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            add();
          }
        }}
        placeholder="Something to do…"
        aria-label="New todo"
        data-testid="todo-title-input"
        className={cx(FIELD, "min-w-0 flex-1 max-md:min-h-11")}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Picker label="Who it is for" testId="todo-owner" value={owner} onChange={setOwner} options={OWNER_OPTIONS} />
        {owner === OTHER && (
          <input
            value={ownerName}
            onChange={(e) => setOwnerName(e.target.value)}
            placeholder="Name"
            aria-label="Who it is for"
            data-testid="todo-owner-name"
            className={cx(FIELD, "w-36 max-md:min-h-11")}
          />
        )}
        <Picker label="How often" testId="todo-repeat" value={repeat} onChange={setRepeat} options={repeatOptions()} />
        <Button kind="primary" data-testid="todo-add" className="max-sm:flex-1 max-md:min-h-11" disabled={!ready} onClick={add}>
          {actions.add.isPending ? "Adding…" : "Add"}
        </Button>
      </div>
    </Panel>
  );
}

/**
 * The project's todo list: what is to be done, by who it is for, with recurring todos that
 * rest after they are done and come back by themselves. The main copy is the project's
 * TODO.md, which agents keep and mirror here.
 */
export function Todos() {
  const { detail, handle } = useProjectContext();
  const actions = useTodoActions(handle);
  const [filter, setFilter] = useState<"todo" | "all">("todo");
  const todos = detail.todos ?? [];
  const groups = useMemo(() => groupTodos(todos), [todos]);
  const failure = [actions.add, actions.change, actions.remove].find((m) => m.isError)?.error;
  const list = "divide-rows divide-line";

  return (
    <div className="space-y-5 clear:space-y-8" data-testid="todos-page">
      <AddTodo actions={actions} />
      {failure ? <ErrorNote>{errorMessage(failure)}</ErrorNote> : null}

      {todos.length === 0 ? (
        <div data-testid="todos-empty">
          <Empty title="Nothing to do" doodle="clear">
            Add what should be done, for you, for the agents or for anyone else. Agents keep the list in the project's{" "}
            <Code>TODO.md</Code> and mirror it here (<Code>aipm todo sync</Code>).
          </Empty>
        </div>
      ) : (
        <>
          <SegmentedControl
            value={filter}
            onValueChange={(next) => setFilter(next === "all" ? "all" : "todo")}
            aria-label="Which todos to show"
            className="flex gap-1.5 clear:mb-6"
          >
            {(
              [
                ["todo", "To do", groups.sections.reduce((n, s) => n + s.todos.length, 0) + groups.resting.length],
                ["all", "All", todos.length],
              ] as const
            ).map(([key, label, count]) => (
              <SegmentedControlItem
                key={key}
                value={key}
                data-testid={`todo-filter-${key}`}
                data-active={filter === key ? "true" : undefined}
                className={cx(
                  "inline-flex items-center gap-1.5 rounded-full edge border-ink px-2.5 py-0.5 font-display text-xs font-semibold max-md:min-h-11 max-md:px-3.5 clear:rounded-lg clear:border-0 clear:py-1 clear:font-medium",
                  filter === key ? "bg-primary text-onprimary lift clear:bg-accent-soft clear:text-accent" : "bg-panel text-fg clear:bg-transparent clear:text-muted clear:hover:bg-neutral-fill clear:hover:text-fg",
                )}
              >
                {label}
                <span className="rounded-full bg-black/10 px-1.5 text-2xs tabular-nums clear:bg-transparent clear:px-0 clear:font-normal">{count}</span>
              </SegmentedControlItem>
            ))}
          </SegmentedControl>

          {groups.sections.map((s) => (
            <section key={s.owner} data-testid="todo-section" data-owner={s.owner} aria-label={s.label}>
              <h2 className="mb-2 flex items-center gap-2 text-base font-semibold clear:mb-2.5 clear:text-lg">
                {s.label}
                <span className="rounded-full edge border-ink bg-panel px-1.5 font-display text-xs leading-4 tabular-nums clear:border-0 clear:bg-transparent clear:px-0 clear:font-normal clear:text-muted">{s.todos.length}</span>
                {s.owner === "human" && s.todos.length > 1 && (
                  <Link
                    to={`/rounds/todos?project=${handle}`}
                    data-testid="todos-go-through"
                    className={buttonClass("default", true, "ml-auto max-md:min-h-11 max-md:px-3.5 clear:md:ml-2")}
                  >
                    Go through them
                  </Link>
                )}
              </h2>
              <Panel className={LIST}>
                <ul className={list}>
                  {s.todos.map((t) => (
                    <TodoRow key={t.id} todo={t} actions={actions} />
                  ))}
                </ul>
              </Panel>
            </section>
          ))}
          {groups.sections.length === 0 && (
            <p className="text-sm text-muted" data-testid="todos-all-done">
              Everything is done for now.
            </p>
          )}

          {groups.resting.length > 0 && (
            <section data-testid="todo-resting" aria-label="Done for now">
              <h2 className="mb-2 text-base font-semibold clear:mb-2.5 clear:text-lg">
                Done for now <span className="text-sm font-normal text-muted">· they come back by themselves</span>
              </h2>
              <Panel className={LIST}>
                <ul className={list}>
                  {groups.resting.map((t) => (
                    <TodoRow key={t.id} todo={t} actions={actions} showOwner />
                  ))}
                </ul>
              </Panel>
            </section>
          )}

          {filter === "all" && groups.done.length > 0 && (
            <section data-testid="todo-done" aria-label="Done">
              <h2 className="mb-2 text-base font-semibold clear:mb-2.5 clear:text-lg">Done</h2>
              <Panel className={LIST}>
                <ul className={list}>
                  {groups.done.map((t) => (
                    <TodoRow key={t.id} todo={t} actions={actions} showOwner />
                  ))}
                </ul>
              </Panel>
            </section>
          )}
        </>
      )}
    </div>
  );
}
