import { describe, expect, it } from "vitest";
import {
  agentLabel,
  ATTENTION,
  isWaiting,
  ITEM_STATUS,
  mechanismLabel,
  PLAN_STATUS,
  SESSION_STATE,
  sessionIdLabel,
  sessionLabel,
  statusWords,
} from "./status";

describe("status labels are plain words", () => {
  it("names every item status", () => {
    expect(Object.fromEntries(Object.entries(ITEM_STATUS).map(([k, v]) => [k, v.label]))).toEqual({
      // Not "todo": that is the word for an entry on the todo list.
      todo: "not started",
      in_progress: "working",
      waiting_decision: "waiting on you",
      blocked: "blocked",
      review: "review",
      done: "done",
      skipped: "skipped",
    });
  });

  it("uses amber for what needs the human and nothing else", () => {
    const amber = [
      ...Object.entries(ITEM_STATUS),
      ...Object.entries(ATTENTION),
      ...Object.entries(SESSION_STATE),
      ...Object.entries(PLAN_STATUS),
    ]
      .filter(([, meta]) => meta.tone === "warn")
      .map(([key]) => key);
    expect(amber.sort()).toEqual(["attention", "needs_you", "waiting_decision"]);
  });

  it("pulses only while an agent is working", () => {
    expect(ITEM_STATUS.in_progress.pulse).toBe(true);
    expect(ATTENTION.working.pulse).toBe(true);
    expect(SESSION_STATE.working.pulse).toBe(true);
    expect(ITEM_STATUS.done.pulse).toBeUndefined();
    expect(ATTENTION.needs_you.pulse).toBeUndefined();
  });

  it("names project and session states", () => {
    expect(ATTENTION.needs_you.label).toBe("needs you");
    expect(ATTENTION.offline.label).toBe("agent offline");
    expect(ATTENTION.empty.label).toBe("no plan yet");
    expect(SESSION_STATE.attention.label).toBe("waiting in terminal");
  });

  it("counts waiting on a decision and blocked as waiting time", () => {
    expect(isWaiting("waiting_decision")).toBe(true);
    expect(isWaiting("blocked")).toBe(true);
    expect(isWaiting("in_progress")).toBe(false);
    expect(isWaiting("review")).toBe(false);
  });
});

describe("session and mechanism names", () => {
  it("labels agents and keeps enough of the id to tell sessions apart", () => {
    expect(agentLabel("claude")).toBe("Claude");
    expect(agentLabel("codex")).toBe("Codex");
    expect(agentLabel("antigravity")).toBe("Antigravity");
    expect(agentLabel("other")).toBe("other");
    expect(sessionIdLabel("antigravity:57b2e819-97fc-4c35")).toBe("Antigravity 57b2e819");
    expect(sessionLabel({ agent: "claude", native_id: "3f9a1c2e-aaaa-bbbb" })).toBe("Claude 3f9a1c2e");
    expect(sessionIdLabel("codex:0199a213-81c0")).toBe("Codex 0199a213");
  });

  it("names the human and the system", () => {
    expect(sessionIdLabel("human")).toBe("you");
    expect(sessionIdLabel("system")).toBe("AIPM");
    expect(sessionIdLabel(null)).toBe("");
  });

  it("puts delivery mechanisms in plain words and falls back to the raw name", () => {
    expect(mechanismLabel("stop_gate")).toBe("turn-end gate");
    expect(mechanismLabel("waiter")).toBe("idle wake");
    expect(mechanismLabel("pull")).toBe("inbox check");
    expect(mechanismLabel("idle-wake")).toBe("idle wake");
    expect(mechanismLabel("mid-turn")).toBe("during the turn");
    expect(mechanismLabel("session-start")).toBe("session start");
    expect(mechanismLabel("codex-queue")).toBe("Codex queue");
    expect(mechanismLabel("stop-gate (repeat)")).toBe("turn-end gate, repeated");
    expect(mechanismLabel("carrier_pigeon")).toBe("carrier pigeon");
    expect(mechanismLabel(undefined)).toBe("");
  });
});

describe("statusWords", () => {
  it("turns the status strings the resolver returns into plain words", () => {
    expect(statusWords("todo")).toBe("not started");
    expect(statusWords("in_progress")).toBe("working");
    expect(statusWords("waiting_decision")).toBe("waiting on you");
    expect(statusWords("needs_you")).toBe("needs you");
    expect(statusWords("planned")).toBe("planned");
    expect(statusWords("open")).toBe("waiting on you");
    expect(statusWords("answered")).toBe("answered");
  });

  it("never shows an underscore for a status it does not know", () => {
    expect(statusWords("half_baked")).toBe("half baked");
  });
});
