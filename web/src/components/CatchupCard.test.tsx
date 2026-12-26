import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { Catchup } from "../api/client";
import { mockApi, renderApp } from "../test/harness";
import { CatchupCard, RoundsButtons } from "./CatchupCard";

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

function open(catchup: Catchup | undefined) {
  const calls = mockApi({
    ...(catchup ? { "GET /api/v1/catchup": { json: catchup } } : {}),
    "POST /api/v1/catchup/mark": { json: nothing },
  });
  renderApp(<CatchupCard />);
  return { calls, user: userEvent.setup() };
}

describe("the catch-up", () => {
  it("gives what was finished or asked a line, and only names the projects with smaller updates", async () => {
    open(news);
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
    const { user, calls } = open(news);
    await user.click(await screen.findByTestId("catchup-mark"));
    await waitFor(() => expect(screen.queryByTestId("catchup")).toBeNull());
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ seq: 57 });
  });

  it("says so the first time, before any marker exists", async () => {
    open({ ...news, since: null, since_seq: 0 });
    await screen.findByTestId("catchup-line-0x995");
    expect(screen.getByRole("heading", { level: 2 }).textContent).toContain("So far");
  });

  it("stays out of the way when nothing is new, and when the server cannot say", async () => {
    for (const answer of [nothing, undefined]) {
      const { calls } = open(answer);
      await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/catchup")).toBe(true));
      await waitFor(() => expect(screen.queryByTestId("catchup")).toBeNull());
      cleanup();
    }
  });
});

describe("the ways to go through what waits", () => {
  it("offers only those that lead to something", () => {
    renderApp(<RoundsButtons stops={3} todos={0} />);
    expect(screen.getByTestId("rounds-start").textContent).toContain("3");
    expect(screen.getByTestId("rounds-start").getAttribute("href")).toBe("/rounds");
    expect(screen.queryByTestId("todo-rounds-start")).toBeNull();
    cleanup();
    renderApp(<RoundsButtons stops={0} todos={261} />);
    expect(screen.getByTestId("todo-rounds-start").textContent).toContain("261");
    expect(screen.getByTestId("todo-rounds-start").getAttribute("href")).toBe("/rounds/todos");
    expect(screen.queryByTestId("rounds-start")).toBeNull();
  });
});
