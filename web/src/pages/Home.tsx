import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Project, type RoundStop, type Session } from "../api/client";
import { useArchivedProjects, useMe, useOverview, useRounds, useTodoActions } from "../api/queries";
import { AgentFace } from "../components/Bot";
import { CatchupCard, RoundsButtons } from "../components/CatchupCard";
import { ConnectCommand } from "../components/ConnectCommand";
import { DecisionCard } from "../components/DecisionCard";
import { UnheededList } from "../components/Unheeded";
import { GroupToggle } from "../components/GroupToggle";
import { Fold } from "../components/kit";
import { ProjectRow } from "../components/ProjectRow";
import { SessionChip } from "../components/SessionChip";
import { AnswerBox, canRevise, Exchange, lastWord, TodoWhy, type AnswerMode } from "../components/TodoAnswer";
import { VaultAsks, VaultWaits } from "../components/VaultAsks";
import { WaitsOnYou } from "../components/WaitsOnYou";
import { Button, buttonClass, Code, Empty, ErrorNote, Loading, Panel, Pill, Ref, SectionTitle, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { dialogIsOpen, inOverlay, isTyping } from "../lib/pageKeys";
import { useGrouped } from "../lib/prefs";
import { atVault, byPresence, sortProjects, stackCounts, needsFirst, needsOf } from "../lib/projects";
import { agentLabel } from "../lib/status";
import { themeScope } from "../lib/themes";
import { fmtDuration, Since } from "../lib/time";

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
            "inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium whitespace-nowrap max-md:min-h-11 max-md:px-3.5",
            current === o.key ? "bg-accent-soft text-accent" : "text-muted hover:bg-neutral-fill hover:text-fg",
          )}
        >
          {o.label}
          <span className="text-2xs font-normal tabular-nums">{o.count}</span>
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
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
          className="card-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm"
        >
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <AgentFace mood="asking" size={26} />
            <Link
              to={stop.url}
              data-testid="waiting-item-link"
              className="inline-flex min-w-0 items-baseline font-semibold hover:underline max-md:min-h-11 max-md:items-center"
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
            <span className="ml-auto text-xs font-semibold text-warn">for {fmtDuration(stop.waiting_seconds)}</span>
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
      className="card-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm"
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <AgentFace mood="asking" size={26} />
        <Link
          to={stop.url}
          data-testid="answered-todo-link"
          className="inline-flex min-w-0 items-baseline font-semibold hover:underline max-md:min-h-11 max-md:items-center"
        >
          <Titled title={todo.title} code={todo.code} codeTitle={`Todo ${todo.code}`} />
        </Link>
        <Pill tone="warn">{lastWord(todo) || "answered"}</Pill>
        <Link to={`/p/${stop.project_handle}`} className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center">
          <span className="text-muted">in</span> {stop.project_name} <Ref>{stop.project_handle}</Ref>
        </Link>
        <span className="ml-auto text-xs font-semibold text-warn">for {fmtDuration(stop.waiting_seconds)}</span>
      </div>
      <TodoWhy todo={todo} />
      <Exchange replies={todo.replies.slice(-3)} />
      {movedOn && (
        <p data-testid="answered-moved-on" role="status" className="rounded-xl border border-dashed border-line px-3 py-1.5">
          This moved on while you were writing. Your words are kept here: send them anyway, or cancel.
        </p>
      )}
      {actions.change.isError && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      {answering ? (
        <AnswerBox key={answering} todo={todo} mode={answering} actions={actions} onClose={() => setAnswering(null)} />
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button small kind="primary" data-testid="todo-reply" className={small} onClick={() => setAnswering("reply")}>
            Reply
          </Button>
          <Button small data-testid="todo-done" className={small} disabled={actions.change.isPending} onClick={() => actions.change.mutate({ id: todo.id, done: true })}>
            Tick off
          </Button>
          {canRevise(todo) && (
            <Button small data-testid="todo-revise" className={small} onClick={() => setAnswering("revise")}>
              Ask for a revision
            </Button>
          )}
          <Button small data-testid="todo-not-needed" className={small} onClick={() => setAnswering("not_needed")}>
            Not needed
          </Button>
        </div>
      )}
    </li>
  );
}

/** An agent stuck at a terminal prompt (permission request and the like) also needs the human. */
/** Findings of the Security list that wait for the human: new ones, and ones an agent wrote on. */
function SecurityWaits({ count }: { count: number }) {
  if (count <= 0) return null;
  return (
    <div data-testid="security-waits" className="card-warn flex flex-wrap items-center gap-x-3 gap-y-2 rounded-2xl bg-panel px-3.5 py-2.5 text-sm">
      <span className="min-w-0 flex-1">
        <span className="font-semibold">
          {count} security {count === 1 ? "finding waits" : "findings wait"} for you
        </span>
        <span className="block text-muted">What agents found in things of third parties: new, or with words of an agent that you have not read.</span>
      </span>
      <Link to="/security?show=needs" className={buttonClass("primary", false, "min-h-11 max-sm:w-full")}>
        Look at {count === 1 ? "it" : "them"}
      </Link>
    </div>
  );
}

function TerminalWaits({ waits }: { waits: Array<{ session: Session; project?: Project }> }) {
  if (waits.length === 0) return null;
  return (
    <ul className="space-y-2.5">
      {waits.map(({ session, project }) => (
        <li
          key={session.id}
          data-testid="terminal-wait"
          data-session={session.id}
          className="card-warn flex flex-wrap items-center gap-x-2 gap-y-1 rounded-2xl bg-panel px-3.5 py-2.5 text-sm"
        >
          <AgentFace mood="asking" size={26} />
          <span className="font-semibold">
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
          <span className="ml-auto text-xs font-semibold text-warn">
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
  const number = "flex size-6 shrink-0 items-center justify-center rounded-full bg-accent-soft text-xs font-bold text-accent";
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
const HOME_KEYS: Record<string, string> = { r: "/rounds", t: "/rounds/todos", l: "/sendoff", "/": "/search" };

function HeadingOut() {
  return (
    <Link
      to="/sendoff"
      data-testid="heading-out"
      title="Before you leave: see what each agent does while you are away, and give them something to do (L)"
      className={buttonClass("ghost", true, "max-md:min-h-11 max-md:px-3.5")}
    >
      Heading out?
      <kbd className="hidden rounded-md border border-current px-1 font-mono text-2xs leading-4 font-medium md:inline">L</kbd>
    </Link>
  );
}

export function Home() {
  const { data, isPending, isError, error } = useOverview();
  const rounds = useRounds();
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
      // The key is taken: "/" would otherwise open the browser's own quick find in Firefox.
      e.preventDefault();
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
  const security = data.security_waiting ?? 0;
  const needs = decisions.length + waiting.length + atVault(data).length + terminalWaits.length + security;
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
      <SecurityWaits count={security} />
      <VaultWaits shut={data.vault_shut ?? []} />
      <VaultAsks asks={data.vault_asks} />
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
      <Panel className="divide-y divide-line">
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

  const nothing = needs === 0 && answered.kept.length === 0;
  const snoozed = rounds.data?.snoozed ?? 0;
  const inNeed = needsOf(data);
  const listed = needsFirst(shownProjects, inNeed);
  const rows = (some: Project[]) => (
    <Panel className="divide-y divide-line overflow-hidden">
      {some.map((p) => (
        <ProjectRow key={p.id} project={p} waiting={waiting.filter((w) => w.project_handle === p.handle)} asks={atVault(data, p.handle).length} />
      ))}
    </Panel>
  );
  return (
    <div className="space-y-10">
      <section aria-label="Needs you" data-testid="needs-you" data-count={needs}>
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
            Questions that agents raise, work that waits on you, todos on which an agent answered you and access that projects ask for appear here.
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
      <UnheededList projects={projects} />
      <CatchupCard />
      <section aria-label="Projects" data-testid="projects">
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
