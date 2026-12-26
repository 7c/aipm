import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { errorMessage, type Decision, type Item, type NewsItem, type Plan } from "../api/client";
import { useProjectNews } from "../api/queries";
import { CopyRef } from "../components/CopyRef";
import { DecisionCard } from "../components/DecisionCard";
import { ScopeCourse } from "../components/ScopeCourse";
import { NewsBar, NewsQuestions } from "../components/NewsBar";
import { ReviewActions } from "../components/ReviewActions";
import { WaitsOnYou } from "../components/WaitsOnYou";
import { Chevron } from "../components/kit";
import { Button, Code, Empty, ErrorNote, Loading, Panel, Pill, ProgressBar, quiet, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { ancestorPaths, childProgress, decisionsByItem, flatten, hasLiveWork, isHere, itemReference } from "../lib/items";
import { newsWords } from "../lib/news";
import { isWaiting, ITEM_STATUS, PLAN_STATUS } from "../lib/status";
import {
  filterCounts,
  filterItems,
  filterLabel,
  NEW_FILTER,
  parseStatusFilter,
  STATUS_FILTERS,
  type FilteredItem,
  type StatusFilter,
} from "../lib/statusFilter";
import { LiveDuration } from "../lib/time";
import { AllPlansArchived, PlanSwitcher, useProjectContext, useSelectedPlan } from "./ProjectLayout";

/*
 * One row is a grid. On a phone the title takes the full width and the status pill and both
 * timers sit on a second line; from 768px up they are columns beside the title.
 */
const GRID =
  "grid grid-cols-[auto_auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1 md:grid-cols-[minmax(0,1fr)_9.5rem_4.5rem_6.5rem] md:items-start";
const INDENT = "pl-[calc(var(--depth)*14px)] md:pl-[calc(var(--depth)*22px)]";

interface TreeState {
  handle: string;
  /** Every item of the plan, also those a filter hides: references name the parents. */
  items: Item[];
  filtered: boolean;
  highlight: string | null;
  gates: Map<string, Decision[]>;
  /** What became of each since the human looked, by path; only under the filter New. */
  news?: Map<string, NewsItem>;
  planCode: string;
  isOpen: (item: Item) => boolean;
  setOpen: (item: Item, open: boolean) => void;
}

function Row({ item, tree, title }: { item: Item; tree: TreeState; title: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const meta = ITEM_STATUS[item.status];
  const here = isHere(item);
  const highlighted = tree.highlight === item.path;
  const gates = tree.gates.get(item.id) ?? [];
  const running = item.status === "in_progress";
  const waiting = isWaiting(item.status);
  const forYou = item.todos_for_you ?? [];
  const news = tree.news?.get(item.path);
  // A question about it is answered in its card; otherwise the human answers the item itself.
  const answerable = waiting && (gates.length === 0 || forYou.length > 0);
  const [writing, setWriting] = useState(false);

  useEffect(() => {
    if (highlighted) ref.current?.scrollIntoView?.({ block: "center", behavior: "smooth" });
  }, [highlighted]);

  return (
    <div
      ref={ref}
      id={`item-${item.path}`}
      data-testid={`item-${item.path}`}
      data-status={item.status}
      data-depth={item.depth}
      data-here={here ? "true" : undefined}
      data-highlighted={highlighted ? "true" : undefined}
      data-context={(item as FilteredItem).context ? "true" : undefined}
      style={{ "--depth": Math.max(0, item.depth - 1) } as CSSProperties}
      className={cx(
        "rule-t border-line",
        here && "bg-info-soft",
        (item as FilteredItem).context && "opacity-75",
        highlighted && "flash outline-3 -outline-offset-3 outline-accent",
      )}
    >
      <div className={cx(GRID, "px-3 py-2")}>
        <div className={cx("col-span-3 min-w-0 md:col-span-1", INDENT)}>
          <div className="flex min-w-0 items-start gap-1 max-md:items-center">
            <div className="min-w-0 flex-1">{title}</div>
            <CopyRef text={itemReference(tree.items, item, tree.handle, tree.planCode)} name={`${item.title} (${item.ref})`} />
          </div>
          {news && (
            <p className="mt-0.5 pl-6 text-xs font-semibold text-accent" data-testid="row-news">
              New: {newsWords(news)}
            </p>
          )}
          {item.summary && <p className="mt-0.5 pl-6 text-xs text-muted">{item.summary}</p>}
          {item.sent_back && (
            <p className="mt-0.5 pl-6 text-xs whitespace-pre-line text-muted" data-testid="row-sent-back">
              <span className="font-medium text-fg">You sent it back:</span> {item.sent_back}
            </p>
          )}
          {item.note && (
            <p className="mt-0.5 pl-6 text-xs text-muted" data-testid="row-note">
              <span className="font-medium text-fg">Latest note:</span> {item.note}
            </p>
          )}
        </div>
        <div className={cx("md:pt-0.5 md:pl-0", "max-md:pl-[calc(var(--depth)*14px+1.5rem)]")}>
          <Pill tone={meta.tone} pulse={meta.pulse} className={quiet(meta.tone) ? "clear:max-md:px-0" : undefined} data-testid="status-pill" data-status={item.status}>
            {meta.label}
          </Pill>
        </div>
        <div className={cx("text-xs tabular-nums md:pt-1 md:text-right md:text-sm", !running && item.active_seconds === 0 && "clear:max-md:hidden")} data-testid="row-active">
          <span className="text-muted md:hidden">active </span>
          <LiveDuration
            className={running ? "font-semibold text-info" : "text-muted"}
            base={item.active_seconds}
            since={item.status_since}
            running={running}
          />
        </div>
        <div className={cx("text-xs tabular-nums md:pt-1 md:text-right md:text-sm", !waiting && item.waiting_seconds === 0 && "clear:max-md:hidden")} data-testid="row-waiting">
          <span className="text-muted md:hidden">waiting </span>
          <LiveDuration
            className={!waiting ? "text-muted" : item.status === "blocked" ? "font-semibold text-warn clear:text-bad" : "font-semibold text-warn"}
            base={item.waiting_seconds}
            since={item.status_since}
            running={waiting}
          />
        </div>
      </div>
      {gates.length > 0 && (
        <div className={cx("space-y-3 px-3 pt-1 pb-3", "pl-[calc(var(--depth)*14px+0.75rem)] md:pl-[calc(var(--depth)*22px+2.25rem)]")}>
          {gates.map((d) => (
            <DecisionCard key={d.id} decision={d} gate planCode={tree.planCode} />
          ))}
        </div>
      )}
      {(item.status === "review" || writing) && (
        <div className={cx("px-3 pt-1 pb-3", "pl-[calc(var(--depth)*14px+0.75rem)] md:pl-[calc(var(--depth)*22px+2.25rem)]")}>
          <ReviewActions item={item} handle={tree.handle} planCode={tree.planCode} onWriting={setWriting} />
        </div>
      )}
      {answerable && (
        <div className={cx("px-3 pt-1 pb-3", "pl-[calc(var(--depth)*14px+0.75rem)] md:pl-[calc(var(--depth)*22px+2.25rem)]")}>
          <WaitsOnYou
            handle={tree.handle}
            planCode={tree.planCode}
            itemPath={item.path}
            todos={forYou}
            repliedAt={item.replied_at}
          />
        </div>
      )}
    </div>
  );
}

function TitleLine({ item, planCode }: { item: Item; planCode: string }) {
  const here = isHere(item);
  // Under a filter some phases are hidden; the count still describes all of them.
  const shown = item as FilteredItem;
  const kids = shown.kids ?? childProgress(item);
  const hidden = shown.hiddenChildren ?? 0;
  const settled = item.status === "done" || item.status === "skipped";
  return (
    <span className={cx("flex min-w-0 flex-wrap items-baseline gap-x-2 text-left", settled && "text-muted")}>
      <Titled
        title={item.title}
        code={item.ref}
        codeTitle={`${item.path} in plan ${planCode}`}
        className={cx(
          item.depth === 1 ? "font-display text-[15px] font-semibold" : "text-sm",
          item.status === "skipped" && "line-through",
        )}
      />
      {here && (
        <span
          data-testid="you-are-here"
          className="rounded-full edge-thin border-ink bg-info-fill px-1.5 font-display text-3xs font-bold tracking-wide whitespace-nowrap text-onfill uppercase clear:border-0 clear:bg-transparent clear:px-0 clear:text-xs clear:font-semibold clear:tracking-normal clear:text-info clear:normal-case"
        >
          you are here
        </span>
      )}
      {kids.total > 0 && (
        <span className="text-xs font-normal whitespace-nowrap text-muted tabular-nums">
          {kids.done}/{kids.total} {item.depth === 1 ? "phases" : "steps"}
          {hidden > 0 && <span data-testid="hidden-count"> · {hidden} hidden</span>}
        </span>
      )}
    </span>
  );
}

/** A module or phase. One with children is a disclosure: its title opens and closes them. */
function Branch({ item, tree }: { item: Item; tree: TreeState }) {
  if (item.children.length === 0) {
    return (
      <Row
        item={item}
        tree={tree}
        title={
          <div className="flex min-w-0 gap-1 max-md:min-h-8 max-md:items-center">
            <span className="w-5 shrink-0" />
            <TitleLine item={item} planCode={tree.planCode} />
          </div>
        }
      />
    );
  }
  return (
    <Collapsible open={tree.isOpen(item)} onOpenChange={(open) => tree.setOpen(item, open)}>
      <Row
        item={item}
        tree={tree}
        title={
          <CollapsibleTrigger
            data-testid="row-toggle"
            className="group flex w-full min-w-0 items-start gap-1 rounded-lg text-left max-md:items-center"
          >
            <span className="grid size-5 shrink-0 place-items-center">
              <Chevron className="transition-transform group-data-open:rotate-90" />
            </span>
            <TitleLine item={item} planCode={tree.planCode} />
          </CollapsibleTrigger>
        }
      />
      <CollapsiblePanel>
        {item.children.map((child) => (
          <Branch key={child.id} item={child} tree={tree} />
        ))}
      </CollapsiblePanel>
    </Collapsible>
  );
}

function Tree({
  handle,
  plan,
  items,
  filtered,
  highlight,
  gates,
  news,
}: {
  handle: string;
  plan: Plan;
  items: Item[];
  filtered: boolean;
  highlight: string | null;
  gates: Map<string, Decision[]>;
  news?: Map<string, NewsItem>;
}) {
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});
  const forced = useMemo(() => new Set(highlight ? ancestorPaths(highlight) : []), [highlight]);
  const parents = useMemo(() => flatten(items).filter((it) => it.children.length > 0), [items]);
  // What is pointed out next is in view, also in a module the human had closed.
  const [pointed, setPointed] = useState(highlight);
  if (highlight !== pointed) {
    setPointed(highlight);
    setOverrides((o) => Object.fromEntries(Object.entries(o).filter(([path]) => !forced.has(path))));
  }

  const tree: TreeState = {
    handle,
    items: plan.items,
    filtered,
    highlight,
    gates,
    news,
    planCode: plan.code,
    // Under a filter everything is open, so what matched is in view.
    isOpen: (item) => overrides[item.path] ?? (filtered || forced.has(item.path) || hasLiveWork(item)),
    setOpen: (item, open) => setOverrides((o) => ({ ...o, [item.path]: open })),
  };
  const setAll = (open: boolean) => setOverrides(Object.fromEntries(parents.map((p) => [p.path, open])));

  return (
    <Panel className="overflow-hidden" data-testid="roadmap">
      <div className={cx(GRID, "bg-neutral-fill px-3 py-1.5 font-display text-xs font-semibold text-fg clear:bg-transparent clear:font-normal clear:text-muted")}>
        <div className="col-span-3 flex flex-wrap items-center gap-x-2 md:col-span-1">
          <span>Modules and phases</span>
          {parents.length > 0 && (
            <span className="flex items-center gap-1">
              <Button small kind="ghost" className="text-fg clear:font-normal clear:text-muted" data-testid="expand-all" onClick={() => setAll(true)}>
                expand all
              </Button>
              <Button small kind="ghost" className="text-fg clear:font-normal clear:text-muted" data-testid="collapse-all" onClick={() => setAll(false)}>
                collapse all
              </Button>
            </span>
          )}
        </div>
        <div className="max-md:hidden">Status</div>
        <div className="text-right max-md:hidden" title="Time spent in progress">
          Active
        </div>
        <div className="text-right max-md:hidden" title="Time spent waiting on a decision or blocked">
          Waiting on you
        </div>
      </div>
      {items.map((item) => (
        <Branch key={item.id} item={item} tree={tree} />
      ))}
    </Panel>
  );
}

function ClearItem() {
  const [params, setParams] = useSearchParams();
  return (
    <Button
      small
      kind="ghost"
      onClick={() => {
        const next = new URLSearchParams(params);
        next.delete("item");
        setParams(next, { replace: true });
      }}
    >
      Clear
    </Button>
  );
}

/**
 * The status filters above the roadmap. The choice lives in `?status=` so a filtered view
 * can be linked and survives a reload.
 */
function StatusFilterBar({
  items,
  value,
  onChange,
  news,
  newInAll,
}: {
  items: Item[];
  value: StatusFilter;
  onChange: (next: StatusFilter) => void;
  news: Map<string, NewsItem>;
  /** How much is new in all plans: chosen where nothing is, the filter leads to the plan with it. */
  newInAll: number;
}) {
  const counts = useMemo(() => {
    const here = filterCounts(items, (it) => news.has(it.path));
    return here.new === 0 && value !== "new" ? { ...here, new: newInAll } : here;
  }, [items, news, newInAll, value]);
  const [all, ...rest] = STATUS_FILTERS;
  const filters = counts.new > 0 || value === "new" ? [all!, NEW_FILTER, ...rest] : STATUS_FILTERS;
  return (
    <div className="mb-3 flex min-w-0 items-center gap-2">
      <span className="shrink-0 font-display text-sm font-medium text-muted max-sm:sr-only">Show</span>
      <SegmentedControl
        value={value}
        onValueChange={(next) => onChange(parseStatusFilter(next))}
        aria-label="Filter the roadmap by status"
        data-testid="status-filter"
        data-value={value}
        className="-mx-1 flex min-w-0 flex-1 gap-1.5 overflow-x-auto px-1 py-1"
      >
        {filters.map((f) => (
          <SegmentedControlItem
            key={f.key}
            value={f.key}
            title={f.hint}
            data-testid={`filter-${f.key}`}
            data-active={value === f.key ? "true" : undefined}
            className={cx(
              "inline-flex shrink-0 items-center gap-1.5 rounded-full edge border-ink px-2.5 py-0.5 font-display text-xs font-semibold whitespace-nowrap max-md:min-h-11 max-md:px-3.5 clear:rounded-lg clear:border-0 clear:py-1 clear:font-medium",
              value === f.key ? "bg-primary text-onprimary lift clear:bg-accent-soft clear:text-accent" : "bg-panel text-fg clear:bg-transparent clear:text-muted clear:hover:bg-neutral-fill clear:hover:text-fg",
              counts[f.key] === 0 && value !== f.key && "classic:opacity-60",
            )}
          >
            {f.label}
            <span className="rounded-full bg-black/10 px-1.5 text-2xs tabular-nums clear:bg-transparent clear:px-0 clear:font-normal">{counts[f.key]}</span>
          </SegmentedControlItem>
        ))}
      </SegmentedControl>
    </div>
  );
}

export function Roadmap() {
  const { detail, handle } = useProjectContext();
  const [params, setParams] = useSearchParams();
  const highlight = params.get("item");
  const filter = parseStatusFilter(params.get("status"));
  const plan = useSelectedPlan(detail);
  const setFilter = (next: StatusFilter) => {
    const q = new URLSearchParams(params);
    if (next === "all") q.delete("status");
    else q.set("status", next);
    setParams(q, { replace: true });
  };

  const fresh = useProjectNews(handle);
  const news = fresh.data;
  const planCode = plan?.code;
  const newHere = useMemo(() => new Map((news?.items ?? []).filter((it) => it.plan_code === planCode).map((it) => [it.path, it])), [news, planCode]);
  // What is new may be in another plan than the current one: that one is shown then.
  const elsewhere = filter === "new" && !params.get("plan") && newHere.size === 0 ? news?.items[0]?.plan_code : undefined;
  useEffect(() => {
    if (!elsewhere) return;
    setParams(
      (prev) => {
        const q = new URLSearchParams(prev);
        q.set("plan", elsewhere);
        return q;
      },
      { replace: true },
    );
  }, [elsewhere, setParams]);

  const openDecisions = useMemo(() => detail.decisions.filter((d) => d.status === "open"), [detail.decisions]);
  const gates = useMemo(() => decisionsByItem(openDecisions), [openDecisions]);

  const newsBar = filter === "new" && news && <NewsBar key={handle} project={detail.project} news={news} planCode={plan?.code ?? ""} />;
  const noNews =
    filter !== "new" || news ? null : fresh.isError ? (
      <ErrorNote>What is new cannot be loaded: {errorMessage(fresh.error)}</ErrorNote>
    ) : (
      <Loading label="Looking for what is new…" />
    );

  if (!plan) {
    return (
      <div>
        {detail.plans.length > 0 ? (
          <AllPlansArchived detail={detail} />
        ) : (
          <Empty title="No plan yet" doodle="plan">
            The roadmap appears when the agent uploads its plan with the <Code>plan_submit</Code> tool: a title, a goal, and
            modules with phases, each with a human title. Ask the agent in this project to “submit the plan to AIPM”.
          </Empty>
        )}
        {filter === "new" && news && <NewsQuestions handle={handle} questions={news.questions} />}
        {noNews}
        {newsBar}
      </div>
    );
  }

  const all = flatten(plan.items);
  const itemIds = new Set(all.map((it) => it.id));
  const loose = openDecisions.filter(
    (d) => (!d.item_id || !itemIds.has(d.item_id)) && (!d.plan_id || d.plan_id === plan.id),
  );
  const meta = PLAN_STATUS[plan.status];
  const missing = highlight !== null && !all.some((it) => it.path === highlight);
  const shown = filterItems(plan.items, filter, (it) => newHere.has(it.path));
  const hiddenByFilter =
    highlight !== null && !missing && filter !== "all" && !flatten(shown).some((it) => it.path === highlight);
  const showAll = (
    <Button small kind="ghost" data-testid="filter-clear" onClick={() => setFilter("all")}>
      Show everything
    </Button>
  );

  return (
    <div>
      <PlanSwitcher detail={detail} selected={plan} />

      <Panel className="mb-4 p-3.5" data-testid="plan-header" data-plan={plan.code}>
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
          <h2 className="text-lg leading-tight font-semibold">
            <Titled title={plan.title} code={plan.code} codeTitle="Plan code" />
          </h2>
          <Pill tone={meta.tone} data-testid="plan-status" data-status={plan.status}>
            {meta.label}
          </Pill>
          {plan.doc_version > 0 && (
            <Link
              to={`/p/${handle}/document?plan=${plan.code}`}
              data-testid="plan-document-link"
              className="text-xs font-medium text-accent underline max-md:inline-flex max-md:min-h-11 max-md:items-center sm:ml-auto"
            >
              Read the plan document (version {plan.doc_version})
            </Link>
          )}
        </div>
        {plan.goal && <p className="mt-1 max-w-3xl text-sm text-muted">{plan.goal}</p>}
        <div className="mt-2.5 flex max-w-md items-center gap-2">
          <ProgressBar done={plan.progress.done} total={plan.progress.total} />
          <span className="shrink-0 font-display text-xs font-medium tabular-nums">
            {plan.progress.done}/{plan.progress.total} modules done
          </span>
        </div>
        {(plan.added ?? 0) > 0 && (
          <p className="mt-1.5 text-xs text-muted" data-testid="plan-added">
            {plan.added} of {plan.progress.total} came in after the plan began.
          </p>
        )}
        <ScopeCourse week={detail.project.week} days={detail.scope} />
      </Panel>

      {loose.length > 0 && (
        <div className="mb-4 space-y-4">
          {loose.map((d) => (
            <DecisionCard key={d.id} decision={d} planCode={plan.code} />
          ))}
        </div>
      )}

      {plan.items.length === 0 ? (
        <Empty title="This plan has no modules yet" doodle="plan">
          The agent adds them with <Code>plan_submit</Code> or by syncing items. Until then there is nothing to track.
        </Empty>
      ) : (
        <>
          <StatusFilterBar items={plan.items} value={filter} onChange={setFilter} news={newHere} newInAll={news?.items.length ?? 0} />
          {filter === "new" && news && <NewsQuestions handle={handle} questions={news.questions} />}
          {hiddenByFilter && (
            <p className="mb-2 flex flex-wrap items-center gap-1 text-xs text-muted" data-testid="filter-hides-item">
              The linked item <Code>{highlight}</Code> is hidden by the “{filterLabel(filter)}” filter. {showAll}
            </p>
          )}
          {noNews ?? (shown.length === 0 ? (
            <Panel className="flex flex-wrap items-center gap-2 p-4 text-sm" data-testid="filter-empty">
              <span>
                Nothing in this plan is <b>{filterLabel(filter).toLowerCase()}</b> right now.
              </span>
              {showAll}
            </Panel>
          ) : (
            <Tree
              key={plan.id}
              handle={handle}
              plan={plan}
              items={shown}
              filtered={filter !== "all"}
              highlight={hiddenByFilter ? null : highlight}
              gates={gates}
              news={filter === "new" ? newHere : undefined}
            />
          ))}
        </>
      )}
      {newsBar}

      {missing && (
        <p className="mt-2 flex flex-wrap items-center gap-1 text-xs text-muted" data-testid="missing-item">
          No item <Code>{highlight}</Code> in this plan. <ClearItem />
        </p>
      )}
    </div>
  );
}
