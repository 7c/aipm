import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Overview, ProjectDetail } from "../api/client";
import { keys } from "../api/queries";
import { routes } from "../router";
import { makeDecision, makeDetail, makeItem, makeMessage, makePlan, makeProject, makeSession } from "../test/fixtures";
import { mockApi, newQueryClient } from "../test/harness";
import { makeTodo } from "../test/fixtures";
import { themeVars } from "../lib/themes";

const session = makeSession({ state: "working", listening: false });
const ended = makeSession({ id: "claude:9bbb0000-1111", native_id: "9bbb0000-1111", state: "ended", resumable: true });

const plan = makePlan({
  doc_version: 2,
  progress: { done: 1, total: 3 },
  items: [
    makeItem({ ref: "M1", title: "Schema changes", status: "done", active_seconds: 4200 }),
    makeItem({
      ref: "M6",
      title: "Webhook handlers",
      status: "in_progress",
      note: "Signature check is in.",
      children: [
        makeItem({ ref: "P1", path: "M6/P1", title: "Signature check", depth: 2, status: "done" }),
        makeItem({ ref: "P2", path: "M6/P2", title: "Retry logic", depth: 2, status: "in_progress" }),
        makeItem({ ref: "P3", path: "M6/P3", title: "Dead-letter queue", depth: 2, status: "todo" }),
      ],
    }),
    makeItem({ ref: "M7", id: "item-M7", title: "Refund flow", status: "waiting_decision", open_decisions: ["D4"] }),
    makeItem({
      ref: "M8",
      title: "Cutover",
      status: "todo",
      children: [makeItem({ ref: "P1", path: "M8/P1", title: "Freeze writes", depth: 2, status: "todo" })],
    }),
  ],
});

const gate = makeDecision({ item_id: "item-M7", item_path: "M7", item_title: "Refund flow" });
const answered = makeDecision({
  id: "d2",
  code: "D2",
  question: "Postgres 16 or 17?",
  status: "answered",
  options: [{ key: "17", label: "Postgres 17" }],
  answer_option: "17",
  answered_at: "2026-11-19T09:00:00Z",
  delivery: { message_id: "m2", status: "delivered", via: "stop_gate", session: session.id, at: "2026-11-19T09:00:05Z" },
});

const project = makeProject({ attention: "needs_you", open_decisions: 1, waiting_since: "2026-11-19T10:00:00Z", sessions: [session] });

const detail: ProjectDetail = makeDetail({
  project,
  plans: [plan],
  decisions: [gate, answered],
  sessions: [session, ended],
  messages: [makeMessage({ id: "m2", decision_id: "d2", decision_code: "D2", body: "Postgres 17", status: "delivered", delivered_via: "stop_gate", delivered_to: session.id })],
});

const overview: Overview = { projects: [project], decisions: [gate], waiting: [], untracked_sessions: [], last_seq: 3 };

function open(route: string, extra: Parameters<typeof mockApi>[0] = {}) {
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/projects/0x995": { json: detail },
    "GET /api/v1/events": { json: [] },
    ...extra,
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  const client = newQueryClient();
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, client, user: userEvent.setup() };
}

describe("a project page while the server cannot be reached", () => {
  it("keeps what is there, and words being written", async () => {
    let up = true;
    const { client, user } = open("/p/0x995/todos", {
      "GET /api/v1/projects/0x995": () => (up ? { json: detail } : { status: 502, json: { error: { code: "bad_gateway", message: "restarting" } } }),
    });
    await user.type(await screen.findByTestId("todo-title-input"), "Renew the certificate");
    up = false;
    await act(async () => {
      await client.refetchQueries({ queryKey: keys.project("0x995") });
      await new Promise((r) => setTimeout(r, 30)); // the page hears of it a moment later
    });
    expect(client.getQueryState(keys.project("0x995"))?.status).toBe("error");
    expect((screen.getByTestId("todo-title-input") as HTMLInputElement).value).toBe("Renew the certificate");
  });

  it("says so when the project was deleted meanwhile", async () => {
    let there = true;
    const { client } = open("/p/0x995/todos", {
      "GET /api/v1/projects/0x995": () => (there ? { json: detail } : { status: 404, json: { error: { code: "not_found", message: "gone" } } }),
    });
    await screen.findByTestId("todo-title-input");
    there = false;
    await act(() => client.refetchQueries({ queryKey: keys.project("0x995") }));
    expect(await screen.findByText("No project with handle 0x995")).toBeTruthy();
  });
});

const row = (path: string) => screen.findByTestId(`item-${path}`);

describe("project roadmap", () => {
  it("shows the project, its plan and each module with a title, ref and status", async () => {
    open("/p/0x995");
    const header = await screen.findByTestId("proj-header");
    expect(within(header).getByRole("heading", { level: 1 }).textContent).toBe("payments-api");
    expect(within(header).getByText("0x995")).toBeTruthy();
    expect(within(header).getByTestId("attention-pill").textContent).toBe("needs you");
    expect(within(header).getByTestId("now-line").textContent).toContain("Retry logic (P2)");

    expect(screen.getByTestId("plan-header").textContent).toContain("Stripe migration");
    expect(screen.getByTestId("plan-header").textContent).toContain("1/3 modules done");

    const m1 = await row("M1");
    expect(within(m1).getByText("Schema changes")).toBeTruthy();
    expect(within(m1).getByText("M1")).toBeTruthy();
    expect(within(m1).getByTestId("status-pill").textContent).toBe("done");
    expect(within(m1).getByTestId("row-active").textContent).toContain("1h 10m");
  });

  it("marks where the agent is and opens only branches in motion", async () => {
    open("/p/0x995");
    const here = await row("M6/P2");
    expect(here.getAttribute("data-here")).toBe("true");
    expect(within(here).getByTestId("you-are-here")).toBeTruthy();
    expect((await row("M6")).getAttribute("data-here")).toBeNull();
    expect(within(await row("M6")).getByTestId("row-note").textContent).toContain("Signature check is in.");
    // M8 has not started, so its phases stay folded away.
    expect(screen.queryByTestId("item-M8/P1")).toBeNull();
  });

  it("folds and unfolds a module from its title", async () => {
    const { user } = open("/p/0x995");
    const toggle = within(await row("M6")).getByTestId("row-toggle");
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    await user.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await waitFor(() => expect(screen.queryByTestId("item-M6/P2")).toBeNull());

    await user.click(within(await row("M8")).getByTestId("row-toggle"));
    expect(await row("M8/P1")).toBeTruthy();
  });

  it("expands and collapses everything", async () => {
    const { user } = open("/p/0x995");
    await row("M6");
    await user.click(screen.getByTestId("expand-all"));
    expect(await row("M8/P1")).toBeTruthy();
    await user.click(screen.getByTestId("collapse-all"));
    await waitFor(() => expect(screen.queryByTestId("item-M6/P1")).toBeNull());
    expect(screen.queryByTestId("item-M8/P1")).toBeNull();
  });

  it("shows an open decision as a gate on the item it blocks, answerable in place", async () => {
    const { user, calls } = open("/p/0x995", {
      "POST /api/v1/decisions/d4/answer": { json: { ...gate, status: "answered" } },
    });
    const m7 = await row("M7");
    expect(within(m7).getByTestId("status-pill").textContent).toBe("waiting on you");
    const card = within(m7).getByTestId("decision-D4");
    expect(card.textContent).toContain("Gate: this item waits for your decision");
    expect(card.textContent).not.toContain("not blocking");
    await user.click(within(card).getByTestId("option-keep"));
    await user.click(within(card).getByTestId("answer-submit"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({ option: "keep" }),
    );
  });

  it("does not call a question that does not block a gate", async () => {
    open("/p/0x995", { "GET /api/v1/projects/0x995": { json: { ...detail, decisions: [{ ...gate, blocking: false }, answered] } } });
    const card = within(await row("M7")).getByTestId("decision-D4");
    expect(card.textContent).toContain("A question about this item");
    expect(card.textContent).toContain("not blocking");
    expect(card.textContent).not.toContain("Gate");
    expect(card.textContent).not.toContain("waits for your decision");
  });

  describe("an item that waits on the human without a question", () => {
    const look = makeTodo({ id: "t5", code: "T5", title: "Look through the site", owner: "human" });
    const waiting = makeItem({
      ref: "M9",
      id: "item-M9",
      title: "Your look through the site",
      status: "waiting_decision",
      note: "Review rounds are live; waiting for your look (T5)",
      todos_for_you: [look],
      replied_at: null,
    });
    const blocked = makeItem({ ref: "M10", id: "item-M10", title: "Larger database machine", status: "blocked", todos_for_you: [] });
    const withItems = (...items: ReturnType<typeof makeItem>[]) => ({
      "GET /api/v1/projects/0x995": { json: { ...detail, plans: [{ ...plan, items: [...plan.items, ...items] }] } },
    });

    it("lists what is theirs to do there, ticked off in place", async () => {
      const { user, calls } = open("/p/0x995", {
        ...withItems(waiting),
        "PATCH /api/v1/todos/t5": { json: { ...look, state: "done", done_at: "2026-11-19T11:00:00Z" } },
      });
      const m9 = await row("M9");
      const todo = within(m9).getByTestId("waits-todo-T5");
      expect(todo.textContent).toContain("Look through the site");
      expect(todo.textContent).toContain("T5");
      await user.click(within(todo).getByTestId("waits-todo-tick"));
      await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/todos/t5", body: { done: true } }));
    });

    it("takes a reply about the item, sent with its plan", async () => {
      const { user, calls } = open("/p/0x995", {
        ...withItems(waiting),
        "POST /api/v1/projects/0x995/notes": { status: 201, json: makeMessage({ id: "m9", body: "Looks good" }) },
      });
      const m9 = await row("M9");
      expect(within(m9).getByTestId("waits-on-you").textContent).toContain("Answer here instead of in the chat.");
      await user.click(within(m9).getByTestId("waits-reply"));
      const box = within(m9).getByTestId("waits-reply-box");
      expect(within(box).queryByTestId("note-item")).toBeNull();
      await user.type(within(box).getByTestId("note-text"), "Looks good, the colours are off on the phone");
      await user.click(within(box).getByTestId("note-send"));
      await waitFor(() =>
        expect(calls.find((c) => c.method === "POST")).toMatchObject({
          path: "/api/v1/projects/0x995/notes",
          body: { body: "Looks good, the colours are off on the phone", item: "M9", plan: "PL1" },
        }),
      );
      await waitFor(() => expect(within(m9).queryByTestId("waits-reply-box")).toBeNull());
    });

    it("says that the human replied, and lets them reply to a blocked item too", async () => {
      open("/p/0x995", withItems({ ...waiting, todos_for_you: [], replied_at: "2026-11-19T10:30:00Z" }, blocked));
      const m9 = await row("M9");
      expect(within(m9).getByTestId("waits-replied").textContent).toContain("You replied");
      expect(within(m9).queryByTestId("waits-todos")).toBeNull();
      expect(within(await row("M10")).getByTestId("waits-reply")).toBeTruthy();
    });

    it("leaves an item with a question to its card, and one at work alone", async () => {
      open("/p/0x995", withItems(waiting));
      await row("M9");
      expect(within(await row("M7")).queryByTestId("waits-on-you")).toBeNull();
      expect(within(await row("M6")).queryByTestId("waits-on-you")).toBeNull();
    });
  });

  describe("a reference to paste into the chat", () => {
    afterEach(() => Reflect.deleteProperty(document, "execCommand"));

    it("is copied from every row, title first, with the address the agent looks up", async () => {
      const { user } = open("/p/0x995");
      const phase = await row("M6/P2");
      const shown = screen.getAllByTestId(/^item-/);
      expect(screen.getAllByTestId("copy-ref")).toHaveLength(shown.length);

      const copy = within(phase).getByTestId("copy-ref");
      expect(copy.getAttribute("aria-label")).toBe("Copy a reference to Retry logic (P2) for the chat");
      await user.click(copy);
      expect(await navigator.clipboard.readText()).toBe("Retry logic (P2) of Webhook handlers (M6), AIPM 0x995/PL1/M6/P2");
      expect(copy.getAttribute("data-copied")).toBe("true");
      const toast = await screen.findByTestId("toast");
      expect(toast.textContent).toContain("Reference copied");
      expect(toast.textContent).toContain("AIPM 0x995/PL1/M6/P2");
    });

    it("leaves a module with phases open when its reference is copied", async () => {
      const { user } = open("/p/0x995");
      const module6 = await row("M6");
      await user.click(within(module6).getByTestId("copy-ref"));
      expect(await navigator.clipboard.readText()).toBe("Webhook handlers (M6), AIPM 0x995/PL1/M6");
      expect(within(module6).getByTestId("row-toggle").getAttribute("aria-expanded")).toBe("true");
      expect(await row("M6/P2")).toBeTruthy();
    });

    it("shows the reference to copy by hand when the browser does not let it copy", async () => {
      const { user } = open("/p/0x995");
      const m1 = await row("M1");
      vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("not allowed"));
      const execCommand = vi.fn(() => false);
      Object.defineProperty(document, "execCommand", { value: execCommand, configurable: true });
      await user.click(within(m1).getByTestId("copy-ref"));
      const toast = await screen.findByTestId("toast");
      expect(toast.textContent).toContain("Could not copy");
      expect(toast.textContent).toContain("Schema changes (M1), AIPM 0x995/PL1/M1");
      expect(execCommand).toHaveBeenCalledWith("copy");
      expect(within(m1).getByTestId("copy-ref").getAttribute("data-copied")).toBe("false");
    });
  });

  it("opens and highlights the item named in the address", async () => {
    open("/p/0x995?plan=PL1&item=M8/P1");
    const target = await row("M8/P1");
    expect(target.getAttribute("data-highlighted")).toBe("true");
    expect(screen.queryByTestId("missing-item")).toBeNull();
  });

  it("says when the address names an item the plan does not have", async () => {
    open("/p/0x995?item=M99");
    expect((await screen.findByTestId("missing-item")).textContent).toContain("M99");
  });
});

describe("project tabs", () => {
  it("has one tab per section, with the current one selected", async () => {
    open("/p/0x995");
    await screen.findByTestId("proj-header");
    const tabs = screen.getAllByRole("tab");
    expect(tabs.map((t) => t.getAttribute("data-testid"))).toEqual([
      "tab-roadmap",
      "tab-board",
      "tab-decisions",
      "tab-todos",
      "tab-activity",
      "tab-document",
      "tab-sessions",
      "tab-rules",
    ]);
    expect(screen.getByTestId("tab-roadmap").getAttribute("aria-selected")).toBe("true");
    expect(screen.getByTestId("tab-decisions").getAttribute("aria-selected")).toBe("false");
    expect(screen.getByTestId("tab-decisions").textContent).toBe("Decisions1");
    expect(screen.getByRole("tablist", { name: "Project sections" })).toBeTruthy();
  });

  it("navigates when a tab is pressed and keeps the chosen plan in the address", async () => {
    const { user, router } = open("/p/0x995?plan=PL1");
    await screen.findByTestId("proj-header");
    await user.click(screen.getByTestId("tab-board"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/p/0x995/board"));
    expect(router.state.location.search).toBe("?plan=PL1");
    expect(screen.getByTestId("tab-board").getAttribute("aria-selected")).toBe("true");
    expect(await screen.findByTestId("plan-board")).toBeTruthy();
    expect(screen.getByTestId("board-column-needs").getAttribute("data-count")).toBe("1");
    expect(screen.getByTestId("board-column-working").getAttribute("data-count")).toBe("1");
  });

  it("selects the tab of the address it was opened at", async () => {
    open("/p/0x995/decisions?d=D2");
    await screen.findByTestId("decisions-page");
    expect(screen.getByTestId("tab-decisions").getAttribute("aria-selected")).toBe("true");
    const focused = screen.getByTestId("decision-D2");
    expect(focused.getAttribute("data-focused")).toBe("true");
    expect(within(focused).getByTestId("trail-delivered").textContent).toContain("Delivered via turn-end gate to Claude 3f9a1c2e");
    expect(within(screen.getByTestId("decisions-open")).getByTestId("decision-D4")).toBeTruthy();
  });

  it("brings the tab of the address into view where the tabs do not fit, without moving the page", async () => {
    const rect = (left: number, right: number) => ({ left, right, width: right - left, top: 0, bottom: 44, height: 44, x: left, y: 0, toJSON: () => ({}) });
    const places = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const id = this.getAttribute("data-testid");
      return id === "tab-sessions" ? rect(620, 700) : this.getAttribute("role") === "tablist" ? rect(0, 390) : rect(0, 80);
    });
    const page = vi.fn();
    Element.prototype.scrollIntoView = page;
    open("/p/0x995/sessions");
    await screen.findByTestId("sessions-page");
    const list = screen.getByRole("tablist", { name: "Project sections" });
    await waitFor(() => expect(list.scrollLeft).toBe(620 + 40 - 195));
    expect(page).not.toHaveBeenCalled();
    places.mockRestore();
  });

  it("shows the tab title badge with the number of open decisions", async () => {
    open("/p/0x995");
    await screen.findByTestId("proj-header");
    await waitFor(() => expect(document.title).toBe("(1) AIPM"));
    expect(screen.getByTestId("needs-you-count").textContent).toBe("1need you");
  });
});

describe("telling the agent and waking it", () => {
  it("sends a note about the whole project", async () => {
    const { user, calls } = open("/p/0x995", {
      "POST /api/v1/projects/0x995/notes": { status: 201, json: makeMessage({ kind: "note", body: "Ship M7 first" }) },
    });
    await screen.findByTestId("proj-header");
    expect(screen.queryByTestId("note-box")).toBeNull();
    await user.click(screen.getByTestId("note-toggle"));
    const send = screen.getByTestId("note-send") as HTMLButtonElement;
    expect(send.disabled).toBe(true);
    await user.type(screen.getByTestId("note-text"), "Ship M7 first");
    await user.click(send);
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ body: "Ship M7 first" }));
    expect(await screen.findByTestId("note-sent")).toBeTruthy();
    expect((screen.getByTestId("note-text") as HTMLTextAreaElement).value).toBe("");
  });

  it("shows what is lined up next on the sessions tab and in the header", async () => {
    const lined = makeDetail({
      ...detail,
      project: { ...detail.project, up_next: 2 },
      queue: {
        project_handle: "0x995",
        paused: false,
        entries: [
          { id: "q1", body: "Write the tests", position: 1, created_at: "2026-11-19T10:00:00Z" },
          { id: "q2", body: "Update the docs", position: 2, created_at: "2026-11-19T10:01:00Z" },
        ],
      },
    });
    open("/p/0x995/sessions", { "GET /api/v1/projects/0x995": { json: lined } });
    await screen.findByTestId("sessions-page");
    expect(screen.getAllByTestId("up-next-entry").map((e) => e.textContent)).toEqual([
      expect.stringContaining("Write the tests"),
      expect.stringContaining("Update the docs"),
    ]);
    const chip = screen.getByTestId("up-next-chip");
    expect(chip.textContent).toBe("2 lined up next");
    expect(chip.getAttribute("href")).toBe("/p/0x995/sessions#up-next");
  });

  it("says that a message is about a todo, whatever the human answered", async () => {
    const reply = makeMessage({ id: "m7", kind: "todo", decision_id: null, decision_code: null, body: "Which size do you mean?" });
    open("/p/0x995/sessions", { "GET /api/v1/projects/0x995": { json: { ...detail, messages: [reply] } } });
    const row = await screen.findByTestId("message-row");
    expect(row.textContent).toContain("about a todo");
    expect(row.textContent).not.toContain("ticked off");
  });

  it("offers Wake only for a resumable session, and asks before starting unattended work", async () => {
    const { user, calls } = open("/p/0x995/sessions", {
      "POST /api/v1/sessions/claude:9bbb0000-1111/wake": { status: 202, json: { started: true, command: "claude -p --resume 9bbb0000-1111" } },
    });
    await screen.findByTestId("sessions-page");
    const wakes = screen.getAllByTestId("wake-session");
    expect(wakes).toHaveLength(1);
    expect(wakes[0]!.getAttribute("data-session")).toBe("claude:9bbb0000-1111");

    await user.click(wakes[0]!);
    const dialog = await screen.findByRole("alertdialog", { name: "Wake Claude?" });
    await user.click(within(dialog).getByTestId("confirm-cancel"));
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(0);

    await user.click(screen.getByTestId("wake-session"));
    await user.click(within(await screen.findByRole("alertdialog")).getByTestId("confirm-ok"));
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    expect((await screen.findByTestId("wake-result")).textContent).toContain("claude -p --resume 9bbb0000-1111");
  });

  it("says where an ended Antigravity conversation goes on, since AIPM does not wake it", async () => {
    const agy = makeSession({ id: "antigravity:57b2e819-97fc", agent: "antigravity", native_id: "57b2e819-97fc", state: "ended", resumable: false });
    open("/p/0x995/sessions", { "GET /api/v1/projects/0x995": { json: { ...detail, sessions: [session, agy] } } });
    const rows = await screen.findAllByTestId("session-row");
    const row = rows.find((r) => r.getAttribute("data-session") === agy.id)!;
    expect(row.textContent).toContain("Antigravity");
    expect(within(row).queryByTestId("wake-session")).toBeNull();
    expect(within(row).getByTestId("not-wakeable").textContent).toContain("open the conversation in Antigravity");
    expect(screen.queryAllByTestId("not-wakeable")).toHaveLength(1);
  });

  it("shows the prompt to paste and the messages with their delivery", async () => {
    open("/p/0x995/sessions");
    await screen.findByTestId("sessions-page");
    expect(screen.getByTestId("copy-prompt-text").textContent).toBe(
      "Check AIPM for project 0x995: there are messages waiting for you.",
    );
    const message = screen.getByTestId("message-row");
    expect(message.getAttribute("data-status")).toBe("delivered");
    expect(message.querySelector("[data-titled]")!.getAttribute("data-titled")).toBe("Postgres 16 or 17? · D2");
  });
});

describe("an unknown project", () => {
  it("says the handle does not exist and links home", async () => {
    mockApi({ "GET /api/v1/overview": { json: { ...overview, projects: [], decisions: [] } } });
    const router = createMemoryRouter(routes, { initialEntries: ["/p/0xdead"] });
    render(
      <QueryClientProvider client={newQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    expect((await screen.findByTestId("empty-state")).textContent).toContain("No project with handle 0xdead");
  });
});

describe("roadmap status filter", () => {
  it("offers the filters with the number of modules each would show", async () => {
    open("/p/0x995");
    const bar = await screen.findByTestId("status-filter");
    const text = (key: string) => within(bar).getByTestId(`filter-${key}`).textContent;
    expect(text("all")).toBe("All4");
    expect(text("open")).toBe("Not done3");
    expect(text("attention")).toBe("Needs attention1");
    expect(text("working")).toBe("Working1");
    expect(text("todo")).toBe("Not started2");
    expect(text("done")).toBe("Done2");
    expect(within(bar).getByTestId("filter-all").getAttribute("data-active")).toBe("true");
  });

  it("Not done hides finished modules and finished phases, and the link remembers it", async () => {
    const { user, router } = open("/p/0x995");
    await row("M1");
    await user.click(screen.getByTestId("filter-open"));
    await waitFor(() => expect(screen.queryByTestId("item-M1")).toBeNull());
    expect(screen.getByTestId("item-M6")).toBeTruthy();
    expect(screen.queryByTestId("item-M6/P1")).toBeNull();
    expect(screen.getByTestId("item-M6/P3")).toBeTruthy();
    // Under a filter every module is open, so what matched is in view.
    expect(screen.getByTestId("item-M8/P1")).toBeTruthy();
    expect(router.state.location.search).toContain("status=open");
    expect(screen.getByTestId("filter-open").getAttribute("data-active")).toBe("true");
    // The module still reports its real progress, and says that something is hidden.
    expect(screen.getByTestId("item-M6").textContent).toContain("1/3 phases");
    expect(screen.getByTestId("item-M6").textContent).toContain("1 hidden");

    await user.click(screen.getByTestId("filter-all"));
    await row("M1");
    expect(router.state.location.search).not.toContain("status");
  });

  it("opens with the filter from the link and marks modules kept only as context", async () => {
    open("/p/0x995?status=done");
    await row("M1");
    expect(screen.queryByTestId("item-M7")).toBeNull();
    expect(screen.getByTestId("item-M6").getAttribute("data-context")).toBe("true");
    expect(screen.getByTestId("item-M1").getAttribute("data-context")).toBeNull();
    expect(screen.getByTestId("item-M6/P1")).toBeTruthy();
    expect(screen.queryByTestId("item-M6/P2")).toBeNull();
  });

  it("says so when nothing matches and offers to show everything", async () => {
    const allDone = makeDetail({
      project,
      plans: [makePlan({ items: [makeItem({ ref: "M1", title: "Schema changes", status: "done" })] })],
    });
    const { user, router } = open("/p/0x995?status=open", { "GET /api/v1/projects/0x995": { json: allDone } });
    const empty = await screen.findByTestId("filter-empty");
    expect(empty.textContent).toContain("Nothing in this plan is not done");
    await user.click(within(empty).getByTestId("filter-clear"));
    await row("M1");
    expect(router.state.location.search).not.toContain("status");
  });

  it("says when the filter hides the item a link points to", async () => {
    const { user } = open("/p/0x995?status=open&item=M1");
    const note = await screen.findByTestId("filter-hides-item");
    expect(note.textContent).toContain("M1");
    await user.click(within(note).getByTestId("filter-clear"));
    expect((await row("M1")).getAttribute("data-highlighted")).toBe("true");
  });
});

describe("project theme and stacks", () => {
  const tagged: ProjectDetail = { ...detail, project: { ...project, theme: "grape", stacks: ["go", "typescript"] } };
  const themedOverview: Overview = { ...overview, projects: [tagged.project] };
  const api = {
    "GET /api/v1/overview": { json: themedOverview },
    "GET /api/v1/projects/0x995": { json: tagged },
    "GET /api/v1/settings": { json: { theme: "sunny", themes: [] } },
    "PATCH /api/v1/projects/0x995": { json: { ...tagged.project, theme: "ocean" } },
  };

  it("shows what the project is built with under its name", async () => {
    open("/p/0x995", api);
    const header = await screen.findByTestId("proj-header");
    expect(within(header).getAllByTestId("stack-chip").map((c) => c.textContent)).toEqual(["go", "typescript"]);
  });

  it("puts the project's own theme on the whole page while it is open", async () => {
    open("/p/0x995", api);
    await screen.findByTestId("proj-header");
    await waitFor(() => expect(document.documentElement.dataset.palette).toBe("grape"));
    expect(document.documentElement.dataset.paletteOf).toBe("0x995");
    expect(document.documentElement.style.getPropertyValue("--bg")).toBe(themeVars("grape", "clear")["--bg"]);
  });

  it("lets the human pick a theme for the project, or go back to the global one", async () => {
    const { user, calls } = open("/p/0x995", api);
    await user.click(await screen.findByTestId("proj-menu"));
    expect((await screen.findByTestId("proj-theme-grape")).getAttribute("data-active")).toBe("true");
    await user.click(screen.getByTestId("proj-theme-ocean"));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    expect(calls.find((c) => c.method === "PATCH")!.body).toEqual({ theme: "ocean" });

    await user.click(screen.getByTestId("proj-menu"));
    await user.click(await screen.findByTestId("proj-theme-global"));
    await waitFor(() => expect(calls.filter((c) => c.method === "PATCH")).toHaveLength(2));
    expect(calls.filter((c) => c.method === "PATCH")[1]!.body).toEqual({ theme: "" });
  });
});

describe("standing answer", () => {
  const ruled: ProjectDetail = { ...detail, project: { ...project, standing_answer: { after_minutes: 10 } } };
  const api = {
    "GET /api/v1/projects/0x995": { json: ruled },
    "PATCH /api/v1/projects/0x995": { json: ruled.project },
  };

  it("shows in the header that the project answers some questions by itself", async () => {
    open("/p/0x995", api);
    const pill = await screen.findByTestId("proj-standing");
    expect(pill.textContent).toContain("after 10 minutes");
    expect(pill.getAttribute("title")).toContain("recommended option");
  });

  it("shows no such pill while the project has no rule", async () => {
    open("/p/0x995");
    await screen.findByTestId("proj-header");
    expect(screen.queryByTestId("proj-standing")).toBeNull();
  });

  it("lets the human choose the rule from the project menu, and switch it off", async () => {
    const { user, calls } = open("/p/0x995", api);
    await user.click(await screen.findByTestId("proj-menu"));
    expect((await screen.findByTestId("proj-standing-10")).getAttribute("data-active")).toBe("true");
    await user.click(screen.getByTestId("proj-standing-0"));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    expect(calls.find((c) => c.method === "PATCH")!.body).toEqual({ standing_answer: { enabled: true, after_minutes: 0 } });

    await user.click(screen.getByTestId("proj-menu"));
    await user.click(await screen.findByTestId("proj-standing-off"));
    await waitFor(() => expect(calls.filter((c) => c.method === "PATCH")).toHaveLength(2));
    expect(calls.filter((c) => c.method === "PATCH")[1]!.body).toEqual({ standing_answer: { enabled: false } });
  });
});

describe("renaming a project", () => {
  const renamed = { ...project, name: "Shoe shop" };
  // Once renamed, the server answers with the new name.
  const server = () => {
    let now = detail;
    return {
      "GET /api/v1/projects/0x995": () => ({ json: now }),
      "POST /api/v1/projects/0x995/rename": () => {
        now = { ...detail, project: renamed };
        return { json: renamed };
      },
    };
  };
  const field = () => screen.getByTestId<HTMLInputElement>("proj-name-field");
  const posts = (calls: { method: string }[]) => calls.filter((c) => c.method === "POST");

  it("turns the name into a field, sends the new name and shows it at once", async () => {
    const { user, calls } = open("/p/0x995", server());
    await user.click(await screen.findByRole("button", { name: `Rename ${project.name}` }));
    expect(field().value).toBe(project.name);
    expect(document.activeElement).toBe(field());
    // The old name is selected, so typing replaces it.
    await user.keyboard("Shoe shop{Enter}");
    await waitFor(() => expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Shoe shop"));
    expect(posts(calls)).toHaveLength(1);
    expect(posts(calls)[0]).toMatchObject({ path: "/api/v1/projects/0x995/rename", body: { name: "Shoe shop" } });
    await waitFor(() => expect(document.activeElement).toBe(screen.getByTestId("proj-rename")));
  });

  it("leaves the name alone on Escape, on Cancel and when nothing was changed", async () => {
    const { user, calls } = open("/p/0x995", server());
    await user.click(await screen.findByTestId("proj-rename"));
    await user.keyboard("Something else{Escape}");
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(project.name);
    await user.click(screen.getByTestId("proj-rename"));
    expect(field().value).toBe(project.name);
    await user.keyboard("Something else");
    await user.click(screen.getByTestId("proj-name-cancel"));
    expect(screen.queryByTestId("proj-name-field")).toBeNull();
    await user.click(screen.getByTestId("proj-rename"));
    await user.click(screen.getByTestId("proj-name-save"));
    expect(screen.queryByTestId("proj-name-field")).toBeNull();
    expect(posts(calls)).toHaveLength(0);
  });

  it("does not take an empty name", async () => {
    const { user, calls } = open("/p/0x995", server());
    await user.click(await screen.findByTestId("proj-rename"));
    await user.keyboard("   {Enter}");
    expect(field()).toBeTruthy();
    expect(screen.getByTestId<HTMLButtonElement>("proj-name-save").disabled).toBe(true);
    expect(posts(calls)).toHaveLength(0);
  });

  it("keeps what was typed and says why when the server refuses it", async () => {
    const { user } = open("/p/0x995", {
      "POST /api/v1/projects/0x995/rename": { status: 400, json: { error: { code: "bad_request", message: "the name is too long" } } },
    });
    await user.click(await screen.findByTestId("proj-rename"));
    await user.keyboard("Shoe shop{Enter}");
    expect(await screen.findByText(/the name is too long/)).toBeTruthy();
    expect(field().value).toBe("Shoe shop");
  });
});
