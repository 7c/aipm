import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import type { AipmEvent } from "../api/client";
import { keys } from "../api/queries";
import { makeEvent } from "../test/fixtures";
import { affectedKeys, FEED_CAP, isFreshDecision, isFreshTodoAnswer, isFreshVaultAsk, pushToFeeds } from "./liveCache";

describe("affectedKeys", () => {
  it("always refreshes the overview and the event's project", () => {
    expect(affectedKeys(makeEvent({ type: "item.status", project_handle: "0x995" }))).toEqual([
      keys.overview,
      keys.project("0x995"),
      keys.rounds,
      keys.catchup,
      keys.sendoff,
      keys.board,
    ]);
  });

  it("refreshes the Feedback page when feedback is handed in, changed or answered", () => {
    expect(affectedKeys(makeEvent({ type: "feedback.given", project_handle: "0x995" }))).toContainEqual(keys.feedback);
    expect(affectedKeys(makeEvent({ type: "feedback.replied", project_handle: "0x995" }))).toContainEqual(keys.feedback);
    // What became of the human's question is shown under it.
    expect(affectedKeys(makeEvent({ type: "message.delivered", project_handle: "0x995" }))).toContainEqual(keys.feedback);
    expect(affectedKeys(makeEvent({ type: "item.status", project_handle: "0x995" }))).not.toContainEqual(keys.feedback);
  });

  it("refreshes only the overview for an event without a project", () => {
    expect(affectedKeys(makeEvent({ type: "settings.other", project_handle: null }))).toEqual([keys.overview]);
    expect(affectedKeys(makeEvent({ type: "session.started", project_handle: null }))).toEqual([
      keys.overview,
      keys.rounds,
      keys.catchup,
      keys.sendoff,
      keys.unheeded,
      keys.heatmap,
      keys.versions,
      keys.ruleProjects,
    ]);
  });

  it("refreshes all about the house rules when they change, and who knows them when a session moves", () => {
    expect(affectedKeys(makeEvent({ type: "rules.saved", project_handle: null }))).toContainEqual(keys.rules);
    expect(affectedKeys(makeEvent({ type: "rules.written", project_handle: "0x995" }))).toContainEqual(keys.rules);
    const session = affectedKeys(makeEvent({ type: "session.ended", project_handle: "0x995" }));
    expect(session).toContainEqual(keys.ruleProjects);
    expect(session).toContainEqual(keys.projectRules("0x995"));
    expect(affectedKeys(makeEvent({ type: "decision.answered" }))).toContainEqual(keys.ruleSuggestions);
  });

  it("refreshes all about the vault when something moves there", () => {
    const changed = affectedKeys(makeEvent({ type: "vault.changed", project_handle: "0x995" }));
    expect(changed).toContainEqual(keys.vault);
    expect(changed).toContainEqual(keys.overview);
    expect(affectedKeys(makeEvent({ type: "vault.connected", project_handle: null }))).toContainEqual(keys.vault);
    expect(affectedKeys(makeEvent({ type: "item.status" }))).not.toContainEqual(keys.vault);
    // Below the same key, so that one event refreshes the link and every project's asks.
    expect(keys.projectVault("0x995").slice(0, 1)).toEqual(keys.vault);
  });

  it("refreshes the document cache when a plan document changes", () => {
    expect(affectedKeys(makeEvent({ type: "plan.document" }))).toContainEqual(keys.docAll);
    expect(affectedKeys(makeEvent({ type: "plan.updated" }))).not.toContainEqual(keys.docAll);
  });

  it("refreshes the archive list on project events, and every project when the handle is gone", () => {
    expect(affectedKeys(makeEvent({ type: "project.updated", project_handle: "0x995" }))).toEqual([
      keys.overview,
      keys.project("0x995"),
      keys.archived,
      keys.rounds,
      keys.catchup,
      keys.sendoff,
      keys.heatmap,
      keys.versions,
      keys.board,
    ]);
    expect(affectedKeys(makeEvent({ type: "project.deleted", project_handle: null }))).toEqual([
      keys.overview,
      keys.projectAll,
      keys.archived,
      keys.rounds,
      keys.catchup,
      keys.sendoff,
      keys.heatmap,
      keys.versions,
      keys.board,
    ]);
  });

  it("refreshes what needs the human and the catch-up, and answers on their way", () => {
    expect(affectedKeys(makeEvent({ type: "decision.asked" }))).toEqual(
      expect.arrayContaining([keys.rounds, keys.catchup, keys.decisionAll]),
    );
    expect(affectedKeys(makeEvent({ type: "message.delivered" }))).toContainEqual(keys.decisionAll);
    expect(affectedKeys(makeEvent({ type: "settings.updated", project_handle: null }))).not.toContainEqual(keys.rounds);
  });

  it("refreshes the heatmap when an agent starts or stops working, not for every event", () => {
    expect(affectedKeys(makeEvent({ type: "session.state" }))).toContainEqual(["heatmap"]);
    expect(affectedKeys(makeEvent({ type: "project.renamed" }))).toContainEqual(["heatmap"]);
    expect(affectedKeys(makeEvent({ type: "item.status" }))).not.toContainEqual(["heatmap"]);
  });
  it("refreshes the send-off whenever an agent's outlook can change", () => {
    for (const type of ["session.state", "session.ended", "queue.added", "queue.paused", "decision.asked", "sendoff.sent"]) {
      expect(affectedKeys(makeEvent({ type })), type).toContainEqual(keys.sendoff);
    }
    expect(affectedKeys(makeEvent({ type: "settings.updated", project_handle: null }))).not.toContainEqual(keys.sendoff);
  });

  it("refreshes tokens and requests to be let in when a machine got a token or lost it, and nothing about the work", () => {
    for (const type of ["token.created", "token.revoked"]) {
      expect(affectedKeys(makeEvent({ type, project_handle: null })), type).toEqual([keys.overview, keys.tokens, keys.pairings]);
    }
  });

  it("refreshes browsers and requests to be let in when a browser was signed in or out", () => {
    for (const type of ["browser.signed_in", "browser.signed_out"]) {
      expect(affectedKeys(makeEvent({ type, project_handle: null })), type).toEqual([keys.overview, keys.browsers, keys.pairings]);
    }
  });

  it("refreshes the board across projects when a plan, an item, a decision or a project changes", () => {
    for (const type of ["plan.created", "plan.updated", "item.updated", "items.synced", "decision.asked", "decision.answered", "project.moved"]) {
      expect(affectedKeys(makeEvent({ type })), type).toContainEqual(keys.board);
    }
    for (const type of ["session.activity", "message.queued", "settings.updated", "token.created"]) {
      expect(affectedKeys(makeEvent({ type })), type).not.toContainEqual(keys.board);
    }
  });
});

describe("pushToFeeds", () => {
  const seed = (qc: QueryClient, scope: string, events: AipmEvent[]) => qc.setQueryData(keys.events(scope), events);
  const feed = (qc: QueryClient, scope: string) => qc.getQueryData<AipmEvent[]>(keys.events(scope));

  it("puts the event on top of the all-projects feed and its own project's feed", () => {
    const qc = new QueryClient();
    seed(qc, "*", [makeEvent({ seq: 1 })]);
    seed(qc, "0x995", [makeEvent({ seq: 1 })]);
    seed(qc, "0x7aa", [makeEvent({ seq: 0, project_handle: "0x7aa" })]);

    pushToFeeds(qc, makeEvent({ seq: 2, project_handle: "0x995" }));

    expect(feed(qc, "*")?.map((e) => e.seq)).toEqual([2, 1]);
    expect(feed(qc, "0x995")?.map((e) => e.seq)).toEqual([2, 1]);
    expect(feed(qc, "0x7aa")?.map((e) => e.seq)).toEqual([0]);
  });

  it("leaves a feed that was never loaded alone", () => {
    const qc = new QueryClient();
    pushToFeeds(qc, makeEvent({ seq: 2 }));
    expect(feed(qc, "*")).toBeUndefined();
    expect(feed(qc, "0x995")).toBeUndefined();
  });

  it("ignores an event it already has", () => {
    const qc = new QueryClient();
    seed(qc, "*", [makeEvent({ seq: 2 }), makeEvent({ seq: 1 })]);
    pushToFeeds(qc, makeEvent({ seq: 2 }));
    expect(feed(qc, "*")?.map((e) => e.seq)).toEqual([2, 1]);
  });

  it("caps a feed so a long session does not grow without bound", () => {
    const qc = new QueryClient();
    seed(
      qc,
      "*",
      Array.from({ length: FEED_CAP }, (_, i) => makeEvent({ seq: FEED_CAP - i })),
    );
    pushToFeeds(qc, makeEvent({ seq: FEED_CAP + 1 }));
    const list = feed(qc, "*")!;
    expect(list).toHaveLength(FEED_CAP);
    expect(list[0]!.seq).toBe(FEED_CAP + 1);
    expect(list[list.length - 1]!.seq).toBe(2);
  });
});

describe("isFreshDecision", () => {
  const now = Date.parse("2026-11-19T10:01:00Z");

  it("is true for a decision asked within the last minute", () => {
    expect(isFreshDecision(makeEvent({ type: "decision.asked", ts: "2026-11-19T10:00:30Z" }), now)).toBe(true);
  });

  it("is false for replayed history, other events and bad timestamps", () => {
    expect(isFreshDecision(makeEvent({ type: "decision.asked", ts: "2026-11-19T09:00:00Z" }), now)).toBe(false);
    expect(isFreshDecision(makeEvent({ type: "decision.answered", ts: "2026-11-19T10:00:30Z" }), now)).toBe(false);
    expect(isFreshDecision(makeEvent({ type: "decision.asked", ts: "nope" }), now)).toBe(false);
  });
});

describe("isFreshTodoAnswer", () => {
  const now = Date.parse("2026-11-19T10:01:00Z");
  const answer = { type: "todo.replied", ts: "2026-11-19T10:00:30Z", data: { answers_human: true } };

  it("is true when an agent just answered the human on their todo", () => {
    expect(isFreshTodoAnswer(makeEvent(answer), now)).toBe(true);
  });

  it("is false for the human's own words, replayed history and other events", () => {
    expect(isFreshTodoAnswer(makeEvent({ ...answer, data: { answers_human: false } }), now)).toBe(false);
    expect(isFreshTodoAnswer(makeEvent({ ...answer, ts: "2026-11-19T09:00:00Z" }), now)).toBe(false);
    expect(isFreshTodoAnswer(makeEvent({ ...answer, type: "todo.done" }), now)).toBe(false);
  });
});

describe("isFreshVaultAsk", () => {
  it("is true when a project just asked for access, and not for what came of it or for history", () => {
    const now = Date.parse("2026-11-19T10:01:00Z");
    const asked = { type: "vault.asked", ts: "2026-11-19T10:00:30Z" };
    expect(isFreshVaultAsk(makeEvent(asked), now)).toBe(true);
    // It was refused because nobody has opened the vault: only the human can do that.
    expect(isFreshVaultAsk(makeEvent({ ...asked, type: "vault.shut" }), now)).toBe(true);
    expect(isFreshVaultAsk(makeEvent({ ...asked, type: "vault.opened" }), now)).toBe(false);
    expect(isFreshVaultAsk(makeEvent({ ...asked, type: "vault.changed" }), now)).toBe(false);
    expect(isFreshVaultAsk(makeEvent({ ...asked, ts: "2026-11-19T09:00:00Z" }), now)).toBe(false);
  });
});
