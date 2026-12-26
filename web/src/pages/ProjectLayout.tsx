import { useEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from "react-router-dom";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@ui-sdk/react/menu";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";
import { ApiError, errorMessage, type Plan, type ProjectDetail } from "../api/client";
import { useArchivePlan, useDeleteProject, usePatchProject, useProject, useRenameProject } from "../api/queries";
import { AgentFace, moodOfAttention } from "../components/Bot";
import { askConfirm, Picker, toast } from "../components/kit";
import { NoteBox } from "../components/NoteBox";
import { SessionChip } from "../components/SessionChip";
import { Button, buttonClass, Empty, ErrorNote, formatTitled, Loading, Panel, Pill, Ref, StackChips, TAP, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { useLook } from "../lib/look";
import { pickPlan } from "../lib/items";
import { archivedWords, finishedWords, PLAN_GROUPS, planGroup, planHint, plansInOrder } from "../lib/plans";
import { sharedWords } from "../lib/servers";
import { ATTENTION } from "../lib/status";
import { THEMES as COLOUR_THEMES } from "../lib/themes";
import { Ago, Since, useNow } from "../lib/time";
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

/** The check mark of a completed plan, the cross of an abandoned one, the box of an archived one. */
function PlanMark({ plan }: { plan: Plan }) {
  const group = planGroup(plan);
  const mark = group === "archived" ? "▣" : plan.status === "done" ? "✔" : plan.status === "abandoned" ? "✕" : "";
  return (
    <span
      aria-hidden
      data-testid="plan-mark"
      data-mark={group === "archived" ? "archived" : mark ? plan.status : "open"}
      className={cx(
        "grid size-6 shrink-0 place-items-center rounded-full edge text-xs leading-none font-bold",
        mark === "✔" && group !== "archived" ? "border-ink bg-ok-fill text-onfill" : "border-line text-muted",
        !mark && "border-dashed",
      )}
    >
      {mark}
    </span>
  );
}

/**
 * Plan picker, shown when a project has more than one plan or a finished one: in progress first,
 * then completed, abandoned and archived, each in its own group. Keeps the choice in `?plan=`.
 */
export function PlanSwitcher({ detail, selected }: { detail: ProjectDetail; selected?: Plan }) {
  const [params, setParams] = useSearchParams();
  const at = useNow();
  if (detail.plans.length < 2 && !detail.plans.some((p) => p.finished_at || p.archived_at)) return null;
  return (
    <div className="mb-3 flex min-w-0 flex-wrap items-center gap-2" data-testid="plan-switcher">
      <span className="shrink-0 font-display text-sm font-medium text-muted">Plan</span>
      <Picker
        label="Plan"
        testId="plan-select"
        value={selected?.code ?? ""}
        placeholder="Choose a plan"
        onChange={(code) => {
          const next = new URLSearchParams(params);
          next.set("plan", code);
          next.delete("item");
          next.delete("v");
          setParams(next, { replace: true });
        }}
        options={plansInOrder(detail.plans).map((p) => {
          const group = planGroup(p);
          return {
            value: p.code,
            label: formatTitled(p.title, p.code),
            hint: planHint(p, at),
            group: { key: group, label: PLAN_GROUPS[group] },
            mark: <PlanMark plan={p} />,
          };
        })}
        className="max-sm:flex-1"
      />
      {selected && <PlanState plan={selected} at={at} />}
      <span className="shrink-0 text-xs text-muted">
        {detail.plans.length} {detail.plans.length === 1 ? "plan" : "plans"}
      </span>
    </div>
  );
}

/** Beside the picker: how the plan shown ended, and archiving or restoring it. */
function PlanState({ plan, at }: { plan: Plan; at: number }) {
  const archive = useArchivePlan();
  const archived = archivedWords(plan, at);
  const finished = finishedWords(plan, at);
  if (!archived && !finished) return null;
  const name = formatTitled(plan.title, plan.code);
  const act = (to: boolean) =>
    archive.mutate(
      { planId: plan.id, archived: to },
      {
        onSuccess: () =>
          to
            ? toast.success(`${name} is archived`, { description: "It is no longer the project's current plan. Restore brings it back." })
            : toast.success(`${name} is restored`),
        onError: (e) => toast.error(to ? "Could not archive it" : "Could not restore it", { description: errorMessage(e) }),
      },
    );
  const words = archived || finished;
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-2">
      <Pill tone={archived ? "faint" : plan.status === "done" ? "ok" : "faint"} data-testid="plan-state" data-group={planGroup(plan)}>
        {!archived && plan.status === "done" && <span aria-hidden>✔</span>}
        {words.charAt(0).toUpperCase() + words.slice(1)}
      </Pill>
      {archived ? (
        <Button small kind="ghost" className={TAP} data-testid="plan-restore" disabled={archive.isPending} onClick={() => act(false)}>
          Restore
        </Button>
      ) : (
        <Button small kind="ghost" className={TAP} data-testid="plan-archive" disabled={archive.isPending} onClick={() => act(true)}>
          Archive
        </Button>
      )}
    </span>
  );
}

/** What a tab shows when every plan of the project is archived: the picker to open one. */
export function AllPlansArchived({ detail }: { detail: ProjectDetail }) {
  return (
    <div data-testid="plans-archived">
      <Empty title="Every plan of this project is archived" doodle="plan">
        Agents archive a finished plan once it is no longer relevant. Choose one to read it, or restore it; a new plan
        appears here as soon as an agent uploads it.
      </Empty>
      <div className="mt-3 flex justify-center">
        <PlanSwitcher detail={detail} />
      </div>
    </div>
  );
}

const TAB_IDS = ["roadmap", "board", "decisions", "todos", "activity", "document", "sessions", "rules"] as const;
type TabId = (typeof TAB_IDS)[number];

const TAB_LABEL: Record<TabId, string> = {
  roadmap: "Roadmap",
  board: "Board",
  decisions: "Decisions",
  activity: "Activity",
  document: "Plan document",
  sessions: "Sessions",
  todos: "Todos",
  rules: "Rules",
};

/** Which tab a path under /p/:handle belongs to. */
export function tabOfPath(pathname: string): TabId {
  const segment = pathname.split("/").filter(Boolean)[2];
  return (TAB_IDS as readonly string[]).includes(segment ?? "") ? (segment as TabId) : "roadmap";
}

/** `warn` when the human is asked for; "classic" when only the classic look counts it as that. */
function Count({ n, warn }: { n: number; warn?: boolean | "classic" }) {
  if (n === 0) return null;
  return (
    <span
      className={cx(
        "rounded-full edge-thin border-ink px-1.5 text-2xs leading-4 font-bold tabular-nums clear:border-0",
        warn ? "bg-warn-fill text-onfill" : "bg-panel text-fg",
        warn === true ? "clear:leading-5" : "clear:bg-transparent clear:px-0 clear:font-normal clear:text-muted",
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
  const look = useLook();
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
        <div className="px-2 pt-1 pb-0.5 font-display text-2xs font-semibold text-muted classic:tracking-wide classic:uppercase">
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
              className="size-3.5 shrink-0 rounded-full edge-thin border-ink"
              style={{ background: `light-dark(${(look === "clear" ? t.clear : t.tokens).primary.join(", ")})` }}
            />
            {t.label}
          </MenuItem>
        ))}
        <div className="my-1 rule-t border-line" />
        <div className="px-2 pt-1 pb-0.5 font-display text-2xs font-semibold text-muted classic:tracking-wide classic:uppercase">
          Standing answer
        </div>
        <p className="max-w-64 px-2 pb-1 text-2xs leading-snug text-muted">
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
        <div className="my-1 rule-t border-line" />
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
          className="min-h-11 min-w-0 flex-1 basis-48 rounded-xl edge border-ink bg-panel px-2.5 py-1 font-display text-lg font-semibold text-fg"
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

/** Where the tabs do not fit side by side, the open one is brought to the middle; the page itself stays. */
function centreTab(list: HTMLElement | null, tab: TabId) {
  const open = list?.querySelector(`[data-testid="tab-${tab}"]`);
  if (!list || !open) return;
  const [strip, own] = [list.getBoundingClientRect(), open.getBoundingClientRect()];
  list.scrollLeft += own.left + own.width / 2 - (strip.left + strip.width / 2);
}

export function ProjectLayout() {
  const { handle = "" } = useParams();
  const [params] = useSearchParams();
  const location = useLocation();
  const { data: detail, isPending, isError, error } = useProject(handle);
  const [noteOpen, setNoteOpen] = useState(false);
  const look = useLook();

  // The route owns the selected tab; local state lets the tab list answer a press at once.
  const routeTab = tabOfPath(location.pathname);
  const [tab, setTab] = useState<TabId>(routeTab);
  useEffect(() => setTab(routeTab), [routeTab]);
  const tabs = useRef<HTMLDivElement>(null);
  const loaded = detail !== undefined;
  useEffect(() => {
    if (look === "clear" && loaded) centreTab(tabs.current, tab);
  }, [look, loaded, tab]);

  if (isPending) return <Loading />;
  const deleted = error instanceof ApiError && error.status === 404;
  // While the server restarts the page stays, with what is being written on it.
  if (isError && (!detail || deleted)) {
    if (deleted) {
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
    rules: `${base}/rules`,
  };
  const tabCount: Partial<Record<TabId, React.ReactNode>> = {
    decisions: <Count n={openDecisions} warn />,
    sessions: <Count n={liveSessions.length} />,
    todos: <Count n={project.todos_open ?? 0} warn={(project.todos_human ?? 0) > 0 && "classic"} />,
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
            <div className="clear:mt-1 clear:flex clear:flex-wrap clear:items-center clear:gap-x-3 clear:gap-y-1">
              <div className="mt-0.5 font-mono text-xs break-all text-muted clear:mt-0" data-testid="proj-location">
                {project.location}
              </div>
              <StackChips stacks={project.stacks} className="mt-1 clear:mt-0" />
              {project.description && <p className="mt-1 max-w-3xl text-sm text-muted clear:mt-0">{project.description}</p>}
            </div>
          </div>
          <div className="flex items-center gap-2 max-sm:w-full">
            <Button
              kind={noteOpen ? (look === "clear" ? "primary" : "answer") : "default"}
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
              <span className="font-display font-semibold text-info clear:font-normal clear:text-muted">Now: </span>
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
              className={cx("font-display font-semibold text-info hover:underline clear:font-normal clear:text-accent", TAP)}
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
          {(detail.shared_servers?.length ?? 0) > 0 && (
            <Link
              to={`${base}/sessions#servers`}
              data-testid="shared-chip"
              title="Agents of these projects reached the same server in the last 24 hours"
              className={cx("text-xs text-muted hover:text-fg hover:underline", TAP)}
            >
              {sharedWords(detail.shared_servers!)}
            </Link>
          )}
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
          ref={tabs}
          aria-label="Project sections"
          className="-mx-3 mb-4 flex gap-2 overflow-x-auto px-3 pt-1 pb-2 sm:mx-0 sm:flex-wrap sm:px-0 clear:mb-5 clear:gap-x-5 clear:gap-y-0 clear:border-b clear:border-line clear:py-0"
        >
          {TAB_IDS.map((id) => (
            <TabsTab
              key={id}
              value={id}
              render={<Link to={tabHref[id]} />}
              data-testid={`tab-${id}`}
              className={cx(
                "pressable inline-flex shrink-0 items-center gap-1.5 rounded-xl edge border-ink bg-panel px-3 py-1 font-display text-sm font-semibold whitespace-nowrap text-fg max-md:min-h-11 classic:data-selected:bg-warn-fill classic:data-selected:text-onfill classic:data-selected:lift-tab",
                // The clear look: words on a line, the chosen one underlined.
                "clear:rounded-none clear:border-0 clear:bg-transparent clear:px-0 clear:py-2 clear:font-normal clear:text-muted clear:shadow-none clear:hover:text-fg clear:focus-visible:-outline-offset-3",
                "clear:data-selected:font-semibold clear:data-selected:text-fg clear:data-selected:shadow-[inset_0_-2px_0_var(--accent)]",
              )}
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
