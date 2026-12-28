import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { themeVars } from "../lib/themes";
import { routes } from "../router";
import { makeDecision, makeItem, makePlan, makeProject } from "../test/fixtures";
import { mockApi, newQueryClient } from "../test/harness";

const planA = makePlan({ id: "plan-a", items: [makeItem({ ref: "M1", title: "Schema changes", status: "in_progress" })] });
const planB = makePlan({ id: "plan-b", project_handle: "0x7aa", items: [makeItem({ ref: "M1", title: "Index shards", status: "todo" })] });
const shop = makeProject({ theme: "berry", active_plan: { id: "plan-a", code: "PL1", title: "Stripe migration", status: "active", progress: { done: 0, total: 1 } } });
const search = makeProject({
  id: "p2",
  handle: "0x7aa",
  name: "search",
  active_plan: { id: "plan-b", code: "PL1", title: "Index rebuild", status: "active", progress: { done: 0, total: 1 } },
});
const overview: Overview = { projects: [shop, search], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 1 };

const fullBoard: Schemas["Board"] = {
  projects: [
    { project: shop, plan: planA, decisions: [] },
    { project: search, plan: planB, decisions: [] },
  ],
};

function openBoard(board: Schemas["Board"] = fullBoard) {
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/board": { json: board },
  });
  const router = createMemoryRouter(routes, { initialEntries: ["/board"] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return calls;
}

describe("board across all projects", () => {
  it("loads every project's plan in one request, not one per project", async () => {
    const calls = openBoard();
    await waitFor(() => expect(screen.getAllByTestId("board-card")).toHaveLength(2));
    expect(calls.filter((c) => c.path === "/api/v1/board")).toHaveLength(1);
    expect(calls.filter((c) => c.path.startsWith("/api/v1/projects/"))).toEqual([]);
  });

  it("puts a card that waits on the human's answer under Needs you", async () => {
    const waiting = makePlan({ id: "plan-a", items: [makeItem({ id: "it-1", ref: "M1", title: "Schema changes", status: "waiting_decision" })] });
    openBoard({ projects: [{ project: shop, plan: waiting, decisions: [makeDecision({ item_id: "it-1" })] }] });
    await waitFor(() => expect(screen.getAllByTestId("board-card")).toHaveLength(1));
    expect(screen.getByTestId("board-card").className).toContain("card-warn");
  });

  it("says on the card when a question does not block the work", async () => {
    const asked = makePlan({ id: "plan-a", items: [makeItem({ id: "it-1", ref: "M1", title: "Schema changes", status: "in_progress" })] });
    const blocks = makeDecision({ id: "d1", code: "D1", item_id: "it-1" });
    const aside = makeDecision({ id: "d2", code: "D2", item_id: "it-1", question: "Rename the table?", blocking: false });
    openBoard({ projects: [{ project: shop, plan: asked, decisions: [blocks, aside] }] });
    await waitFor(() => expect(screen.getAllByTestId("card-decision")).toHaveLength(2));
    const [first, second] = screen.getAllByTestId("card-decision");
    expect(first!.textContent).toBe("Decision: Keep Stripe v1 webhooks? D1");
    expect(second!.textContent).toBe("Decision: Rename the table? D2 not blocking");
  });

  it("keeps the time on a card in one piece, however narrow the card", async () => {
    const waiting = makePlan({ id: "plan-a", items: [makeItem({ id: "it-1", ref: "M1", title: "Schema changes", status: "waiting_decision", active_seconds: 7 })] });
    openBoard({ projects: [{ project: shop, plan: waiting, decisions: [makeDecision({ item_id: "it-1" })] }] });
    const time = await screen.findByTestId("card-time");
    expect(time.textContent).toBe("7s");
    expect(time.className).toContain("whitespace-nowrap");
  });

  it("says there is nothing to show while no project has a plan", async () => {
    openBoard({ projects: [] });
    expect(await screen.findByText("No plans to show")).toBeTruthy();
  });

  it("shows the modules of every project, each naming its project", async () => {
    openBoard();
    await waitFor(() => expect(screen.getAllByTestId("board-card")).toHaveLength(2));
    const cards = screen.getAllByTestId("board-card");
    expect(cards.map((c) => c.getAttribute("data-project")).sort()).toEqual(["0x7aa", "0x995"]);
    expect(cards.find((c) => c.getAttribute("data-project") === "0x995")!.textContent).toContain("payments-api");
  });

  it("colours each card in its project's own theme, so projects are told apart at a glance", async () => {
    openBoard();
    await waitFor(() => expect(screen.getAllByTestId("board-card")).toHaveLength(2));
    const card = (handle: string) => screen.getAllByTestId("board-card").find((c) => c.getAttribute("data-project") === handle)!;
    expect(card("0x995").getAttribute("data-theme-name")).toBe("berry");
    expect(card("0x995").style.getPropertyValue("--mark")).toBe(themeVars("berry")["--primary"]);
    expect(card("0x7aa").getAttribute("data-theme-name")).toBeNull();
    expect(card("0x7aa").style.getPropertyValue("--mark")).toBe("");
  });
});
