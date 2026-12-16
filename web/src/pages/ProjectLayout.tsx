import { useEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from "react-router-dom";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@ui-sdk/react/menu";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";
import { ApiError, errorMessage, type Plan, type ProjectDetail } from "../api/client";
import { useDeleteProject, usePatchProject, useProject, useRenameProject } from "../api/queries";
import { AgentFace, moodOfAttention } from "../components/Bot";
import { askConfirm, Picker, toast } from "../components/kit";
import { NoteBox } from "../components/NoteBox";
import { SessionChip } from "../components/SessionChip";
import { Button, buttonClass, Empty, ErrorNote, formatTitled, Loading, Panel, Pill, Ref, StackChips, TAP, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { pickPlan } from "../lib/items";
import { ATTENTION, PLAN_STATUS } from "../lib/status";
import { THEMES as COLOUR_THEMES } from "../lib/themes";
import { Ago, Since } from "../lib/time";
import { STANDING_CHOICES, STANDING_EXPLAINED, standingLabel, type StandingChoice } from "../lib/standing";

export interface ProjectContext {
  detail: ProjectDetail;
  handle: string;
}

export function useProjectContext(): ProjectContext {
  return useOutletContext<ProjectContext>();
}

/** The plan a project tab shows, from `?plan=` / `?item=` or the project's active plan. */
export function useSelectedPlan(detail: ProjectDetail): Plan | undefined {
  const [params] = useSearchParams();
  return pickPlan(detail, params.get("plan"), params.get("item"));
}

/** Plan picker, shown when a project has more than one plan. Keeps the choice in `?plan=`. */
export function PlanSwitcher({ detail, selected }: { detail: ProjectDetail; selected?: Plan }) {
  const [params, setParams] = useSearchParams();
  if (detail.plans.length < 2 || !selected) return null;
  return (
    <div className="mb-3 flex min-w-0 items-center gap-2" data-testid="plan-switcher">
      <span className="shrink-0 font-display text-sm font-medium text-muted">Plan</span>
      <Picker
        label="Plan"
        testId="plan-select"
        value={selected.code}
        onChange={(code) => {
          const next = new URLSearchParams(params);
          next.set("plan", code);
          next.delete("item");
          next.delete("v");
          setParams(next, { replace: true });
        }}
        options={detail.plans.map((p) => ({
          value: p.code,
          label: formatTitled(p.title, p.code),
          hint: `${PLAN_STATUS[p.status].label} · ${p.progress.done}/${p.progress.total} modules`,
        }))}
        className="max-sm:flex-1"
      />
      <span className="shrink-0 text-xs text-muted">{detail.plans.length} plans</span>
    </div>
  );
}

const TAB_IDS = ["roadmap", "board", "decisions", "todos", "activity", "document", "sessions"] as const;
type TabId = (typeof TAB_IDS)[number];

const TAB_LABEL: Record<TabId, string> = {
  roadmap: "Roadmap",
  board: "Board",
  decisions: "Decisions",
  activity: "Activity",
  document: "Plan document",
  sessions: "Sessions",
  todos: "Todos",
};

/** Which tab a path under /p/:handle belongs to. */
export function tabOfPath(pathname: string): TabId {
  const segment = pathname.split("/").filter(Boolean)[2];
  return (TAB_IDS as readonly string[]).includes(segment ?? "") ? (segment as TabId) : "roadmap";
}

function Count({ n, warn }: { n: number; warn?: boolean }) {
  if (n === 0) return null;
  return (
    <span
      className={cx(
        "rounded-full border-[1.5px] border-ink px-1.5 text-[11px] leading-4 font-bold tabular-nums",
        warn ? "bg-warn-fill text-onfill" : "bg-panel text-fg",
      )}
    >
      {n}
    </span>
  );
}

/** The menu's choices, with the project's own wait added when it is not one of them. */
function standingChoices(current: number | null): readonly StandingChoice[] {
  if (current === null || STANDING_CHOICES.some((c) => c.minutes === current)) return STANDING_CHOICES;
  return [...STANDING_CHOICES, { minutes: current, label: standingLabel(current).replace(/^./, (ch) => ch.toUpperCase()) }];
}

function ProjectMenu({ detail, handle }: { detail: ProjectDetail; handle: string }) {
  const navigate = useNavigate();
  const patch = usePatchProject(handle);
  const remove = useDeleteProject(handle);
  const archived = detail.project.archived;
  const name = detail.project.name;

  const ownTheme = detail.project.theme ?? "";
  const standing = detail.project.standing_answer?.after_minutes ?? null;

  const onAction = (value: string) => {
    if (value.startsWith("standing:")) {
      const choice = value.slice("standing:".length);
      const minutes = choice === "off" ? null : Number(choice);
      patch.mutate(
        { standing_answer: minutes === null ? { enabled: false } : { enabled: true, after_minutes: minutes } },
        {
          onSuccess: () =>
            toast.success(minutes === null ? "Standing answer off" : `Standing answer: the recommendation ${standingLabel(minutes)}`, {
              description: minutes === null ? "Every question waits for you." : STANDING_EXPLAINED,
            }),
          onError: (err) => toast.error("Could not change the standing answer", { description: errorMessage(err) }),
        },
      );
      return;
    }
    if (value.startsWith("theme:")) {
      const theme = value.slice("theme:".length);
      patch.mutate(
        { theme },
        { onError: (err) => toast.error("Could not change the theme", { description: errorMessage(err) }) },
      );
      return;
    }
    if (value === "archive") {
      patch.mutate(
        { archived: !archived },
        {
          onSuccess: () => toast.success(archived ? "Project restored" : "Project archived"),
          onError: (err) => toast.error("Could not update the project", { description: errorMessage(err) }),
        },
      );
    }
    if (value === "delete") {
      void askConfirm({
        title: `Delete ${name}?`,
        description: `${formatTitled(name, handle)} goes away with all its plans, decisions and history. This cannot be undone.`,
        confirmLabel: "Delete project",
        danger: true,
      }).then((yes) => {
        if (!yes) return;
        remove.mutate(undefined, {
          onSuccess: () => {
            toast.success("Project deleted");
            navigate("/");
          },
          onError: (err) => toast.error("Could not delete the project", { description: errorMessage(err) }),
        });
      });
    }
  };

  return (
    <Menu onAction={onAction}>
      <MenuTrigger aria-label="Project actions" data-testid="proj-menu" className={buttonClass("default", false, "px-2.5")}>
        <svg viewBox="0 0 20 20" className="size-5" fill="currentColor" aria-hidden>
          <circle cx="4" cy="10" r="1.8" />
          <circle cx="10" cy="10" r="1.8" />
          <circle cx="16" cy="10" r="1.8" />
        </svg>
      </MenuTrigger>
      <MenuContent align="end" sideOffset={6} className="popup min-w-52">
        <div className="px-2 pt-1 pb-0.5 font-display text-[11px] font-semibold tracking-wide text-muted uppercase">
          Theme of this project
        </div>
        <MenuItem value="theme:" data-testid="proj-theme-global" data-active={ownTheme === "" ? "true" : undefined} className="popup-item">
          <span className="w-4">{ownTheme === "" ? "✓" : ""}</span> Same as everywhere
        </MenuItem>
        {COLOUR_THEMES.map((t) => (
          <MenuItem
            key={t.name}
            value={`theme:${t.name}`}
            data-testid={`proj-theme-${t.name}`}
            data-active={ownTheme === t.name ? "true" : undefined}
            className="popup-item"
          >
            <span className="w-4">{ownTheme === t.name ? "✓" : ""}</span>
            <span
              aria-hidden
              className="size-3.5 shrink-0 rounded-full border-[1.5px] border-ink"
              style={{ background: `light-dark(${t.tokens.primary[0]}, ${t.tokens.primary[1]})` }}
            />
            {t.label}
          </MenuItem>
        ))}
        <div className="my-1 border-t-2 border-dashed border-line" />
        <div className="px-2 pt-1 pb-0.5 font-display text-[11px] font-semibold tracking-wide text-muted uppercase">
          Standing answer
        </div>
        <p className="max-w-64 px-2 pb-1 text-[11px] leading-snug text-muted">
          Questions that do not block work get the agent's recommendation when you have not answered.
        </p>
        {standingChoices(standing).map((c) => {
          const key = c.minutes === null ? "off" : String(c.minutes);
          const active = c.minutes === standing;
          return (
            <MenuItem
              key={key}
              value={`standing:${key}`}
              data-testid={`proj-standing-${key}`}
              data-active={active ? "true" : undefined}
              className="popup-item"
            >
              <span className="w-4">{active ? "✓" : ""}</span> {c.label}
            </MenuItem>
          );
        })}
        <div className="my-1 border-t-2 border-dashed border-line" />
        <MenuItem value="archive" data-testid="proj-archive" className="popup-item">
          {archived ? "Restore from archive" : "Archive project"}
        </MenuItem>
        <MenuItem value="delete" destructive data-testid="proj-delete" className="popup-item">
          Delete project…
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}

/** The name of the project, which the human can change in place. */
function ProjectName({ handle, name }: { handle: string; name: string }) {
  const rename = useRenameProject(handle);
  const [draft, setDraft] = useState<string | null>(null);
  const editing = draft !== null;
  const pencil = useRef<HTMLButtonElement>(null);
  const wasEditing = useRef(false);
  // The keyboard goes on where it was before the field took its place.
  useEffect(() => {
    if (wasEditing.current && !editing) pencil.current?.focus();
    wasEditing.current = editing;
  }, [editing]);

  const close = () => {
    setDraft(null);
    rename.reset();
  };
  const save = () => {
    const next = (draft ?? "").trim().replace(/\s+/g, " ");
    if (!next || rename.isPending) return;
    if (next === name) return close();
    rename.mutate(next, { onSuccess: close });
  };

  if (!editing) {
    return (
      <div className="flex min-w-0 items-center gap-1">
        <h1 className="min-w-0 text-2xl leading-tight font-bold tracking-tight wrap-anywhere">{name}</h1>
        <button
          ref={pencil}
          type="button"
          aria-label={`Rename ${name}`}
          title="Rename"
          data-testid="proj-rename"
          onClick={() => setDraft(name)}
          className="inline-flex size-8 shrink-0 items-center justify-center rounded-lg text-muted hover:bg-neutral-fill hover:text-fg max-md:size-11"
        >
          <svg viewBox="0 0 20 20" className="size-4" fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" aria-hidden>
            <path d="M3 17l1-4L13.5 3.5l3 3L7 16z" />
          </svg>
        </button>
      </div>
    );
  }
  return (
    <form
      data-testid="proj-name-form"
      className="w-full max-w-xl space-y-2"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <input
          autoFocus
          onFocus={(e) => e.target.select()}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
          }}
          maxLength={80}
          aria-label="Name of the project"
          data-testid="proj-name-field"
          className="min-h-11 min-w-0 flex-1 basis-48 rounded-xl border-2 border-ink bg-panel px-2.5 py-1 font-display text-lg font-semibold text-fg"
        />
        <Button kind="primary" type="submit" data-testid="proj-name-save" className="min-h-11" disabled={!draft.trim() || rename.isPending}>
          Save
        </Button>
        <Button kind="ghost" data-testid="proj-name-cancel" className="min-h-11" onClick={close}>
          Cancel
        </Button>
      </div>
      {rename.isError && <ErrorNote>{errorMessage(rename.error)}</ErrorNote>}
    </form>
  );
}

export function ProjectLayout() {
  const { handle = "" } = useParams();
  const [params] = useSearchParams();
  const location = useLocation();
  const { data: detail, isPending, isError, error } = useProject(handle);
  const [noteOpen, setNoteOpen] = useState(false);

  // The route owns the selected tab; local state lets the tab list answer a press at once.
  const routeTab = tabOfPath(location.pathname);
  const [tab, setTab] = useState<TabId>(routeTab);
  useEffect(() => setTab(routeTab), [routeTab]);

  if (isPending) return <Loading />;
  if (isError) {
    if (error instanceof ApiError && error.status === 404) {
      return (
        <Empty title={`No project with handle ${handle}`} doodle="lost">
          It may have been deleted, or the handle was mistyped.{" "}
          <Link to="/" className={cx("font-medium text-accent underline", TAP)}>
            Back to all projects
          </Link>
        </Empty>
      );
    }
    return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  }

  const { project } = detail;
  const meta = ATTENTION[project.attention];
  const openDecisions = detail.decisions.filter((d) => d.status === "open").length;
  const liveSessions = detail.sessions.filter((s) => s.state !== "ended");
  const plan = pickPlan(detail, params.get("plan"), params.get("item"));
  const planQuery = params.get("plan") ? `?plan=${encodeURIComponent(params.get("plan")!)}` : "";
  const base = `/p/${project.handle}`;

  const tabHref: Record<TabId, string> = {
    roadmap: `${base}${planQuery}`,
    board: `${base}/board${planQuery}`,
    decisions: `${base}/decisions`,
    activity: `${base}/activity`,
    document: `${base}/document${planQuery}`,
    sessions: `${base}/sessions`,
    todos: `${base}/todos`,
  };
  const tabCount: Partial<Record<TabId, React.ReactNode>> = {
    decisions: <Count n={openDecisions} warn />,
    sessions: <Count n={liveSessions.length} />,
    todos: <Count n={project.todos_open ?? 0} warn={(project.todos_human ?? 0) > 0} />,
  };

  return (
    <div data-testid="proj-page" data-handle={project.handle} data-theme-name={project.theme ?? undefined}>
      <header className="mb-4 space-y-2.5" data-testid="proj-header">
        <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
          <AgentFace mood={moodOfAttention(project.attention)} size={44} title={`Agent ${meta.label}`} />
          <div className="min-w-0 flex-1 basis-56">
            <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
              <ProjectName key={project.id} handle={handle} name={project.name} />
              <Ref className="text-xs">{project.handle}</Ref>
              <Pill tone={meta.tone} pulse={meta.pulse} data-testid="attention-pill" data-attention={project.attention}>
                {meta.label}
              </Pill>
              {project.archived && <Pill tone="faint">archived</Pill>}
              {project.standing_answer && (
                <Pill
                  tone="info"
                  data-testid="proj-standing"
                  title={`${STANDING_EXPLAINED} Change it in the project menu.`}
                >
                  standing answer {standingLabel(project.standing_answer.after_minutes)}
                </Pill>
              )}
            </div>
            <div className="mt-0.5 font-mono text-xs break-all text-muted" data-testid="proj-location">
              {project.location}
            </div>
            <StackChips stacks={project.stacks} className="mt-1" />
            {project.description && <p className="mt-1 max-w-3xl text-sm text-muted">{project.description}</p>}
          </div>
          <div className="flex items-center gap-2 max-sm:w-full">
            <Button
              kind={noteOpen ? "answer" : "default"}
              onClick={() => setNoteOpen((v) => !v)}
              aria-expanded={noteOpen}
              data-testid="note-toggle"
              className="max-sm:flex-1"
            >
              Tell the agent
            </Button>
            <ProjectMenu detail={detail} handle={project.handle} />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm">
          {project.now && (
            <span className="min-w-0" data-testid="now-line">
              <span className="font-display font-semibold text-info">Now: </span>
              {project.now}
            </span>
          )}
          {project.open_decisions > 0 && (
            <Link to={`${base}/decisions`} className={cx("font-display font-semibold text-warn hover:underline", TAP)}>
              <span data-testid="open-decisions-line">
                {project.open_decisions} {project.open_decisions === 1 ? "decision" : "decisions"} waiting on you
                {project.waiting_since && (
                  <>
                    {" "}
                    for <Since iso={project.waiting_since} />
                  </>
                )}
              </span>
            </Link>
          )}
          {(project.up_next ?? 0) > 0 && (
            <Link
              to={`${base}/sessions#up-next`}
              data-testid="up-next-chip"
              title="Instructions you lined up; the agent gets the next one when it finishes"
              className={cx("font-display font-semibold text-info hover:underline", TAP)}
            >
              {project.up_next} lined up next
            </Link>
          )}
          <span className="flex flex-wrap items-center gap-1.5">
            {liveSessions.map((s) => (
              <SessionChip key={s.id} session={s} />
            ))}
            {liveSessions.length === 0 && <span className="text-xs text-muted">No agent session open</span>}
          </span>
          {project.last_activity_at && (
            <span className="text-xs text-muted sm:ml-auto">
              updated <Ago iso={project.last_activity_at} />
            </span>
          )}
        </div>

        {noteOpen && (
          <Panel className="pop-in p-3">
            <div className="mb-2 flex flex-wrap items-baseline gap-x-2">
              <h2 className="text-base font-semibold">Tell the agent</h2>
              {plan && (
                <span className="text-xs text-muted">
                  about <Titled title={plan.title} code={plan.code} /> or the project
                </span>
              )}
            </div>
            <NoteBox handle={project.handle} plan={plan} defaultItem={params.get("item") ?? undefined} />
          </Panel>
        )}
      </header>

      <Tabs value={tab} onValueChange={(next) => next && setTab(next as TabId)}>
        <TabsList
          aria-label="Project sections"
          className="-mx-3 mb-4 flex gap-2 overflow-x-auto px-3 pt-1 pb-2 sm:mx-0 sm:flex-wrap sm:px-0"
        >
          {TAB_IDS.map((id) => (
            <TabsTab
              key={id}
              value={id}
              render={<Link to={tabHref[id]} />}
              data-testid={`tab-${id}`}
              className="pressable inline-flex shrink-0 items-center gap-1.5 rounded-xl border-2 border-ink bg-panel px-3 py-1 font-display text-sm font-semibold whitespace-nowrap text-fg data-selected:bg-warn-fill data-selected:text-onfill data-selected:shadow-[3px_3px_0_0_var(--shadow)] max-md:min-h-11"
            >
              {TAB_LABEL[id]}
              {tabCount[id]}
            </TabsTab>
          ))}
        </TabsList>
        <TabsPanel value={tab} data-testid="tabpanel">
          <Outlet context={{ detail, handle: project.handle } satisfies ProjectContext} />
        </TabsPanel>
      </Tabs>
    </div>
  );
}
