import { describe, expect, it } from "vitest";
import type { Item } from "../api/client";
import { makeItem } from "../test/fixtures";
import { filterCounts, filterItems, parseStatusFilter, STATUS_FILTERS, type FilteredItem } from "./statusFilter";

const phase = (parent: string, ref: string, status: Item["status"], over: Partial<Item> = {}) =>
  makeItem({ ref, path: `${parent}/${ref}`, depth: 2, status, ...over });

const items: Item[] = [
  makeItem({ ref: "M1", status: "done", children: [phase("M1", "P1", "done"), phase("M1", "P2", "done")] }),
  makeItem({
    ref: "M2",
    status: "in_progress",
    children: [phase("M2", "P1", "done"), phase("M2", "P2", "in_progress"), phase("M2", "P3", "todo")],
  }),
  makeItem({ ref: "M3", status: "waiting_decision", open_decisions: ["D1"] }),
  makeItem({ ref: "M4", status: "todo" }),
  makeItem({ ref: "M5", status: "blocked", children: [phase("M5", "P1", "todo")] }),
  makeItem({ ref: "M6", status: "skipped" }),
  makeItem({ ref: "M7", status: "review" }),
];

/** "M2[P2,P3]" style outline of a filtered tree; a leading ~ marks a row kept only as context. */
const outline = (list: FilteredItem[]): string =>
  list
    .map((it) => `${it.context ? "~" : ""}${it.ref}${it.children.length ? `[${outline(it.children)}]` : ""}`)
    .join(",");

describe("status filters", () => {
  it("offers plain-language filters, starting with everything", () => {
    expect(STATUS_FILTERS.map((f) => [f.key, f.label])).toEqual([
      ["all", "All"],
      ["open", "Not done"],
      ["attention", "Needs attention"],
      ["working", "Working"],
      ["todo", "Not started"],
      ["done", "Done"],
    ]);
  });

  it("reads the filter from a link and falls back to everything", () => {
    expect(parseStatusFilter("open")).toBe("open");
    expect(parseStatusFilter("DONE")).toBe("done");
    expect(parseStatusFilter(null)).toBe("all");
    expect(parseStatusFilter("nonsense")).toBe("all");
  });

  it("leaves the tree alone when showing everything", () => {
    expect(filterItems(items, "all")).toBe(items);
  });

  it("Not done hides finished and skipped work, including finished phases of an unfinished module", () => {
    expect(outline(filterItems(items, "open"))).toBe("M2[P2,P3],M3,M4,M5[P1],M7");
  });

  it("Needs attention shows what waits on the human, is blocked or in review", () => {
    expect(outline(filterItems(items, "attention"))).toBe("M3,M5,M7");
  });

  it("New shows what the server says is new, and its module for the context", () => {
    const isNew = (it: Item) => it.path === "M2/P3" || it.path === "M4";
    expect(outline(filterItems(items, "new", isNew))).toBe("~M2[P3],M4");
    expect(filterCounts(items, isNew).new).toBe(2);
    expect(parseStatusFilter("new")).toBe("new");
  });

  it("an item with an open decision needs attention whatever its status", () => {
    const withGate = [makeItem({ ref: "M9", status: "in_progress", open_decisions: ["D2"] })];
    expect(outline(filterItems(withGate, "attention"))).toBe("M9");
  });

  it("Working shows what is in progress", () => {
    expect(outline(filterItems(items, "working"))).toBe("M2[P2]");
  });

  it("keeps a module as context when only something below it matches", () => {
    expect(outline(filterItems(items, "todo"))).toBe("~M2[P3],M4,~M5[P1]");
    expect(outline(filterItems(items, "done"))).toBe("M1[P1,P2],~M2[P1],M6");
  });

  it("remembers how many phases a module really has while some are hidden", () => {
    const m2 = filterItems(items, "open").find((it) => it.ref === "M2")!;
    expect(m2.kids).toEqual({ done: 1, total: 3 });
    expect(m2.hiddenChildren).toBe(1);
    const m4 = filterItems(items, "open").find((it) => it.ref === "M4")!;
    expect(m4.hiddenChildren).toBe(0);
  });

  it("counts the modules each filter would show", () => {
    expect(filterCounts(items)).toEqual({ all: 7, new: 0, open: 5, attention: 3, working: 1, todo: 3, done: 3 });
  });
});
