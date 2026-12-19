import { describe, expect, it } from "vitest";
import type { ItemStatus } from "../api/client";
import { makeDecision, makeDetail, makeItem, makePlan, makeProject } from "../test/fixtures";
import {
  ancestorPaths,
  childProgress,
  decisionsByItem,
  findByPath,
  flatten,
  hasLiveWork,
  isHere,
  itemReference,
  itemUrl,
  referenceText,
  pickPlan,
} from "./items";

const phase = (ref: string, status: ItemStatus) => makeItem({ ref, path: `M6/${ref}`, depth: 2, status });

const module6 = makeItem({
  ref: "M6",
  status: "in_progress",
  children: [phase("P1", "done"), phase("P2", "in_progress"), phase("P3", "todo"), phase("P4", "skipped")],
});

describe("item tree helpers", () => {
  it("flattens depth first and finds by path", () => {
    expect(flatten([module6]).map((i) => i.path)).toEqual(["M6", "M6/P1", "M6/P2", "M6/P3", "M6/P4"]);
    expect(findByPath([module6], "M6/P2")?.ref).toBe("P2");
    expect(findByPath([module6], "M9")).toBeUndefined();
  });

  it("lists the ancestors of a path", () => {
    expect(ancestorPaths("M20/P8/S1")).toEqual(["M20", "M20/P8"]);
    expect(ancestorPaths("M20")).toEqual([]);
  });

  it("counts done children and leaves skipped ones out of the total", () => {
    expect(childProgress(module6)).toEqual({ done: 1, total: 3 });
  });

  it("marks the deepest in-progress item as where the agent is", () => {
    expect(isHere(module6)).toBe(false);
    expect(isHere(module6.children[1]!)).toBe(true);
    expect(isHere(makeItem({ status: "in_progress" }))).toBe(true);
    expect(isHere(makeItem({ status: "done" }))).toBe(false);
  });

  it("opens branches that are in motion, stuck or gated", () => {
    expect(hasLiveWork(module6)).toBe(true);
    expect(hasLiveWork(makeItem({ status: "todo", children: [makeItem({ ref: "P1", status: "todo" })] }))).toBe(false);
    expect(hasLiveWork(makeItem({ status: "done" }))).toBe(false);
    expect(hasLiveWork(makeItem({ status: "todo", open_decisions: ["D4"] }))).toBe(true);
    expect(hasLiveWork(makeItem({ status: "todo", children: [makeItem({ ref: "P1", status: "blocked" })] }))).toBe(true);
  });

  it("groups decisions by the item they block", () => {
    const map = decisionsByItem([
      makeDecision({ id: "a", item_id: "x" }),
      makeDecision({ id: "b", item_id: "x" }),
      makeDecision({ id: "c", item_id: null }),
    ]);
    expect(map.get("x")?.map((d) => d.id)).toEqual(["a", "b"]);
    expect(map.size).toBe(1);
  });

  it("links to an item on its roadmap", () => {
    expect(itemUrl("0x995", "M20/P8", "PL1")).toBe("/p/0x995?plan=PL1&item=M20%2FP8");
    expect(itemUrl("0x995", "M20")).toBe("/p/0x995?item=M20");
  });
});

describe("pickPlan", () => {
  const active = makePlan({ id: "plan1", code: "PL1", items: [module6] });
  const other = makePlan({ id: "plan2", code: "PL2", status: "planned", items: [makeItem({ ref: "X1" })] });
  const finished = makePlan({ id: "plan0", code: "PL0", status: "done" });
  const detail = makeDetail({ plans: [finished, active, other] });

  it("uses the active plan by default", () => {
    expect(pickPlan(detail, null, null)?.code).toBe("PL1");
  });

  it("honours ?plan= by code (any case) or id", () => {
    expect(pickPlan(detail, "pl2", null)?.code).toBe("PL2");
    expect(pickPlan(detail, "plan0", null)?.code).toBe("PL0");
  });

  it("falls back to the active plan for an unknown ?plan=", () => {
    expect(pickPlan(detail, "PL9", null)?.code).toBe("PL1");
  });

  it("finds the plan that holds ?item= when it is not the active one", () => {
    expect(pickPlan(detail, null, "X1")?.code).toBe("PL2");
    expect(pickPlan(detail, null, "M6/P2")?.code).toBe("PL1");
  });

  it("without an active plan shows the newest unfinished one, else the last", () => {
    const noActive = makeDetail({ project: makeProject({ active_plan: null }), plans: [finished, other] });
    expect(pickPlan(noActive, null, null)?.code).toBe("PL2");
    const allDone = makeDetail({ project: makeProject({ active_plan: null }), plans: [finished] });
    expect(pickPlan(allDone, null, null)?.code).toBe("PL0");
    expect(pickPlan(makeDetail({ plans: [] }), null, null)).toBeUndefined();
  });
});

describe("a reference to name an item in the chat", () => {
  const step = makeItem({ ref: "S1", path: "M6/P2/S1", depth: 3, title: "Write the test" });
  const tree = [
    makeItem({
      ref: "M6",
      title: "Webhook handlers",
      children: [makeItem({ ref: "P2", path: "M6/P2", depth: 2, title: "Retry logic", children: [step] })],
    }),
  ];

  it("names the item by title and ref, inside its parents, with the address that finds it", () => {
    expect(itemReference(tree, tree[0], "0x995", "PL1")).toBe("Webhook handlers (M6), AIPM 0x995/PL1/M6");
    expect(itemReference(tree, tree[0].children[0], "0x995", "PL1")).toBe(
      "Retry logic (P2) of Webhook handlers (M6), AIPM 0x995/PL1/M6/P2",
    );
    expect(itemReference(tree, step, "0x995", "PL3")).toBe(
      "Write the test (S1) of Retry logic (P2) of Webhook handlers (M6), AIPM 0x995/PL3/M6/P2/S1",
    );
  });

  it("leaves out characters nobody sees, so the human pastes only what they read", () => {
    // Bidi overrides, zero-width spaces, tag characters and line breaks in an agent's title.
    const sneaky = makeItem({ ref: "M7", title: "Retry\u200B logic\u202E\u{E0069}\u{E0067}\nnow" });
    const ref = itemReference([sneaky], sneaky, "0x995", "PL1");
    expect(ref).toBe("Retry logic now (M7), AIPM 0x995/PL1/M7");
    // Joiners that make up emoji and some scripts stay.
    const emoji = makeItem({ ref: "M8", title: "Dev setup \u{1F469}\u200D\u{1F4BB}" });
    expect(itemReference([emoji], emoji, "0x995", "PL1")).toBe("Dev setup \u{1F469}\u200D\u{1F4BB} (M8), AIPM 0x995/PL1/M8");
  });

  it("is built the same way from names alone, as the palette has them", () => {
    expect(referenceText([{ title: "Retry logic", ref: "P2" }, { title: "Webhook handlers", ref: "M6" }], "0x995", "PL1", "M6/P2")).toBe(
      itemReference(tree, tree[0]!.children[0]!, "0x995", "PL1"),
    );
    expect(referenceText([{ title: "Retry\u202E logic", ref: "P2" }], "0x995", "PL1", "M6/P2")).toBe("Retry logic (P2), AIPM 0x995/PL1/M6/P2");
  });

  it("leaves out a parent it cannot find, and keeps the address whole", () => {
    expect(itemReference([], step, "0x995", "PL1")).toBe("Write the test (S1), AIPM 0x995/PL1/M6/P2/S1");
  });
});
