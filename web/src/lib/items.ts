import type { Decision, Item, Plan, ProjectDetail } from "../api/client";

export function flatten(items: Item[]): Item[] {
  const out: Item[] = [];
  const walk = (list: Item[]) => {
    for (const it of list) {
      out.push(it);
      walk(it.children);
    }
  };
  walk(items);
  return out;
}

export function findByPath(items: Item[], path: string): Item | undefined {
  return flatten(items).find((it) => it.path === path);
}

/** Paths of every ancestor of `path`: "M20/P8/S1" -> ["M20", "M20/P8"]. */
export function ancestorPaths(path: string): string[] {
  const parts = path.split("/");
  const out: string[] = [];
  for (let i = 1; i < parts.length; i++) out.push(parts.slice(0, i).join("/"));
  return out;
}

/** Done and total direct children, leaving skipped ones out of the total. */
export function childProgress(item: Item): { done: number; total: number } {
  const counted = item.children.filter((c) => c.status !== "skipped");
  return { done: counted.filter((c) => c.status === "done").length, total: counted.length };
}

/** True for the deepest in-progress item of a branch: where the agent actually is. */
export function isHere(item: Item): boolean {
  return item.status === "in_progress" && !item.children.some((c) => c.status === "in_progress");
}

const LIVE = new Set(["in_progress", "waiting_decision", "blocked", "review"]);

/** A module opens by default when it, or anything under it, is in motion or stuck. */
export function hasLiveWork(item: Item): boolean {
  if (LIVE.has(item.status) || item.open_decisions.length > 0) return true;
  return item.children.some(hasLiveWork);
}

/**
 * Choose which plan a project page shows: an explicit `?plan=` (code or id), else the plan
 * that contains `?item=`, else the active plan, else the newest unfinished one.
 */
export function pickPlan(
  detail: ProjectDetail,
  planParam: string | null,
  itemPath: string | null,
): Plan | undefined {
  const plans = detail.plans;
  if (plans.length === 0) return undefined;
  if (planParam) {
    const wanted = planParam.toLowerCase();
    const hit = plans.find((p) => p.code.toLowerCase() === wanted || p.id === planParam);
    if (hit) return hit;
  }
  const activeId = detail.project.active_plan?.id;
  const active = plans.find((p) => p.id === activeId);
  if (itemPath) {
    if (active && findByPath(active.items, itemPath)) return active;
    const holder = plans.find((p) => findByPath(p.items, itemPath));
    if (holder) return holder;
  }
  if (active) return active;
  // An archived plan is shown only when asked for by name.
  const shown = plans.filter((p) => !p.archived_at);
  const open = shown.filter((p) => p.status !== "done" && p.status !== "abandoned");
  return open[open.length - 1] ?? shown[shown.length - 1];
}

export function decisionsByItem(decisions: Decision[]): Map<string, Decision[]> {
  const map = new Map<string, Decision[]>();
  for (const d of decisions) {
    if (!d.item_id) continue;
    const list = map.get(d.item_id);
    if (list) list.push(d);
    else map.set(d.item_id, [d]);
  }
  return map;
}

/** Link to an item on its project's roadmap. */
export function itemUrl(handle: string, itemPath: string, planCode?: string): string {
  const q = new URLSearchParams();
  if (planCode) q.set("plan", planCode);
  q.set("item", itemPath);
  return `/p/${encodeURIComponent(handle)}?${q.toString()}`;
}

/**
 * What the human pastes into the chat to name an item: its title and ref inside those of its
 * parents, then its full address, which the agent's resolve tool looks up. For example
 * "Retry logic (P2) of Webhook handlers (M6), AIPM 0x995/PL1/M6/P2".
 */
export function itemReference(items: Item[], item: Item, handle: string, planCode: string): string {
  const names = [item, ...ancestorPaths(item.path).reverse().map((p) => findByPath(items, p))].filter(
    (it): it is Item => it !== undefined,
  );
  return referenceText(names, handle, planCode, item.path);
}

/** The reference from names alone, the item's first and then its parents, nearest first. */
export function referenceText(names: { title: string; ref: string }[], handle: string, planCode: string, path: string): string {
  return visibleOnly(`${names.map((n) => `${n.title} (${n.ref})`).join(" of ")}, AIPM ${handle}/${planCode}/${path}`);
}

/**
 * Text without the characters nobody sees: control characters, bidi overrides, zero-width spaces,
 * tag characters. Titles are agents' words, and what the human pastes into a chat must be what
 * they read. Line breaks and tabs become spaces; the joiners that make up emoji and some scripts stay.
 */
export function visibleOnly(text: string): string {
  return text.replace(/[\t\n\r]/g, " ").replace(/[\p{Cc}\p{Cf}]/gu, (c) => (c === "\u200C" || c === "\u200D" ? c : ""));
}
