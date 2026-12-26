import { useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import type { Decision, Item, ItemStatus, Plan } from "../api/client";
import { cx } from "../lib/cx";
import { childProgress, flatten, itemUrl } from "../lib/items";
import { useLook } from "../lib/look";
import { ITEM_STATUS, type Tone } from "../lib/status";
import { themeScope } from "../lib/themes";
import { LiveDuration } from "../lib/time";
import { Button, Dot, Pill, ProgressBar, quiet, Ref, Titled } from "./ui";

export interface BoardCard {
  key: string;
  item: Item;
  url: string;
  /** Shown on the cross-project board; the card takes the project's own colours. */
  project?: { handle: string; name: string; theme?: string | null };
  /** Open decisions on this module or anything under it. */
  decisions: Decision[];
}

export type ColumnId = "planned" | "working" | "needs" | "review" | "done";

/* On a phone the columns stack, so what needs the human comes first. */
const COLUMNS: Array<{ id: ColumnId; label: string; tone: Tone; hint: string; order: string; head: string }> = [
  { id: "planned", label: "Planned", tone: "neutral", hint: "Not started", order: "max-lg:order-4", head: "bg-neutral-fill text-fg" },
  { id: "working", label: "Working", tone: "info", hint: "An agent is on it", order: "max-lg:order-2", head: "bg-info-fill text-onfill" },
  { id: "needs", label: "Needs you", tone: "warn", hint: "A question for you, or blocked", order: "max-lg:order-1", head: "bg-warn-fill text-onfill" },
  { id: "review", label: "Review", tone: "rev", hint: "Finished, to be checked", order: "max-lg:order-3", head: "bg-rev-fill text-onfill" },
  { id: "done", label: "Done", tone: "ok", hint: "Done or skipped", order: "max-lg:order-5", head: "bg-ok-fill text-onfill" },
];

/* In the clear look it comes first at every width, and in the document too: for the keyboard as for the eye. */
const CLEAR_ORDER: ColumnId[] = ["needs", "working", "review", "planned", "done"];
const CLEAR_COLUMNS = CLEAR_ORDER.map((id) => COLUMNS.find((c) => c.id === id)!);

const BY_STATUS: Record<ItemStatus, ColumnId> = {
  todo: "planned",
  in_progress: "working",
  waiting_decision: "needs",
  blocked: "needs",
  review: "review",
  done: "done",
  skipped: "done",
};

/** An open decision anywhere under a module that is not finished means it needs the human. */
export function columnOf(card: Pick<BoardCard, "item" | "decisions">): ColumnId {
  const base = BY_STATUS[card.item.status];
  if (card.decisions.length > 0 && base !== "done") return "needs";
  return base;
}

/** Cards for the modules of one plan. */
export function cardsForPlan(
  plan: Plan,
  openDecisions: Decision[],
  project?: { handle: string; name: string; theme?: string | null },
): BoardCard[] {
  return plan.items.map((module) => {
    const ids = new Set(flatten([module]).map((it) => it.id));
    return {
      key: module.id,
      item: module,
      url: itemUrl(plan.project_handle, module.path, plan.code),
      project,
      decisions: openDecisions.filter((d) => d.item_id && ids.has(d.item_id)),
    };
  });
}

/** What both looks show of a card. */
function readCard(card: BoardCard) {
  const { item } = card;
  const column = columnOf(card);
  return {
    column,
    phases: childProgress(item),
    current: item.children.find((c) => c.status === "in_progress"),
    meta: ITEM_STATUS[item.status],
    /** Whether the status says something that the column does not. */
    offColumn: item.status === "blocked" || item.status === "skipped" || (column === "needs" && item.status !== "waiting_decision"),
    link: {
      to: card.url,
      "data-testid": "board-card",
      "data-ref": item.ref,
      "data-path": item.path,
      "data-project": card.project?.handle,
      "data-status": item.status,
      "data-theme-name": card.project?.theme ?? undefined,
      style: themeScope(card.project?.theme) as CSSProperties,
    },
  };
}

function Card({ card }: { card: BoardCard }) {
  const { item } = card;
  const { column, phases, current, meta, offColumn, link } = readCard(card);
  return (
    <Link {...link} className={cx("pressable block rounded-xl bg-panel p-2.5", column === "needs" ? "sticker-warn" : "sticker-sm")}>
      {card.project && (
        <div className="mb-1 flex min-w-0 items-baseline gap-1.5 text-xs text-muted">
          <span className="truncate">{card.project.name}</span>
          <Ref className="shrink-0">{card.project.handle}</Ref>
        </div>
      )}
      <div className="font-display text-sm leading-snug font-semibold">
        <Titled title={item.title} code={item.ref} />
      </div>
      {item.summary && <p className="mt-1 line-clamp-2 text-xs text-muted">{item.summary}</p>}
      {current && (
        <p className="mt-1.5 flex min-w-0 items-baseline gap-1.5 text-xs font-medium text-info">
          <Dot tone="info" pulse className="translate-y-px" />
          <span className="min-w-0 truncate">{current.title}</span>
          <Ref strong className="shrink-0">{current.ref}</Ref>
        </p>
      )}
      {card.decisions.map((d) => (
        <p key={d.id} data-testid="card-decision" className="mt-1.5 rounded-lg edge-thin border-ink bg-warn-soft px-1.5 py-1 text-xs text-fg">
          <span className="font-display font-semibold">Decision: </span>
          {d.question} <Ref strong className="ml-0.5 clear:ml-0">{d.code}</Ref>
          {!d.blocking && <span className="text-muted"> not blocking</span>}
        </p>
      ))}
      <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        {phases.total > 0 && (
          <>
            <ProgressBar done={phases.done} total={phases.total} className="h-2.5 max-w-16" />
            <span className="tabular-nums whitespace-nowrap">
              {phases.done}/{phases.total} phases
            </span>
          </>
        )}
        {offColumn && (
          <Pill tone={meta.tone} pulse={meta.pulse} data-testid="status-pill" data-status={item.status}>
            {meta.label}
          </Pill>
        )}
        {/* On a narrow card it takes the next line as a whole; "7s" is never cut in two. */}
        <span data-testid="card-time" className="ml-auto whitespace-nowrap tabular-nums">
          <LiveDuration base={item.active_seconds} since={item.status_since} running={item.status === "in_progress"} />
        </span>
      </div>
    </Link>
  );
}

/**
 * A card in the clear look: whose it is and for how long it was worked on, what it is, what it
 * asks, then the rest. What is settled steps back.
 */
function ClearCard({ card }: { card: BoardCard }) {
  const { item, project } = card;
  const { column, phases, current, meta, offColumn, link } = readCard(card);
  const time = (
    <span
      data-testid="card-time"
      hidden={item.active_seconds <= 0 && item.status !== "in_progress"}
      className="ml-auto shrink-0 text-xs font-normal whitespace-nowrap text-muted tabular-nums"
    >
      <LiveDuration base={item.active_seconds} since={item.status_since} running={item.status === "in_progress"} />
    </span>
  );
  return (
    <Link {...link} className={cx("pressable block space-y-1 rounded-xl bg-panel px-3 py-2.5 text-xs", column === "needs" ? "sticker-warn" : "sticker")}>
      {project && (
        <div className="flex min-w-0 items-baseline gap-1.5 text-muted">
          {project.theme && <span aria-hidden className="size-2 shrink-0 self-center rounded-[2px] bg-mark" />}
          <span className="truncate">{project.name}</span>
          <Ref className="shrink-0">{project.handle}</Ref>
          {time}
        </div>
      )}
      <div className={cx("flex min-w-0 items-baseline gap-2 text-sm leading-snug font-semibold", column === "done" && "text-muted")}>
        <Titled title={item.title} code={item.ref} />
        {!project && time}
      </div>
      {card.decisions.map((d) => (
        <p key={d.id} data-testid="card-decision" className="text-fg">
          <span className="font-semibold text-warn">Decision: </span>
          {d.question} <Ref strong className="ml-0.5 clear:ml-0">{d.code}</Ref>
          {!d.blocking && <span className="text-muted"> not blocking</span>}
        </p>
      ))}
      {item.summary && <p className="line-clamp-2 text-muted">{item.summary}</p>}
      {current && (
        <p className="flex min-w-0 items-baseline gap-1.5 font-medium text-info">
          <Dot tone="info" pulse className="-translate-y-px" />
          <span className="min-w-0 truncate">{current.title}</span>
          <Ref strong className="shrink-0">{current.ref}</Ref>
        </p>
      )}
      {(phases.total > 0 || offColumn) && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 pt-1 text-muted">
          {phases.total > 0 && (
            <>
              <ProgressBar done={phases.done} total={phases.total} className="max-w-16" />
              <span className="tabular-nums whitespace-nowrap">
                {phases.done}/{phases.total} phases
              </span>
            </>
          )}
          {offColumn && (
            <Pill tone={meta.tone} pulse={meta.pulse} className={quiet(meta.tone) ? "clear:px-0" : undefined} data-testid="status-pill" data-status={item.status}>
              {meta.label}
            </Pill>
          )}
        </div>
      )}
    </Link>
  );
}

/** The head of a column in the clear look. Its number is amber where something needs the human. */
function ClearHead({ label, tone, hint, count }: { label: string; tone: Tone; hint: string; count: number }) {
  const needed = tone === "warn" && count > 0;
  return (
    <header title={hint} className="mb-3 flex items-center gap-2 border-b border-line pb-2 text-sm">
      <h2 className="font-semibold">{label}</h2>
      <span
        className={cx(
          "tabular-nums",
          needed ? "min-w-5 rounded-full bg-warn-fill px-1.5 text-center text-2xs leading-5 font-semibold text-onfill" : "text-xs text-muted",
        )}
      >
        {count}
      </span>
    </header>
  );
}

const DONE_PREVIEW = 6;

/**
 * Modules as cards in Planned, Working, Needs you, Review, Done. Five columns on a wide
 * screen, two on a tablet, one on a phone. Read-only: agents own status. In the clear look
 * Needs you is the first one, and beside the projects there are three until five have room.
 */
export function BoardColumns({ cards }: { cards: BoardCard[] }) {
  const clear = useLook() === "clear";
  const [showAllDone, setShowAllDone] = useState(false);
  const grouped = new Map<ColumnId, BoardCard[]>(COLUMNS.map((c) => [c.id, []]));
  for (const card of cards) grouped.get(columnOf(card))!.push(card);

  return (
    <div
      className={cx("grid grid-cols-1 gap-x-3 sm:grid-cols-2", clear ? "gap-y-7 lg:grid-cols-3 xl:grid-cols-5" : "gap-y-5 lg:grid-cols-5")}
      data-testid="board"
    >
      {(clear ? CLEAR_COLUMNS : COLUMNS).map((col) => {
        const all = grouped.get(col.id)!;
        const clipped = col.id === "done" && !showAllDone && all.length > DONE_PREVIEW;
        const list = clipped ? all.slice(0, DONE_PREVIEW) : all;
        return (
          <section
            key={col.id}
            aria-label={col.label}
            data-testid={`board-column-${col.id}`}
            data-count={all.length}
            className={cx("min-w-0", clear ? col.id === "planned" && "sm:max-lg:row-span-2" : col.order)}
          >
            {clear ? (
              <ClearHead label={col.label} tone={col.tone} hint={col.hint} count={all.length} />
            ) : (
              <header
                title={col.hint}
                className={cx(
                  "mb-2.5 flex items-center gap-2 rounded-xl edge border-ink px-2.5 py-1 font-display text-sm font-semibold",
                  col.head,
                )}
              >
                {col.label}
                <span className="ml-auto tabular-nums">{all.length}</span>
              </header>
            )}
            <div className="space-y-2.5 clear:space-y-2">
              {list.map((card) => (clear ? <ClearCard key={card.key} card={card} /> : <Card key={card.key} card={card} />))}
              {all.length === 0 && <p className="px-1 text-xs text-muted clear:px-0">Nothing here.</p>}
              {clipped && (
                <Button small kind="ghost" className="w-full clear:max-md:min-h-11" onClick={() => setShowAllDone(true)}>
                  Show all {all.length}
                </Button>
              )}
            </div>
          </section>
        );
      })}
    </div>
  );
}
