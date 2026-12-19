import type { QueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import type { Decision, RoundStop } from "../api/client";
import { keys } from "../api/queries";
import { Picker } from "../components/kit";
import { makeDecision, makeSession } from "../test/fixtures";
import { mockApi, renderApp, type Call } from "../test/harness";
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

function start(stops: RoundStop[], undoMs = 30, replies: Parameters<typeof mockApi>[0] = {}, beside?: ReactNode): World {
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
    "GET /api/v1/rounds": () => ({ json: { stops: world.stops, snoozed: 0 } }),
    ...Object.fromEntries([webhooks, database, freeText, friday, tag].map((d) => [`POST /api/v1/decisions/${d.id}/answer`, answered(d)])),
    "POST /api/v1/decisions/d4/snooze": () => {
      drop("decision:d4");
      return { json: { ...webhooks, snoozed_until: "2026-11-19T12:00:00Z" } };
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
  world.client = renderApp(<RoundsPage undoMs={undoMs} />, {
    route: "/rounds",
    path: "/rounds",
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
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep" });
  });

  it("takes the agent's recommendation with Enter", async () => {
    const w = start([question(webhooks)]);
    await waitFor(() => expect(stop().textContent).toContain("Keep Stripe v1 webhooks?"));
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "drop" });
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
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep", text: "until 1 March" });
  });

  it("answers a question without options by typing", async () => {
    const w = start([question(freeText)]);
    await waitFor(() => expect(stop().textContent).toContain("What should the banner say?"));
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Back at nine{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d6/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d6/answer")[0]!.body).toEqual({ text: "Back at nine" });
  });

  it("sends a note to an agent that stopped, and about work in review", async () => {
    const w = start([idle, review]);
    await waitFor(() => expect(stop().textContent).toContain("Claude stopped with the plan unfinished"));
    expect(stop().textContent).toContain("1 of 3 modules");
    expect(stop().getAttribute("data-theme-name")).toBe("forest");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Carry on with the search index{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/projects/0x0d2/notes")).toHaveLength(1));
    expect(sent(w, "/api/v1/projects/0x0d2/notes")[0]!.body).toEqual({ body: "Carry on with the search index" });

    await waitFor(() => expect(stop().textContent).toContain("Checkout page"));
    expect(stop().textContent).toContain("Ready for a look on staging");
    await w.user.keyboard("n");
    await w.user.type(await screen.findByTestId("round-note"), "Looks good, ship it{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/projects/0x995/notes")).toHaveLength(1));
    expect(sent(w, "/api/v1/projects/0x995/notes")[0]!.body).toEqual({ body: "Looks good, ship it", item: "M4" });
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
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")[0]?.body).toEqual({ option: "drop" }));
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
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d4/answer")[0]?.body).toEqual({ option: "keep" }));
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
    expect(sent(w, "/api/v1/decisions/d8/answer")[0]!.body).toEqual({ option: "yes" });
  });

  it("takes the recommendation with Enter after an option was clicked", async () => {
    const w = start([question(friday), question(tag)]);
    await waitFor(() => expect(stop().textContent).toContain("Ship on Friday?"));
    await w.user.click(screen.getAllByTestId("round-option")[1]!);
    await waitFor(() => expect(stop().textContent).toContain("Tag the release?"));
    await w.user.keyboard("{Enter}");
    await waitFor(() => expect(sent(w, "/api/v1/decisions/d8/answer")).toHaveLength(1));
    expect(sent(w, "/api/v1/decisions/d8/answer")[0]!.body).toEqual({ option: "yes" });
    expect(sent(w, "/api/v1/decisions/d7/answer")[0]!.body).toEqual({ option: "no" });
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
    expect(sent(w, "/api/v1/decisions/d4/answer")[0]!.body).toEqual({ option: "keep" });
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
