import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import type { Decision, RoundStop } from "../api/client";
import { keys } from "../api/queries";
import { Picker } from "../components/kit";
import { routes } from "../router";
import { makeDecision, makeProject, makeSession } from "../test/fixtures";
import { mockApi, newQueryClient, renderApp, type Call } from "../test/harness";
import { makeTodo } from "../test/fixtures";
import { RoundsPage } from "./Rounds";

function question(decision: Decision, over: Partial<RoundStop> = {}): RoundStop {
  return {
    id: `decision:${decision.id}`,
    kind: "question",
    project_handle: decision.project_handle,
    project_name: decision.project_name,
    title: decision.question,
    waiting_seconds: 300,
    url: `/p/${decision.project_handle}/decisions?d=${decision.code}`,
    decision,
    agent: "claude",
    ...over,
  };
}

const webhooks = makeDecision({ item_path: "M3/P2", item_title: "Handle v1 events" });
const database = makeDecision({
  id: "d5",
  code: "D5",
  project_handle: "0x7aa",
  project_name: "search",
  question: "Which database for the index?",
  context: "",
  options: [
    { key: "pg", label: "Postgres" },
    { key: "os", label: "OpenSearch" },
    { key: "lite", label: "SQLite" },
  ],
});
const freeText = makeDecision({ id: "d6", code: "D6", question: "What should the banner say?", options: [], context: "" });
const idle: RoundStop = {
  id: "idle:claude:s9",
  kind: "idle",
  project_handle: "0x0d2",
  project_name: "docs-site",
  theme: "forest",
  title: "Claude stopped with the plan unfinished",
  detail: "1 of 3 modules of Search and versioned docs are done.",
  waiting_seconds: 1200,
  url: "/p/0x0d2",
  session: makeSession({ id: "claude:s9", native_id: "s9", state: "idle" }),
  agent: "claude",
};
const review: RoundStop = {
  id: "item:i7",
  kind: "review",
  project_handle: "0x995",
  project_name: "payments-api",
  title: "Checkout page",
  detail: "Ready for a look on staging",
  waiting_seconds: 60,
  url: "/p/0x995?plan=PL1&item=M4",
  item_path: "M4",
  item_id: "i7",
};

// Two questions with the same options, as yes-or-no questions often are.
const yesNo = [
  { key: "yes", label: "Yes", recommended: true },
  { key: "no", label: "No" },
];
const friday = makeDecision({ id: "d7", code: "D7", question: "Ship on Friday?", options: yesNo, context: "" });
const tag = makeDecision({ id: "d8", code: "D8", question: "Tag the release?", options: yesNo, context: "" });

interface World {
  stops: RoundStop[];
  calls: Call[];
  user: ReturnType<typeof userEvent.setup>;
  client: QueryClient;
}

function start(stops: RoundStop[], undoMs = 30, replies: Parameters<typeof mockApi>[0] = {}, beside?: ReactNode, route = "/rounds"): World {
  const world = { stops: [...stops] } as World;
  const drop = (id: string) => {
    world.stops = world.stops.filter((s) => s.id !== id);
  };
  const answered = (d: Decision) => (call: Call) => {
    drop(`decision:${d.id}`);
    const body = call.body as { option?: string; text?: string };
    return { json: { ...d, status: "answered", answer_option: body.option ?? null, answer_text: body.text ?? null } };
  };
  world.calls = mockApi({
    "GET /api/v1/rounds": () => ({ json: { stops: world.stops, snoozed: 0, todos: 0 } }),
    ...Object.fromEntries([webhooks, database, freeText, friday, tag].map((d) => [`POST /api/v1/decisions/${d.id}/answer`, answered(d)])),
    "POST /api/v1/decisions/d4/snooze": () => {
      drop("decision:d4");
      return { json: { ...webhooks, snoozed_until: "2026-11-19T12:00:00Z" } };
    },
    "POST /api/v1/items/i7/review": () => {
      drop("item:i7");
      return { json: {} };
    },
    "POST /api/v1/projects/0x0d2/notes": { status: 201, json: { id: "m1" } },
    "POST /api/v1/projects/0x995/notes": { status: 201, json: { id: "m2" } },
    "GET /api/v1/decisions/d4": {
      json: {
        ...webhooks,
        status: "answered",
        answer_option: "drop",
        delivery: { message_id: "m9", status: "delivered", via: "idle-wake", session: "claude:3f9a1c2e-0000", at: "2026-11-19T10:05:00Z" },
      },
    },
    "GET /api/v1/decisions/d5": { json: { ...database, status: "answered", delivery: { message_id: "m8", status: "queued" } } },
    ...replies,
  });
  // Only /rounds shows the page, so leaving it unmounts the page as in the app.
  world.client = renderApp(<RoundsPage undoMs={undoMs} todos={route !== "/rounds"} />, {
    route,
    path: route.split("?")[0],
    wrap: (page) => (
      <>
        {beside}
        {page}
      </>
    ),
  }).client;
  world.user = userEvent.setup();
  return world;
}

/** The server's list changes, as it does when an agent moves on by itself. */
async function serverNow(w: World, stops: RoundStop[]) {
  w.stops = stops;
  await w.client.refetchQueries({ queryKey: keys.rounds });
}

const stop = () => screen.getByTestId("round-stop");
const sent = (w: World, path: string) => w.calls.filter((c) => c.method === "POST" && c.path === path);
const where = () => screen.getByTestId("where").textContent;

afterEach(() => {
  document.body.innerHTML = "";
});

describe("rounds", () => {
  it("shows one thing at a time, in the server's order, with numbered options", async () => {
    start([question(webhooks), question(database), idle]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    expect(screen.getByTestId("round-progress").textContent).toContain("1 of 3");
    expect(stop().textContent).toContain("payments-api");
    expect(stop().textContent).toContain("blocks Handle v1 events");
    expect(stop().textContent).not.toContain("not blocking");
    const options = screen.getAllByTestId("round-option");
    expect(options.map((o) => o.getAttribute("data-key"))).toEqual(["drop", "keep"]);
    expect(options[0]!.textContent).toContain("1");
    expect(options[0]!.textContent).toContain("agent recommends");
    expect(options[1]!.textContent).toContain("2");
  });

  it("says what a question that does not block is about, not that it blocks it", async () => {
    start([question({ ...webhooks, blocking: false })]);
    await waitFor(() => expect(stop().textContent).toContain("about Handle v1 events"));
    expect(stop().textContent).toContain("not blocking");
    expect(stop().textContent).not.toContain("blocks");
  });

  it("says when the project's standing answer would take the question", async () => {
    start([question(makeDecision({ blocking: false, auto_answer_at: "2026-11-21T14:20:00Z" }))]);
    await waitFor(() => expect(screen.getByTestId("round-auto-at").textContent).toContain("unless you answer first"));
  });

  it("answers with one key and moves on; the answer is sent after a moment", async () => {
    // The window must outlast a busy machine between the key and the first look at the undo bar.
    const w = start([question(webhooks), question(database)], 1000);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("2");
    await waitFor(() => expect(stop().textContent).toContain("Which database for the index?"));
    expect(screen.getByTestId("round-undo").textContent).toContain("Keep both");
    expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(0);
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1), { timeout: 3000 });
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep", version: 1 });
  });

  it("gives the answer of the last time again with one press", async () => {
    const again = { ...webhooks, asked_before: { id: "d1", code: "D1", question: webhooks.question, answer: "Keep both — until May", answer_option: "keep", answer_text: "until May", answered_at: "2026-11-18T09:00:00Z" } };
    const { user, calls } = start([question(again)]);
    expect((await screen.findByTestId("asked-before")).textContent).toContain("Keep both — until May");
    await user.click(screen.getByTestId("same-answer"));
    await waitFor(() => expect(calls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([{ option: "keep", text: "until May", version: 1 }]));
  });

  it("takes the agent's recommendation with Enter", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "drop", version: 1 });
  });

  it("takes an answer back with Z before it is sent", async () => {
    const w = start([question(webhooks), question(database)], 400);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await w.user.keyboard("z");
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    expect(screen.queryByTestId("round-undo")).toBeNull();
    await new Promise((r) => setTimeout(r, 500));
    expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(0);
  });

  it("does nothing on a key that means nothing here", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("7q");
    expect(stop().textContent).toContain("Keep Stripe v1 webhooks?");
    expect(screen.queryByTestId("round-undo")).toBeNull();
  });

  it("leaves the keys to a menu that is open", async () => {
    const chosen: string[] = [];
    const picker = (
      <Picker label="Colour theme" testId="colour-theme" value="1 red" onChange={(v) => chosen.push(v)}
        options={[{ value: "1 red", label: "1 red" }, { value: "2 blue", label: "2 blue" }]} />
    );
    const w = start([question(webhooks), question(database)], 60_000, {}, picker);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.click(screen.getByTestId("colour-theme"));
    await screen.findByRole("option", { name: "2 blue" });
    await w.user.keyboard("2x");
    expect(stop().textContent).toContain("Keep Stripe v1 webhooks?");
    expect(screen.queryByTestId("round-undo")).toBeNull();
    await w.user.keyboard("{Enter}");
    expect(chosen).toEqual(["2 blue"]);
    expect(stop().textContent).toContain("Keep Stripe v1 webhooks?");
    // Closed, the keys are those of the round again.
    await waitFor(() => expect(screen.queryByRole("option", { name: "2 blue" })).toBeNull());
    act(() => (document.activeElement as HTMLElement | null)?.blur());
    await w.user.keyboard("2");
    await waitFor(() => expect(stop().textContent).toContain("Which database for the index?"));
  });

  it("closes a question that was answered in the chat with C, which can be taken back", async () => {
    const w = start([question(webhooks), question(database)], 60_000, {
      "POST /api/v1/decisions/dismiss": { json: [{ ...webhooks, status: "dismissed", dismissed_as: "in_chat" }] },
    });
    await screen.findByText("Keep Stripe v1 webhooks?");
    await w.user.keyboard("c");
    await screen.findByText("Which database for the index?");
    expect(screen.getByTestId("round-undo").textContent).toContain("I answered in the chat");
    expect(sent(w, "/api/v1/decisions/dismiss")).toHaveLength(0);
    await w.user.keyboard("z");
    await screen.findByText("Keep Stripe v1 webhooks?");
    // A note written before goes along, as it does with an answer.
    await w.user.keyboard("n");
    await w.user.type(screen.getByTestId("round-note"), "both of them{Enter}");
    await w.user.keyboard("x");
    await w.user.keyboard("{Escape}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/dismiss")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/dismiss")[0]!.body).toEqual({ decisions: ["d4"], reason: "not_needed", note: "both of them" });
    const summary = await screen.findByTestId("round-summary");
    expect(summary.textContent).toContain("1 dismissed");
    expect(within(screen.getByTestId("round-summary-dismissed")).getByText(/Not needed any more/)).toBeTruthy();
  });

  it("snoozes a question for an hour with S", async () => {
    const w = start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("s");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/snooze")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/snooze")[0]!.body).toEqual({ minutes: 60 });
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
  });

  it("skips with the right arrow and goes back with the left", async () => {
    const w = start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    expect(screen.getByTestId("round-progress").textContent).toContain("2 of 2");
    await w.user.keyboard("{ArrowLeft}");
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
  });

  it("attaches a note to the answer: N, type, Enter, then choose", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("n");
    const field = await screen.findByTestId("round-note");
    expect(document.activeElement).toBe(field);
    // Typing a digit into the note is typing, not choosing.
    await w.user.type(field, "until 1 March{Enter}");
    expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(0);
    await waitFor(() => expect(screen.getByTestId("round-attached").textContent).toContain("until 1 March"));
    await w.user.keyboard("2");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep", text: "until 1 March", version: 1 });
  });

  it("answers a question without options by typing", async () => {
    const w = start([question(freeText)]);
    await waitFor(() => expect(stop().textContent).toContain("What should the banner say?"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Back at nine{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d6/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d6/answer")[0]!.body).toEqual({ text: "Back at nine", version: 1 });
  });

  it("sends a note to an agent that stopped", async () => {
    const w = start([idle]);
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped with the plan unfinished"));
    expect(stop().textContent).toContain("1 of 3 modules");
    expect(stop().getAttribute("data-theme-name")).toBe("forest");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Carry on with the search index{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/projects/0x0d2/notes")).toHaveLength(1));
    expect(sent(w, "/api/v1/projects/0x0d2/notes")[0]!.body).toEqual({ body: "Carry on with the search index" });
  });

  it("accepts work in review with Enter, and one press takes it back", async () => {
    const w = start([review], 5000);
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    expect(stop().textContent).toContain("Ready for a look on staging");
    await w.user.keyboard("{Enter}");
    await screen.findByTestId("round-summary");
    expect(screen.getByTestId("round-summary-accepted").textContent).toContain("Checkout page");
    // Finishing sent it.
    await waitFor(() => expect(sent(w, "/api/v1/items/i7/review")).toHaveLength(1));
    expect(sent(w, "/api/v1/items/i7/review")[0]!.body).toEqual({ accept: true });

    cleanup();
    const again = start([review, idle], 5000);
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    await again.user.click(screen.getByTestId("round-review-accept"));
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped"));
    await again.user.keyboard("z");
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    expect(sent(again, "/api/v1/items/i7/review")).toHaveLength(0);
  });

  it("sends work in review back with N and what is missing", async () => {
    const w = start([review]);
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    expect(screen.getByTestId("round-add-note").textContent).toContain("Send back");
    await w.user.keyboard("n");
    // Nothing goes back without a word why.
    expect((await screen.findByTestId("round-send-note")).hasAttribute("disabled")).toBe(true);
    await w.user.type(await screen.findByTestId("round-note"), "The total is wrong{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/items/i7/review")).toHaveLength(1));
    expect(sent(w, "/api/v1/items/i7/review")[0]!.body).toEqual({ accept: false, note: "The total is wrong" });
    expect((await screen.findByTestId("round-summary-sent-back")).textContent).toContain("You wrote: The total is wrong");
  });

  it("shows work again that was sent back and is in review once more", async () => {
    const w = start([{ ...review, since: "2026-11-19T10:00:00Z" }, idle]);
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "The total is wrong{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/items/i7/review")).toHaveLength(1));
    w.stops = [idle, { ...review, detail: "The total is right now", since: "2026-11-19T10:20:00Z" }];
    await act(() => w.client.refetchQueries({ queryKey: keys.rounds }));
    await w.user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("The total is right now"));
  });

  it("keeps the words of what could not be sent back", async () => {
    const w = start([review, idle], 0, { "POST /api/v1/items/i7/review": { status: 502, json: { error: { code: "bad_gateway", message: "The server cannot be reached" } } } });
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "The total is wrong{Enter}");
    expect((await screen.findByText(/cannot be reached/)).textContent).toContain("The total is wrong");
  });

  it("sends what is being written along with the same answer", async () => {
    const again = { ...webhooks, asked_before: { id: "d1", code: "D1", question: webhooks.question, answer: "Keep both", answer_option: "keep", answer_text: null, answered_at: "2026-11-18T09:00:00Z" } };
    const w = start([{ id: "decision:d4", kind: "question", project_handle: "0x995", project_name: "payments-api", title: again.question, waiting_seconds: 3, url: "/", decision: again, agent: "claude" }, idle]);
    await screen.findByTestId("same-answer");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "but tell the partners");
    await w.user.click(screen.getByTestId("same-answer"));
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep", text: "but tell the partners", version: 1 });
  });

  it("accepts with a word to go along", async () => {
    const w = start([review]);
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Nice, thank you");
    await w.user.click(screen.getByTestId("round-review-accept"));
    await waitFor(() => expect(sent(w, "/api/v1/items/i7/review")).toHaveLength(1));
    expect(sent(w, "/api/v1/items/i7/review")[0]!.body).toEqual({ accept: true, note: "Nice, thank you" });
  });

  it("opens the work again when it could not be sent, for example because the agent went on with it", async () => {
    const w = start([review, idle], 0, { "POST /api/v1/items/i7/review": { status: 409, json: { error: { code: "conflict", message: "Checkout page (M4) is not in review any more: it is in progress" } } } });
    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    await w.user.keyboard("{Enter}");
    await screen.findByText(/not in review any more/);
  });

  it("answers a module that waits on the human: their todo ticked off in place, or a reply about it", async () => {
    const look = makeTodo({ id: "t5", code: "T5", title: "Look through the site", owner: "human" });
    const base = {
      kind: "waiting" as const,
      project_handle: "0x995",
      project_name: "payments-api",
      waiting_seconds: 3600,
      plan_code: "PL2",
      plan_title: "Partner site",
    };
    const looks: RoundStop = {
      ...base,
      id: "waiting:i9",
      title: "Your look through the site",
      detail: "Review rounds are live; waiting for your look (T5)",
      url: "/p/0x995?plan=PL2&item=M4",
      item_path: "M4",
      item_ref: "M4",
      todos: [look],
    };
    const day: RoundStop = { ...base, id: "waiting:i10", title: "Launch day", url: "/p/0x995?plan=PL2&item=M5", item_path: "M5", item_ref: "M5", todos: [] };
    const w = start([looks, day], 30, { "PATCH /api/v1/todos/t5": { json: { ...look, state: "done" } } });
    await waitFor(() => expect(stop().textContent).toContain("Your look through the site"));
    expect(stop().getAttribute("data-kind")).toBe("waiting");
    for (const words of ["waiting on you", "waits on you", "M4", "in plan Partner site", "PL2", "waiting for your look (T5)", "Look through the site"]) {
      expect(stop().textContent).toContain(words);
    }
    // Ticked off, it goes out a moment later, like an answer, and the round moves on.
    await w.user.click(within(stop()).getByTestId("waits-todo-tick"));
    await waitFor(() => expect(stop().textContent).toContain("Launch day"));
    await waitFor(() => expect(w.calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/todos/t5", body: { done: true } }));

    expect(screen.getByTestId("round-add-note").textContent).toContain("Reply");
    await w.user.keyboard("n");
    const note = await screen.findByTestId("round-note");
    expect(note.getAttribute("placeholder")).toContain("Reply about this");
    await w.user.type(note, "Friday works{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/projects/0x995/notes")).toHaveLength(1));
    expect(sent(w, "/api/v1/projects/0x995/notes")[0]!.body).toEqual({ body: "Friday works", item: "M5", plan: "PL2" });
    const ticked = await screen.findByTestId("round-summary-ticked");
    expect(ticked.textContent).toContain("You ticked off: Look through the site (T5)");
    expect(screen.getByTestId("round-summary").textContent).toContain("2 sent");
  });

  it("goes through todos an agent answered: reply with N, tick off with D, not needed with X", async () => {
    const answered = (n: number, title: string): RoundStop => ({
      id: `todo:t${n}`, kind: "todo_answered", project_handle: "0x995", project_name: "payments-api", title, detail: "The 64 GB one",
      waiting_seconds: 600, url: "/p/0x995/todos", agent: "claude",
      todos: [makeTodo({ id: `t${n}`, code: `T${n}`, title, owner: "human", replies: [
        { id: "r1", by: "human", human: true, kind: "reply", text: "Which size do you mean?", created_at: "2026-11-19T09:05:00Z", message_id: "msg_1" },
        { id: "r2", by: "claude:3f9a1c2e-0000", human: false, kind: "reply", text: "The 64 GB one", created_at: "2026-11-19T09:10:00Z" },
      ] })],
    });
    const ok = { json: makeTodo() };
    const w = start([answered(7, "Order a larger machine"), answered(8, "Renew the domain"), answered(9, "Pick a colour")], 30, {
      "PATCH /api/v1/todos/t7": ok, "PATCH /api/v1/todos/t8": ok, "PATCH /api/v1/todos/t9": ok,
    });
    const patched = (id: string) => w.calls.find((c) => c.method === "PATCH" && c.path === `/api/v1/todos/${id}`)?.body;
    await waitFor(() => expect(stop().textContent).toContain("Order a larger machine"));
    for (const words of ["T7", "answered you", "Which size do you mean?", "The 64 GB one"]) expect(stop().textContent).toContain(words);
    expect(screen.getByTestId("round-add-note").textContent).toContain("Reply");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Order it{Enter}");
    await waitFor(() => expect(patched("t7")).toEqual({ reply: "Order it" }));
    expect(sent(w, "/api/v1/projects/0x995/notes")).toHaveLength(0);

    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await w.user.keyboard("d");
    await waitFor(() => expect(patched("t8")).toEqual({ done: true }));
    await waitFor(() => expect(stop().textContent).toContain("Pick a colour"));
    await w.user.click(screen.getByTestId("round-todo-not-needed"));
    await waitFor(() => expect(patched("t9")).toEqual({ not_needed: true }));

    expect((await screen.findByTestId("round-summary-noted")).textContent).toContain("You wrote: Order it");
    expect(screen.getByTestId("round-summary-ticked").textContent).toContain("Renew the domain (T8)");
    expect(screen.getByTestId("round-summary-dismissed").textContent).toContain("Not needed");
  });

  it("takes a tick back with Z before it is sent", async () => {
    const look = makeTodo({ id: "t5", code: "T5", title: "Look through the site", owner: "human" });
    const w = start(
      [
        {
          id: "waiting:i9",
          kind: "waiting",
          project_handle: "0x995",
          project_name: "payments-api",
          title: "Your look through the site",
          waiting_seconds: 60,
          url: "/p/0x995?plan=PL2&item=M4",
          item_path: "M4",
          plan_code: "PL2",
          todos: [look],
        },
        idle,
      ],
      4000,
    );
    await waitFor(() => expect(stop().textContent).toContain("Your look through the site"));
    await w.user.click(within(stop()).getByTestId("waits-todo-tick"));
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped with the plan unfinished"));
    await w.user.keyboard("z");
    await waitFor(() => expect(stop().textContent).toContain("Your look through the site"));
    expect(w.calls.some((c) => c.method === "PATCH")).toBe(false);
  });

  it("ends with a summary that says whether each answer has reached its agent", async () => {
    const w = start([question(webhooks), question(database), idle]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await w.user.keyboard("3");
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped"));
    await w.user.keyboard("{ArrowRight}");

    const summary = await screen.findByTestId("round-summary");
    await waitFor(() => expect(summary.textContent).toContain("delivered via idle wake"));
    expect(summary.textContent).toContain("Keep Stripe v1 webhooks?");
    expect(summary.textContent).toContain("Drop v1");
    expect(summary.textContent).toContain("SQLite");
    expect(summary.textContent).toContain("on its way");
    expect(screen.getByTestId("round-summary-skipped").textContent).toContain("Claude stopped with the plan unfinished");
    // Both answers were sent, the second one without waiting out its moment.
    expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1);
    expect(sent(w, "/api/v1/decisions/d5/answer")).toHaveLength(1);
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(where()).toBe("/"));
  });

  it("leaves with Esc: straight home when nothing was done", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{Escape}");
    await waitFor(() => expect(where()).toBe("/"));
  });

  it("leaves with Esc: to the summary when something was done", async () => {
    const w = start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1{Escape}");
    await screen.findByTestId("round-summary");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
  });

  it("does not say all clear when the only answer could not be sent", async () => {
    const w = start([question(webhooks)], 30, {
      "POST /api/v1/decisions/d4/answer": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } },
    });
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    await waitFor(() => expect(document.body.textContent).toContain("Drop v1: the disk is full"));
    expect(screen.queryByTestId("round-empty")).toBeNull();
    await w.user.click(within(screen.getByTestId("round-summary")).getByTestId("round-again"));
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
  });

  it("says all clear when nothing needs the human", async () => {
    start([]);
    expect((await screen.findByTestId("round-empty")).textContent).toContain("All clear");
  });

  it("on a phone, a swipe right takes the recommendation and a swipe left skips", async () => {
    const w = start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    const swipe = (from: number, to: number) => {
      fireEvent.pointerDown(stop(), { pointerType: "touch", clientX: from, clientY: 300, pointerId: 1 });
      fireEvent.pointerMove(stop(), { pointerType: "touch", clientX: (from + to) / 2, clientY: 302, pointerId: 1 });
      fireEvent.pointerUp(stop(), { pointerType: "touch", clientX: to, clientY: 304, pointerId: 1 });
    };
    swipe(60, 260);
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")[0]?.body).toEqual({ option: "drop", version: 1 }));
    swipe(260, 60);
    await screen.findByTestId("round-summary");
    expect(sent(w, "/api/v1/decisions/d5/answer")).toHaveLength(0);
  });

  it("has a button for everything a key does", async () => {
    const w = start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    for (const id of ["round-accept", "round-add-note", "round-in-chat", "round-not-needed", "round-snooze", "round-skip", "round-leave"]) {
      expect(screen.getByTestId(id)).toBeTruthy();
    }
    await w.user.click(screen.getAllByTestId("round-option")[1]!);
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")[0]?.body).toEqual({ option: "keep", version: 1 }));
    await w.user.click(await screen.findByTestId("round-skip"));
    await screen.findByTestId("round-summary");
  });

  it("keeps a note being written on its own stop when that stop leaves the round", async () => {
    const w = start([idle, review]);
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped with the plan unfinished"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Carry on with the search index");
    // The agent resumes by itself: its stop drops out of the round while the human writes.
    await serverNow(w, [review]);
    await waitFor(() => expect(stop().textContent!.includes("Checkout page") || screen.queryByTestId("round-moved-on") !== null).toBe(true));
    await w.user.keyboard("{Enter}");
    const notes = () => w.calls.filter((c) => c.method === "POST" && c.path.endsWith("/notes"));
    await waitFor(() => expect(notes()).toHaveLength(1));
    expect(notes().map((c) => [c.path, c.body])).toEqual([["/api/v1/projects/0x0d2/notes", { body: "Carry on with the search index" }]]);
  });

  it("never sends a note kept for a question that left the round with the next question", async () => {
    const w = start([question(friday), question(tag)], 5000);
    await waitFor(() => expect(stop().textContent).toContain("Ship on Friday?"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "only after the freeze{Enter}");
    await screen.findByTestId("round-attached");
    // Answered on another device meanwhile.
    await serverNow(w, [question(tag)]);
    await waitFor(() => expect(stop().textContent!.includes("Tag the release?") || screen.queryByTestId("round-moved-on") !== null).toBe(true));
    if (screen.queryByTestId("round-moved-on")) await w.user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("Tag the release?"));
    expect(screen.queryByTestId("round-attached")).toBeNull();
    await w.user.keyboard("1{ArrowRight}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d8/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d8/answer")[0]!.body).toEqual({ option: "yes", version: 1 });
  });

  it("takes the recommendation with Enter after an option was clicked", async () => {
    const w = start([question(friday), question(tag)]);
    await waitFor(() => expect(stop().textContent).toContain("Ship on Friday?"));
    await w.user.click(screen.getAllByTestId("round-option")[1]!);
    await waitFor(() => expect(stop().textContent).toContain("Tag the release?"));
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d8/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d8/answer")[0]!.body).toEqual({ option: "yes", version: 1 });
    expect(sent(w, "/api/v1/decisions/d7/answer")[0]!.body).toEqual({ option: "no", version: 1 });
  });

  it("answers one question per key press, however long the key is held", async () => {
    const w = start([question(webhooks), question(database), question(friday)], 200);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{1>3}");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d5/answer")).toHaveLength(0);
    expect(sent(w, "/api/v1/decisions/d7/answer")).toHaveLength(0);
    expect(stop().textContent).toContain("Which database");
  });

  it("sends a waiting answer at once, so it survives, when the page is hidden or closed", async () => {
    const w = start([question(webhooks), question(database), question(friday)], 60_000);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("2");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(0);
    window.dispatchEvent(new Event("pagehide"));
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.keepalive).toBe(true);

    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Ship on Friday?"));
    // The tab goes to the background (on a phone, often the last thing before it is closed).
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" });
    try {
      document.dispatchEvent(new Event("visibilitychange"));
      await waitFor(() => expect(sent(w, "/api/v1/decisions/d5/answer")).toHaveLength(1));
    } finally {
      Reflect.deleteProperty(document, "visibilityState");
    }
    expect(sent(w, "/api/v1/decisions/d5/answer")[0]!.keepalive).toBe(true);
  });

  it("says so when an answer sent on leaving the page fails", async () => {
    const w = start([question(webhooks), question(database)], 60_000, {
      "POST /api/v1/decisions/d4/answer": { status: 409, json: { error: { code: "conflict", message: "decision D4 is already answered" } } },
    });
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await w.user.click(within(stop()).getByRole("link", { name: /search/ }));
    await waitFor(() => expect(where()).toBe("/p/0x7aa/decisions?d=D5"));
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect((await screen.findByTestId("toast")).textContent).toContain("already answered");
  });

  it("takes an answer back with Z without carrying the next question's note to it", async () => {
    const w = start([question(webhooks), question(database)], 10_000);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "only for the index{Enter}");
    await screen.findByTestId("round-attached");
    await w.user.keyboard("z");
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    expect(screen.queryByTestId("round-attached")).toBeNull();
    // Choose again, then skip the rest: moving on sends at once.
    await w.user.keyboard("2{ArrowRight}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep", version: 1 });
  });

  it("finishing sends the last answer, so the summary has nothing to take back", async () => {
    const w = start([question(webhooks)], 60_000);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    await screen.findByTestId("round-summary");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(screen.queryByTestId("round-undo")).toBeNull();
    await w.user.keyboard("z");
    expect(screen.getByTestId("round-summary")).toBeTruthy();
    expect(screen.queryByTestId("round-stop")).toBeNull();
  });

  it("makes the links in the summary big enough to tap on a phone", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("1");
    const summary = await screen.findByTestId("round-summary");
    const link = within(summary).getByRole("link", { name: "Keep Stripe v1 webhooks?" });
    expect(link.className.split(" ")).toEqual(expect.arrayContaining(["max-md:min-h-11", "max-md:inline-flex", "max-md:items-center"]));
  });
});

describe("the buttons of a stop", () => {
  const buttons = () => within(stop()).getAllByRole("button").map((b) => b.getAttribute("data-testid"));

  it("puts answering and going on before the other ways to be done with it", async () => {
    start([question(webhooks), question(database)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    const options = ["round-option", "round-option"];
    expect(buttons()).toEqual([...options, "round-accept", "round-add-note", "round-skip", "round-in-chat", "round-not-needed", "round-snooze"]);
    fireEvent.click(screen.getByTestId("round-skip"));
    await waitFor(() => expect(stop().textContent).toContain("Which database"));
    expect(buttons().slice(3)).toEqual(["round-add-note", "round-back", "round-skip", "round-in-chat", "round-not-needed", "round-snooze"]);
  });

  it("says when a todo was added and when it is due", async () => {
    const todo = makeTodo({ id: "t1", code: "T1", title: "Buy a USB stick", owner: "human", project_handle: "0x995", created_at: "2025-12-22T12:00:00Z", due_at: "2099-03-05T12:00:00Z" });
    start([{ id: "open:t1", kind: "todo", project_handle: "0x995", project_name: "payments-api", title: todo.title, todos: [todo], url: "/p/0x995/todos", waiting_seconds: 4 * 86400 }]);
    await screen.findByTestId("round-stop");
    expect(within(stop()).getByTestId("todo-added").textContent).toBe("added Dec 22, 2025");
    expect(within(stop()).getByTestId("todo-due").textContent).toMatch(/^due Mar 5, 2099, in/);
    expect(stop().textContent).toContain("waiting 4d");
  });

  it("does the same with a todo", async () => {
    const todo = makeTodo({ id: "t1", code: "T1", title: "Buy a USB stick", owner: "human", project_handle: "0x995" });
    start([{ id: "open:t1", kind: "todo", project_handle: "0x995", project_name: "payments-api", title: todo.title, todos: [todo], url: "/p/0x995/todos", waiting_seconds: 60 }]);
    await waitFor(() => expect(stop().textContent).toContain("Buy a USB stick"));
    expect(buttons()).toEqual(["round-todo-go", "round-todo-dont", "round-add-note", "round-todo-done", "round-skip", "round-todo-later", "round-todo-not-needed", "round-todo-revise"]);
  });

  it("says why a todo is the human's, and sends one back for a revised version with V", async () => {
    const why = "only you have the login of the registrar, and the launch on Friday waits on it.";
    const said = makeTodo({ id: "t1", code: "T1", title: "Point the domain to the new server", owner: "human", project_handle: "0x995", notes: `Why: ${why}\n\nAt the registrar.`, why, how: "At the registrar." });
    const own = makeTodo({ id: "t2", code: "T2", title: "Call the bank", owner: "human", created_by: "human", project_handle: "0x995" });
    const w = start(
      [
        { id: "open:t1", kind: "todo", project_handle: "0x995", project_name: "payments-api", title: said.title, todos: [said], url: "/p/0x995/todos", waiting_seconds: 60 },
        { id: "open:t2", kind: "todo", project_handle: "0x995", project_name: "payments-api", title: own.title, todos: [own], url: "/p/0x995/todos", waiting_seconds: 60 },
      ],
      30,
      { "PATCH /api/v1/todos/t1": { json: said } },
    );
    await waitFor(() => expect(stop().textContent).toContain("Point the domain to the new server"));
    expect(within(stop()).getByTestId("todo-why").textContent).toBe(`Why${why}`);
    // How to do it follows, and the why is not said twice.
    expect(stop().textContent).toContain("At the registrar.");
    expect(stop().textContent!.split("only you have the login").length).toBe(2);
    expect(screen.getByTestId("round-todo-revise").textContent).toBe("Ask for a revision V");
    // The key that starts the rounds from Home does nothing here: pressed twice, it must not send anything.
    await w.user.keyboard("r");
    // Had it sent the todo back, the round would have moved on, and the request would go out
    // once the moment for Undo is over.
    await new Promise((done) => setTimeout(done, 150));
    expect(stop().textContent).toContain("Point the domain to the new server");
    expect(w.calls.some((c) => c.method === "PATCH")).toBe(false);
    await w.user.keyboard("v");
    await waitFor(() => expect(w.calls.find((c) => c.method === "PATCH" && c.path === "/api/v1/todos/t1")?.body).toEqual({ revise: true }));
    // The human's own todo is nobody else's to reword.
    await waitFor(() => expect(stop().textContent).toContain("Call the bank"));
    expect(screen.queryByTestId("round-todo-revise")).toBeNull();
  });

});

describe("the round of open todos", () => {
  const names: Record<string, string> = { "0x995": "payments-api", "0x7aa": "search", "0x0d2": "docs-site" };
  const todo = (n: number, title: string, over: Parameters<typeof makeTodo>[0] = {}) =>
    makeTodo({ id: `t${n}`, code: `T${n}`, title, owner: "human", notes: "", project_handle: "0x995", ...over });
  const about = (...todos: ReturnType<typeof makeTodo>[]): RoundStop => ({
    id: `open:${todos[0]!.id}`,
    kind: "todo",
    project_handle: todos[0]!.project_handle,
    project_name: names[todos[0]!.project_handle]!,
    title: todos[0]!.title,
    waiting_seconds: 86400,
    url: `/p/${todos[0]!.project_handle}/todos`,
    agent: "claude",
    todos,
  });
  /**
   * Starts the round on a server that keeps the list, and says what each todo was sent. As on the
   * real one, what is left of a request of several projects is named by the first todo left.
   */
  function round(stops: RoundStop[], route = "/rounds/todos", over: Parameters<typeof mockApi>[0] = {}, undoMs = 30) {
    let left = [...stops];
    const ids = stops.flatMap((s) => s.todos!.map((t) => t.id));
    const w = start([], undoMs, {
      "GET /api/v1/rounds/todos": () => ({ json: { stops: left, snoozed: 0, todos: left.length } }),
      "GET /api/v1/overview": {
        json: { projects: Object.entries(names).map(([handle, name]) => makeProject({ id: handle, handle, name })), decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 1 },
      },
      ...Object.fromEntries(
        ids.map((id) => [
          `PATCH /api/v1/todos/${id}`,
          () => {
            left = left.flatMap((s) => {
              const rest = s.todos!.filter((t) => t.id !== id);
              return rest.length === s.todos!.length ? [s] : rest.length > 0 ? [about(...rest)] : [];
            });
            return { json: makeTodo({ id }) };
          },
        ]),
      ),
      ...over,
    }, undefined, route);
    return {
      ...w,
      patched: (id: string) => w.calls.filter((c) => c.method === "PATCH" && c.path === `/api/v1/todos/${id}`).map((c) => c.body),
      /** The list changes by itself, as when an agent answers. */
      listNow: async (change: (left: RoundStop[]) => RoundStop[]) => {
        left = change(left);
        await act(() => w.client.refetchQueries({ queryKey: keys.rounds }));
      },
    };
  }
  /** The same request of three projects. */
  const address = () =>
    about(
      todo(1, "Give the address for error reports"),
      todo(2, "Provide the error reports address", { project_handle: "0x7aa", notes: "For the crawler." }),
      todo(3, "Error reports address for the site", { project_handle: "0x0d2" }),
    );
  const ticked = (code: string) => within(stop()).getByTestId(`round-for-${code}`).getAttribute("aria-checked");
  const full = { status: 500, json: { error: { code: "internal", message: "the disk is full" } } };

  it("answers each with one key: go ahead, don't, done, later, not needed, or a reply", async () => {
    const w = round([
      about(todo(1, "Drop the v1 API?", { notes: "**Nobody** used it for 30 days.", item_path: "M2", item_title: "Clean up" })),
      about(todo(2, "Delete the old logs?")),
      about(todo(3, "Renew the domain")),
      about(todo(4, "Choose a colour")),
      about(todo(5, "Look at the old site")),
      about(todo(6, "Give the size of the machine")),
    ]);
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    expect(stop().getAttribute("data-kind")).toBe("todo");
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Your todos");
    for (const words of ["payments-api", "T1", "Nobody used it for 30 days.", "about Clean up", "M2", "Go ahead", "Don't"]) expect(stop().textContent).toContain(words);
    await w.user.keyboard("1");
    await waitFor(() => expect(w.patched("t1")).toEqual([{ done: true, reply: "Go ahead." }]));
    await waitFor(() => expect(stop().textContent).toContain("Delete the old logs?"));
    await w.user.keyboard("2");
    await waitFor(() => expect(w.patched("t2")).toEqual([{ done: true, reply: "Don't do it." }]));
    await w.user.keyboard("d");
    await waitFor(() => expect(w.patched("t3")).toEqual([{ done: true }]));
    await w.user.keyboard("s");
    await waitFor(() => expect(w.patched("t4")).toEqual([{ later_days: 7 }]));
    await w.user.keyboard("x");
    await waitFor(() => expect(w.patched("t5")).toEqual([{ not_needed: true }]));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "64 GB{Enter}");
    await waitFor(() => expect(w.patched("t6")).toEqual([{ reply: "64 GB" }]));

    expect((await screen.findByTestId("round-summary-answered")).textContent).toContain("You answered: Go ahead");
    expect(screen.getByTestId("round-summary-answered").textContent).not.toContain("on its way");
    expect(screen.getByTestId("round-summary-snoozed").textContent).toContain("Comes back in 1 week");
    expect(screen.getByTestId("round-summary-dismissed").textContent).toContain("Look at the old site");
    expect(screen.getByTestId("round-summary").textContent).toContain("4 sent, 1 not needed, 1 put off, 0 skipped");
    expect(screen.getByTestId("round-summary-noted").textContent).toContain("You wrote: 64 GB");
  });

  it("sends words along with the button that is pressed", async () => {
    const w = round([about(todo(1, "Drop the v1 API?")), about(todo(2, "Renew the domain"))]);
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    await w.user.click(screen.getByTestId("round-add-note"));
    await w.user.type(await screen.findByTestId("round-note"), "But not before Friday");
    await w.user.click(screen.getByTestId("round-todo-go"));
    await waitFor(() => expect(w.patched("t1")).toEqual([{ done: true, reply: "Go ahead. But not before Friday" }]));
    await w.user.click(screen.getByTestId("round-add-note"));
    await w.user.type(await screen.findByTestId("round-note"), "Until 2028");
    await w.user.click(screen.getByTestId("round-todo-done"));
    await waitFor(() => expect(w.patched("t2")).toEqual([{ done: true, reply: "Until 2028" }]));
  });

  it("answers what several projects ask for at once, but for a project that is taken out", async () => {
    const w = round([address()]);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    expect(stop().textContent).toMatch(/^3 projects/);
    expect(document.body.textContent).not.toContain("Swipe right");
    for (const words of ["payments-api", "search", "docs-site", "T2", "Provide the error reports address"]) expect(stop().textContent).toContain(words);
    await w.user.click(within(stop()).getByTestId("round-for-T3"));
    expect(ticked("T3")).toBe("false");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "It is in the secret store{Enter}");
    await waitFor(() => expect(w.patched("t1")).toEqual([{ reply: "It is in the secret store" }]));
    expect(w.patched("t2")).toEqual([{ reply: "It is in the secret store" }]);
    expect(w.patched("t3")).toEqual([]);
    // What was taken out comes up by itself.
    await waitFor(() => expect(stop().textContent).toContain("Error reports address for the site"));
    await w.user.keyboard("{ArrowRight}");
    expect((await screen.findByTestId("round-summary-noted")).textContent).toContain("for 2 projects");
  });

  it("keeps a project out of the answer when that is taken back, skipped or not sent", async () => {
    const w = round([address(), about(todo(9, "Renew the domain"))], "/rounds/todos", { "PATCH /api/v1/todos/t1": full, "PATCH /api/v1/todos/t3": full }, 700);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    await w.user.click(within(stop()).getByTestId("round-for-T2"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await w.user.keyboard("z");
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    expect(["T1", "T2", "T3"].map(ticked)).toEqual(["true", "false", "true"]);
    await w.user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await w.user.keyboard("{ArrowLeft}");
    await waitFor(() => expect(ticked("T2")).toBe("false"));
    await w.user.keyboard("2");
    await waitFor(() => expect(document.body.textContent).toContain("the disk is full"), { timeout: 4000 });
    expect(w.patched("t1")).toEqual([{ done: true, reply: "Don't do it." }]);
    expect(w.patched("t3")).toEqual([{ done: true, reply: "Don't do it." }]);
    await w.user.keyboard("{ArrowLeft}");
    await waitFor(() => expect(ticked("T2")).toBe("false"));
    expect(w.patched("t2")).toEqual([]);
  });

  it("offers the todo of the first project when that was taken out, and names those the answer went to", async () => {
    const w = round([address()]);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    await w.user.click(within(stop()).getByTestId("round-for-T1"));
    await w.user.keyboard("1");
    await waitFor(() => expect(w.patched("t3")).toEqual([{ done: true, reply: "Go ahead." }]));
    expect(w.patched("t2")).toEqual([{ done: true, reply: "Go ahead." }]);
    // Left alone, it is a card of its own, with nothing to tick and every answer possible.
    await waitFor(() => expect(stop().textContent).toContain("Give the address for error reports"));
    expect(screen.getByTestId("round-progress").textContent).toContain("2 of 2");
    expect(stop().textContent).not.toContain("They ask for the same.");
    await w.user.keyboard("d");
    await waitFor(() => expect(w.patched("t1")).toEqual([{ done: true }]));

    const answered = within(await screen.findByTestId("round-summary-answered")).getByRole("listitem").textContent;
    for (const words of ["search", "0x7aa", "docs-site", "0x0d2", "Provide the error reports address", "Go ahead · for 2 projects"]) expect(answered).toContain(words);
    expect(answered).not.toContain("payments-api");
    const done = within(screen.getByTestId("round-summary-ticked")).getByRole("listitem").textContent;
    for (const words of ["payments-api", "Give the address for error reports (T1)"]) expect(done).toContain(words);
    expect(screen.getByTestId("round-summary").textContent).toContain("2 sent");
  });

  it("never sends the words to a project that was taken out, also when it is the only one left", async () => {
    const said = { id: "r1", by: "claude:3f9a1c2e-0000", human: false, kind: "reply" as const, text: "Any will do", created_at: "2026-11-19T09:10:00Z" };
    const first = todo(1, "Give the address for error reports");
    const second = todo(2, "Provide the error reports address", { project_handle: "0x7aa" });
    for (const left of [[about(first)], [about(first), about({ ...second, replies: [said] })]]) {
      const w = round([about(first, second)]);
      await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
      await w.user.click(within(stop()).getByTestId("round-for-T1"));
      await w.user.keyboard("n");
      await w.user.type(await screen.findByTestId("round-note"), "Only for search");
      // Meanwhile the other todo is ticked off elsewhere, or its agent writes and it gets a card of its own.
      await w.listNow(() => left);
      await waitFor(() => expect(within(stop()).queryByTestId("round-for-T2")).toBeNull());
      await w.user.keyboard("{Enter}");
      await new Promise((r) => setTimeout(r, 60));
      expect(w.patched("t1")).toEqual([]);
      expect(ticked("T1")).toBe("false");
      expect((screen.getByTestId("round-send-note") as HTMLButtonElement).disabled).toBe(true);
      expect((screen.getByTestId("round-note") as HTMLTextAreaElement).value).toBe("Only for search");
      // Ticked again, it is what the human wants.
      await w.user.click(within(stop()).getByTestId("round-for-T1"));
      await w.user.click(screen.getByTestId("round-send-note"));
      await waitFor(() => expect(w.patched("t1")).toEqual([{ reply: "Only for search" }]));
      cleanup();
    }
  });

  it("lets a todo be answered that was taken out and got a card of its own meanwhile", async () => {
    const said = { id: "r1", by: "claude:3f9a1c2e-0000", human: false, kind: "reply" as const, text: "Any will do", created_at: "2026-11-19T09:10:00Z" };
    const first = todo(1, "Give the address for error reports");
    const second = todo(2, "Provide the error reports address", { project_handle: "0x7aa" });
    // Its card comes up before the answer to the other one has gone, and after it.
    for (const undoMs of [700, 1]) {
      const w = round([about(first, second)], "/rounds/todos", {}, undoMs);
      await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
      await w.user.click(within(stop()).getByTestId("round-for-T2"));
      await w.listNow(() => [about(first), about({ ...second, replies: [said] })]);
      await waitFor(() => expect(within(stop()).queryByTestId("round-for-T2")).toBeNull());
      await w.user.keyboard("d");
      await waitFor(() => expect(stop().textContent).toContain("Provide the error reports address"));
      expect(stop().textContent).not.toContain("You took this one out");
      await w.user.keyboard("1");
      await waitFor(() => expect(w.patched("t2")).toEqual([{ done: true, reply: "Go ahead." }]));
      expect(w.patched("t1")).toEqual([{ done: true }]);
      cleanup();
    }
  });

  it("asks once for a todo that is answered after another answer was taken back", async () => {
    const first = todo(1, "Give the address for error reports");
    const second = todo(2, "Provide the error reports address", { project_handle: "0x7aa" });
    const third = about(todo(3, "Renew the domain"));
    const w = round([about(first, second), third], "/rounds/todos", {}, 8000);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    await w.user.click(within(stop()).getByTestId("round-for-T1"));
    await w.user.keyboard("d");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    // The other one is ticked off elsewhere before the answer has gone, so the first one is asked for alone.
    await w.listNow(() => [about(first), third]);
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("2 of 3"));
    await w.user.keyboard("z");
    await waitFor(() => expect(ticked("T1")).toBe("false"));
    await w.user.click(within(stop()).getByTestId("round-for-T1"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await w.user.keyboard("{ArrowRight}");
    await screen.findByTestId("round-summary");
    await waitFor(() => expect(w.patched("t1")).toEqual([{ done: true, reply: "Go ahead." }]));
    expect(w.patched("t2")).toEqual([]);
  });

  it("keeps a todo that no answer went to in the round when one that was answered is opened again", async () => {
    const first = todo(1, "Give the address for error reports");
    const second = todo(2, "Provide the error reports address", { project_handle: "0x7aa" });
    const w = round([about(first, second)]);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    await w.user.click(within(stop()).getByTestId("round-for-T1"));
    await w.user.keyboard("d");
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("2 of 2"));
    await w.listNow(() => [about(first, second)]);
    await waitFor(() => expect(stop().textContent).toContain("They ask for the same."));
    expect(screen.getByTestId("round-progress").textContent).toContain("2 of 2");
    await w.user.keyboard("1");
    await waitFor(() => expect(w.patched("t1")).toEqual([{ done: true, reply: "Go ahead." }]));
    await screen.findByTestId("round-summary");
    expect(screen.queryByTestId("round-again")).toBeNull();
  });

  it("says what could not be sent instead of all clear, and goes through it again", async () => {
    const w = round([about(todo(1, "Drop the v1 API?"))], "/rounds/todos", { "PATCH /api/v1/todos/t1": full });
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "But not before Friday");
    await w.user.click(screen.getByTestId("round-todo-go"));
    await waitFor(() => expect(document.body.textContent).toContain("the disk is full"));
    expect(screen.queryByTestId("round-empty")).toBeNull();
    const summary = screen.getByTestId("round-summary");
    expect(summary.textContent).toContain("But not before Friday");
    expect(summary.textContent).toContain("0 sent");
    const again = within(summary).getByTestId("round-again");
    expect(again.textContent).toBe("Go through the 1 still waiting");
    await w.user.click(again);
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
  });

  it("brings a todo back into the round once an agent answers", async () => {
    const said = (id: string, by: string, text: string) => ({ id, by, human: by === "human", kind: "reply" as const, text, created_at: "2026-11-19T09:10:00Z" });
    const w = round([about(todo(1, "Order a larger machine")), about(todo(2, "Choose a colour")), about(todo(3, "Renew the domain"))]);
    await waitFor(() => expect(stop().textContent).toContain("Order a larger machine"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Which size?{Enter}");
    await waitFor(() => expect(stop().textContent).toContain("Choose a colour"));
    await w.user.keyboard("s");
    await waitFor(() => expect(w.patched("t2")).toEqual([{ later_days: 7 }]));
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    expect(screen.getByTestId("round-progress").textContent).toContain("3 of 3");

    const size = todo(1, "Order a larger machine", { replies: [said("r1", "human", "Which size?"), said("r2", "claude:3f9a1c2e-0000", "The 64 GB one")] });
    const colour = todo(2, "Choose a colour", { replies: [said("r3", "claude:3f9a1c2e-0000", "Blue is taken")] });
    await w.listNow((left) => [about(size), about(colour), ...left]);
    // The card in front of the human stays; the answers join the end.
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("3 of 5"));
    expect(stop().textContent).toContain("Renew the domain");
    await w.user.keyboard("d");
    await waitFor(() => expect(stop().textContent).toContain("The 64 GB one"));
    await w.user.keyboard("1");
    await waitFor(() => expect(stop().textContent).toContain("Blue is taken"));
    await w.user.keyboard("x");

    // Both what the human wrote first and how it ended are in the summary.
    expect((await screen.findByTestId("round-summary-noted")).textContent).toContain("You wrote: Which size?");
    expect(screen.getByTestId("round-summary-answered").textContent).toContain("Order a larger machine");
    expect(screen.queryByTestId("round-again")).toBeNull();
  });

  it("takes an answer back with Z, and opens the todo again when it could not be sent", async () => {
    const w = round([about(todo(1, "Drop the v1 API?")), about(todo(2, "Renew the domain"))], "/rounds/todos", {
      "PATCH /api/v1/todos/t2": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } },
    }, 8000); // long enough on a busy machine; the last answer goes out at once
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    await w.user.keyboard("1z");
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    expect(w.patched("t1")).toEqual([]);
    await w.user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await w.user.keyboard("d");
    await waitFor(() => expect(document.body.textContent).toContain("the disk is full"));
    expect(screen.queryByTestId("round-summary-ticked")).toBeNull();
  });

  it("goes through one project only, and back to its todos", async () => {
    const w = round([about(todo(1, "Drop the v1 API?"))], "/rounds/todos?project=0x995");
    await waitFor(() => expect(stop().textContent).toContain("Drop the v1 API?"));
    expect(w.calls.find((c) => c.path === "/api/v1/rounds/todos")!.search.get("project")).toBe("0x995");
    await w.user.keyboard("{Escape}");
    await waitFor(() => expect(where()).toBe("/p/0x995/todos"));
  });

  it("starts a new round when going from one project's todos to those of all", async () => {
    const first = about(todo(1, "Drop the v1 API?"));
    const all = [first, about(todo(2, "Renew the domain")), about(todo(3, "Choose a colour", { project_handle: "0x7aa" }))];
    mockApi({
      "GET /api/v1/rounds/todos": (call) => {
        const stops = call.search.get("project") ? all.slice(0, 2) : all;
        return { json: { stops, snoozed: 0, todos: stops.length } };
      },
    });
    const router = createMemoryRouter(routes, { initialEntries: ["/rounds/todos?project=0x995"] });
    render(
      <QueryClientProvider client={newQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("1 of 2"));
    await user.keyboard("{ArrowRight}");
    await waitFor(() => expect(stop().textContent).toContain("Renew the domain"));
    await user.keyboard("{Escape}");
    await screen.findByTestId("round-summary");
    // Where the palette's "Your open todos in all projects" goes.
    await act(() => router.navigate("/rounds/todos"));
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("1 of 3"));
    expect(stop().textContent).toContain("Drop the v1 API?");
  });

  it("shows a bar instead of a hundred dots, and says when there is nothing to do", async () => {
    round(Array.from({ length: 60 }, (_, i) => about(todo(i + 1, `Look at page ${i + 1}`))));
    await waitFor(() => expect(screen.getByTestId("round-progress").textContent).toContain("1 of 60"));
    expect(screen.getByTestId("progress-bar").getAttribute("data-total")).toBe("60");
    document.body.innerHTML = "";
    round([]);
    expect((await screen.findByTestId("round-empty")).textContent).toContain("No open todos");
  });

  it("is offered at the end of the rounds", async () => {
    start([], 30, { "GET /api/v1/rounds": { json: { stops: [], snoozed: 0, todos: 12 } } });
    const link = await screen.findByTestId("round-todos");
    expect(link.textContent).toContain("12");
    expect(link.getAttribute("href")).toBe("/rounds/todos");
  });
});
