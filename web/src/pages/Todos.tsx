import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Todo } from "../api/client";
import { useTodoActions } from "../api/queries";
import { Fold, Picker, type PickerOption } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { AnswerBox, Exchange, lastWord, type AnswerMode } from "../components/TodoAnswer";
import { Button, buttonClass, Code, Empty, ErrorNote, Panel, Pill, Ref, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { sessionIdLabel } from "../lib/status";
import { fmtDuration, useNow } from "../lib/time";
import { dueChange, dueWords, groupTodos, localDay, metadataText, ownerLabel, parseMetadata, recurrenceWords, repeatValue, REPEATS } from "../lib/todos";
import { useProjectContext } from "./ProjectLayout";

const FIELD = "w-full rounded-xl border-2 border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint";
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
    <div className="space-y-2">
      <input
        value={title}
        onChange={(e) => setTitle(e.target.value)}
        aria-label={`Title of ${todo.code}`}
        data-testid="todo-edit-title"
        className={cx(FIELD, "font-medium")}
      />
      <textarea
        value={notes}
        onChange={(e) => setNotes(e.target.value)}
        rows={2}
        placeholder="Details (markdown)"
        aria-label={`Details of ${todo.code}`}
        data-testid="todo-edit-notes"
        className={cx(FIELD, "resize-y")}
      />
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
      <textarea
        value={meta}
        onChange={(e) => setMeta(e.target.value)}
        rows={2}
        placeholder={"Metadata, one per line: file=README.md"}
        aria-label={`Metadata of ${todo.code}`}
        data-testid="todo-edit-meta"
        className={cx(FIELD, "resize-y font-mono text-xs")}
      />
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="todo-save" className="max-md:min-h-11 max-md:px-3.5" disabled={!title.trim() || actions.change.isPending} onClick={save}>
          Save
        </Button>
        <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" onClick={onClose}>
          Cancel
        </Button>
        <Button
          small
          kind="danger"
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

function TodoRow({ todo, actions, showOwner }: { todo: Todo; actions: Actions; showOwner?: boolean }) {
  const now = useNow();
  const [editing, setEditing] = useState(false);
  const [answering, setAnswering] = useState<AnswerMode | null>(null);
  const notNeeded = todo.resolution === "not_needed";
  const answered = lastWord(todo);
  const open = todo.state === "open";
  const due = dueWords(todo, now);
  const metaKeys = Object.keys(todo.metadata).sort();
  const author = todo.created_by !== "human" ? sessionIdLabel(todo.created_by) : "";
  const tickLabel = open ? `Tick off ${todo.title}` : todo.state === "resting" ? `Do ${todo.title} again now` : `Open ${todo.title} again`;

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
          "pressable mt-0.5 grid size-7 shrink-0 place-items-center rounded-lg border-2 border-ink font-bold max-md:size-11",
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
              </span>
            </div>
            {(todo.item_path || metaKeys.length > 0 || author || todo.done_count > 0) && (
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
                {todo.item_path && (
                  <span>
                    about{" "}
                    {todo.item_title ? <Titled title={todo.item_title} code={todo.item_path} className="text-fg" /> : <Ref>{todo.item_path}</Ref>}
                  </span>
                )}
                {metaKeys.map((k) => (
                  <span key={k} className="rounded-md border-[1.5px] border-line px-1.5 py-px font-mono text-[11px]">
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
            {todo.replies.length > 0 && <Exchange replies={todo.replies} />}
            {answering && <AnswerBox todo={todo} mode={answering} actions={actions} onClose={() => setAnswering(null)} />}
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
    <Panel className="flex flex-col gap-2 p-3 lg:flex-row lg:items-center" data-testid="todo-add-box">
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
  const list = "divide-y-2 divide-dashed divide-line";

  return (
    <div className="space-y-5" data-testid="todos-page">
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
            className="flex gap-1.5"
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
                  "inline-flex items-center gap-1.5 rounded-full border-2 border-ink px-2.5 py-0.5 font-display text-xs font-semibold max-md:min-h-11 max-md:px-3.5",
                  filter === key ? "bg-primary text-onprimary shadow-[2px_2px_0_var(--color-ink)]" : "bg-panel text-fg",
                )}
              >
                {label}
                <span className="rounded-full bg-black/10 px-1.5 text-[11px] tabular-nums">{count}</span>
              </SegmentedControlItem>
            ))}
          </SegmentedControl>

          {groups.sections.map((s) => (
            <section key={s.owner} data-testid="todo-section" data-owner={s.owner} aria-label={s.label}>
              <h2 className="mb-2 flex items-center gap-2 text-base font-semibold">
                {s.label}
                <span className="rounded-full border-2 border-ink bg-panel px-1.5 font-display text-xs leading-4 tabular-nums">{s.todos.length}</span>
                {s.owner === "human" && s.todos.length > 1 && (
                  <Link
                    to={`/rounds/todos?project=${handle}`}
                    data-testid="todos-go-through"
                    className={buttonClass("default", true, "ml-auto max-md:min-h-11 max-md:px-3.5")}
                  >
                    Go through them
                  </Link>
                )}
              </h2>
              <Panel>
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
              <h2 className="mb-2 text-base font-semibold">
                Done for now <span className="text-sm font-normal text-muted">· they come back by themselves</span>
              </h2>
              <Panel>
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
              <h2 className="mb-2 text-base font-semibold">Done</h2>
              <Panel>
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
