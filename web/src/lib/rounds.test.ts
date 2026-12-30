import { describe, expect, it } from "vitest";
import type { CatchupProject, RoundStop } from "../api/client";
import { makeDecision, makeTodo } from "../test/fixtures";
import { catchupParts, isBack, keyAction, recommendedOption, swipeAction, SWIPE_DISTANCE, todoAnswer } from "./rounds";

function question(over: Partial<RoundStop> = {}): RoundStop {
  const decision = makeDecision();
  return {
    id: `decision:${decision.id}`,
    kind: "question",
    project_handle: decision.project_handle,
    project_name: decision.project_name,
    title: decision.question,
    waiting_seconds: 300,
    url: `/p/${decision.project_handle}/decisions?d=${decision.code}`,
    decision,
    ...over,
  };
}

const idle: RoundStop = {
  id: "idle:claude:s1",
  kind: "idle",
  project_handle: "0x7aa",
  project_name: "search",
  title: "Claude stopped with the plan unfinished",
  waiting_seconds: 900,
  url: "/p/0x7aa",
};

describe("what an answer to a todo sends", () => {
  it("says it in words where an agent has to act on it", () => {
    expect(todoAnswer("go", "")).toEqual({ done: true, reply: "Go ahead." });
    expect(todoAnswer("dont", "It is in use")).toEqual({ done: true, reply: "Don't do it. It is in use" });
    expect(todoAnswer("done", "")).toEqual({ done: true });
    expect(todoAnswer("not_needed", "Covered by T4")).toEqual({ not_needed: true, reply: "Covered by T4" });
    // Sent back for a revised version, with what is missing or without a word.
    expect(todoAnswer("revise", "")).toEqual({ revise: true });
    expect(todoAnswer("revise", "Which registrar?")).toEqual({ revise: true, reply: "Which registrar?" });
    expect(todoAnswer("later", "")).toEqual({ later_days: 7 });
  });
});

describe("a stop that was answered and is listed again under the same id", () => {
  const human = { id: "r1", by: "human", human: true, kind: "reply" as const, text: "Which size?", created_at: "2026-11-19T09:05:00Z" };
  const agent = (id: string) => ({ ...human, id, by: "claude:s1", human: false, text: "The 64 GB one" });
  const listed = (...todos: RoundStop["todos"] & object): RoundStop => ({ ...idle, id: "open:t1", kind: "todo", todos });
  const t = (id: string, ...replies: (typeof human)[]) => makeTodo({ id, owner: "human", replies });

  it("is the human's again when only todos are left that the answer did not go to", () => {
    expect(isBack(listed(t("t2"), t("t3")), listed(t("t1")), null)).toBe(true);
    // Still being sent: some of those answered are in the list yet.
    expect(isBack(listed(t("t2"), t("t3")), listed(t("t1"), t("t3")), null)).toBe(false);
    expect(isBack(listed(t("t1")), listed(t("t1")), null)).toBe(false);
  });

  it("is the human's again when an agent answered on what stayed open", () => {
    expect(isBack(listed(t("t1")), listed(t("t1", human, agent("r2"))), "noted")).toBe(true);
    expect(isBack(listed(t("t1")), listed(t("t1", agent("r2"))), "snoozed")).toBe(true);
    expect(isBack(listed(t("t1")), listed(t("t1", human)), "noted")).toBe(false);
    // Words the human had read, or that crossed with theirs, are no answer.
    expect(isBack(listed(t("t1", agent("r0"))), listed(t("t1", agent("r0"))), "snoozed")).toBe(false);
    expect(isBack(listed(t("t1")), listed(t("t1", agent("r0"))), "noted")).toBe(false);
    // A todo that was closed is not up again for words that came late.
    expect(isBack(listed(t("t1")), listed(t("t1", human, agent("r2"))), null)).toBe(false);
  });

  it("is the human's again when work they sent back comes to review once more", () => {
    const review = (since: string): RoundStop => ({ id: "item:i7", kind: "review", project_handle: "0x995", project_name: "shop", title: "Checkout page", waiting_seconds: 9, url: "/", item_id: "i7", since });
    const then = review("2026-11-19T10:00:00Z");
    expect(isBack(then, review("2026-11-19T10:20:00Z"), null)).toBe(true);
    // Still being sent: it is the same review.
    expect(isBack(then, { ...then, waiting_seconds: 13 }, null)).toBe(false);
  });

  it("is never so for what is neither a todo nor work in review", () => {
    expect(isBack(question(), question(), null)).toBe(false);
    expect(isBack(idle, idle, "noted")).toBe(false);
  });
});

describe("keys in rounds", () => {
  it("chooses an option by its number", () => {
    expect(keyAction("1", question())).toEqual({ type: "choose", option: "drop" });
    expect(keyAction("2", question())).toEqual({ type: "choose", option: "keep" });
  });

  it("ignores a number with no option behind it", () => {
    expect(keyAction("3", question())).toBeNull();
    expect(keyAction("0", question())).toBeNull();
    expect(keyAction("1", idle)).toBeNull();
  });

  it("accepts the agent's recommendation with Enter, when there is one", () => {
    expect(keyAction("Enter", question())).toEqual({ type: "choose", option: "drop" });
    const none = makeDecision({ options: [{ key: "a", label: "A" }, { key: "b", label: "B" }] });
    expect(keyAction("Enter", question({ decision: none }))).toBeNull();
    expect(keyAction("Enter", idle)).toBeNull();
  });

  it("answers a todo with one key", () => {
    for (const kind of ["todo", "todo_answered"] as const) {
      const about: RoundStop = { ...idle, id: "todo:t7", kind, todos: [makeTodo({ id: "t7", code: "T7" })] };
      expect(keyAction("1", about)).toEqual({ type: "todo", how: "go" });
      expect(keyAction("2", about)).toEqual({ type: "todo", how: "dont" });
      expect(keyAction("d", about)).toEqual({ type: "todo", how: "done" });
      expect(keyAction("s", about)).toEqual({ type: "todo", how: "later" });
      expect(keyAction("X", about)).toEqual({ type: "todo", how: "not_needed" });
      // An agent's todo can be sent back; the human's own is nobody else's to reword.
      expect(keyAction("v", about)).toEqual({ type: "todo", how: "revise" });
      expect(keyAction("v", { ...about, todos: [makeTodo({ id: "t7", code: "T7", created_by: "human" })] })).toBeNull();
      // Not R: that key starts the rounds from Home, and pressed twice it would send the first todo back.
      expect(keyAction("r", about)).toBeNull();
      expect(keyAction("n", about)).toEqual({ type: "note" });
      for (const key of ["3", "c", "Enter"]) expect(keyAction(key, about)).toBeNull();
    }
    expect(keyAction("d", question())).toBeNull();
    for (const key of ["1", "x", "s", "d", "r", "v"]) expect(keyAction(key, idle)).toBeNull();
  });

  it("maps the other keys, in either case", () => {
    expect(keyAction("n", question())).toEqual({ type: "note" });
    expect(keyAction("N", idle)).toEqual({ type: "note" });
    expect(keyAction("s", question())).toEqual({ type: "snooze" });
    expect(keyAction("ArrowRight", question())).toEqual({ type: "skip" });
    expect(keyAction("ArrowLeft", question())).toEqual({ type: "back" });
    expect(keyAction("Escape", idle)).toEqual({ type: "leave" });
    expect(keyAction("z", question())).toEqual({ type: "undo" });
    expect(keyAction("q", question())).toBeNull();
  });

  it("closes a question with C or X, and nothing else", () => {
    expect(keyAction("c", question())).toEqual({ type: "dismiss", reason: "in_chat" });
    expect(keyAction("X", question())).toEqual({ type: "dismiss", reason: "not_needed" });
    expect(keyAction("c", idle)).toBeNull();
    expect(keyAction("x", idle)).toBeNull();
  });

  it("only snoozes questions", () => {
    expect(keyAction("s", idle)).toBeNull();
  });

  it("offers no note when the question takes none", () => {
    const fixed = makeDecision({ allow_text: false });
    expect(keyAction("n", question({ decision: fixed }))).toBeNull();
  });
});

describe("swipes in rounds", () => {
  it("accepts the recommendation on a swipe to the right", () => {
    expect(swipeAction(SWIPE_DISTANCE + 1, question())).toEqual({ type: "choose", option: "drop" });
  });

  it("skips on a swipe to the left", () => {
    expect(swipeAction(-SWIPE_DISTANCE - 1, question())).toEqual({ type: "skip" });
    expect(swipeAction(-SWIPE_DISTANCE - 1, idle)).toEqual({ type: "skip" });
  });

  it("does nothing on a short drag, or to the right when nothing is recommended", () => {
    expect(swipeAction(20, question())).toBeNull();
    expect(swipeAction(-20, question())).toBeNull();
    expect(swipeAction(SWIPE_DISTANCE + 50, idle)).toBeNull();
  });
});

describe("the recommended option", () => {
  it("is the one the agent marked", () => {
    expect(recommendedOption(makeDecision())?.key).toBe("drop");
    expect(recommendedOption(makeDecision({ options: [] }))).toBeUndefined();
  });
});

describe("catch-up wording", () => {
  const base: CatchupProject = {
    handle: "0x995",
    name: "payments-api",
    attention: "working",
    events: 6,
    modules_done: [],
    phases_done: 0,
    worked_seconds: 0,
    waited_seconds: 0,
    questions_asked: 0,
    questions_open: 0,
    auto_answered: [],
  };

  it("names what the human's standing answer answered, question first with its code", () => {
    const parts = catchupParts({ ...base, auto_answered: [{ code: "D3", question: "Keep the v1 webhooks?", answer: "Drop v1" }] });
    expect(parts).toContain("your standing answer took Drop v1 for Keep the v1 webhooks? (D3)");
  });

  it("names finished modules by title with the ref beside it", () => {
    const parts = catchupParts({ ...base, modules_done: [{ path: "M1", title: "Schema changes" }, { path: "M2", title: "Refund flow" }] });
    expect(parts[0]).toBe("Finished Schema changes (M1) and Refund flow (M2)");
  });

  it("counts phases, time worked and time waiting on you", () => {
    const parts = catchupParts({ ...base, phases_done: 3, worked_seconds: 3000, waited_seconds: 900 });
    expect(parts).toEqual(["3 phases done", "worked 50m", "waited on you 15m"]);
  });

  it("says how many questions were asked and how many are still open", () => {
    expect(catchupParts({ ...base, questions_asked: 2, questions_open: 1 })).toEqual(["asked 2 questions, 1 still open"]);
    // None open may mean answered or withdrawn by the agent; the line must not claim either.
    expect(catchupParts({ ...base, questions_asked: 1, questions_open: 0 })).toEqual(["asked 1 question, none still open"]);
    expect(catchupParts({ ...base, phases_done: 1 })).toEqual(["1 phase done"]);
  });

  it("falls back to the number of updates when nothing else can be said", () => {
    expect(catchupParts(base)).toEqual(["6 updates"]);
    expect(catchupParts({ ...base, events: 1 })).toEqual(["1 update"]);
  });
});
