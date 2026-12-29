import { describe, expect, it } from "vitest";
import { makeTodo } from "../test/fixtures";
import { filterOf, filterParams, isFiltering, matchesFilter, NO_FILTER, ownersOf, sortTodos, type TodoFilter } from "./todoFilter";

const NOW = Date.parse("2026-11-19T12:00:00Z");
const only = (over: Partial<TodoFilter>): TodoFilter => ({ ...NO_FILTER, ...over });

const key = makeTodo({ id: "a", code: "T1", title: "Rotate the API key", owner: "human", due_at: "2026-11-10T00:00:00Z", created_at: "2026-11-01T09:00:00Z" });
const tests = makeTodo({
  id: "b", code: "T12", title: "Write the migration tests", notes: "Cover the **backfill** of orders", metadata: { file: "db/migrate.go", priority: "high" },
  item_path: "M1/P2", item_title: "Backfill", created_at: "2026-11-05T09:00:00Z",
});
const deps = makeTodo({ id: "c", code: "T3", title: "Update the dependencies", recurrence: { every: 1, unit: "week" }, due_at: "2026-11-25T00:00:00Z", done_at: "2026-11-18T00:00:00Z", created_at: "2026-10-01T09:00:00Z" });
const later = makeTodo({ id: "d", code: "T4", title: "Call the bank", owner: "human", later_until: "2026-11-25T00:00:00Z", due_at: "2026-12-24T00:00:00Z", created_at: "2026-11-18T09:00:00Z" });
const asked = makeTodo({
  id: "e", code: "T5", title: "Order a larger machine", owner: "human", metadata: { file: "docs/guide.md" }, created_at: "2026-11-17T09:00:00Z",
  replies: [
    { id: "r1", by: "human", human: true, kind: "reply", text: "Which size?", created_at: "2026-11-19T09:05:00Z" },
    { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: "2026-11-19T09:10:00Z" },
  ],
});
const ops = makeTodo({ id: "f", code: "T6", title: "Renew the certificate", owner: "ops", created_at: "2026-11-02T09:00:00Z" });
const all = [key, tests, deps, later, asked, ops];
const ids = (f: TodoFilter) => all.filter((t) => matchesFilter(t, f, NOW)).map((t) => t.code);

describe("which todos a filter shows", () => {
  it("shows every one when nothing is chosen", () => {
    expect(isFiltering(NO_FILTER)).toBe(false);
    expect(ids(NO_FILTER)).toEqual(["T1", "T12", "T3", "T4", "T5", "T6"]);
  });

  it("finds words in the title, the code, the details, the metadata and the item, whatever their case", () => {
    expect(ids(only({ q: "API" }))).toEqual(["T1"]);
    expect(ids(only({ q: "t12" }))).toEqual(["T12"]);
    expect(ids(only({ q: "backfill orders" }))).toEqual(["T12"]); // every word, in any of them
    expect(ids(only({ q: "migrate.go" }))).toEqual(["T12"]);
    expect(ids(only({ q: "priority high" }))).toEqual(["T12"]);
    expect(ids(only({ q: "M1/P2" }))).toEqual(["T12"]);
    expect(ids(only({ q: "64 gb" }))).toEqual(["T5"]); // what was said about it
    expect(ids(only({ q: "the  " }))).toEqual(["T1", "T12", "T3", "T4", "T5", "T6"]);
    expect(ids(only({ q: "nothing-like-it" }))).toEqual([]);
    // A code is a whole word: T1 is not T12.
    expect(ids(only({ q: "T1" }))).toEqual(["T1"]);
  });

  it("shows those for one owner", () => {
    expect(ids(only({ owner: "human" }))).toEqual(["T1", "T4", "T5"]);
    expect(ids(only({ owner: "ops" }))).toEqual(["T6"]);
    expect(ownersOf(all)).toEqual(["human", "ai", "ops"]);
  });

  it("shows what is late, has a day, was put off, was answered by an agent, or comes back", () => {
    expect(ids(only({ show: "late" }))).toEqual(["T1"]);
    expect(ids(only({ show: "due" }))).toEqual(["T1", "T3", "T4"]);
    expect(ids(only({ show: "later" }))).toEqual(["T4"]);
    expect(ids(only({ show: "answered" }))).toEqual(["T5"]);
    expect(ids(only({ show: "recurring" }))).toEqual(["T3"]);
  });

  it("shows those with one value of the metadata", () => {
    expect(ids(only({ meta: "file=docs/guide.md" }))).toEqual(["T5"]);
    expect(ids(only({ meta: "file=docs" }))).toEqual([]); // the whole value
    expect(ids(only({ meta: "priority=high" }))).toEqual(["T12"]);
  });

  it("needs all of what is chosen at once", () => {
    expect(ids(only({ owner: "human", q: "the" }))).toEqual(["T1", "T4", "T5"]); // T5 in what was said about it
    expect(ids(only({ owner: "human", q: "the bank" }))).toEqual(["T4"]);
    expect(ids(only({ owner: "human", show: "late", q: "bank" }))).toEqual([]);
    expect(isFiltering(only({ q: "  " }))).toBe(false);
    expect(isFiltering(only({ order: "newest" }))).toBe(false); // an order hides nothing
    expect(isFiltering(only({ meta: "file=x" }))).toBe(true);
  });
});

describe("the order of todos", () => {
  const codes = (order: TodoFilter["order"]) => sortTodos(all, order).map((t) => t.code);
  it("leaves them as they come, or puts the oldest, the newest or what is due first", () => {
    expect(codes("")).toEqual(["T1", "T12", "T3", "T4", "T5", "T6"]);
    expect(codes("oldest")).toEqual(["T3", "T1", "T6", "T12", "T5", "T4"]);
    expect(codes("newest")).toEqual(["T4", "T5", "T12", "T6", "T1", "T3"]);
    // What has no day comes after what has one, in the order it came.
    expect(codes("due")).toEqual(["T1", "T3", "T4", "T12", "T5", "T6"]);
    expect(all.map((t) => t.code)).toEqual(["T1", "T12", "T3", "T4", "T5", "T6"]); // the list itself is left alone
  });
});

describe("a filter in the address", () => {
  it("is read from it and written into it, with nothing for what is not chosen", () => {
    const f = filterOf(new URLSearchParams("q=api+key&for=human&show=late&meta=file%3Ddb%2Fmigrate.go&order=due&list=all"));
    expect(f).toEqual({ q: "api key", owner: "human", show: "late", meta: "file=db/migrate.go", order: "due", list: "all" });
    expect(filterParams(f).toString()).toBe("q=api+key&for=human&show=late&meta=file%3Ddb%2Fmigrate.go&order=due&list=all");
    expect(filterParams(NO_FILTER).toString()).toBe("");
    // What it does not know is as if it was not there.
    expect(filterOf(new URLSearchParams("show=everything&order=sideways&list=none&plan=PL2"))).toEqual(NO_FILTER);
  });

  it("keeps what else stands in the address", () => {
    const next = filterParams(only({ q: "bank" }), new URLSearchParams("plan=PL2&q=old&for=ai"));
    expect(next.toString()).toBe("plan=PL2&q=bank");
  });
});
