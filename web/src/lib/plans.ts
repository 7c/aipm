import type { Plan } from "../api/client";
import { PLAN_STATUS, sessionIdLabel } from "./status";
import { fmtAgo } from "./time";

/** Where a plan stands in the plan picker. */
export type PlanGroup = "progress" | "completed" | "abandoned" | "archived";

export const PLAN_GROUPS: Record<PlanGroup, string> = {
  progress: "In progress",
  completed: "Completed",
  abandoned: "Abandoned",
  archived: "Archived",
};

const ORDER: PlanGroup[] = ["progress", "completed", "abandoned", "archived"];

export function planGroup(p: Plan): PlanGroup {
  if (p.archived_at) return "archived";
  if (p.status === "done") return "completed";
  if (p.status === "abandoned") return "abandoned";
  return "progress";
}

/** The plans in the picker's order: in progress, completed, abandoned, archived. */
export function plansInOrder(plans: Plan[]): Plan[] {
  return ORDER.flatMap((g) => plans.filter((p) => planGroup(p) === g));
}

/** "completed 3d ago", "abandoned 5d ago": how a finished plan ended, or "" for one in progress. */
export function finishedWords(p: Plan, at: number): string {
  if (p.status !== "done" && p.status !== "abandoned") return "";
  const how = p.status === "done" ? "completed" : "abandoned";
  return p.finished_at ? `${how} ${fmtAgo(p.finished_at, at)}` : how;
}

/** "archived 1d ago by Claude 3f9a1c2e", or "" for a plan that is not archived. */
export function archivedWords(p: Plan, at: number): string {
  if (!p.archived_at) return "";
  const by = p.archived_by ? ` by ${sessionIdLabel(p.archived_by)}` : "";
  return `archived ${fmtAgo(p.archived_at, at)}${by}`;
}

/** The line under a plan in the picker. */
export function planHint(p: Plan, at: number): string {
  const modules = `${p.progress.done}/${p.progress.total} modules`;
  const archived = archivedWords(p, at);
  if (archived) return `${archived} · ${p.status === "done" ? "completed" : PLAN_STATUS[p.status].label} · ${modules}`;
  return `${finishedWords(p, at) || PLAN_STATUS[p.status].label} · ${modules}`;
}
