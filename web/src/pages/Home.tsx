import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Project, type RoundStop, type Session } from "../api/client";
import { useArchivedProjects, useMe, useOverview, useRounds, useTodoActions } from "../api/queries";
import { AgentFace, Doodle, moodOfAttention } from "../components/Bot";
import { CatchupCard, RoundsButtons } from "../components/CatchupCard";
import { ConnectCommand } from "../components/ConnectCommand";
import { DecisionCard } from "../components/DecisionCard";
import { UnheededList } from "../components/Unheeded";
import { GroupToggle } from "../components/GroupToggle";
import { Fold } from "../components/kit";
import { ProjectRow } from "../components/ProjectRow";
import { SessionChip } from "../components/SessionChip";
import { AnswerBox, Exchange, lastWord, type AnswerMode } from "../components/TodoAnswer";
import { WaitsOnYou } from "../components/WaitsOnYou";
import { Button, buttonClass, Code, Empty, ErrorNote, Loading, Panel, Pill, ProgressBar, Ref, SectionTitle, StackChips, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { useLook } from "../lib/look";
import { dialogIsOpen, inOverlay, isTyping } from "../lib/pageKeys";
import { useGrouped } from "../lib/prefs";
import { byPresence, sortProjects, stackCounts, needsFirst, needsOf } from "../lib/projects";
import { agentLabel, ATTENTION, PLAN_STATUS } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago, fmtDuration, Since } from "../lib/time";

/** Narrow the project list to one stack. Kept in `?stack=` so the view can be linked. */
function StackFilter({
  projects,
  value,
  onChange,
}: {
  projects: Project[];
  value: string;
  onChange: (stack: string) => void;
}) {
  const stacks = useMemo(() => stackCounts(projects), [projects]);
  if (stacks.length === 0) return null;
  const options = [{ key: "all", label: "All", count: projects.length }, ...stacks.map((s) => ({ key: s.stack, label: s.stack, count: s.count }))];
  const current = value || "all";
  return (
    <SegmentedControl
      value={current}
      onValueChange={(next) => onChange(next === "all" ? "" : String(next))}
      aria-label="Filter projects by what they are built with"
      data-testid="stack-filter"
      className="-mx-1 mb-3 flex min-w-0 gap-1.5 overflow-x-auto px-1 py-1"
    >
      {options.map((o) => (
        <SegmentedControlItem
          key={o.key}
          value={o.key}
          data-testid={`stack-filter-${o.key}`}
          data-active={current === o.key ? "true" : undefined}
          className={cx(
            "inline-flex shrink-0 items-center gap-1.5 rounded-full edge border-ink px-2.5 py-0.5 font-display text-xs font-semibold whitespace-nowrap max-md:min-h-11 max-md:px-3.5 clear:rounded-lg clear:border-0 clear:py-1 clear:font-medium",
            current === o.key ? "bg-primary text-onprimary lift clear:bg-accent-soft clear:text-accent" : "bg-panel text-fg clear:bg-transparent clear:text-muted clear:hover:bg-neutral-fill clear:hover:text-fg",
          )}
        >
          {o.label}
          <span className="rounded-full bg-black/10 px-1.5 text-2xs tabular-nums clear:bg-transparent clear:px-0 clear:font-normal">{o.count}</span>
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}

function ProjectCard({ project }: { project: Project }) {
  const meta = ATTENTION[project.attention];
  const plan = project.active_plan;
  const needsYou = project.attention === "needs_you";
  const live = project.sessions.filter((s) => s.state !== "ended");
  return (
    <Link
      to={`/p/${project.handle}`}
      data-testid={`project-${project.handle}`}
      data-attention={project.attention}
      data-theme-name={project.theme ?? undefined}
      style={themeScope(project.theme) as CSSProperties}
      className={cx(
        "pressable flex min-w-0 flex-col gap-2 rounded-2xl bg-panel p-3.5",
        needsYou ? "sticker-warn" : "sticker",
      )}
    >
      <div className="flex items-start gap-2.5">
        <AgentFace mood={moodOfAttention(project.attention)} size={34} title={`Agent ${meta.label}`} />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-baseline gap-2">
            <span className="truncate font-display text-base leading-tight font-semibold">{project.name}</span>
            <Ref className="shrink-0">{project.handle}</Ref>
          </div>
          <div className="truncate font-mono text-2xs text-muted" title={project.location}>
            {project.location}
          </div>
          <StackChips stacks={project.stacks} className="mt-1" />
        </div>
        <Pill tone={meta.tone} pulse={meta.pulse} data-testid="attention-pill" data-attention={project.attention}>
          {meta.label}
        </Pill>
      </div>

      {plan ? (
        <div className="space-y-1.5">
          <div className="flex min-w-0 items-baseline gap-1.5 text-sm">
            <span className="shrink-0 text-muted">Plan</span>
            <Titled title={plan.title} code={plan.code} className="font-medium" />
            {plan.status !== "active" && (
              <span className="shrink-0 text-xs text-muted">({PLAN_STATUS[plan.status].label})</span>
            )}
          </div>
          <div className="flex items-center gap-2">
            <ProgressBar done={plan.progress.done} total={plan.progress.total} tone={needsYou ? "warn" : "ok"} />
            <span className="shrink-0 font-display text-xs font-medium tabular-nums">
              {plan.progress.done}/{plan.progress.total} modules
            </span>
          </div>
        </div>
      ) : (project.plan_count ?? 0) > 0 ? (
        <p className="text-sm text-muted">
          No current plan: {project.plan_count === 1 ? "its plan is" : `its ${project.plan_count} plans are`} archived or
          abandoned.
        </p>
      ) : (
        <p className="text-sm text-muted">No plan uploaded yet.</p>
      )}

      {project.now && (
        <p className="text-sm" data-testid="now-line">
          <span className="font-display font-semibold text-info">Now: </span>
          {project.now}
        </p>
      )}

      {project.open_decisions > 0 && (
        <p className="font-display text-sm font-semibold text-warn" data-testid="open-decisions-line">
          {project.open_decisions} {project.open_decisions === 1 ? "decision" : "decisions"} waiting on you
          {project.waiting_since && (
            <>
              {" "}
              for <Since iso={project.waiting_since} />
            </>
          )}
        </p>
      )}

      {(project.todos_human ?? 0) > 0 && (
        <p className="font-display text-sm font-semibold text-warn" data-testid="card-todos">
          {project.todos_human} {project.todos_human === 1 ? "todo" : "todos"} for you
        </p>
      )}

      {(project.up_next ?? 0) > 0 && (
        <p className="font-display text-sm font-semibold text-info" data-testid="card-up-next">
          {project.up_next} lined up next
        </p>
      )}

      <div className="mt-auto flex flex-wrap items-center gap-1.5 pt-1">
        {live.map((s) => (
          <SessionChip key={s.id} session={s} />
        ))}
        {live.length === 0 && <span className="text-xs text-muted">No agent session open</span>}
        {project.last_activity_at && (
          <span className="ml-auto text-xs text-muted">
            updated <Ago iso={project.last_activity_at} />
          </span>
        )}
      </div>
    </Link>
  );
}

/**
 * A module or phase that waits on the human with no question to answer: they tick off what is
 * theirs to do, or reply about it, right here.
 */
function WaitingItems({ stops }: { stops: RoundStop[] }) {
  if (stops.length === 0) return null;
  return (
    <ul className="space-y-2.5">
      {stops.map((stop) => (
        <li
          key={stop.id}
          data-testid="waiting-item"
          data-item={stop.item_path ?? undefined}
          data-project={stop.project_handle}
          data-theme-name={stop.theme ?? undefined}
          style={themeScope(stop.theme) as CSSProperties}
          className="sticker-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm"
        >
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <AgentFace mood="asking" size={26} />
            <Link
              to={stop.url}
              data-testid="waiting-item-link"
              className="inline-flex min-w-0 items-baseline font-display font-semibold hover:underline max-md:min-h-11 max-md:items-center"
            >
              <Titled title={stop.title} code={stop.item_ref ?? stop.item_path ?? ""} codeTitle={`${stop.item_path ?? ""} in plan ${stop.plan_title ?? ""} (${stop.plan_code ?? ""})`} />
            </Link>
            <Pill tone="warn">waiting on you</Pill>
            <Link
              to={`/p/${stop.project_handle}`}
              className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center"
            >
              <span className="text-muted">in</span> {stop.project_name} <Ref>{stop.project_handle}</Ref>
            </Link>
            <span className="ml-auto font-display text-xs font-semibold text-warn">for {fmtDuration(stop.waiting_seconds)}</span>
          </div>
          {stop.detail && <p className="text-muted">{stop.detail}</p>}
          <WaitsOnYou handle={stop.project_handle} planCode={stop.plan_code} itemPath={stop.item_path ?? ""} todos={stop.todos ?? []} />
        </li>
      ))}
    </ul>
  );
}

/** When the agent wrote what the human has not reacted to: the order these todos are listed in. */
function answeredAt(stop: RoundStop): number {
  return Date.parse(stop.todos?.[0]?.replies.at(-1)?.created_at ?? "") || 0;
}

/**
 * The todos on which an agent answered, and in its old place one that left the list while the
 * human is writing about it, until they send or cancel: their words are not lost.
 */
function useAnsweredTodos(waiting: RoundStop[] | undefined) {
  const [writing, setWriting] = useState<ReadonlySet<string>>(new Set());
  const known = useRef(new Map<string, RoundStop>());
  useEffect(() => {
    for (const w of waiting ?? []) known.current.set(w.id, w);
  }, [waiting]);
  const onWriting = useCallback((id: string, on: boolean) => {
    setWriting((prev) => {
      const next = new Set(prev);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);
  const live = (waiting ?? []).filter((w) => w.kind === "todo_answered");
  const kept = [...writing].flatMap((id) => (live.some((w) => w.id === id) ? [] : (known.current.get(id) ?? [])));
  return {
    shown: kept.length === 0 ? live : [...live, ...kept].sort((a, b) => answeredAt(a) - answeredAt(b)),
    kept,
    onWriting,
  };
}

/** A todo of the human on which an agent answered them: they read it and go on, right here. */
function AnsweredTodo({ stop, movedOn, onWriting }: { stop: RoundStop; movedOn: boolean; onWriting: (id: string, on: boolean) => void }) {
  const actions = useTodoActions(stop.project_handle);
  const [answering, setAnswering] = useState<AnswerMode | null>(null);
  const writing = answering !== null;
  useEffect(() => {
    if (!writing) return;
    onWriting(stop.id, true);
    // Also when the card is taken down with the page: there are no words left to keep it for.
    return () => onWriting(stop.id, false);
  }, [onWriting, stop.id, writing]);
  const todo = stop.todos?.[0];
  if (!todo) return null;
  const small = "max-md:min-h-11 max-md:px-3.5";
  return (
    <li
      data-testid="answered-todo"
      data-todo={todo.code}
      data-project={stop.project_handle}
      data-theme-name={stop.theme ?? undefined}
      style={themeScope(stop.theme) as CSSProperties}
      className="sticker-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm"
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <AgentFace mood="asking" size={26} />
        <Link
          to={stop.url}
          data-testid="answered-todo-link"
          className="inline-flex min-w-0 items-baseline font-display font-semibold hover:underline max-md:min-h-11 max-md:items-center"
        >
          <Titled title={todo.title} code={todo.code} codeTitle={`Todo ${todo.code}`} />
        </Link>
        <Pill tone="warn">{lastWord(todo) || "answered"}</Pill>
        <Link to={`/p/${stop.project_handle}`} className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center">
          <span className="text-muted">in</span> {stop.project_name} <Ref>{stop.project_handle}</Ref>
        </Link>
        <span className="ml-auto font-display text-xs font-semibold text-warn">for {fmtDuration(stop.waiting_seconds)}</span>
      </div>
      <Exchange replies={todo.replies.slice(-3)} />
      {movedOn && (
        <p data-testid="answered-moved-on" role="status" className="rounded-xl edge border-dashed border-line px-3 py-1.5">
          This moved on while you were writing. Your words are kept here: send them anyway, or cancel.
        </p>
      )}
      {actions.change.isError && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      {answering ? (
        <AnswerBox key={answering} todo={todo} mode={answering} actions={actions} onClose={() => setAnswering(null)} />
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button small kind="answer" data-testid="todo-reply" className={small} onClick={() => setAnswering("reply")}>
            Reply
          </Button>
          <Button small data-testid="todo-done" className={small} disabled={actions.change.isPending} onClick={() => actions.change.mutate({ id: todo.id, done: true })}>
            Tick off
          </Button>
          <Button small data-testid="todo-not-needed" className={small} onClick={() => setAnswering("not_needed")}>
            Not needed
          </Button>
        </div>
      )}
    </li>
  );
}

/** An agent stuck at a terminal prompt (permission request and the like) also needs the human. */
function TerminalWaits({ waits }: { waits: Array<{ session: Session; project?: Project }> }) {
  if (waits.length === 0) return null;
  return (
    <ul className="space-y-2.5">
      {waits.map(({ session, project }) => (
        <li
          key={session.id}
          data-testid="terminal-wait"
          data-session={session.id}
          className="sticker-warn flex flex-wrap items-center gap-x-2 gap-y-1 rounded-2xl bg-panel px-3.5 py-2.5 text-sm"
        >
          <AgentFace mood="asking" size={26} />
          <span className="font-display font-semibold">
            {agentLabel(session.agent)} is waiting for you in its terminal
          </span>
          {project ? (
            <Link to={`/p/${project.handle}/sessions`} className="inline-flex items-baseline gap-1.5 hover:underline">
              <span className="text-muted">in</span> {project.name} <Ref>{project.handle}</Ref>
            </Link>
          ) : (
            <span className="font-mono text-xs text-muted">{session.cwd}</span>
          )}
          {session.attention_reason && <span className="text-muted">– {session.attention_reason}</span>}
          <span className="ml-auto font-display text-xs font-semibold text-warn">
            for <Since iso={session.state_since} />
          </span>
        </li>
      ))}
    </ul>
  );
}

/** A server other machines reach: the first agent most likely runs on one of them. */
function ConnectFirst() {
  const step = "flex gap-2.5";
  const number = "flex size-6 shrink-0 items-center justify-center rounded-full edge border-ink bg-warn-fill font-display text-xs font-bold text-onfill clear:border-0 clear:bg-accent-soft clear:text-accent";
  return (
    <Empty title="No projects yet" doodle="empty">
      <ol className="mx-auto mt-3 max-w-lg space-y-3 text-left">
        <li className={step}>
          <span aria-hidden className={number}>
            1
          </span>
          <div className="min-w-0 flex-1 space-y-1.5">
            <p>On the machine your agent runs on:</p>
            <ConnectCommand />
          </div>
        </li>
        <li className={step}>
          <span aria-hidden className={number}>
            2
          </span>
          <p className="min-w-0 flex-1">It shows a code, and the request appears on this page: approve it if the code is the same.</p>
        </li>
        <li className={step}>
          <span aria-hidden className={number}>
            3
          </span>
          <p className="min-w-0 flex-1">
            Start Claude Code, Codex or Antigravity there, in the directory of a project, and ask it to plan its work. The plan shows up here.
          </p>
        </li>
      </ol>
    </Empty>
  );
}

function GettingStarted() {
  const me = useMe();
  if (me.data?.auth_required) return <ConnectFirst />;
  return (
    <Empty title="No projects yet" doodle="empty">
      <p>
        A project appears when an agent registers the directory it works in. Install the agent integration once with{" "}
        <Code>aipm install claude</Code> (or <Code>aipm install codex</Code>, <Code>aipm install antigravity</Code>), then ask the agent to plan its work: it
        calls the <Code>project_open</Code> and <Code>plan_submit</Code> tools and the plan shows up here.
      </p>
      <p className="mt-2">
        To register a directory by hand:{" "}
        <Code>
          curl -X POST http://127.0.0.1:7717/api/v1/projects/ensure -H 'Content-Type: application/json' -d
          '&#123;"path":"/abs/path"&#125;'
        </Code>
      </p>
    </Empty>
  );
}

function Archived() {
  const [open, setOpen] = useState(false);
  const archived = useArchivedProjects(open);
  const list = (archived.data ?? []).filter((p) => p.archived);
  return (
    <Fold summary="Archived projects" testId="archived-toggle" onOpenChange={setOpen}>
      <div className="mt-2 text-sm" data-testid="archived-list">
        {archived.isPending && open && <p className="text-xs text-muted">Loading…</p>}
        {archived.isError && <ErrorNote>{errorMessage(archived.error)}</ErrorNote>}
        {archived.isSuccess && list.length === 0 && <p className="text-xs text-muted">None.</p>}
        <ul className="space-y-1">
          {list.map((p) => (
            <li key={p.id}>
              <Link to={`/p/${p.handle}`} className="inline-flex flex-wrap items-baseline gap-1.5 hover:underline">
                {p.name} <Ref>{p.handle}</Ref>
                <span className="font-mono text-2xs text-muted">{p.location}</span>
              </Link>
            </li>
          ))}
        </ul>
      </div>
    </Fold>
  );
}

/** Single keys on the home screen and where they go. */
const HOME_KEYS: Record<string, string> = { r: "/rounds", t: "/rounds/todos", l: "/sendoff" };

function HeadingOut() {
  const look = useLook();
  return (
    <Link
      to="/sendoff"
      data-testid="heading-out"
      title="Before you leave: see what each agent does while you are away, and give them something to do (L)"
      className={buttonClass(look === "clear" ? "ghost" : "default", true, "max-md:min-h-11 max-md:px-3.5")}
    >
      Heading out?
      <kbd className="hidden rounded-md edge-thin border-current px-1 font-mono text-2xs leading-4 font-medium opacity-80 md:inline clear:opacity-100">L</kbd>
    </Link>
  );
}

export function Home() {
  const { data, isPending, isError, error } = useOverview();
  const rounds = useRounds();
  const look = useLook();
  const { grouped } = useGrouped();

  const projects = useMemo(() => sortProjects(data?.projects ?? []), [data]);
  const [params, setParams] = useSearchParams();
  const stack = params.get("stack") ?? "";
  const setStack = (next: string) => {
    const q = new URLSearchParams(params);
    if (next) q.set("stack", next);
    else q.delete("stack");
    setParams(q, { replace: true });
  };
  // A stack nobody has (an old link) shows everything rather than an empty page.
  const shownProjects = useMemo(
    () => (stack && projects.some((p) => p.stacks.includes(stack)) ? projects.filter((p) => p.stacks.includes(stack)) : projects),
    [projects, stack],
  );

  // From home, R starts rounds, T goes through the open todos and L opens the send-off, as long
  // as nobody is typing.
  const navigate = useNavigate();
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const to = HOME_KEYS[e.key.toLowerCase()];
      if (!to || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
      if (isTyping(e.target) || inOverlay(e.target) || dialogIsOpen()) return;
      navigate(to);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navigate]);

  const answered = useAnsweredTodos(data?.waiting);

  const terminalWaits = useMemo(() => {
    if (!data) return [];
    const tracked = data.projects.flatMap((p) =>
      p.sessions.map((s) => ({ session: s, project: p as Project | undefined })),
    );
    const untracked = data.untracked_sessions.map((s) => ({ session: s, project: undefined as Project | undefined }));
    return [...tracked, ...untracked].filter((w) => w.session.state === "attention");
  }, [data]);

  if (isPending) return <Loading />;
  // Later, while the server restarts, the page stays with what is known and what is being written;
  // the header says that the connection is gone.
  if (isError && !data) {
    return (
      <div className="space-y-3">
        <ErrorNote>{errorMessage(error)}</ErrorNote>
        <p className="text-sm text-muted">
          Is the server running? Start it with <Code>aipm serve</Code>. This page retries on its own.
        </p>
      </div>
    );
  }

  const decisions = data.decisions;
  const waiting = data.waiting ?? [];
  const needs = decisions.length + waiting.length + terminalWaits.length;
  const untracked = data.untracked_sessions.filter((s) => s.state !== "ended");

  const needsList = (
    <div className="space-y-4">
      {decisions.map((d) => (
        <DecisionCard
          key={d.id}
          decision={d}
          showProject
          openInProject={decisions.filter((o) => o.project_id === d.project_id).map((o) => o.id)}
          theme={projects.find((p) => p.handle === d.project_handle)?.theme}
        />
      ))}
      <WaitingItems stops={waiting.filter((w) => w.kind !== "todo_answered")} />
      {answered.shown.length > 0 && (
        <ul className="space-y-2.5">
          {answered.shown.map((w) => (
            <AnsweredTodo key={w.id} stop={w} movedOn={answered.kept.includes(w)} onWriting={answered.onWriting} />
          ))}
        </ul>
      )}
      <TerminalWaits waits={terminalWaits} />
    </div>
  );
  const untrackedSessions = untracked.length > 0 && (
  <section aria-label="Untracked sessions" data-testid="untracked-sessions">
    <SectionTitle count={untracked.length}>Untracked sessions</SectionTitle>
    <Panel className="divide-rows divide-line">
      {untracked.map((s) => (
        <div key={s.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3.5 py-2">
          <SessionChip session={s} />
          <span className="min-w-0 font-mono text-xs break-all text-muted" title={`${s.user}@${s.host}:${s.cwd}`}>
            {s.cwd}
          </span>
          {s.activity && <span className="min-w-0 text-xs text-muted">{s.activity}</span>}
        </div>
      ))}
    </Panel>
    <p className="mt-2 text-xs text-muted">
      Agent sessions in directories that are not registered as projects. They become a project when the agent
      registers the directory or submits a plan.
    </p>
  </section>
);

  // Both looks have the same parts under the same keys: what is being written in one of them stays
  // when the look changes.
  if (look === "clear") {
    const nothing = needs === 0 && answered.kept.length === 0;
    const snoozed = rounds.data?.snoozed ?? 0;
    const inNeed = needsOf(data);
    const listed = needsFirst(shownProjects, inNeed);
    const rows = (some: Project[]) => (
      <Panel className="divide-rows divide-line overflow-hidden">
        {some.map((p) => (
          <ProjectRow key={p.id} project={p} waiting={waiting.filter((w) => w.project_handle === p.handle)} />
        ))}
      </Panel>
    );
    return (
      <div className="space-y-10">
        <section key="needs-you" aria-label="Needs you" data-testid="needs-you" data-count={needs}>
          <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-3">
            <h1 className="text-2xl font-bold">
              {needs === 0 ? "Nothing needs you" : needs === 1 ? "1 thing needs you" : `${needs} things need you`}
            </h1>
            <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
              <RoundsButtons stops={rounds.data?.stops.length ?? 0} todos={rounds.data?.todos ?? 0} />
              {projects.length > 0 && <HeadingOut />}
            </div>
          </div>
          {nothing ? (
            <p className="max-w-prose text-sm text-muted" data-testid="needs-you-empty">
              Questions that agents raise, work that waits on you, and todos on which an agent answered you appear here and can be answered in place.
            </p>
          ) : (
            needsList
          )}
          {snoozed > 0 && (
            <p className="mt-3 text-xs text-muted" data-testid="snoozed-later">
              {snoozed} snoozed {snoozed === 1 ? "question comes" : "questions come"} back later.
            </p>
          )}
        </section>
        <UnheededList key="unheeded" projects={projects} />
        <CatchupCard key="catchup" />
        <section key="projects" aria-label="Projects" data-testid="projects">
          <SectionTitle
            count={projects.length}
            aside={
              projects.length > 0 && (
                <GroupToggle testId="home-group" className={buttonClass("ghost", true, "max-md:min-h-11 max-md:px-3.5 data-pressed:bg-accent-soft data-pressed:text-accent")} />
              )
            }
          >
            Projects
          </SectionTitle>
          {projects.length === 0 ? (
            <GettingStarted />
          ) : (
            <>
              <StackFilter projects={projects} value={stack} onChange={setStack} />
              {grouped ? (
                <div className="space-y-6">
                  {byPresence(listed, (p) => p, (p) => p.attention === "needs_you" || inNeed.has(p.handle)).map((g) => (
                    <section key={g.presence} aria-label={g.label} data-testid={`home-${g.presence}`}>
                      <h3 className="mb-2 text-sm font-semibold">
                        {g.label} <span className="font-normal text-muted tabular-nums">{g.items.length}</span>
                      </h3>
                      {g.items.length === 0 ? <p className="text-sm text-muted">{listed.length < projects.length ? "None of those shown." : g.none}</p> : rows(g.items)}
                    </section>
                  ))}
                </div>
              ) : (
                rows(listed)
              )}
            </>
          )}
        </section>
        {untrackedSessions}
        <Archived />
      </div>
    );
  }

  return (
    <div className="space-y-8">
      <CatchupCard key="catchup" />

      <section key="needs-you" aria-label="Needs you" data-testid="needs-you" data-count={needs}>
        <SectionTitle tone={needs > 0 ? "warn" : undefined} count={needs}>
          Needs you
        </SectionTitle>
        {needs === 0 && answered.kept.length === 0 ? (
          <Panel className="flex items-center gap-3 px-3.5 py-2.5" data-testid="needs-you-empty">
            <Doodle kind="clear" className="!mx-0 h-14 w-auto shrink-0" />
            <p className="text-sm text-muted">
              <span className="font-display font-semibold text-fg">All clear. </span>
              Nothing is waiting on you. Questions that agents raise, work that waits on you, and todos on which an agent answered you appear here and can be answered in place.
            </p>
          </Panel>
        ) : (
          needsList
        )}
      </section>

      <UnheededList key="unheeded" projects={projects} />

      <section key="projects" aria-label="Projects" data-testid="projects">
        <SectionTitle count={projects.length} aside={projects.length > 0 && <HeadingOut />}>
          Projects
        </SectionTitle>
        {projects.length === 0 ? (
          <GettingStarted />
        ) : (
          <>
            <StackFilter projects={projects} value={stack} onChange={setStack} />
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
              {shownProjects.map((p) => (
                <ProjectCard key={p.id} project={p} />
              ))}
            </div>
          </>
        )}
      </section>

      {untrackedSessions}

      <Archived />
    </div>
  );
}
