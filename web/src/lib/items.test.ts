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
  itemUrl,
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
