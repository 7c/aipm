import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Overview, ProjectDetail, Todo } from "../api/client";
import { makeTodo } from "../test/fixtures";
import { routes } from "../router";
import { makeDetail, makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient } from "../test/harness";

const weekly = { every: 1, unit: "week" } as const;
const todos: Todo[] = [
  makeTodo({ id: "t1", code: "T1", title: "Rotate the API key", owner: "human", created_by: "human", due_at: "2020-01-01T00:00:00Z" }),
  makeTodo({ id: "t2", code: "T2", title: "Write the migration tests", metadata: { file: "db/migrate.go", priority: "high" }, notes: "Cover the **backfill**", item_path: "M1/P2", item_title: "Backfill customers" }),
  makeTodo({ id: "t3", code: "T3", title: "Update the dependencies", recurrence: weekly, due_at: "2020-01-01T00:00:00Z" }),
  makeTodo({ id: "t4", code: "T4", title: "Rebuild the search index", owner: "system" }),
  makeTodo({ id: "t5", code: "T5", title: "Review the invoices", owner: "human", state: "resting", recurrence: { every: 1, unit: "month" }, done_at: "2026-11-01T00:00:00Z", due_at: "2099-01-01T00:00:00Z", done_count: 3 }),
  makeTodo({ id: "t6", code: "T6", title: "Tag the release", state: "done", done_at: "2026-11-18T00:00:00Z", done_by: "claude:3f9a1c2e-0000", done_count: 1 }),
];

const project = makeProject({ todos_open: 4, todos_human: 1 });
const detail: ProjectDetail = makeDetail({ project, todos });
const overview: Overview = { projects: [project], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };

function open(extra: Parameters<typeof mockApi>[0] = {}, data: ProjectDetail = detail) {
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/projects/0x995": { json: data },
    "POST /api/v1/projects/0x995/todos": { status: 201, json: makeTodo({ id: "t9", code: "T9", title: "new" }) },
    ...extra,
  });
  const router = createMemoryRouter(routes, { initialEntries: ["/p/0x995/todos"] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}

const row = (code: string) => screen.getByTestId(`todo-${code}`);
const sent = (calls: ReturnType<typeof mockApi>, method: string) => calls.filter((c) => c.method === method && c.path.includes("todos")).at(-1);

// A list long enough to be narrowed down: the six above, and six more.
const many: Todo[] = [
  ...todos,
  makeTodo({ id: "t10", code: "T10", title: "Call the bank about the card", owner: "human", metadata: { file: "notes/bank.md" }, created_at: "2026-11-10T09:00:00Z" }),
  makeTodo({ id: "t11", code: "T11", title: "Check the supplier login", owner: "human", metadata: { file: "notes/suppliers.md" }, created_at: "2026-11-12T09:00:00Z", later_until: "2099-01-01T00:00:00Z" }),
  makeTodo({ id: "t12", code: "T12", title: "Sort the old statistics", owner: "human", metadata: { file: "notes/suppliers.md" }, created_at: "2026-11-11T09:00:00Z" }),
  makeTodo({ id: "t13", code: "T13", title: "Add the second DNS provider", metadata: { file: "notes/dns.md" } }),
  makeTodo({ id: "t14", code: "T14", title: "Renew the certificate", owner: "ops" }),
  makeTodo({ id: "t15", code: "T15", title: "Archive the old bank exports", state: "done", done_at: "2026-11-18T00:00:00Z", done_by: "claude:3f9a1c2e-0000", done_count: 1 }),
];

function openMany(at = "/p/0x995/todos") {
  const calls = mockApi({ "GET /api/v1/overview": { json: overview }, "GET /api/v1/projects/0x995": { json: makeDetail({ project, todos: many }) } });
  const router = createMemoryRouter(routes, { initialEntries: [at] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}

const shownCodes = () => screen.queryAllByTestId(/^todo-T\d+$/).map((r) => r.getAttribute("data-testid")!.slice(5));

describe("a long list of todos", () => {
  it("has nothing to narrow it down while it is short", async () => {
    open();
    await screen.findByTestId("todos-page");
    expect(screen.queryByTestId("todo-filters")).toBeNull();
  });

  it("is narrowed down by words, says how many it shows, and keeps that in the address", async () => {
    const { user, router } = openMany();
    await screen.findByTestId("todos-page");
    expect(screen.queryByTestId("todo-filter-count")).toBeNull();
    const search = screen.getByTestId("todo-search");
    await user.type(search, "bank");
    await waitFor(() => expect(shownCodes()).toEqual(["T10"]));
    expect(document.activeElement).toBe(screen.getByTestId("todo-search")); // typing goes on where it was
    expect(screen.getByTestId("todo-filter-count").textContent).toContain("1 of 10");
    expect(router.state.location.search).toBe("?q=bank");
    // The tabs count what they would show: one that is finished has the word too.
    expect(screen.getByTestId("todo-filter-all").textContent).toContain("2");
    await user.click(screen.getByTestId("todo-filter-all"));
    await waitFor(() => expect(shownCodes()).toEqual(["T10", "T15"]));
    expect(router.state.location.search).toBe("?q=bank&list=all");
    await user.click(screen.getByTestId("todo-filters-clear"));
    await waitFor(() => expect(shownCodes().length).toBe(12));
    expect((screen.getByTestId("todo-search") as HTMLInputElement).value).toBe("");
    expect(router.state.location.search).toBe("?list=all"); // which list is no filter: it stays
  });

  it("shows those for one owner, or only what is late or put off", async () => {
    const { user, router } = openMany();
    await screen.findByTestId("todos-page");
    await user.click(screen.getByTestId("todo-filter-for"));
    await user.click(await screen.findByTestId("todo-filter-for-option-human"));
    await waitFor(() => expect(screen.getAllByTestId("todo-section").map((s) => s.getAttribute("data-owner"))).toEqual(["human"]));
    expect(shownCodes()).toEqual(["T1", "T10", "T11", "T12", "T5"]); // and its chore that rests
    expect(router.state.location.search).toBe("?for=human");
    await user.click(screen.getByTestId("todo-filter-show"));
    await user.click(await screen.findByTestId("todo-filter-show-option-later"));
    await waitFor(() => expect(shownCodes()).toEqual(["T11"]));
    expect(screen.getByTestId("todo-filter-count").textContent).toContain("1 of 10");
    await user.click(screen.getByTestId("todo-filter-show"));
    await user.click(await screen.findByTestId("todo-filter-show-option-late"));
    await waitFor(() => expect(shownCodes()).toEqual(["T1"]));
  });

  it("shows the todos with one value of the metadata after a click on it", async () => {
    const { user, router } = openMany();
    await screen.findByTestId("todos-page");
    await user.click(within(row("T12")).getByRole("button", { name: "Only todos with file notes/suppliers.md" }));
    await waitFor(() => expect(shownCodes()).toEqual(["T11", "T12"]));
    expect(router.state.location.search).toBe("?meta=file%3Dnotes%2Fsuppliers.md");
    const chip = screen.getByTestId("todo-filter-meta");
    expect(chip.textContent).toContain("file notes/suppliers.md");
    await user.click(within(chip).getByRole("button", { name: "Show todos with any file again" }));
    await waitFor(() => expect(shownCodes().length).toBe(10));
    expect(router.state.location.search).toBe("");
  });

  it("puts the oldest or the newest first, without hiding anything", async () => {
    const { user } = openMany();
    await screen.findByTestId("todos-page");
    await user.click(screen.getByTestId("todo-filter-order"));
    await user.click(await screen.findByTestId("todo-filter-order-option-oldest"));
    const mine = () => within(screen.getAllByTestId("todo-section")[0]!).getAllByTestId(/^todo-T\d+$/).map((r) => r.getAttribute("data-testid")!.slice(5));
    await waitFor(() => expect(mine()).toEqual(["T10", "T12", "T11", "T1"]));
    expect(screen.queryByTestId("todo-filter-count")).toBeNull();
  });

  it("says when nothing matches, which is not the same as nothing to do, and keeps the way out", async () => {
    const { user } = openMany("/p/0x995/todos?q=xylophone");
    await screen.findByTestId("todos-page");
    expect((screen.getByTestId("todo-search") as HTMLInputElement).value).toBe("xylophone"); // the address is the filter
    const none = screen.getByTestId("todos-no-match");
    expect(none.textContent).toContain("No todo matches");
    expect(screen.queryByTestId("todos-all-done")).toBeNull();
    expect(shownCodes()).toEqual([]);
    await user.click(within(none).getByRole("button", { name: "Show all of them" }));
    await waitFor(() => expect(shownCodes().length).toBe(10));
  });

  it("folds a section away and brings it back", async () => {
    const { user } = openMany();
    await screen.findByTestId("todos-page");
    const fold = within(screen.getAllByTestId("todo-section")[0]!).getByTestId("todo-section-fold");
    expect(fold.getAttribute("aria-expanded")).toBe("true");
    await user.click(fold);
    expect(fold.getAttribute("aria-expanded")).toBe("false");
    expect(shownCodes()).not.toContain("T1");
    expect(shownCodes()).toContain("T13");
    await user.click(fold);
    expect(shownCodes()).toContain("T1");
  });
});

describe("the todos tab", () => {
  it("is a tab of the project with a count of what is to be done", async () => {
    open();
    await screen.findByTestId("todos-page");
    const tab = screen.getByTestId("tab-todos");
    expect(tab.textContent).toContain("Todos");
    expect(tab.textContent).toContain("4");
    expect(tab.getAttribute("href")).toBe("/p/0x995/todos");
  });

  it("groups what is to be done by who it is for, the human first", async () => {
    open();
    await screen.findByTestId("todos-page");
    const sections = screen.getAllByTestId("todo-section").map((s) => s.getAttribute("data-owner"));
    expect(sections).toEqual(["human", "ai", "system"]);
    expect(within(screen.getAllByTestId("todo-section")[0]!).getByRole("heading").textContent).toContain("For you");
    expect(row("T2").textContent).toContain("Write the migration tests");
    expect(row("T2").textContent).toContain("T2");
  });

  it("shows rhythm, due time, the item and the metadata of a todo", async () => {
    open();
    await screen.findByTestId("todos-page");
    expect(row("T3").textContent).toContain("every week");
    expect(row("T1").textContent).toContain("overdue");
    expect(row("T2").textContent).toContain("Backfill customers");
    expect(row("T2").textContent).toContain("file");
    expect(row("T2").textContent).toContain("db/migrate.go");
    expect(row("T2").textContent).toContain("priority");
  });

  it("says quietly which todos of agents are not in the format yet, and that their agent is asked to shorten them", async () => {
    const off = ["the notes have 2,039 characters (at most 1,200): keep what is needed to act on it", "a paragraph of the notes has 2,039 characters (at most 500): break it into a list"];
    const list = todos.map((t) => (t.code === "T2" ? { ...t, not_in_format: off } : t));
    open({}, makeDetail({ project, todos: list }));
    await screen.findByTestId("todos-page");
    const mark = within(row("T2")).getByTestId("todo-off-format");
    expect(mark.textContent).toBe("Not in the format for todos yet. Its agent is asked to shorten it.");
    // What it does not meet is there for who wants to know, without the advice meant for the agent.
    expect(mark.getAttribute("title")).toBe("the notes have 2,039 characters (at most 1,200)\na paragraph of the notes has 2,039 characters (at most 500)");
    // Amber means that the human is needed: this is the agent's to do.
    expect(amberIn(mark)).toEqual([]);
    expect(within(row("T1")).queryByTestId("todo-off-format")).toBeNull();
    expect(within(row("T3")).queryByTestId("todo-off-format")).toBeNull();
  });

  it("lists recurring todos that rest, and hides finished ones until asked", async () => {
    const { user } = open();
    await screen.findByTestId("todos-page");
    const resting = screen.getByTestId("todo-resting");
    expect(resting.textContent).toContain("Review the invoices");
    expect(resting.textContent).toMatch(/back Jan 1, 2099, in \d+d/);
    expect(resting.textContent).toContain("done 3 times");
    expect(screen.queryByTestId("todo-T6")).toBeNull();
    await user.click(screen.getByTestId("todo-filter-all"));
    expect(row("T6").textContent).toContain("Tag the release");
    expect(screen.getByTestId("todo-done").textContent).toContain("Claude");
  });

  it("ticks a todo off and opens a finished one again", async () => {
    const { user, calls } = open({
      "PATCH /api/v1/todos/t2": { json: { ...todos[1], state: "done" } },
      "PATCH /api/v1/todos/t6": { json: { ...todos[5], state: "open" } },
    });
    await screen.findByTestId("todos-page");
    const tick = within(row("T2")).getByTestId("todo-tick");
    expect(tick.getAttribute("aria-checked")).toBe("false");
    await user.click(tick);
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ path: "/api/v1/todos/t2", body: { done: true } }));
    await user.click(screen.getByTestId("todo-filter-all"));
    await user.click(within(row("T6")).getByTestId("todo-tick"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ path: "/api/v1/todos/t6", body: { done: false } }));
  });

  it("offers to take a tick back, right after it and on the row for as long as the server lets it", async () => {
    const soon = new Date(Date.now() + 9 * 60_000).toISOString();
    const ticked = { ...todos[0]!, state: "done", resolution: "done", done_at: new Date().toISOString(), done_by: "human", done_count: 1, undo_until: soon } as Todo;
    const { user, calls } = open({
      "PATCH /api/v1/todos/t1": { json: ticked },
      "POST /api/v1/todos/t1/undo": { json: todos[0] },
    });
    await screen.findByTestId("todos-page");
    await user.click(within(row("T1")).getByTestId("todo-tick"));
    // A notice says what was ticked, by its title, and can take it back: the row has left the list by then.
    const notice = await screen.findByTestId("toast");
    expect(notice.textContent).toContain("Ticked off");
    expect(notice.textContent).toContain("Rotate the API key");
    expect(notice.textContent).toContain("T1");
    await user.click(within(notice).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(sent(calls, "POST")).toMatchObject({ path: "/api/v1/todos/t1/undo" }));
  });

  it("keeps Undo on a row that the human just ticked, and on no other", async () => {
    const soon = new Date(Date.now() + 9 * 60_000).toISOString();
    const just = makeTodo({ id: "t7", code: "T7", title: "Sign the contract", owner: "human", state: "done", done_at: new Date().toISOString(), done_by: "human", done_count: 1, undo_until: soon });
    const byAgent = makeTodo({ id: "t8", code: "T8", title: "Ship it", state: "done", done_at: new Date().toISOString(), done_by: "claude:3f9a1c2e-0000", done_count: 1, undo_until: soon });
    const { user, calls } = open({ "POST /api/v1/todos/t7/undo": { json: { ...just, state: "open" } } }, makeDetail({ project, todos: [...todos, just, byAgent] }));
    await screen.findByTestId("todos-page");
    await user.click(screen.getByTestId("todo-filter-all"));
    expect(within(row("T6")).queryByTestId("todo-undo")).toBeNull(); // done long ago
    expect(within(row("T8")).queryByTestId("todo-undo")).toBeNull(); // an agent's tick is the agent's to take back
    const undo = within(row("T7")).getByTestId("todo-undo");
    expect(undo.textContent).toBe("Undo");
    await user.click(undo);
    await waitFor(() => expect(sent(calls, "POST")).toMatchObject({ path: "/api/v1/todos/t7/undo" }));
  });

  it("adds a todo for someone, once or with a rhythm", async () => {
    const { user, calls } = open();
    await screen.findByTestId("todos-page");
    expect((screen.getByTestId("todo-add") as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByTestId("todo-title-input"), "Renew the certificate{Enter}");
    await waitFor(() => expect(sent(calls, "POST")?.body).toEqual({ title: "Renew the certificate", owner: "human" }));
    await waitFor(() => expect((screen.getByTestId("todo-title-input") as HTMLInputElement).value).toBe(""));

    await user.type(screen.getByTestId("todo-title-input"), "Check the backups");
    await user.click(screen.getByTestId("todo-owner"));
    await user.click(await screen.findByTestId("todo-owner-option-ai"));
    await user.click(screen.getByTestId("todo-repeat"));
    await user.click(await screen.findByTestId("todo-repeat-option-1week"));
    await user.click(screen.getByTestId("todo-add"));
    await waitFor(() =>
      expect(sent(calls, "POST")?.body).toEqual({ title: "Check the backups", owner: "ai", recurrence: { every: 1, unit: "week" } }),
    );
  });

  it("adds a todo for anyone else by name", async () => {
    const { user, calls } = open();
    await screen.findByTestId("todos-page");
    await user.type(screen.getByTestId("todo-title-input"), "Test on Safari");
    await user.click(screen.getByTestId("todo-owner"));
    await user.click(await screen.findByTestId("todo-owner-option-@other"));
    await user.type(await screen.findByTestId("todo-owner-name"), "QA");
    await user.click(screen.getByTestId("todo-add"));
    await waitFor(() => expect(sent(calls, "POST")?.body).toEqual({ title: "Test on Safari", owner: "QA" }));
  });

  it("changes title, notes, rhythm and metadata of a todo", async () => {
    const { user, calls } = open({ "PATCH /api/v1/todos/t2": { json: todos[1] } });
    await screen.findByTestId("todos-page");
    await user.click(within(row("T2")).getByTestId("todo-edit"));
    const title = within(row("T2")).getByTestId("todo-edit-title") as HTMLInputElement;
    expect(title.value).toBe("Write the migration tests");
    expect((within(row("T2")).getByTestId("todo-edit-meta") as HTMLTextAreaElement).value).toBe("file=db/migrate.go\npriority=high");
    await user.clear(title);
    await user.type(title, "Write the backfill tests");
    await user.clear(within(row("T2")).getByTestId("todo-edit-meta"));
    await user.type(within(row("T2")).getByTestId("todo-edit-meta"), "file=db/backfill_test.go");
    await user.click(within(row("T2")).getByTestId("todo-edit-repeat"));
    await user.click(await screen.findByTestId("todo-edit-repeat-option-1day"));
    await user.click(within(row("T2")).getByTestId("todo-save"));
    await waitFor(() =>
      expect(sent(calls, "PATCH")).toMatchObject({
        path: "/api/v1/todos/t2",
        body: {
          title: "Write the backfill tests",
          notes: "Cover the **backfill**",
          owner: "ai",
          metadata: { file: "db/backfill_test.go" },
          recurrence: { every: 1, unit: "day" },
        },
      }),
    );
  });

  it("makes a recurring todo one-time", async () => {
    const { user, calls } = open({ "PATCH /api/v1/todos/t3": { json: todos[2] } });
    await screen.findByTestId("todos-page");
    await user.click(within(row("T3")).getByTestId("todo-edit"));
    await user.click(within(row("T3")).getByTestId("todo-edit-repeat"));
    await user.click(await screen.findByTestId("todo-edit-repeat-option-once"));
    await user.click(within(row("T3")).getByTestId("todo-save"));
    await waitFor(() => expect(sent(calls, "PATCH")?.body).toMatchObject({ clear_recurrence: true }));
    expect((sent(calls, "PATCH")?.body as { recurrence?: unknown }).recurrence).toBeUndefined();
  });

  it("sends only what was changed, so saving leaves the due date and the metadata as they are", async () => {
    const backups = makeTodo({
      id: "t7",
      code: "T7",
      title: "Check the backups",
      due_at: "2026-11-21T23:30:00Z",
      metadata: { file: "ops.md", steps: "open the console\nrun the check" },
    });
    const { user, calls } = open({ "PATCH /api/v1/todos/t7": { json: backups } }, makeDetail({ project, todos: [...todos, backups] }));
    await screen.findByTestId("todos-page");
    await user.click(within(row("T7")).getByTestId("todo-edit"));
    const title = within(row("T7")).getByTestId("todo-edit-title");
    await user.clear(title);
    await user.type(title, "Check the backups twice");
    await user.click(within(row("T7")).getByTestId("todo-save"));
    await waitFor(() => expect(sent(calls, "PATCH")?.body).toMatchObject({ title: "Check the backups twice" }));
    const body = sent(calls, "PATCH")!.body as Record<string, unknown>;
    expect(body.due_at).toBeUndefined();
    expect(body.clear_due).toBeUndefined();
    expect(body.metadata).toBeUndefined();
  });

  it("keeps a metadata value with line breaks whole when other metadata is changed", async () => {
    const backups = makeTodo({ id: "t7", code: "T7", title: "Check the backups", metadata: { file: "ops.md", steps: "open the console\nrun the check" } });
    const { user, calls } = open({ "PATCH /api/v1/todos/t7": { json: backups } }, makeDetail({ project, todos: [...todos, backups] }));
    await screen.findByTestId("todos-page");
    await user.click(within(row("T7")).getByTestId("todo-edit"));
    await user.type(within(row("T7")).getByTestId("todo-edit-meta"), "{Enter}priority=high");
    await user.click(within(row("T7")).getByTestId("todo-save"));
    await waitFor(() =>
      expect((sent(calls, "PATCH")?.body as { metadata?: unknown } | undefined)?.metadata).toEqual({
        file: "ops.md",
        steps: "open the console\nrun the check",
        priority: "high",
      }),
    );
  });

  it("removes a todo", async () => {
    const { user, calls } = open({ "DELETE /api/v1/todos/t4": { status: 204 } });
    await screen.findByTestId("todos-page");
    await user.click(within(row("T4")).getByTestId("todo-edit"));
    await user.click(within(row("T4")).getByTestId("todo-remove"));
    await waitFor(() => expect(sent(calls, "DELETE")?.path).toBe("/api/v1/todos/t4"));
  });

  it("says who added a todo when it was not the human", async () => {
    open();
    await screen.findByTestId("todos-page");
    expect(row("T2").textContent).toMatch(/added Nov 19(, 2026)? by Claude/);
    expect(row("T1").textContent).toMatch(/added Nov 19(, 2026)? by you/);
  });

  it("says which agent ticked off a todo the human wrote for themselves", async () => {
    const own = makeTodo({ id: "t7", code: "T7", title: "Renew the domain", owner: "human", created_by: "human", state: "done", done_at: "2026-12-22T00:00:00Z", done_by: "claude:3f9a1c2e-0000", done_count: 1 });
    const { user } = open({}, makeDetail({ project, todos: [...todos, own] }));
    await screen.findByTestId("todos-page");
    await user.click(screen.getByTestId("todo-filter-all"));
    expect(row("T7").textContent).toContain("Renew the domain");
    expect(row("T7").textContent).toMatch(/done (Dec 22(, 2026)?|\w+) by Claude/);
    expect(row("T7").textContent).toMatch(/added Nov 19(, 2026)? by you/);
  });

  it("says who ticked off the round of a chore that rests", async () => {
    const chore = makeTodo({ id: "t8", code: "T8", title: "Water the plants", owner: "human", created_by: "human", state: "resting", recurrence: { every: 1, unit: "week" }, done_at: "2026-12-22T00:00:00Z", due_at: "2099-01-01T00:00:00Z", done_by: "claude:3f9a1c2e-0000", done_count: 1 });
    open({}, makeDetail({ project, todos: [...todos, chore] }));
    await screen.findByTestId("todos-page");
    expect(within(row("T8")).getByTestId("todo-done-at").textContent).toMatch(/^done Dec 2[12](, 2026)? by Claude/);
    expect(within(row("T5")).queryByTestId("todo-done-at")).toBeNull();
  });

  it("replies about a todo, and ticks it off or closes it as not needed with words", async () => {
    const { user, calls } = open({ "PATCH /api/v1/todos/t1": { json: todos[0] } });
    await screen.findByTestId("todos-page");
    await user.click(within(row("T1")).getByTestId("todo-reply"));
    const box = within(row("T1")).getByTestId("todo-answer-text");
    expect(within(row("T1")).getByTestId("todo-answer-send")).toHaveProperty("disabled", true);
    await user.type(box, "Which key, the staging one?");
    await user.click(within(row("T1")).getByTestId("todo-answer-send"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ path: "/api/v1/todos/t1", body: { reply: "Which key, the staging one?" } }));
    await waitFor(() => expect(within(row("T1")).queryByTestId("todo-answer-text")).toBeNull());

    await user.click(within(row("T1")).getByTestId("todo-reply"));
    await user.type(within(row("T1")).getByTestId("todo-answer-text"), "Rotated it this morning");
    await user.click(within(row("T1")).getByTestId("todo-answer-done"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ body: { reply: "Rotated it this morning", done: true } }));

    await user.click(within(row("T1")).getByTestId("todo-not-needed"));
    await user.click(within(row("T1")).getByTestId("todo-answer-close"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ body: { not_needed: true } }));
    expect(sent(calls, "PATCH")?.body).not.toHaveProperty("reply");

    await user.click(within(row("T1")).getByTestId("todo-not-needed"));
    await user.type(within(row("T1")).getByTestId("todo-answer-text"), "We dropped that key");
    await user.click(within(row("T1")).getByTestId("todo-answer-close"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ body: { not_needed: true, reply: "We dropped that key" } }));
  });

  it("shows the exchange as speech bubbles, and says when the agent has answered", async () => {
    const asked = makeTodo({
      id: "t7", code: "T7", title: "Order a larger machine", owner: "human",
      replies: [
        { id: "r1", by: "human", human: true, kind: "reply", text: "Which size do you mean?", created_at: "2026-11-19T09:05:00Z", message_id: "msg_1" },
        { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one <b>now</b>", created_at: "2026-11-19T09:10:00Z" },
      ],
    });
    const closed = makeTodo({
      id: "t8", code: "T8", title: "Renew the old domain", owner: "human", state: "done", resolution: "not_needed",
      done_at: "2026-11-19T09:00:00Z", done_by: "human", done_count: 0,
      replies: [{ id: "r3", by: "human", human: true, kind: "not_needed", text: "", created_at: "2026-11-19T09:00:00Z" }],
    });
    const { user } = open({}, makeDetail({ project, todos: [...todos, asked, closed] }));
    await screen.findByTestId("todos-page");
    const bubbles = within(row("T7")).getAllByTestId("todo-reply-bubble");
    expect(bubbles.map((b) => b.getAttribute("data-human"))).toEqual(["true", "false"]);
    expect(bubbles[0]!.textContent).toContain("You");
    expect(bubbles[0]!.textContent).toContain("Which size do you mean?");
    expect(bubbles[1]!.textContent).toContain("Claude");
    // An agent's words are shown as text, never as markup.
    expect(bubbles[1]!.textContent).toContain("The 64 GB one <b>now</b>");
    expect(bubbles[1]!.querySelector("b")).toBeNull();
    expect(within(row("T7")).getByTestId("todo-answered").textContent).toContain("Claude answered");
    expect(within(row("T1")).queryByTestId("todo-answered")).toBeNull();

    await user.click(screen.getByTestId("todo-filter-all"));
    expect(within(row("T8")).getByTestId("todo-resolution").textContent).toContain("Not needed");
    expect(within(row("T8")).getByTestId("todo-reply-bubble").textContent).toContain("closed it as not needed");
    expect(within(row("T8")).queryByTestId("todo-not-needed")).toBeNull();
  });

  it("says under each of the human's replies what became of it", async () => {
    const at = "2026-11-19T09:06:00Z";
    const said = (id: string, text: string, delivery: NonNullable<Todo["replies"][number]["delivery"]>) =>
      ({ id, by: "human", human: true, kind: "reply", text, created_at: "2026-11-19T09:05:00Z", message_id: delivery.message_id, delivery }) as const;
    const talked = makeTodo({
      id: "t7", code: "T7", title: "Order a larger machine", owner: "human",
      replies: [
        said("r1", "Take the 64 GB one", { message_id: "msg_1", status: "acked", session: "claude:3f9a1c2e-0000", via: "stop", at, reply: "Ordered <b>it</b>, it comes on Friday" }),
        { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "Anything else?", created_at: "2026-11-19T09:10:00Z" },
        said("r3", "And a spare disk", { message_id: "msg_2", status: "delivered", session: "claude:3f9a1c2e-0000", via: "stop", at }),
        said("r4", "By Friday please", { message_id: "msg_3", status: "queued" }),
      ],
    });
    open({}, makeDetail({ project, todos: [...todos, talked] }));
    await screen.findByTestId("todos-page");
    const bubbles = within(row("T7")).getAllByTestId("todo-reply-bubble");
    const became = bubbles.map((b) => within(b).queryByTestId("todo-reply-delivery"));
    expect(became.map((e) => e?.getAttribute("data-status") ?? null)).toEqual(["acked", null, "delivered", "queued"]);
    expect(became[0]!.textContent).toContain("Acknowledged by Claude 3f9a1c2e");
    // What the agent said it did is an agent's words: text, never markup.
    expect(became[0]!.textContent).toContain("Ordered <b>it</b>, it comes on Friday");
    expect(became[0]!.querySelector("b")).toBeNull();
    expect(became[2]!.textContent).toContain("Delivered to Claude 3f9a1c2e");
    expect(became[2]!.textContent).toContain("not acknowledged yet");
    expect(became[3]!.textContent).toContain("Waiting for an agent");
    // None of it needs the human: no amber.
    expect(became.flatMap((e) => (e ? amberIn(e) : []))).toEqual([]);
  });

  it("sends a pasted screenshot with a reply, also without a word, and shows those that were sent", async () => {
    const pictured = makeTodo({
      id: "t7", code: "T7", title: "Order a larger machine", owner: "human",
      replies: [{ id: "r1", by: "human", human: true, kind: "reply", text: "It looks like this", created_at: "2026-11-19T09:05:00Z", message_id: "msg_1",
        pictures: [{ id: "pic_old", type: "image/png", bytes: 2048, width: 640, height: 480, created_at: "2026-11-19T09:05:00Z" }] }],
    });
    const { user, calls } = open(
      { "POST /api/v1/projects/0x995/pictures": { status: 201, json: { id: "pic_new", type: "image/png", bytes: 7, created_at: "2026-11-19T09:00:00Z" } }, "PATCH /api/v1/todos/t7": { json: pictured } },
      makeDetail({ project, todos: [...todos, pictured] }),
    );
    await screen.findByTestId("todos-page");
    expect((within(row("T7")).getByTestId("sent-picture") as HTMLImageElement).getAttribute("src")).toBe("/api/v1/pictures/pic_old");
    await user.click(within(row("T7")).getByTestId("todo-reply"));
    const send = within(row("T7")).getByTestId("todo-answer-send") as HTMLButtonElement;
    expect(send.disabled).toBe(true);
    fireEvent.paste(within(row("T7")).getByTestId("todo-answer-text"), { clipboardData: { files: [new File([new Uint8Array([137, 80, 78, 71])], "shot.png", { type: "image/png" })], items: [] } });
    await waitFor(() => expect(within(row("T7")).getByTestId("pasted-picture").getAttribute("data-state")).toBe("kept"));
    await waitFor(() => expect(send.disabled).toBe(false));
    await user.click(send);
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ path: "/api/v1/todos/t7", body: { reply: "See the picture.", pictures: ["pic_new"] } }));
  });

  it("says when an agent reworded a todo, and what it said before", async () => {
    const reworded = makeTodo({
      id: "t7", code: "T7", title: "Order the 64 GB machine from the usual supplier", owner: "human",
      replies: [
        { id: "r1", by: "human", human: true, kind: "reply", text: "Which size, and from whom?", created_at: "2026-11-19T09:05:00Z" },
        { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "revised", text: "", before: "Order a <b>larger</b> machine", created_at: "2026-11-19T09:10:00Z" },
      ],
    });
    open({}, makeDetail({ project, todos: [...todos, reworded] }));
    await screen.findByTestId("todos-page");
    const bubble = within(row("T7")).getAllByTestId("todo-reply-bubble")[1]!;
    expect(bubble.getAttribute("data-kind")).toBe("revised");
    expect(bubble.textContent).toContain("Claude");
    expect(bubble.textContent).toContain("reworded the todo");
    // What it said before is an agent's words too: text, never markup.
    expect(bubble.textContent).toContain("Before: Order a <b>larger</b> machine");
    expect(bubble.querySelector("b")).toBeNull();
    // The code is the same, and the row says that the human may want to look again.
    expect(within(row("T7")).getByTestId("todo-answered").textContent).toContain("Claude reworded it");
  });

  it("shows why a todo is the human's to do before anything else, and how behind Details", async () => {
    const why = "only you have the login of the registrar, and the launch on Friday waits on it.";
    const said = makeTodo({ id: "t20", code: "T20", title: "Point the domain to the new server", owner: "human", notes: `Why: ${why}\n\n1. Sign in at the registrar`, why, how: "1. Sign in at the registrar" });
    const alone = makeTodo({ id: "t21", code: "T21", title: "Renew the certificate", owner: "human", notes: `Why: ${why}`, why, how: "" });
    const { user } = open({}, makeDetail({ project, todos: [...todos, said, alone] }));
    await screen.findByTestId("todos-page");
    // It is read without a click.
    const reason = within(row("T20")).getByTestId("todo-why");
    expect(reason.textContent).toBe(`Why${why}`);
    expect(row("T20").textContent).not.toContain("Sign in at the registrar");
    // How to do it is behind Details, and does not say the why a second time.
    await user.click(within(row("T20")).getByTestId("todo-notes"));
    await waitFor(() => expect(row("T20").textContent).toContain("Sign in at the registrar"));
    expect(row("T20").textContent!.split("only you have the login").length).toBe(2);
    // Nothing but the why: no empty fold.
    expect(within(row("T21")).getByTestId("todo-why").textContent).toContain(why);
    expect(within(row("T21")).queryByTestId("todo-notes")).toBeNull();
    // A todo without one shows its notes as before.
    expect(within(row("T2")).queryByTestId("todo-why")).toBeNull();
    await user.click(within(row("T2")).getByTestId("todo-notes"));
    await waitFor(() => expect(row("T2").textContent).toContain("Cover the backfill"));
  });

  it("says quietly that a todo for the human does not say why yet, and that its agent is asked to", async () => {
    const off = ['the notes do not say why, and a todo for the human needs that: begin a paragraph of the notes with "Why:" and say why'];
    const thin = makeTodo({ id: "t22", code: "T22", title: "Give me the staging key", owner: "human", not_in_format: off });
    const both = makeTodo({ id: "t23", code: "T23", title: "Order the machine", owner: "human", not_in_format: [...off, "the notes have 2,400 characters (at most 2,000): keep what is needed"] });
    open({}, makeDetail({ project, todos: [...todos, thin, both] }));
    await screen.findByTestId("todos-page");
    const mark = within(row("T22")).getByTestId("todo-off-format");
    expect(mark.textContent).toBe("Does not say why yet. Its agent is asked to add that.");
    expect(amberIn(mark)).toEqual([]);
    expect(within(row("T23")).getByTestId("todo-off-format").textContent).toBe("Does not say why yet, and is not in the format for todos. Its agent is asked to put it right.");
  });

  it("sends an agent's todo back for a revised version, with words or without", async () => {
    const asked = makeTodo({ id: "t20", code: "T20", title: "Point the domain to the new server", owner: "human" });
    const { user, calls } = open({ "PATCH /api/v1/todos/t20": { json: asked } }, makeDetail({ project, todos: [...todos, asked] }));
    await screen.findByTestId("todos-page");
    // Not on what the human wrote themselves, and not on what is finished: nobody is to reword those.
    expect(within(row("T1")).queryByTestId("todo-revise")).toBeNull();
    await user.click(screen.getByTestId("todo-filter-all"));
    expect(within(row("T6")).queryByTestId("todo-revise")).toBeNull();

    await user.click(within(row("T20")).getByTestId("todo-revise"));
    const box = within(row("T20")).getByTestId("todo-answer");
    expect(box.getAttribute("data-mode")).toBe("revise");
    expect(within(box).getByTestId("todo-answer-text").getAttribute("placeholder")).toBe("What is missing?");
    // What happens is said above the field, in full on a phone too, with the code that stays.
    expect(within(box).getByTestId("todo-revise-how").textContent).toBe(
      "Its agent rewords this todo and comes back with it. It keeps its code, T20, and waits on the agent until then. Without a word the agent is asked to say why it is yours and how to do it.",
    );
    // Without a word: the agent is asked for what is most often missing. One button is named for
    // opening the box, another for sending.
    const send = within(box).getByTestId("todo-answer-revise");
    expect(send.textContent).toBe("Send it back");
    expect(send).toHaveProperty("disabled", false);
    await user.click(send);
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ path: "/api/v1/todos/t20", body: { revise: true } }));
    expect(sent(calls, "PATCH")?.body).not.toHaveProperty("reply");
    await waitFor(() => expect(within(row("T20")).queryByTestId("todo-answer")).toBeNull());

    await user.click(within(row("T20")).getByTestId("todo-revise"));
    await user.type(within(row("T20")).getByTestId("todo-answer-text"), "Which registrar?");
    await user.click(within(row("T20")).getByTestId("todo-answer-revise"));
    await waitFor(() => expect(sent(calls, "PATCH")).toMatchObject({ body: { revise: true, reply: "Which registrar?" } }));
  });

  it("says that a todo waits for its revision, and shows what it said before once it is reworded", async () => {
    const waiting = makeTodo({
      id: "t20", code: "T20", title: "Point the domain to the new server", owner: "human", revision_asked_at: "2026-11-19T09:05:00Z",
      replies: [
        { id: "r1", by: "human", human: true, kind: "revise", text: "", created_at: "2026-11-19T09:05:00Z" },
        { id: "r2", by: "human", human: true, kind: "revise", text: "Which registrar?", created_at: "2026-11-19T09:06:00Z" },
      ],
    });
    const back = makeTodo({
      id: "t21", code: "T21", title: "Renew the certificate of the shop", owner: "human",
      replies: [
        { id: "r3", by: "human", human: true, kind: "revise", text: "Why me?", created_at: "2026-11-19T09:05:00Z" },
        { id: "r4", by: "claude:3f9a1c2e-0000", human: false, kind: "revised", text: "", before_notes: "It runs <b>out</b> soon.", created_at: "2026-11-19T09:10:00Z" },
      ],
    });
    open({}, makeDetail({ project, todos: [...todos, waiting, back] }));
    await screen.findByTestId("todos-page");
    const state = within(row("T20")).getByTestId("todo-revision");
    expect(state.textContent).toBe("revision asked, waiting for the agent");
    // It waits on the agent: no amber.
    expect(amberIn(state)).toEqual([]);
    const bubbles = within(row("T20")).getAllByTestId("todo-reply-bubble");
    expect(bubbles[0]!.textContent).toContain("asked for a revised version");
    expect(bubbles[1]!.textContent).toContain("Revise: Which registrar?");

    expect(within(row("T21")).queryByTestId("todo-revision")).toBeNull();
    expect(within(row("T21")).getByTestId("todo-answered").textContent).toContain("Claude reworded it");
    const was = within(row("T21")).getByTestId("todo-reply-before");
    expect(was.textContent).toContain("What it said before");
    // An agent's words: text, never markup.
    expect(was.textContent).toContain("It runs <b>out</b> soon.");
    expect(was.querySelector("b")).toBeNull();
  });

  it("goes through the human's todos one at a time, and says which were put off", async () => {
    const later = new Date(Date.now() + 5 * 86400_000 + 60_000).toISOString();
    open({}, {
      ...detail,
      todos: [
        makeTodo({ id: "t1", code: "T1", title: "Renew the domain", owner: "human", later_until: later }),
        makeTodo({ id: "t2", code: "T2", title: "Choose a colour", owner: "human" }),
      ],
    });
    expect((await screen.findByTestId("todos-go-through")).getAttribute("href")).toBe("/rounds/todos?project=0x995");
    expect(within(screen.getByTestId("todo-T1")).getByTestId("todo-later").textContent).toContain("back in 5d");
    expect(within(screen.getByTestId("todo-T2")).queryByTestId("todo-later")).toBeNull();
  });

  it("explains itself when the list is empty", async () => {
    open({}, makeDetail({ project: makeProject({ todos_open: 0 }), todos: [] }));
    expect((await screen.findByTestId("todos-empty")).textContent).toContain("Nothing to do");
    expect(screen.getByTestId("todos-empty").textContent).toContain("aipm todo sync");
    expect(screen.getByTestId("todos-empty").textContent).toContain("TODO.md");
  });
});

describe("the dates of the todos", () => {
  const ago = (days: number) => new Date(Date.now() - days * 86400_000 - 60_000).toISOString();
  const dated = [
    makeTodo({ id: "t1", code: "T1", title: "Choose a colour", owner: "human", created_at: ago(4) }),
    makeTodo({ id: "t2", code: "T2", title: "Renew the domain", owner: "human", created_at: ago(9), due_at: "2099-03-05T12:00:00Z" }),
    makeTodo({ id: "t3", code: "T3", title: "Tag the release", created_at: ago(9), state: "done", done_at: "2025-12-24T12:00:00Z", done_by: "human", done_count: 1 }),
  ];

  it("says when each was added, how long it waits and when it is due", async () => {
    const { user } = open({}, makeDetail({ project, todos: dated }));
    await screen.findByTestId("todos-page");
    const added = within(row("T1")).getByTestId("todo-added");
    expect(added.textContent).toMatch(/^added \w+ \d+(, \d+)? by Claude/);
    // The day is enough to read; the exact time is there for who wants it.
    expect(added.title).toBe(new Date(dated[0]!.created_at).toLocaleString());
    expect(within(row("T1")).getByTestId("todo-waiting").textContent).toBe("waiting 4d");
    expect(within(row("T1")).queryByTestId("todo-due")).toBeNull();
    expect(within(row("T2")).getByTestId("todo-due").textContent).toMatch(/^due Mar 5, 2099, in \d+d/);
    expect(within(row("T2")).getByTestId("todo-due").title).toBe(new Date(dated[1]!.due_at!).toLocaleString());
    expect(within(row("T2")).getByTestId("todo-waiting").textContent).toBe("waiting 9d");

    await user.click(screen.getByTestId("todo-filter-all"));
    expect(within(row("T3")).queryByTestId("todo-waiting")).toBeNull();
    expect(within(row("T3")).getByTestId("todo-done-at").textContent).toBe("done Dec 24, 2025 by you");
  });

  it("says when one that is not needed was closed", async () => {
    const { user } = open({}, makeDetail({ project, todos: [{ ...dated[2]!, resolution: "not_needed" }] }));
    await screen.findByTestId("todos-page");
    await user.click(screen.getByTestId("todo-filter-all"));
    expect(within(row("T3")).getByTestId("todo-done-at").textContent).toBe("closed Dec 24, 2025 by you");
  });

  it("says when one that came back was last done", async () => {
    const back = makeTodo({ id: "t4", code: "T4", title: "Check the backups", owner: "human", created_at: ago(90), recurrence: { every: 1, unit: "month" }, done_at: "2025-12-24T12:00:00Z", done_count: 3, due_at: ago(2) });
    open({}, makeDetail({ project, todos: [back] }));
    await screen.findByTestId("todos-page");
    expect(row("T4").textContent).toContain("done 3 times, last Dec 24, 2025");
    expect(within(row("T4")).queryByTestId("todo-waiting")).toBeNull();
  });
});

describe("how the todos tab reads", () => {
  const late = (over: Partial<Todo>) => makeTodo({ id: "t7", code: "T7", title: "Renew the certificate", due_at: "2020-01-01T00:00:00Z", ...over });
  const due = (code: string) => within(row(code)).getByText(/overdue/);

  it("keeps amber for what is overdue for the human; what others are late with is red", async () => {
    open({}, makeDetail({ project, todos: [todos[0]!, late({ owner: "ai" })] }));
    await screen.findByTestId("todos-page");
    expect(due("T1").className).toContain("bg-warn-fill");
    expect(due("T7").className).not.toContain("warn");
    expect(due("T7").className).toContain("text-bad");
  });

  it("reads a todo first and its buttons after it", async () => {
    open();
    await screen.findByTestId("todos-page");
    const details = within(row("T2")).getByTestId("todo-notes");
    const reply = within(row("T2")).getByTestId("todo-reply");
    expect(details.compareDocumentPosition(reply) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("names the fields of the edit form where they can be seen", async () => {
    const { user } = open();
    await screen.findByTestId("todos-page");
    await user.click(within(row("T2")).getByTestId("todo-edit"));
    for (const [field, words] of [["title", "Title"], ["notes", "Details"], ["meta", "Metadata"]] as const) {
      const control = within(row("T2")).getByTestId(`todo-edit-${field}`);
      expect(control.closest("label")?.textContent).toContain(words);
      expect(control.getAttribute("aria-label")).toBe(`${words} of T2`);
    }
  });
});
