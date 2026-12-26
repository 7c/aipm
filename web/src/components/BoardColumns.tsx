import { useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import type { Decision, Item, ItemStatus, Plan } from "../api/client";
import { cx } from "../lib/cx";
import { childProgress, flatten, itemUrl } from "../lib/items";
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

/* What needs the human comes first at every width, and in the document too: for the keyboard as for the eye. */
const COLUMNS: Array<{ id: ColumnId; label: string; tone: Tone; hint: string }> = [
  { id: "needs", label: "Needs you", tone: "warn", hint: "A question for you, or blocked" },
  { id: "working", label: "Working", tone: "info", hint: "An agent is on it" },
  { id: "review", label: "Review", tone: "rev", hint: "Finished, to be checked" },
  { id: "planned", label: "Planned", tone: "neutral", hint: "Not started" },
  { id: "done", label: "Done", tone: "ok", hint: "Done or skipped" },
];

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

/**
 * A card: whose it is and for how long it was worked on, what it is, what it asks, then the rest.
 * What is settled steps back.
 */
function Card({ card }: { card: BoardCard }) {
  const { item, project } = card;
  const column = columnOf(card);
  const phases = childProgress(item);
  const current = item.children.find((c) => c.status === "in_progress");
  const meta = ITEM_STATUS[item.status];
  // Whether the status says something that the column does not.
  const offColumn = item.status === "blocked" || item.status === "skipped" || (column === "needs" && item.status !== "waiting_decision");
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
    <Link
      to={card.url}
      data-testid="board-card"
      data-ref={item.ref}
      data-path={item.path}
      data-project={project?.handle}
      data-status={item.status}
      data-theme-name={project?.theme ?? undefined}
      style={themeScope(project?.theme) as CSSProperties}
      className={cx("pressable block space-y-1 rounded-xl bg-panel px-3 py-2.5 text-xs", column === "needs" ? "card-warn" : "card")}
    >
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
          {d.question} <Ref strong className="ml-0">{d.code}</Ref>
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
            <Pill tone={meta.tone} pulse={meta.pulse} flush={quiet(meta.tone)} data-testid="status-pill" data-status={item.status}>
              {meta.label}
            </Pill>
          )}
        </div>
      )}
    </Link>
  );
}

/** The head of a column. Its number is amber where something needs the human. */
function Head({ label, tone, hint, count }: { label: string; tone: Tone; hint: string; count: number }) {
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
 * screen, two on a tablet, one on a phone. Read-only: agents own status. Needs you is the first
 * one, and beside the projects there are three until five have room.
 */
export function BoardColumns({ cards }: { cards: BoardCard[] }) {
  const [showAllDone, setShowAllDone] = useState(false);
  const grouped = new Map<ColumnId, BoardCard[]>(COLUMNS.map((c) => [c.id, []]));
  for (const card of cards) grouped.get(columnOf(card))!.push(card);

  return (
    <div
      className="grid grid-cols-1 gap-x-3 gap-y-7 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5"
      data-testid="board"
    >
      {COLUMNS.map((col) => {
        const all = grouped.get(col.id)!;
        const clipped = col.id === "done" && !showAllDone && all.length > DONE_PREVIEW;
        const list = clipped ? all.slice(0, DONE_PREVIEW) : all;
        return (
          <section
            key={col.id}
            aria-label={col.label}
            data-testid={`board-column-${col.id}`}
            data-count={all.length}
            className={cx("min-w-0", col.id === "planned" && "sm:max-lg:row-span-2")}
          >
            <Head label={col.label} tone={col.tone} hint={col.hint} count={all.length} />
            <div className="space-y-2">
              {list.map((card) => (
                <Card key={card.key} card={card} />
              ))}
              {all.length === 0 && <p className="text-xs text-muted">Nothing here.</p>}
              {clipped && (
                <Button small kind="ghost" className="w-full max-md:min-h-11" onClick={() => setShowAllDone(true)}>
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
