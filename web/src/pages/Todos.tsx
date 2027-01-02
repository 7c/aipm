import { useCallback, useMemo, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useTyped } from "../lib/typed";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Todo } from "../api/client";
import { useTodoActions } from "../api/queries";
import { Chevron, Fold, Picker, type PickerOption } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { OffFormat } from "../components/OffFormat";
import { AnswerBox, canRevise, Exchange, lastWord, todoDetails, TodoWhy, type AnswerMode } from "../components/TodoAnswer";
import { Button, buttonClass, Code, Empty, ErrorNote, Ref, Rows, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { sessionIdLabel } from "../lib/status";
import { fmtDuration, useNow } from "../lib/time";
import { dayWords, dueChange, dueWords, groupTodos, localDay, metadataText, ownerLabel, parseMetadata, recurrenceWords, repeatValue, REPEATS, waitingWords } from "../lib/todos";
import { filterOf, filterParams, isFiltering, matchesFilter, NO_FILTER, ORDERS, ownersOf, SHOWS, sortTodos, type TodoFilter } from "../lib/todoFilter";
import { undoable } from "../lib/undoTick";
import { useProjectContext } from "./ProjectLayout";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";
const OTHER = "@other";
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

/** A field of the edit form. Its name stands above it and stays while one writes. */
function Labelled({ name, hint, children }: { name: string; hint?: string; children: ReactNode }) {
  return (
    <label className="block space-y-1 text-xs">
      <span className="block text-muted">
        <span className="font-medium text-fg">{name}</span>
        {hint && ` ${hint}`}
      </span>
      {children}
    </label>
  );
}

function EditTodo({ todo, actions, onClose }: { todo: Todo; actions: Actions; onClose: () => void }) {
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
    <div className="max-w-2xl space-y-3 pb-1">
      <Labelled name="Title">
        <input
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          aria-label={`Title of ${todo.code}`}
          data-testid="todo-edit-title"
          className={cx(FIELD, "w-full font-medium")}
        />
      </Labelled>
      <Labelled name="Details" hint="(markdown)">
        <textarea
          value={notes}
          onChange={(e) => setNotes(e.target.value)}
          rows={3}
          aria-label={`Details of ${todo.code}`}
          data-testid="todo-edit-notes"
          className={cx(FIELD, "w-full resize-y")}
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
            <input type="date" value={due} onChange={(e) => setDue(e.target.value)} data-testid="todo-edit-due" className={FIELD} />
          </label>
        )}
      </div>
      <Labelled name="Metadata" hint="one per line: file=README.md">
        <textarea
          value={meta}
          onChange={(e) => setMeta(e.target.value)}
          rows={2}
          aria-label={`Metadata of ${todo.code}`}
          data-testid="todo-edit-meta"
          className={cx(FIELD, "w-full resize-y font-mono")}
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
          kind="remove"
          data-testid="todo-remove"
          className="ml-auto max-md:min-h-11 max-md:px-3.5"
          disabled={actions.remove.isPending}
          onClick={() => actions.remove.mutate(todo.id)}
        >
          Remove
        </Button>
      </div>
    </div>
  );
}

/** What the box of a todo shows: a tick, a tick that shows under the pointer, or that it comes back. */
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

/** Under the title: first when it is due, how long it waits and who said what, then the rest, on one quiet line. */
function TodoFacts({ todo, now, showOwner, onMeta }: { todo: Todo; now: number; showOwner?: boolean; onMeta?: (key: string, value: string) => void }) {
  const due = dueWords(todo, now);
  const waiting = waitingWords(todo, now);
  const added = dayWords(todo.created_at, now);
  const doneDay = todo.done_at ? dayWords(todo.done_at, now) : "";
  const exactly = (iso: string) => new Date(iso).toLocaleString();
  const answered = lastWord(todo);
  const notNeeded = todo.resolution === "not_needed";
  const facts = [
    // Amber says that the human is needed: what others are late with is red.
    due && (
      <span key="due" data-testid="todo-due" title={exactly(todo.due_at!)} className={cx(due.late ? "font-semibold" : "text-fg", due.late && (todo.owner === "human" ? "rounded-pill bg-warn-fill px-2 text-onfill" : "text-bad"))}>
        {due.text}
      </span>
    ),
    answered && (
      <span key="answered" data-testid="todo-answered" className="rounded-pill bg-warn-fill px-2 font-semibold text-onfill">
        {answered}
      </span>
    ),
    // It waits on the agent, not on the human: no amber.
    todo.revision_asked_at && (
      <span key="revision" data-testid="todo-revision" title={`You asked ${exactly(todo.revision_asked_at)}`}>
        revision asked, waiting for the agent
      </span>
    ),
    waiting && (
      <span key="waiting" data-testid="todo-waiting" title={`Since ${exactly(todo.created_at)}`}>
        {waiting}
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
          {k}{" "}
          {onMeta ? (
            // In a long list a value such as a file is a way to those that belong together. What can be
            // hit is taller than the words, as with the tick.
            <button
              type="button"
              data-testid="todo-meta"
              aria-label={`Only todos with ${k} ${todo.metadata[k]}`}
              title={`Only todos with ${k} ${todo.metadata[k]}`}
              onClick={() => onMeta(k, todo.metadata[k]!)}
              className="text-left font-mono text-[0.92em] break-all text-fg underline decoration-line decoration-1 underline-offset-2 hover:decoration-ink max-md:-my-3 max-md:py-3"
            >
              {todo.metadata[k]}
            </button>
          ) : (
            <span className="font-mono text-[0.92em] break-all text-fg">{todo.metadata[k]}</span>
          )}
        </span>
      )),
    added && (
      <span key="added" data-testid="todo-added" title={exactly(todo.created_at)}>
        added {added} by {sessionIdLabel(todo.created_by)}
      </span>
    ),
    todo.recurrence && todo.done_count > 0 && (
      <span key="count">
        done {todo.done_count} {todo.done_count === 1 ? "time" : "times"}
        {todo.state === "open" && doneDay && `, last ${doneDay}`}
      </span>
    ),
    todo.state !== "open" && todo.done_by && (
      <span key="done-by" data-testid="todo-done-at" title={todo.done_at ? exactly(todo.done_at) : undefined}>
        {notNeeded ? "closed" : "done"} {doneDay} by {sessionIdLabel(todo.done_by)}
      </span>
    ),
  ].filter(Boolean);
  if (facts.length === 0) return null;
  return <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-muted tabular-nums">{facts}</div>;
}

function TodoRow({ todo, actions, showOwner, onMeta }: { todo: Todo; actions: Actions; showOwner?: boolean; onMeta?: (key: string, value: string) => void }) {
  const now = useNow();
  const [editing, setEditing] = useState(false);
  const [answering, setAnswering] = useState<AnswerMode | null>(null);
  const open = todo.state === "open";
  const tickLabel = open ? `Tick off ${todo.title}` : todo.state === "resting" ? `Do ${todo.title} again now` : `Open ${todo.title} again`;
  // The why stands above the fold while the todo is to be done; behind it is how. A finished
  // todo keeps all of its notes behind the fold.
  const details = todoDetails(todo);

  const buttons = (
    <>
      {/* The notice with Undo goes after a moment: the row keeps the way back for as long as there is one. */}
      {undoable(todo, now) && (
        <Button small data-testid="todo-undo" className="max-md:min-h-11 max-md:px-3.5" disabled={actions.undo.isPending} onClick={() => actions.undo.mutate(todo.id)}>
          Undo
        </Button>
      )}
      <Button small kind="ghost" data-testid="todo-reply" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAnswering("reply")}>
        Reply
      </Button>
      {/* What an agent wrote and the human cannot act on goes back to it, as a question does. */}
      {canRevise(todo) && (
        <Button small kind="ghost" data-testid="todo-revise" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAnswering("revise")}>
          Ask for a revision
        </Button>
      )}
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
            "pressable grid size-7 place-items-center rounded-lg border-[1.5px] border-ink bg-panel md:size-6",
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
            <TodoFacts todo={todo} now={now} showOwner={showOwner} onMeta={onMeta} />
            <OffFormat kind="todo" problems={todo.not_in_format} testId="todo-off-format" />
            <TodoWhy todo={todo} />
            {details && (
              <Fold summary="Details" testId="todo-notes">
                <Markdown className="mt-1 mb-2 max-w-[75ch] text-sm">{details}</Markdown>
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
    <div className="flex flex-col gap-2 lg:flex-row lg:items-center" data-testid="todo-add-box">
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
    </div>
  );
}

/** From this many todos on a list is not read at a glance any more, and can be narrowed down. */
const FILTERS_FROM = 8;
/** A section shows this many rows, and the rest when asked: what is looked for is found with the filters. */
const ROWS_AT_FIRST = 50;
/** A select cannot have "" as a value. */
const ANY = "@any";

/** Narrows a long list down: by words, by who it is for, by what is the matter with it, and in which order. */
function Filters({ f, change, owners }: { f: TodoFilter; change: (next: Partial<TodoFilter>) => void; owners: string[] }) {
  const pick = <K extends "owner" | "show" | "order">(key: K) => (value: string) => change({ [key]: value === ANY ? "" : value } as Partial<TodoFilter>);
  // What is typed shows at once: the address, where it is kept, follows a moment later.
  const [typed, type] = useTyped(f.q, (q) => change({ q }));
  return (
    <div className="flex flex-col gap-2 lg:flex-row lg:items-center" role="search" aria-label="Narrow the todos down" data-testid="todo-filters">
      {/* The glass tells it from the field above, which adds a todo. */}
      <label className="relative block min-w-0 flex-1">
        <svg viewBox="0 0 16 16" className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden>
          <circle cx="7" cy="7" r="4.5" />
          <path d="M10.5 10.5 14 14" />
        </svg>
        <input
          type="search"
          value={typed}
          onChange={(e) => type(e.target.value)}
          placeholder="Find by words, code or file…"
          aria-label="Find todos by words in their title, code, details or metadata"
          data-testid="todo-search"
          className="w-full rounded-xl border border-ink bg-panel py-1.5 pr-2.5 pl-8 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem]"
        />
      </label>
      <div className="flex flex-wrap items-center gap-2">
        <Picker
          label="Who it is for"
          testId="todo-filter-for"
          value={f.owner || ANY}
          onChange={pick("owner")}
          options={[{ value: ANY, label: "For anyone" }, ...owners.map((o) => ({ value: o, label: ownerLabel(o) }))]}
        />
        <Picker label="Which to show" testId="todo-filter-show" value={f.show || ANY} onChange={pick("show")} options={SHOWS.map((o) => ({ value: o.value || ANY, label: o.label }))} />
        <Picker label="In which order" testId="todo-filter-order" value={f.order || ANY} onChange={pick("order")} options={ORDERS.map((o) => ({ value: o.value || ANY, label: o.label }))} />
      </div>
    </div>
  );
}

/** How many of the list a filter shows, the value of the metadata that was chosen, and the way back. */
function Narrowed({ f, change, shown, of }: { f: TodoFilter; change: (next: Partial<TodoFilter>) => void; shown: number; of: number }) {
  const at = f.meta.indexOf("=");
  const key = f.meta.slice(0, at);
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted" data-testid="todo-narrowed">
      <span data-testid="todo-filter-count" aria-live="polite" className="tabular-nums">
        Showing {shown} of {of}
      </span>
      {f.meta && (
        <span data-testid="todo-filter-meta" className="inline-flex min-w-0 items-center gap-1 rounded-lg bg-neutral-fill py-0.5 pr-0.5 pl-2 text-fg">
          <span className="min-w-0 break-all">
            {key} <span className="font-mono text-[0.92em]">{f.meta.slice(at + 1)}</span>
          </span>
          <button
            type="button"
            aria-label={`Show todos with any ${key} again`}
            title={`Show todos with any ${key} again`}
            onClick={() => change({ meta: "" })}
            className="grid size-6 shrink-0 place-items-center rounded-md text-muted hover:bg-panel hover:text-fg max-md:size-11"
          >
            <svg viewBox="0 0 12 12" className="size-3" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden>
              <path d="M2.5 2.5l7 7M9.5 2.5l-7 7" />
            </svg>
          </button>
        </span>
      )}
      <Button small kind="ghost" data-testid="todo-filters-clear" className="max-md:min-h-11 max-md:px-3.5" onClick={() => change({ ...NO_FILTER, list: f.list, order: f.order })}>
        Clear
      </Button>
    </div>
  );
}

/**
 * The project's todo list: what is to be done, by who it is for, with recurring todos that
 * rest after they are done and come back by themselves. The main copy is the project's
 * TODO.md, which agents keep and mirror here. A long list can be narrowed down; what is chosen
 * stands in the address.
 */
export function Todos() {
  const { detail, handle } = useProjectContext();
  const actions = useTodoActions(handle);
  const now = useNow();
  const [params, setParams] = useSearchParams();
  const f = useMemo(() => filterOf(params), [params]);
  const change = useCallback(
    (next: Partial<TodoFilter>) => setParams((before) => filterParams({ ...filterOf(before), ...next }, before), { replace: true }),
    [setParams],
  );
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const [whole, setWhole] = useState<ReadonlySet<string>>(new Set());
  const todos = detail.todos ?? [];
  const long = todos.length >= FILTERS_FROM;
  // A short list has no filters to see, so none works on it either, whatever the address says.
  const filtering = long && isFiltering(f);
  const all = f.list === "all";
  const matching = useMemo(() => (filtering ? todos.filter((t) => matchesFilter(t, f, now)) : todos), [todos, f, filtering, now]);
  const groups = useMemo(() => {
    const g = groupTodos(matching);
    const order = long ? f.order : "";
    return { sections: g.sections.map((s) => ({ ...s, todos: sortTodos(s.todos, order) })), resting: sortTodos(g.resting, order), done: sortTodos(g.done, order) };
  }, [matching, long, f.order]);
  const toDo = groups.sections.reduce((n, s) => n + s.todos.length, 0) + groups.resting.length;
  const shown = toDo + (all ? groups.done.length : 0);
  const failure = [actions.add, actions.change, actions.undo, actions.remove].find((m) => m.isError)?.error;
  const list = "divide-y divide-line";
  const onMeta = long ? (key: string, value: string) => change({ meta: `${key}=${value}` }) : undefined;
  const toggle = (set: ReadonlySet<string>, key: string) => {
    const next = new Set(set);
    if (!next.delete(key)) next.add(key);
    return next;
  };

  return (
    <div className="space-y-8" data-testid="todos-page">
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
          <div className="mb-6 space-y-3">
            <SegmentedControl
              value={all ? "all" : "todo"}
              onValueChange={(next) => change({ list: next === "all" ? "all" : "" })}
              aria-label="Which todos to show"
              className="flex gap-1.5"
            >
              {(
                [
                  ["todo", "To do", toDo],
                  ["all", "All", matching.length],
                ] as const
              ).map(([key, label, count]) => (
                <SegmentedControlItem
                  key={key}
                  value={key}
                  data-testid={`todo-filter-${key}`}
                  data-active={(all ? "all" : "todo") === key ? "true" : undefined}
                  className={cx(
                    "inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium max-md:min-h-11 max-md:px-3.5",
                    (all ? "all" : "todo") === key ? "bg-accent-soft text-accent" : "text-muted hover:bg-neutral-fill hover:text-fg",
                  )}
                >
                  {label}
                  <span className="text-2xs font-normal tabular-nums">{count}</span>
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
            {long && <Filters f={f} change={change} owners={ownersOf(todos)} />}
            {filtering && <Narrowed f={f} change={change} shown={shown} of={todos.filter((t) => all || t.state !== "done").length} />}
          </div>

          {groups.sections.map((s) => {
            const open = !folded.has(s.owner);
            const rows = filtering || whole.has(s.owner) ? s.todos : s.todos.slice(0, ROWS_AT_FIRST);
            return (
              <section key={s.owner} data-testid="todo-section" data-owner={s.owner} aria-label={s.label}>
                <h2 className="flex items-center gap-2 font-semibold mb-2.5 text-lg">
                  {long ? (
                    <button
                      type="button"
                      data-testid="todo-section-fold"
                      aria-expanded={open}
                      onClick={() => setFolded((before) => toggle(before, s.owner))}
                      className="-ml-1.5 inline-flex items-center gap-2 rounded-lg px-1.5 text-left hover:bg-neutral-fill max-md:min-h-11"
                    >
                      <Chevron className={cx("text-muted transition-transform", open && "rotate-90")} />
                      {s.label}
                      <span className="text-xs leading-4 font-normal text-muted tabular-nums">{s.todos.length}</span>
                    </button>
                  ) : (
                    <>
                      {s.label}
                      <span className="text-xs leading-4 font-normal text-muted tabular-nums">{s.todos.length}</span>
                    </>
                  )}
                  {s.owner === "human" && s.todos.length > 1 && (
                    <Link
                      to={`/rounds/todos?project=${handle}`}
                      data-testid="todos-go-through"
                      className={buttonClass("default", true, "ml-auto max-md:min-h-11 max-md:px-3.5 md:ml-2")}
                    >
                      Go through them
                    </Link>
                  )}
                </h2>
                {open && (
                  <Rows>
                    <ul className={list}>
                      {rows.map((t) => (
                        <TodoRow key={t.id} todo={t} actions={actions} onMeta={onMeta} />
                      ))}
                    </ul>
                    {rows.length < s.todos.length && (
                      <Button small data-testid="todo-section-more" className="mt-3 max-md:min-h-11 max-md:px-3.5" onClick={() => setWhole((before) => toggle(before, s.owner))}>
                        Show all {s.todos.length}
                      </Button>
                    )}
                  </Rows>
                )}
              </section>
            );
          })}
          {filtering && shown === 0 ? (
            <div className="text-sm text-muted" data-testid="todos-no-match">
              <p>No todo matches what you chose{!all && matching.length > 0 ? `; ${matching.length} that ${matching.length === 1 ? "is" : "are"} finished ${matching.length === 1 ? "does" : "do"}, under All` : ""}.</p>
              <Button small className="mt-2 max-md:min-h-11 max-md:px-3.5" onClick={() => change({ ...NO_FILTER, list: f.list, order: f.order })}>
                Show all of them
              </Button>
            </div>
          ) : (
            groups.sections.length === 0 &&
            !filtering && (
              <p className="text-sm text-muted" data-testid="todos-all-done">
                Everything is done for now.
              </p>
            )
          )}

          {groups.resting.length > 0 && (
            <section data-testid="todo-resting" aria-label="Done for now">
              <h2 className="font-semibold mb-2.5 text-lg">
                Done for now <span className="text-sm font-normal text-muted">· they come back by themselves</span>
              </h2>
              <Rows>
                <ul className={list}>
                  {groups.resting.map((t) => (
                    <TodoRow key={t.id} todo={t} actions={actions} showOwner onMeta={onMeta} />
                  ))}
                </ul>
              </Rows>
            </section>
          )}

          {all && groups.done.length > 0 && (
            <section data-testid="todo-done" aria-label="Done">
              <h2 className="font-semibold mb-2.5 text-lg">Done</h2>
              <Rows>
                <ul className={list}>
                  {groups.done.map((t) => (
                    <TodoRow key={t.id} todo={t} actions={actions} showOwner onMeta={onMeta} />
                  ))}
                </ul>
              </Rows>
            </section>
          )}
        </>
      )}
    </div>
  );
}
