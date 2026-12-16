import type { Item } from "../api/client";
import { childProgress } from "./items";

/** A named way of narrowing the roadmap to what the human wants to look at. */
export type StatusFilter = "all" | "open" | "attention" | "working" | "todo" | "done";

export const STATUS_FILTERS: { key: StatusFilter; label: string; hint: string }[] = [
  { key: "all", label: "All", hint: "Every module and phase" },
  { key: "open", label: "Not done", hint: "Everything that is not finished or skipped" },
  { key: "attention", label: "Needs attention", hint: "Waiting on you, blocked or in review" },
  { key: "working", label: "Working", hint: "In progress right now" },
  { key: "todo", label: "Not started", hint: "Still to do" },
  { key: "done", label: "Done", hint: "Finished or skipped" },
];

const KEYS = new Set<string>(STATUS_FILTERS.map((f) => f.key));

/** Reads `?status=` from a link; anything unknown means everything. */
export function parseStatusFilter(value: string | null | undefined): StatusFilter {
  const key = (value ?? "").toLowerCase();
  return KEYS.has(key) ? (key as StatusFilter) : "all";
}

export function filterLabel(filter: StatusFilter): string {
  return STATUS_FILTERS.find((f) => f.key === filter)?.label ?? "All";
}

/** Does this item, on its own, belong under the filter? */
export function matchesFilter(item: Item, filter: StatusFilter): boolean {
  switch (filter) {
    case "all":
      return true;
    case "open":
      return item.status !== "done" && item.status !== "skipped";
    case "attention":
      return (
        item.status === "waiting_decision" ||
        item.status === "blocked" ||
        item.status === "review" ||
        item.open_decisions.length > 0
      );
    case "working":
      return item.status === "in_progress";
    case "todo":
      return item.status === "todo";
    case "done":
      return item.status === "done" || item.status === "skipped";
  }
}

/** An item as shown under a filter. */
export interface FilteredItem extends Item {
  children: FilteredItem[];
  /** Shown only because something below it matches. */
  context?: boolean;
  /** Progress over all of its real children, not just the ones shown. */
  kids?: { done: number; total: number };
  /** How many of its children the filter hides. */
  hiddenChildren?: number;
}

/**
 * Narrows a tree to the items that match. A module stays when it matches or when a phase
 * below it does (then it is marked as context); phases that do not match are left out.
 */
export function filterItems(items: Item[], filter: StatusFilter): FilteredItem[] {
  if (filter === "all") return items;
  const out: FilteredItem[] = [];
  for (const item of items) {
    const children = filterItems(item.children, filter);
    const self = matchesFilter(item, filter);
    if (!self && children.length === 0) continue;
    out.push({
      ...item,
      children,
      context: !self,
      kids: childProgress(item),
      hiddenChildren: item.children.length - children.length,
    });
  }
  return out;
}

/** How many modules each filter would show, for the numbers on the filter buttons. */
export function filterCounts(items: Item[]): Record<StatusFilter, number> {
  const counts = {} as Record<StatusFilter, number>;
  for (const f of STATUS_FILTERS) counts[f.key] = filterItems(items, f.key).length;
  return counts;
}
