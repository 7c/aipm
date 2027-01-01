import type { QueryClient } from "@tanstack/react-query";
import type { AipmEvent } from "../api/client";
import { keys } from "../api/queries";

export const FEED_CAP = 1000;

/** Events that move a card on the board across projects. */
const BOARD_EVENTS = ["plan.", "item.", "items.", "decision.", "project."];

/** Which cached queries a live event can have changed. */
export function affectedKeys(ev: AipmEvent): Array<readonly unknown[]> {
  const out: Array<readonly unknown[]> = [keys.overview];
  // Who has access says nothing about the work. Most of these events come from a request to
  // be let in that was just collected, so that list changed too.
  if (ev.type.startsWith("token.")) return [...out, keys.tokens, keys.pairings];
  if (ev.type.startsWith("browser.")) return [...out, keys.browsers, keys.pairings];
  const projectEvent = ev.type.startsWith("project.");
  if (ev.project_handle) out.push(keys.project(ev.project_handle));
  else if (projectEvent) out.push(keys.projectAll);
  if (projectEvent) out.push(keys.archived);
  if (ev.type === "plan.document") out.push(keys.docAll);
  if (ev.type === "settings.updated") out.push(keys.settings);
  // What needs the human and what is news can change with almost any event; both are small.
  if (!ev.type.startsWith("settings.")) out.push(keys.rounds, keys.catchup, keys.sendoff);
  if (ev.type.startsWith("decision.") || ev.type.startsWith("message.")) out.push(keys.decisionAll, keys.ruleSuggestions);
  if (ev.type.startsWith("message.") || ev.type.startsWith("session.")) out.push(keys.unheeded);
  if (ev.type.startsWith("rules.")) out.push(keys.rules);
  if (ev.type.startsWith("vault.")) out.push(keys.vault);
  if (ev.type.startsWith("security.") || ev.type.startsWith("message.")) out.push(keys.security);
  if (ev.type.startsWith("security.token.")) out.push(keys.securityTokens);
  if (ev.type.startsWith("feedback.") || ev.type.startsWith("message.")) out.push(keys.feedback);
  if (ev.type.startsWith("session.") || projectEvent) out.push(keys.heatmap, keys.versions);
  // A session that starts or ends knows the house rules or knows them no more.
  if (ev.type.startsWith("session.")) out.push(keys.ruleProjects, ...(ev.project_handle ? [keys.projectRules(ev.project_handle)] : []));
  if (BOARD_EVENTS.some((prefix) => ev.type.startsWith(prefix))) out.push(keys.board);
  return out;
}

/**
 * Put a live event at the top of every activity feed that is already loaded: the feed of
 * all projects and the feed of the event's own project. Feeds that were never opened are
 * left alone (they load from the server when opened). Replayed events are ignored.
 */
export function pushToFeeds(qc: QueryClient, ev: AipmEvent): void {
  const scopes = ["*"];
  if (ev.project_handle) scopes.push(ev.project_handle);
  for (const scope of scopes) {
    qc.setQueryData<AipmEvent[]>(keys.events(scope), (old) => {
      if (!old) return old;
      if (old.some((e) => e.seq === ev.seq)) return old;
      return [ev, ...old].slice(0, FEED_CAP);
    });
  }
}

/** A new decision is worth a notification only when it is fresh, not replayed history. */
export function isFreshDecision(ev: AipmEvent, now: number, maxAgeMs = 60_000): boolean {
  return ev.type === "decision.asked" && isFresh(ev, now, maxAgeMs);
}

/** So is an agent's answer to what the human wrote about one of their todos. */
export function isFreshTodoAnswer(ev: AipmEvent, now: number, maxAgeMs = 60_000): boolean {
  return ev.type === "todo.replied" && ev.data?.answers_human === true && isFresh(ev, now, maxAgeMs);
}

/** So is a project that asks for access, also one that was refused because nobody has opened the vault. */
export function isFreshVaultAsk(ev: AipmEvent, now: number, maxAgeMs = 60_000): boolean {
  return (ev.type === "vault.asked" || ev.type === "vault.shut") && isFresh(ev, now, maxAgeMs);
}

function isFresh(ev: AipmEvent, now: number, maxAgeMs: number): boolean {
  const ts = Date.parse(ev.ts);
  return !Number.isNaN(ts) && now - ts <= maxAgeMs;
}
