import type { Overview, Project, VaultAsk, VaultShut } from "../api/client";
import { ATTENTION_ORDER } from "./status";
import { byTime } from "./time";

/**
 * Home order: what needs the human first, then working, idle, offline, no plan, done.
 * Within a group the most recently active project comes first.
 */
export function sortProjects(projects: Project[]): Project[] {
  return [...projects].sort(
    (a, b) =>
      ATTENTION_ORDER[a.attention] - ATTENTION_ORDER[b.attention] ||
      byTime(b.last_activity_at, a.last_activity_at) ||
      a.name.localeCompare(b.name),
  );
}

/** What waits for the human at the vault: access asked for, also by those whom it refused because nobody has opened it. */
export function atVault(overview: Pick<Overview, "vault_asks" | "vault_shut"> | undefined, handle?: string): (VaultAsk | VaultShut)[] {
  return [...(overview?.vault_asks ?? []), ...(overview?.vault_shut ?? [])].filter((a) => handle === undefined || a.project_handle === handle);
}

/** How many things wait on the human in each project: questions, work that waits, todos an agent answered, access asked for. */
export function needsOf(overview: Pick<Overview, "decisions" | "waiting" | "vault_asks" | "vault_shut"> | undefined): Map<string, number> {
  const needs = new Map<string, number>();
  for (const n of [...(overview?.decisions ?? []), ...(overview?.waiting ?? []), ...atVault(overview)]) {
    needs.set(n.project_handle, (needs.get(n.project_handle) ?? 0) + 1);
  }
  return needs;
}

/** The same order, with every project in which something waits on the human before all others. */
export function needsFirst(projects: Project[], needs: Map<string, number>): Project[] {
  const waits = (p: Project) => p.attention === "needs_you" || needs.has(p.handle);
  return [...projects.filter(waits), ...projects.filter((p) => !waits(p))];
}

export interface PresenceGroup<T> {
  presence: Project["presence"];
  label: string;
  /** What stands where the group has no project. */
  none: string;
  items: T[];
}

/**
 * Parted by whether an agent uses AIPM there now, as the server says. Those in progress stay in the
 * order they come in; of the silent ones the last that was heard from is on top, after those in
 * which something waits on the human.
 */
export function byPresence<T>(items: T[], projectOf: (item: T) => Project, waits: (item: T) => boolean): PresenceGroup<T>[] {
  const of = (presence: Project["presence"]) => items.filter((x) => projectOf(x).presence === presence);
  const heard = (x: T) => Date.parse(projectOf(x).last_sign_at ?? "") || 0;
  const silent = of("silent").sort((a, b) => Number(waits(b)) - Number(waits(a)) || heard(b) - heard(a));
  return [
    { presence: "in_progress", label: "In progress", none: "No agent is at work.", items: of("in_progress") },
    { presence: "silent", label: "Silent", none: "No project is silent.", items: silent },
  ];
}

/** The one-line prompt a human can paste into an agent session to make it check its inbox. */
export function nudgePrompt(handle: string): string {
  return `Check AIPM for project ${handle}: there are messages waiting for you.`;
}

/** The stacks in use across projects, most used first, with how many projects have each. */
export function stackCounts(projects: Array<{ stacks: string[] }>): Array<{ stack: string; count: number }> {
  const counts = new Map<string, number>();
  for (const p of projects) for (const s of p.stacks) counts.set(s, (counts.get(s) ?? 0) + 1);
  return [...counts.entries()]
    .map(([stack, count]) => ({ stack, count }))
    .sort((a, b) => b.count - a.count || a.stack.localeCompare(b.stack));
}
