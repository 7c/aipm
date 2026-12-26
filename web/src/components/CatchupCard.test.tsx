import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import type { Catchup, Rounds } from "../api/client";
import { mockApi, renderApp } from "../test/harness";
import { CatchupCard } from "./CatchupCard";

const news: Catchup = {
  since: "2026-11-19T08:00:00Z",
  since_seq: 40,
  seq: 57,
  quiet: 2,
  projects: [
    {
      handle: "0x995",
      name: "payments-api",
      theme: "ocean",
      attention: "needs_you",
      now: "Refund flow (M2) › Partial refunds (P2)",
      events: 9,
      modules_done: [{ path: "M1", title: "Schema changes" }],
      phases_done: 3,
      worked_seconds: 3000,
      waited_seconds: 900,
      questions_asked: 1,
      questions_open: 1,
      auto_answered: [],
    },
    {
      handle: "0x7aa",
      name: "search",
      attention: "working",
      events: 2,
      modules_done: [],
      phases_done: 0,
      worked_seconds: 0,
      waited_seconds: 0,
      questions_asked: 0,
      questions_open: 0,
      auto_answered: [],
    },
  ],
};

const nothing: Catchup = { since: "2026-11-19T08:00:00Z", since_seq: 57, seq: 57, quiet: 4, projects: [] };
const noStops: Rounds = { stops: [], snoozed: 0, todos: 0 };
const threeStops = { stops: [{}, {}, {}], snoozed: 1, todos: 0 } as unknown as Rounds;

function open(catchup: Catchup | undefined, rounds: Rounds | undefined) {
  const calls = mockApi({
    ...(catchup ? { "GET /api/v1/catchup": { json: catchup } } : {}),
    ...(rounds ? { "GET /api/v1/rounds": { json: rounds } } : {}),
    "POST /api/v1/catchup/mark": { json: nothing },
  });
  renderApp(<CatchupCard />);
  return { calls, user: userEvent.setup() };
}

describe("the catch-up card, in the classic look", () => {
  beforeEach(() => {
    document.documentElement.dataset.look = "classic";
  });

  it("says what changed in each project since the human last looked", async () => {
    open(news, noStops);
    const line = await screen.findByTestId("catchup-line-0x995");
    expect(screen.getByTestId("catchup").textContent).toContain("Since you last looked");
    expect(line.textContent).toContain("payments-api");
    expect(line.textContent).toContain("Finished Schema changes (M1)");
    expect(line.textContent).toContain("worked 50m");
    expect(line.textContent).toContain("waited on you 15m");
    expect(line.getAttribute("href")).toBe("/p/0x995?status=new");
    expect(line.getAttribute("data-theme-name")).toBe("ocean");
    expect(screen.getByTestId("catchup-line-0x7aa").textContent).toContain("2 updates");
    expect(screen.getByTestId("catchup-quiet").textContent).toContain("2 other projects");
  });

  it("moves the marker to what was on screen when the human is caught up", async () => {
    const { user, calls } = open(news, noStops);
    await user.click(await screen.findByTestId("catchup-mark"));
    await waitFor(() => expect(screen.queryByTestId("catchup-line-0x995")).toBeNull());
    const sent = calls.find((c) => c.method === "POST" && c.path === "/api/v1/catchup/mark");
    expect(sent!.body).toEqual({ seq: 57 });
  });

  it("offers to start rounds when something needs the human", async () => {
    open(news, threeStops);
    const start = await screen.findByTestId("rounds-start");
    expect(start.textContent).toContain("3");
    expect(start.getAttribute("href")).toBe("/rounds");
    expect(screen.getByTestId("catchup").textContent).toContain("1 snoozed");
  });

  it("offers to go through the open todos, also when nothing else needs the human", async () => {
    open(nothing, { ...noStops, todos: 261 });
    const link = await screen.findByTestId("todo-rounds-start");
    expect(link.textContent).toContain("261");
    expect(link.getAttribute("href")).toBe("/rounds/todos");
    expect(screen.queryByTestId("rounds-start")).toBeNull();
  });

  it("stays out of the way when nothing is new and nothing needs the human", async () => {
    const { calls } = open(nothing, noStops);
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/rounds")).toBe(true));
    await waitFor(() => expect(screen.queryByTestId("catchup")).toBeNull());
  });

  it("still offers rounds when nothing is new but something waits", async () => {
    open(nothing, threeStops);
    expect((await screen.findByTestId("rounds-start")).textContent).toContain("3");
    expect(screen.getByTestId("catchup").textContent).toContain("Nothing new");
    expect(screen.queryByTestId("catchup-mark")).toBeNull();
  });

  it("says so the first time, before any marker exists", async () => {
    open({ ...news, since: null, since_seq: 0 }, noStops);
    await screen.findByTestId("catchup-line-0x995");
    expect(screen.getByTestId("catchup").textContent).toContain("So far");
  });

  it("shows nothing when the server cannot say", async () => {
    const { calls } = open(undefined, undefined);
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/catchup")).toBe(true));
    expect(screen.queryByTestId("catchup")).toBeNull();
  });
});

describe("the catch-up in the clear look", () => {
  it("gives what was finished or asked a line, and only names the projects with smaller updates", async () => {
    open(news, noStops);
    const line = await screen.findByTestId("catchup-line-0x995");
    expect(screen.getByRole("heading", { level: 2 }).textContent).toContain("Since you last looked");
    expect(line.textContent).toContain("Finished Schema changes (M1)");
    expect(line.getAttribute("href")).toBe("/p/0x995?status=new");
    expect(line.closest("li")).toBeTruthy();
    const small = screen.getByTestId("catchup-line-0x7aa");
    expect(small.closest("p")!.textContent).toBe("Smaller updates in search.");
    expect(small.getAttribute("title")).toBe("2 updates");
    expect(screen.getByTestId("catchup-quiet").textContent).toContain("2 other projects");
  });

  it("moves the marker, and is gone when nothing is new", async () => {
    const { user, calls } = open(news, threeStops);
    await user.click(await screen.findByTestId("catchup-mark"));
    await waitFor(() => expect(screen.queryByTestId("catchup")).toBeNull());
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ seq: 57 });
  });
});
