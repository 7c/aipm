import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, RoundStop } from "../api/client";
import { keys } from "../api/queries";
import { askConfirm } from "../components/kit";
import { routes } from "../router";
import { makeDecision, makeMessage, makeProject, makeSession } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient } from "../test/harness";
import { makeTodo } from "../test/fixtures";
import { themeVars } from "../lib/themes";

const working = makeSession({ id: "claude:aa110000", native_id: "aa110000", state: "working" });
const listening = makeSession({ id: "codex:0199a213", agent: "codex", native_id: "0199a213", state: "idle", listening: true });
const stuck = makeSession({
  id: "claude:77aa0000",
  native_id: "77aa0000",
  project_id: null,
  project_handle: null,
  cwd: "/tmp/scratch",
  state: "attention",
  attention_reason: "permission to run npm install",
});

const overview: Overview = {
  projects: [
    makeProject({ id: "p4", handle: "0x0d2", name: "docs-site", attention: "done", now: null, sessions: [] }),
    makeProject({ id: "p3", handle: "0x7aa", name: "search", attention: "working", sessions: [working] }),
    makeProject({
      id: "p1",
      handle: "0x995",
      name: "payments-api",
      attention: "needs_you",
      open_decisions: 1,
      waiting_since: "2026-11-19T10:00:00Z",
      sessions: [listening],
    }),
    makeProject({ id: "p5", handle: "0xb41", name: "mobile-app", attention: "empty", now: null, active_plan: null, sessions: [] }),
  ],
  decisions: [
    makeDecision({ id: "d2", code: "D2", project_handle: "0x3c1", project_name: "infra-remote", question: "Postgres 16 or 17?", options: [] }),
    makeDecision(),
  ],
  waiting: [],
  vault_asks: [],
  untracked_sessions: [stuck],
  last_seq: 12,
};

function open(data: Overview = overview, extra: Parameters<typeof mockApi>[0] = {}, route = "/") {
  const calls = mockApi({ "GET /api/v1/overview": { json: data }, ...extra });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  const client = newQueryClient();
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, client, user: userEvent.setup() };
}

describe("home", () => {
  it("counts the security findings that wait among what needs the human, with the way to them", async () => {
    open({ ...overview, decisions: [], waiting: [], security_waiting: 2 });
    const strip = await screen.findByTestId("needs-you");
    const card = within(strip).getByTestId("security-waits");
    expect(card.textContent).toContain("2 security findings wait for you");
    expect(within(card).getByRole("link", { name: "Look at them" }).getAttribute("href")).toBe("/security?show=needs");
    expect(amberIn(card).length).toBeGreaterThan(0);
    const before = Number(strip.getAttribute("data-count"));
    cleanup();
    open({ ...overview, decisions: [], waiting: [] });
    const without = await screen.findByTestId("needs-you");
    expect(Number(without.getAttribute("data-count"))).toBe(before - 2);
    expect(within(without).queryByTestId("security-waits")).toBeNull();
  });

  it("says on the card of a project whose plans are all archived or abandoned that it has no current plan", async () => {
    open({
      ...overview,
      projects: [
        makeProject({ id: "p6", handle: "0x6a1", name: "old-site", attention: "done", now: null, active_plan: null, plan_count: 2, sessions: [] }),
        makeProject({ id: "p5", handle: "0xb41", name: "mobile-app", attention: "empty", now: null, active_plan: null, plan_count: 0, sessions: [] }),
      ],
    });
    const old = await screen.findByTestId("project-0x6a1");
    expect(old.textContent).toContain("No current plan: its 2 plans are archived or abandoned.");
    expect(old.textContent).not.toContain("No plan uploaded yet");
    expect(screen.getByTestId("project-0xb41").textContent).toContain("No plan uploaded yet.");
  });

  it("lists open decisions in the server's order, each naming its project", async () => {
    open();
    const strip = await screen.findByTestId("needs-you");
    const cards = within(strip).getAllByTestId(/^decision-/);
    expect(cards.map((c) => `${c.getAttribute("data-project")}/${c.getAttribute("data-testid")}`)).toEqual([
      "0x3c1/decision-D2",
      "0x995/decision-D4",
    ]);
    expect(within(cards[0]!).getByTestId("dc-project").textContent).toBe("infra-remote0x3c1");
  });

  it("counts an agent stuck at a terminal prompt among what needs you", async () => {
    open();
    const strip = await screen.findByTestId("needs-you");
    expect(strip.getAttribute("data-count")).toBe("3");
    const wait = within(strip).getByTestId("terminal-wait");
    expect(wait.textContent).toContain("Claude is waiting for you in its terminal");
    expect(wait.textContent).toContain("permission to run npm install");
  });

  it("lists a module that waits on the human without a question, answered in place", async () => {
    const look = makeTodo({ id: "t5", code: "T5", title: "Look through the site", owner: "human", project_handle: "0x995" });
    const { user, calls } = open(
      {
        ...overview,
        waiting: [
          {
            id: "waiting:item-M4",
            kind: "waiting",
            project_handle: "0x995",
            project_name: "payments-api",
            title: "Your look through the site",
            detail: "Review rounds are live; waiting for your look (T5)",
            waiting_seconds: 8 * 3600 + 15 * 60,
            url: "/p/0x995?plan=PL2&item=M4",
            item_path: "M4",
            item_ref: "M4",
            plan_code: "PL2",
            todos: [look],
          },
        ],
      },
      {
        "PATCH /api/v1/todos/t5": { json: { ...look, state: "done" } },
        "POST /api/v1/projects/0x995/notes": { status: 201, json: makeMessage({ id: "m9", body: "Looks good" }) },
      },
    );
    const strip = await screen.findByTestId("needs-you");
    expect(strip.getAttribute("data-count")).toBe("4");
    const card = within(strip).getByTestId("waiting-item");
    expect(card.textContent).toContain("Your look through the site");
    expect(card.textContent).toContain("M4");
    expect(card.textContent).toContain("payments-api");
    expect(card.textContent).toContain("waiting on you");
    expect(card.textContent).toContain("for 8h 15m");
    expect(card.textContent).toContain("waiting for your look (T5)");
    expect(within(card).getByTestId("waiting-item-link").getAttribute("href")).toBe("/p/0x995?plan=PL2&item=M4");
    // The badge in the bar counts it with the questions.
    expect(screen.getByTestId("needs-you-count").textContent).toContain("3");
    expect(screen.getByTestId("needs-you-count").getAttribute("title")).toBe("2 open decisions and 1 module or phase waiting for you");

    await user.click(within(card).getByTestId("waits-todo-tick"));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/todos/t5", body: { done: true } }));
    await user.click(within(card).getByTestId("waits-reply"));
    await user.type(within(card).getByTestId("note-text"), "Looks good");
    await user.click(within(card).getByTestId("note-send"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")).toMatchObject({
        path: "/api/v1/projects/0x995/notes",
        body: { body: "Looks good", item: "M4", plan: "PL2" },
      }),
    );
  });

  it("lists a todo on which an agent answered, with the exchange, answered in place", async () => {
    const machine = makeTodo({
      id: "t7", code: "T7", title: "Order a larger machine", owner: "human", project_handle: "0x995",
      replies: [
      { id: "r1", by: "human", human: true, kind: "reply", text: "Which size do you mean?", created_at: "2026-11-19T09:05:00Z", message_id: "msg_1" },
      { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: "2026-11-19T09:10:00Z" },
    ],
    });
    const { user, calls } = open(
      {
        ...overview,
        waiting: [
          {
            id: "todo:t7", kind: "todo_answered", project_handle: "0x995", project_name: "payments-api", title: machine.title,
            detail: "The 64 GB one", waiting_seconds: 1500, url: "/p/0x995/todos", agent: "claude", todos: [machine],
          },
        ],
      },
      { "PATCH /api/v1/todos/t7": { json: machine } },
    );
    const strip = await screen.findByTestId("needs-you");
    expect(strip.getAttribute("data-count")).toBe("4");
    const card = within(strip).getByTestId("answered-todo");
    for (const words of ["Order a larger machine", "T7", "Claude answered", "payments-api", "for 25m", "Which size do you mean?", "The 64 GB one"]) {
      expect(card.textContent).toContain(words);
    }
    expect(within(card).getByTestId("answered-todo-link").getAttribute("href")).toBe("/p/0x995/todos");
    expect(within(strip).queryByTestId("waiting-item")).toBeNull();
    expect(screen.getByTestId("needs-you-count").getAttribute("title")).toBe("2 open decisions and 1 answered todo waiting for you");

    await user.click(within(card).getByTestId("todo-reply"));
    await user.type(within(card).getByTestId("todo-answer-text"), "Order it");
    await user.click(within(card).getByTestId("todo-answer-send"));
    const last = () => calls.filter((c) => c.method === "PATCH").at(-1);
    await waitFor(() => expect(last()).toMatchObject({ path: "/api/v1/todos/t7", body: { reply: "Order it" } }));
    await user.click(within(card).getByTestId("todo-done"));
    await waitFor(() => expect(last()?.body).toEqual({ done: true }));
    await user.click(within(card).getByTestId("todo-not-needed"));
    await user.click(within(card).getByTestId("todo-answer-close"));
    await waitFor(() => expect(last()?.body).toEqual({ not_needed: true }));
  });

  describe("a reply being written when its todo leaves the list", () => {
    const answered = (n: number, title: string): RoundStop => ({
      id: `todo:t${n}`, kind: "todo_answered", project_handle: "0x995", project_name: "payments-api", title,
      detail: "The 64 GB one", waiting_seconds: 1500 - n, url: "/p/0x995/todos", agent: "claude",
      todos: [
        makeTodo({
          id: `t${n}`, code: `T${n}`, title, owner: "human", project_handle: "0x995",
          replies: [
            { id: `r${n}`, by: "human", human: true, kind: "reply", text: "Which size do you mean?", created_at: "2026-11-19T09:05:00Z" },
            { id: `s${n}`, by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: `2026-11-19T09:1${n}:00Z` },
          ],
        }),
      ],
    });
    const quiet = { ...overview, decisions: [], untracked_sessions: [] };
    /** Three answered todos, and words on the second one when the server's list becomes `then`. */
    async function writing(then: RoundStop[]) {
      let waiting = [answered(1, "Pay the invoice"), answered(2, "Order a larger machine"), answered(3, "Renew the domain")];
      const w = open(quiet, {
        "GET /api/v1/overview": () => ({ json: { ...quiet, waiting } }),
        "PATCH /api/v1/todos/t2": { json: makeTodo({ id: "t2" }) },
      });
      const cards = () => screen.queryAllByTestId("answered-todo").map((c) => c.getAttribute("data-todo"));
      await waitFor(() => expect(cards()).toEqual(["T1", "T2", "T3"]));
      await w.user.click(within(screen.getAllByTestId("answered-todo")[1]!).getByTestId("todo-reply"));
      await w.user.type(screen.getByTestId("todo-answer-text"), "A long answer");
      expect(screen.queryByTestId("answered-moved-on")).toBeNull();
      waiting = then;
      await act(() => w.client.refetchQueries({ queryKey: keys.overview }));
      return { ...w, cards };
    }

    it("keeps the card and the words until they are sent", async () => {
      const w = await writing([]);
      await waitFor(() => expect(w.cards()).toEqual(["T2"]));
      const words = screen.getByTestId("todo-answer-text") as HTMLTextAreaElement;
      expect(words.value).toBe("A long answer");
      expect(document.activeElement).toBe(words);
      expect(screen.getByTestId("answered-moved-on").textContent).toContain("This moved on while you were writing. Your words are kept here");
      expect(screen.queryByTestId("needs-you-empty")).toBeNull();
      // It does not count as waiting any more.
      expect(screen.getByTestId("needs-you").getAttribute("data-count")).toBe("0");
      await w.user.click(screen.getByTestId("todo-answer-send"));
      await waitFor(() => expect(w.calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/todos/t2", body: { reply: "A long answer" } }));
      await screen.findByTestId("needs-you-empty");
      expect(w.cards()).toEqual([]);
    });

    it("leaves the card where it was, and lets it go when the reply is cancelled", async () => {
      const w = await writing([answered(1, "Pay the invoice"), answered(3, "Renew the domain")]);
      await screen.findByTestId("answered-moved-on");
      expect(w.cards()).toEqual(["T1", "T2", "T3"]);
      await w.user.click(screen.getByRole("button", { name: "Cancel" }));
      await waitFor(() => expect(w.cards()).toEqual(["T1", "T3"]));
      expect(w.calls.some((c) => c.method === "PATCH")).toBe(false);
    });
  });

  it("keeps the page, and words being written, while the server cannot be reached", async () => {
    let up = true;
    const todo = makeTodo({
      id: "t1", code: "T1", title: "Order a larger machine", owner: "human", project_handle: "0x995",
      replies: [{ id: "s1", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: "2026-11-19T09:10:00Z" }],
    });
    const stop: RoundStop = {
      id: "todo:t1", kind: "todo_answered", project_handle: "0x995", project_name: "payments-api", title: todo.title,
      detail: "The 64 GB one", waiting_seconds: 60, url: "/p/0x995/todos", agent: "claude", todos: [todo],
    };
    const { user, client } = open(overview, {
      "GET /api/v1/overview": () => (up ? { json: { ...overview, waiting: [stop] } } : { status: 502, json: { error: { code: "bad_gateway", message: "restarting" } } }),
    });
    await user.click(within(await screen.findByTestId("answered-todo")).getByTestId("todo-reply"));
    await user.type(screen.getByTestId("todo-answer-text"), "A long answer");
    up = false;
    await act(async () => {
      await client.refetchQueries({ queryKey: keys.overview });
      await new Promise((r) => setTimeout(r, 30)); // the page hears of it a moment later
    });
    expect(client.getQueryState(keys.overview)?.status).toBe("error");
    expect((screen.getByTestId("todo-answer-text") as HTMLTextAreaElement).value).toBe("A long answer");
  });

  it("shows what an agent answered on a todo that a module waits on", async () => {
    const machine = makeTodo({
      id: "t7", code: "T7", title: "Order a larger machine", owner: "human", project_handle: "0x995",
      replies: [
      { id: "r1", by: "human", human: true, kind: "reply", text: "Which size do you mean?", created_at: "2026-11-19T09:05:00Z", message_id: "msg_1" },
      { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: "2026-11-19T09:10:00Z" },
    ],
    });
    open({
      ...overview,
      waiting: [
        {
          id: "waiting:item-M4", kind: "waiting", project_handle: "0x995", project_name: "payments-api", title: "Move the database",
          waiting_seconds: 60, url: "/p/0x995?plan=PL2&item=M4", item_path: "M4", item_ref: "M4", plan_code: "PL2",
          todos: [machine, makeTodo({ id: "t8", code: "T8", title: "Choose the day", owner: "human" })],
        },
      ],
    });
    const card = await screen.findByTestId("waiting-item");
    expect(within(within(card).getByTestId("waits-todo-T7")).getByTestId("todo-exchange").textContent).toContain("The 64 GB one");
    expect(within(within(card).getByTestId("waits-todo-T8")).queryByTestId("todo-exchange")).toBeNull();
  });

  it("orders project cards by who needs you, and shows each one's state", async () => {
    open();
    const projects = await screen.findByTestId("projects");
    const cards = within(projects).getAllByTestId(/^project-/);
    expect(cards.map((c) => c.getAttribute("data-testid"))).toEqual([
      "project-0x995",
      "project-0x7aa",
      "project-0xb41",
      "project-0x0d2",
    ]);
    const first = cards[0]!;
    expect(first.getAttribute("href")).toBe("/p/0x995");
    expect(within(first).getByTestId("attention-pill").textContent).toBe("needs you");
    expect(within(first).getByTestId("now-line").textContent).toBe("Now: Webhook handlers (M6) › Retry logic (P2)");
    expect(within(first).getByTestId("progress-bar").getAttribute("data-done")).toBe("5");
    expect(within(first).getByTestId("open-decisions-line").textContent).toMatch(/^1 decision waiting on you for /);
    expect(first.textContent).toContain("Stripe migration");
    expect(first.textContent).toContain("PL1");
  });

  it("shows each session's agent, state and whether it is listening", async () => {
    open();
    const card = await screen.findByTestId("project-0x995");
    const chip = within(card).getByTestId("session-chip");
    expect(chip.getAttribute("data-state")).toBe("idle");
    expect(chip.getAttribute("data-listening")).toBe("true");
    expect(chip.textContent).toContain("Codex");
    expect(chip.textContent).toContain("listening");
    expect(within(screen.getByTestId("project-0x7aa")).getByTestId("session-chip").getAttribute("data-listening")).toBe("false");
  });

  it("lists untracked sessions with their directory", async () => {
    open();
    const untracked = await screen.findByTestId("untracked-sessions");
    expect(untracked.textContent).toContain("/tmp/scratch");
    expect(within(untracked).getByTestId("session-chip").getAttribute("data-state")).toBe("attention");
  });

  it("puts the number of open decisions in the tab title and the header", async () => {
    open();
    await screen.findByTestId("needs-you");
    await waitFor(() => expect(document.title).toBe("(2) AIPM"));
    expect(screen.getByTestId("needs-you-count").textContent).toBe("2need you");
    expect(screen.getByTestId("live-indicator").getAttribute("data-state")).toBe("connecting");
  });

  it("answers a decision in place", async () => {
    const { user, calls } = open(overview, {
      "POST /api/v1/decisions/d2/answer": { json: makeDecision({ id: "d2", code: "D2", status: "answered" }) },
    });
    const card = within(await screen.findByTestId("needs-you")).getByTestId("decision-D2");
    await user.type(within(card).getByTestId("answer-text"), "17");
    await user.click(within(card).getByTestId("answer-submit"));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ text: "17", version: 1 }));
    expect(calls.find((c) => c.method === "POST")?.path).toBe("/api/v1/decisions/d2/answer");
  });

  it("shows on a project's card how many instructions are lined up next", async () => {
    open({
      ...overview,
      projects: [makeProject({ id: "p3", handle: "0x7aa", name: "search", up_next: 3 }), makeProject({ id: "p4", handle: "0x0d2", name: "docs-site" })],
    });
    const card = await screen.findByTestId("project-0x7aa");
    expect(within(card).getByTestId("card-up-next").textContent).toBe("3 lined up next");
    expect(within(screen.getByTestId("project-0x0d2")).queryByTestId("card-up-next")).toBeNull();
  });

  it("says all clear and explains how projects appear when there is nothing yet", async () => {
    open({ projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 });
    await screen.findByTestId("needs-you-empty");
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Nothing needs you");
    expect(screen.getByTestId("empty-state").textContent).toContain("No projects yet");
    expect(screen.getByTestId("empty-state").textContent).toContain("aipm install claude");
    expect(screen.getByTestId("empty-state").textContent).toContain("aipm install antigravity");
    expect(screen.queryByTestId("untracked-sessions")).toBeNull();
    await waitFor(() => expect(document.title).toBe("AIPM"));
    expect(screen.queryByTestId("needs-you-count")).toBeNull();
  });

  it("says the server cannot be reached", async () => {
    open(overview, { "GET /api/v1/overview": { status: 500, json: { error: { code: "boom", message: "Database is locked." } } } });
    expect((await screen.findByTestId("error-note")).textContent).toBe("Database is locked.");
  });

  it("says first how much needs the human, with the ways to go through it", async () => {
    open(overview, { "GET /api/v1/rounds": { json: { stops: [{}, {}, {}], snoozed: 0, todos: 5 } } });
    const needs = await screen.findByTestId("needs-you");
    expect(within(needs).getByRole("heading", { level: 1 }).textContent).toBe("3 things need you");
    expect((await within(needs).findByTestId("rounds-start")).textContent).toContain("3");
    expect(within(needs).getByTestId("todo-rounds-start").textContent).toContain("5");
    // Before the projects, and before what is only news.
    expect(needs.compareDocumentPosition(screen.getByTestId("projects")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("puts a project first in which work waits on the human or an agent answered, and says so in its row", async () => {
    const stop = (over: Partial<RoundStop>): RoundStop => ({ id: "item:i1", kind: "waiting", project_handle: "0x0d2", project_name: "docs-site", title: "Look at the site", waiting_seconds: 60, url: "/p/0x0d2", ...over });
    open({ ...overview, decisions: [], waiting: [stop({}), stop({ id: "todo_answered:t1", kind: "todo_answered", todos: [makeTodo()] })] });
    const rows = within(await screen.findByTestId("projects")).getAllByTestId(/^project-/);
    expect(rows.map((r) => r.dataset.testid).slice(0, 2)).toEqual(["project-0x995", "project-0x0d2"]);
    expect(within(rows[1]!).getByTestId("waiting-line").textContent).toBe("1 module or phase waits on you, 1 todo answered for you");
    expect(within(rows[2]!).queryByTestId("waiting-line")).toBeNull();
  });

  it("says that a snoozed question comes back, also when there is no news", async () => {
    open({ ...overview, decisions: [], untracked_sessions: [] }, { "GET /api/v1/rounds": { json: { stops: [], snoozed: 1, todos: 0 } } });
    expect((await screen.findByTestId("snoozed-later")).textContent).toBe("1 snoozed question comes back later.");
    expect(screen.queryByTestId("catchup")).toBeNull();
  });

  it("counts the steps to a first project without calling for the human", async () => {
    open({ projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 }, { "GET /api/v1/me": { json: { role: "human", auth_required: true } }, "GET /api/v1/pairings": { json: [] } });
    const steps = await screen.findByText("On the machine your agent runs on:");
    expect(amberIn(steps.closest("ol")!)).toEqual([]);
  });

  it("goes to the send-off from the Heading out button and the key L", async () => {
    const { router, user } = open();
    await user.click(await screen.findByTestId("heading-out"));
    expect(router.state.location.pathname).toBe("/sendoff");
    await router.navigate("/");
    await screen.findByTestId("needs-you");
    await user.keyboard("l");
    expect(router.state.location.pathname).toBe("/sendoff");
  });

  it("does not leave for the send-off when L is typed into a field", async () => {
    const { router, user } = open();
    await screen.findByTestId("needs-you");
    const field = document.createElement("input");
    document.body.append(field);
    field.focus();
    await user.keyboard("l");
    field.remove();
    expect(router.state.location.pathname).toBe("/");
  });

  it("leaves for nothing while a question is open on top of the page", async () => {
    const { router } = open();
    await screen.findByTestId("needs-you");
    void askConfirm({ title: "Really?", description: "", confirmLabel: "Yes" });
    await screen.findByTestId("confirm-dialog");
    fireEvent.keyDown(screen.getByTestId("confirm-dialog"), { key: "l" });
    fireEvent.keyDown(screen.getByTestId("confirm-dialog"), { key: "r" });
    expect(router.state.location.pathname).toBe("/");
    fireEvent.click(screen.getByTestId("confirm-cancel"));
    await waitFor(() => expect(screen.queryByTestId("confirm-dialog")).toBeNull());
    fireEvent.keyDown(document.body, { key: "l" });
    await waitFor(() => expect(router.state.location.pathname).toBe("/sendoff"));
  });

  it("opens the palette from the header", async () => {
    const { user } = open();
    await screen.findByTestId("needs-you");
    expect(screen.queryByTestId("palette")).toBeNull();
    await user.click(screen.getByTestId("palette-open"));
    expect(await screen.findByTestId("palette-input")).toBeTruthy();
    await waitFor(() => expect(screen.getAllByTestId("palette-result").length).toBeGreaterThan(0));
  });
});

describe("themes and stacks on the home screen", () => {
  const themed: Overview = {
    ...overview,
    projects: overview.projects.map((p) =>
      p.handle === "0x995" ? { ...p, theme: "berry", stacks: ["go", "react"] } : p,
    ),
  };

  function openThemed(route = "/", settingsTheme = "ocean") {
    const calls = mockApi({
      "GET /api/v1/overview": { json: themed },
      "GET /api/v1/settings": { json: { theme: settingsTheme, themes: ["sunny", "ocean", "forest", "berry", "tangerine", "grape", "slate"] } },
      "PATCH /api/v1/settings": (call) => ({ json: { theme: (call.body as { theme: string }).theme, themes: [] } }),
      "GET /api/v1/projects/0x995": { status: 404, json: { error: { code: "not_found", message: "no" } } },
      "GET /api/v1/events": { json: [] },
    });
    const router = createMemoryRouter(routes, { initialEntries: [route] });
    render(
      <QueryClientProvider client={newQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    return { calls, router, user: userEvent.setup() };
  }

  it("shows what a project is built with", async () => {
    openThemed();
    const card = await screen.findByTestId("project-0x995");
    expect(within(card).getAllByTestId("stack-chip").map((c) => c.textContent)).toEqual(["go", "react"]);
    expect(within(await screen.findByTestId("project-0x7aa")).queryByTestId("stack-chip")).toBeNull();
  });

  it("marks a project's row and its questions with the colour of the project's own theme", async () => {
    openThemed();
    const card = await screen.findByTestId("project-0x995");
    expect(card.getAttribute("data-theme-name")).toBe("berry");
    expect(card.style.getPropertyValue("--mark")).toBe(themeVars("berry")["--primary"]);
    // Its question in "Needs you" carries the same colour, so it is recognised at a glance.
    const question = screen.getByTestId("decision-D4");
    expect(question.getAttribute("data-theme-name")).toBe("berry");
    expect(question.style.getPropertyValue("--mark")).toBe(themeVars("berry")["--primary"]);
    // A project without a theme of its own just uses the global one.
    const plain = screen.getByTestId("project-0x7aa");
    expect(plain.getAttribute("data-theme-name")).toBeNull();
    expect(plain.style.getPropertyValue("--mark")).toBe("");
  });

  it("puts the global theme on the page and lets the human change it", async () => {
    const { user, calls } = openThemed();
    await waitFor(() => expect(document.documentElement.dataset.palette).toBe("ocean"));
    expect(document.documentElement.style.getPropertyValue("--bg")).toBe(themeVars("ocean")["--bg"]);

    await user.click(await screen.findByTestId("colour-theme"));
    await user.click(await screen.findByTestId("colour-theme-option-forest"));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH" && c.path === "/api/v1/settings")).toBe(true));
    expect(calls.find((c) => c.method === "PATCH")!.body).toEqual({ theme: "forest" });
    await waitFor(() => expect(document.documentElement.dataset.palette).toBe("forest"));
  });

  it("remembers the colours so the next page load paints them at once", async () => {
    openThemed();
    await waitFor(() => expect(localStorage.getItem("aipm.palettes")).toContain("ocean"));
    const cache = JSON.parse(localStorage.getItem("aipm.palettes")!);
    expect(cache.global.name).toBe("ocean");
    expect(cache.projects["0x995"].name).toBe("berry");
    expect(cache.projects["0x995"].vars["--bg"]).toContain("light-dark(");
  });
});

describe("filtering projects by stack", () => {
  const tagged: Overview = {
    ...overview,
    projects: overview.projects.map((p) => {
      if (p.handle === "0x995") return { ...p, stacks: ["go", "react"] };
      if (p.handle === "0x7aa") return { ...p, stacks: ["rust"] };
      if (p.handle === "0x0d2") return { ...p, stacks: ["react"] };
      return p;
    }),
  };
  const shown = () => screen.getAllByTestId(/^project-0x/).map((c) => c.getAttribute("data-testid"));

  it("offers the stacks in use, most used first, with how many projects each has", async () => {
    open(tagged);
    const bar = await screen.findByTestId("stack-filter");
    const text = (key: string) => within(bar).getByTestId(`stack-filter-${key}`).textContent;
    expect(within(bar).getAllByTestId(/^stack-filter-/).map((b) => b.getAttribute("data-testid"))).toEqual([
      "stack-filter-all",
      "stack-filter-react",
      "stack-filter-go",
      "stack-filter-rust",
    ]);
    expect(text("all")).toBe("All4");
    expect(text("react")).toBe("react2");
    expect(text("rust")).toBe("rust1");
  });

  it("shows only the projects built with the chosen stack, and the link remembers it", async () => {
    const { user, router } = open(tagged);
    await user.click(await screen.findByTestId("stack-filter-react"));
    await waitFor(() => expect(shown().sort()).toEqual(["project-0x0d2", "project-0x995"]));
    expect(router.state.location.search).toBe("?stack=react");
    expect(screen.getByTestId("stack-filter-react").getAttribute("data-active")).toBe("true");
    await user.click(screen.getByTestId("stack-filter-all"));
    await waitFor(() => expect(shown()).toHaveLength(4));
    expect(router.state.location.search).toBe("");
  });

  it("is not shown when no project has stack tags", async () => {
    open();
    await screen.findByTestId("projects");
    expect(screen.queryByTestId("stack-filter")).toBeNull();
  });
});

describe("home, its projects grouped by who is at work", () => {
  const seen: Overview = {
    ...overview,
    projects: overview.projects.map((p) => ({ ...p, presence: p.handle === "0x7aa" ? ("in_progress" as const) : ("silent" as const) })),
  };
  const names = (list: HTMLElement) => within(list).getAllByTestId(/^project-0x/).map((l) => l.dataset.testid);

  it("does it with the same button as the side", async () => {
    const { user } = open(seen);
    const projects = await screen.findByTestId("projects");
    await user.click(within(projects).getByRole("button", { name: "Group by who is at work" }));
    expect(names(within(projects).getByRole("region", { name: "In progress" }))).toEqual(["project-0x7aa"]);
    expect(names(within(projects).getByRole("region", { name: "Silent" }))).toEqual(["project-0x995", "project-0xb41", "project-0x0d2"]);
    expect(localStorage.getItem("aipm.grouped")).toBe("1");
  });

  it("says nothing about all projects while only some are shown", async () => {
    localStorage.setItem("aipm.grouped", "1");
    open({ ...seen, projects: seen.projects.map((p) => ({ ...p, stacks: p.presence === "silent" ? ["swift"] : ["go"] })) }, {}, "/?stack=go");
    const silent = within(await screen.findByTestId("projects")).getByRole("region", { name: "Silent" });
    expect(silent.textContent).toBe("Silent 0None of those shown.");
  });

  it("groups also where the browser has no room to keep the choice", async () => {
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    try {
      const { user } = open(seen);
      const projects = await screen.findByTestId("projects");
      const button = within(projects).getByRole("button", { name: "Group by who is at work" });
      await user.click(button);
      expect(within(projects).getByRole("region", { name: "Silent" })).toBeTruthy();
      await user.click(button);
      expect(within(projects).queryByRole("region", { name: "Silent" })).toBeNull();
    } finally {
      full.mockRestore();
    }
  });

});

describe("home, what an agent did not acknowledge", () => {
  const late = makeMessage({ id: "m7", status: "delivered", delivered_to: "claude:3f9a1c2e-0000", decision_question: "Keep Stripe v1 webhooks?", unheeded: { minutes: 45, turn_ended: false } });

  it("names the session, how long, and which answer", async () => {
    open(overview, { "GET /api/v1/unheeded": { json: [late, makeMessage({ id: "m8", kind: "note", decision_code: null, body: "Mind the backups\nand the logs", status: "delivered", delivered_to: "codex:0199a213", unheeded: { minutes: 31, turn_ended: true } })] } });
    const section = await screen.findByTestId("unheeded");
    const [first, second] = within(section).getAllByTestId("unheeded-row");
    expect(first!.textContent).toContain("payments-api: Claude 3f9a1c2e worked on for 45m without acknowledging your answer toKeep Stripe v1 webhooks? D4");
    expect(within(first!).getByRole("link").getAttribute("href")).toBe("/p/0x995/decisions?d=D4");
    expect(second!.textContent).toContain("ended its turn without acknowledging your note“Mind the backups”");
    expect(amberIn(section)).toEqual([]);
  });

  it("calls a question about feedback or a finding what it is, not a note", async () => {
    const asked = (id: string, kind: "feedback" | "security" | "revision", body: string) =>
      makeMessage({ id, kind, decision_code: null, body, status: "delivered", delivered_to: "codex:0199a213", unheeded: { minutes: 12, turn_ended: true } });
    open(overview, { "GET /api/v1/unheeded": { json: [asked("m1", "feedback", "Which version was it?"), asked("m2", "security", "Is the fix out?"), asked("m3", "revision", "Name the cost")] } });
    const rows = within(await screen.findByTestId("unheeded")).getAllByTestId("unheeded-row");
    expect(rows[0]!.textContent).toContain("without acknowledging your question about feedback:“Which version was it?”");
    expect(rows[1]!.textContent).toContain("without acknowledging your question about a security finding:“Is the fix out?”");
    expect(rows[2]!.textContent).toContain("without acknowledging your request to revise a question:“Name the cost”");
    expect(rows.map((r) => r.textContent).join(" ")).not.toContain("your note");
  });

  it("sends it again, or lets it be", async () => {
    let list = [late];
    const { calls, user } = open(overview, {
      "GET /api/v1/unheeded": () => ({ json: list }),
      "POST /api/v1/messages/m7/unheeded": () => {
        list = [];
        return { json: { ...late, status: "queued", unheeded: null } };
      },
    });
    await user.click(await screen.findByTestId("unheeded-again"));
    await waitFor(() => expect(screen.queryByTestId("unheeded")).toBeNull());
    expect(calls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([{ action: "send_again" }]);
  });

  it("is not there when everything was acknowledged", async () => {
    open(overview, { "GET /api/v1/unheeded": { json: [] } });
    await screen.findByTestId("projects");
    expect(screen.queryByTestId("unheeded")).toBeNull();
  });
});

describe("home, how much came in against how much got done", () => {
  it("stands on the row of a project where something did", async () => {
    open({ ...overview, projects: overview.projects.map((p) => (p.handle === "0x995" ? { ...p, week: { added: 12, done: 9 } } : { ...p, week: { added: 0, done: 0 } })) });
    const row = await screen.findByTestId("project-0x995");
    expect(within(row).getByTestId("week-line").textContent).toBe("Last 7 days: 12 modules added, 9 done");
    expect(within(screen.getByTestId("project-0x7aa")).queryByTestId("week-line")).toBeNull();
  });
});
