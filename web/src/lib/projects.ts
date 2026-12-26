import type { Overview, Project } from "../api/client";
import { ATTENTION_ORDER } from "./status";

/**
 * Home order: what needs the human first, then working, idle, offline, no plan, done.
 * Within a group the most recently active project comes first.
 */
export function sortProjects(projects: Project[]): Project[] {
  return [...projects].sort(
    (a, b) =>
      ATTENTION_ORDER[a.attention] - ATTENTION_ORDER[b.attention] ||
      (b.last_activity_at ?? "").localeCompare(a.last_activity_at ?? "") ||
      a.name.localeCompare(b.name),
  );
}

/** How many things wait on the human in each project: questions, work that waits, todos an agent answered. */
export function needsOf(overview: Pick<Overview, "decisions" | "waiting"> | undefined): Map<string, number> {
  const needs = new Map<string, number>();
  for (const n of [...(overview?.decisions ?? []), ...(overview?.waiting ?? [])]) {
    needs.set(n.project_handle, (needs.get(n.project_handle) ?? 0) + 1);
  }
  return needs;
}

/** The same order, with every project in which something waits on the human before all others. */
export function needsFirst(projects: Project[], needs: Map<string, number>): Project[] {
  const waits = (p: Project) => p.attention === "needs_you" || needs.has(p.handle);
  return [...projects.filter(waits), ...projects.filter((p) => !waits(p))];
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
