import type { Project } from "../api/client";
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
