import type { HouseRule, RuleScope, RulesReach, RulesStanding, Schemas } from "../api/client";

/** The house rules in words, the same on every page that speaks of them. */

export const AGENTS = [
  { value: "claude", label: "Claude Code" },
  { value: "codex", label: "Codex" },
  { value: "antigravity", label: "Antigravity" },
];

export function listed(words: string[], last: "and" | "or"): string {
  return words.length < 2 ? (words[0] ?? "") : `${words.slice(0, -1).join(", ")} ${last} ${words[words.length - 1]}`;
}

/** Projects by name, the handle beside it. */
export function projectList(projects: { handle: string; name: string }[]): string {
  return listed(projects.map((p) => `${p.name} (${p.handle})`), "and");
}

/** Who a rule is for. `names` are the projects there are, by handle. */
export function forWhom(scope: RuleScope, names: Record<string, string>): string {
  const values = scope.values ?? [];
  switch (scope.to) {
    case "stacks":
      return `projects built with ${listed(values, "or")}`;
    case "agents":
      return `${listed(values.map((v) => AGENTS.find((a) => a.value === v)?.label ?? v), "and")} only`;
    case "projects":
      return `${projectList(values.map((handle) => ({ handle, name: names[handle] ?? "a project that is gone" })))} only`;
  }
  return "every project";
}

const counted = (n: number, one: string, more = `${one}s`) => `${n} ${n === 1 ? one : more}`;

/** Whom a change reaches, and how they hear of it. */
export function reachWords(reach: RulesReach): string[] {
  const [live, kept, sessions] = [reach.live.length, reach.in_repository.length, reach.sessions];
  if (live + kept === 0) return ["It changes nothing for any project."];
  const hear = sessions > 0 && `${counted(sessions, "open session")} ${sessions === 1 ? "hears it at its" : "hear it at their"} next step.`;
  const out: string[] = [];
  if (live > 0) out.push(`AIPM tells the agents of ${counted(live, "project")}. ${hear || "No session is open there now."}`);
  if (kept > 0) {
    const [keep, their] = kept === 1 ? ["keeps", "its"] : ["keep", "their"];
    out.push(`${counted(kept, "project")} ${keep} the rules in ${their} repository. You can ask ${their} agents to write them there once this is saved.`);
    if (live === 0 && hear) out.push(hear);
  }
  return out;
}

/** Whether an agent has to write the files of the repository, or take the rules out of them. */
export function needsSync(standing: RulesStanding): boolean {
  return standing.state === "behind" || standing.state === "missing" || standing.state === "leftover";
}

export function standingWords(s: RulesStanding): string {
  switch (s.state) {
    case "none":
      return "no rule is for this project";
    case "missing":
      return "not in its repository yet";
    case "behind":
      return `version ${s.version} is in its repository`;
    case "leftover":
      return "still in its repository, where you do not want them";
  }
  return s.kept === "repository" ? "in its repository, up to date" : "AIPM tells its agents";
}

/** The open sessions that have not heard the rules as they are now; empty when all have. */
export function unheard(s: RulesStanding): string {
  const n = s.sessions - s.sessions_current;
  return n > 0 ? `${counted(n, "open session")} ${n === 1 ? "has" : "have"} not heard them yet` : "";
}

/** How the human's request to write the rules into the repository reads as a message; the words are AIPM's. */
export const SYNC_ASKED = "Bring the house rules in this project's repository up to date";

/** A rule as the form has it; one without a code is new. */
export type RuleDraft = { code?: string; title: string; text: string; scope: RuleScope };

/** Whether two rules say the same to the same agents. */
export function sameRule(a: RuleDraft, b: RuleDraft): boolean {
  const scope = (r: RuleDraft) => [r.scope.to, ...[...(r.scope.values ?? [])].sort()].join("\n");
  return a.title.trim() === b.title.trim() && a.text.trim() === b.text.trim() && scope(a) === scope(b);
}

/** The whole list, as the server takes it, with one rule changed or added, or one taken out. */
export function listToSave(rules: HouseRule[], change?: RuleDraft, without?: string): Schemas["HouseRuleInput"][] {
  const plain = ({ code, title, text, scope }: RuleDraft): Schemas["HouseRuleInput"] => ({
    ...(code ? { code } : {}),
    title: title.trim(),
    text: text.trim(),
    scope: { to: scope.to, values: scope.values ?? [] },
  });
  const out = rules.filter((r) => r.code !== without).map((r) => plain(change?.code === r.code ? change : r));
  // Taken out by somebody else while it was edited: what was written is a new rule then.
  const isThere = rules.some((r) => r.code === change?.code);
  return change && !isThere ? [...out, plain({ ...change, code: undefined })] : out;
}
