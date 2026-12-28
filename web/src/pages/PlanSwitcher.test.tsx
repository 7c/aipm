import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Overview, ProjectDetail } from "../api/client";
import { routes } from "../router";
import { makeDetail, makePlan, makeProject } from "../test/fixtures";
import { mockApi, newQueryClient } from "../test/harness";

const daysAgo = (d: number) => new Date(Date.now() - d * 86_400_000 - 60_000).toISOString();

const completed = makePlan({ id: "pl1", code: "PL1", title: "Stripe migration", status: "done", progress: { done: 2, total: 2 }, finished_at: daysAgo(3) });
const active = makePlan({ id: "pl2", code: "PL2", title: "Refund flow", status: "active", progress: { done: 2, total: 5 } });
const dropped = makePlan({ id: "pl3", code: "PL3", title: "Old search", status: "abandoned", progress: { done: 1, total: 4 }, finished_at: daysAgo(5) });
const archived = makePlan({
  id: "pl4",
  code: "PL4",
  title: "Beta signup",
  status: "done",
  progress: { done: 3, total: 3 },
  finished_at: daysAgo(20),
  archived_at: daysAgo(1),
  archived_by: "claude:3f9a1c2e-0000",
});

const project = makeProject({ active_plan: { id: "pl2", code: "PL2", title: "Refund flow", status: "active", progress: { done: 2, total: 5 } } });
const detail: ProjectDetail = makeDetail({ project, plans: [completed, active, dropped, archived] });
const overview: Overview = { projects: [project], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };

function open(route: string, data: ProjectDetail = detail) {
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/projects/0x995": { json: data },
    "GET /api/v1/events": { json: [] },
    "PATCH /api/v1/plans/pl1": { json: { ...completed, archived_at: new Date().toISOString(), archived_by: "human" } },
    "PATCH /api/v1/plans/pl4": { json: { ...archived, archived_at: null, archived_by: null } },
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}

describe("the plan picker", () => {
  it("groups the plans so that what is completed stands out", async () => {
    const { user } = open("/p/0x995");
    await user.click(await screen.findByTestId("plan-select"));
    const groups = (await screen.findAllByTestId(/^plan-select-group-/)).map((g) => g.getAttribute("data-testid"));
    expect(groups).toEqual(["plan-select-group-progress", "plan-select-group-completed", "plan-select-group-abandoned", "plan-select-group-archived"]);
    const done = screen.getByTestId("plan-select-group-completed");
    expect(done.textContent).toContain("Completed");
    const pl1 = within(done).getByTestId("plan-select-option-PL1");
    expect(pl1.textContent).toContain("Stripe migration");
    expect(pl1.textContent).toContain("completed 3d ago");
    expect(pl1.textContent).toContain("2/2 modules");
    expect(within(pl1).getByTestId("plan-mark").getAttribute("data-mark")).toBe("done");
    expect(within(screen.getByTestId("plan-select-group-progress")).getByTestId("plan-select-option-PL2").textContent).toContain("active · 2/5 modules");
    expect(within(screen.getByTestId("plan-select-group-abandoned")).getByTestId("plan-select-option-PL3").textContent).toContain("abandoned 5d ago");
    const pl4 = within(screen.getByTestId("plan-select-group-archived")).getByTestId("plan-select-option-PL4");
    expect(pl4.textContent).toContain("archived 1d ago by Claude");
    expect(pl4.textContent).toContain("completed");
  });

  it("says beside the picker that the plan shown is completed, and lets the human archive it", async () => {
    const { user, calls } = open("/p/0x995?plan=PL1");
    const state = await screen.findByTestId("plan-state");
    expect(state.textContent).toContain("Completed 3d ago");
    await user.click(screen.getByTestId("plan-archive"));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/plans/pl1", body: { archived: true } }));
  });

  it("shows an archived plan as archived, with who did it, and restores it", async () => {
    const { user, calls } = open("/p/0x995?plan=PL4");
    const state = await screen.findByTestId("plan-state");
    expect(state.textContent).toContain("Archived 1d ago by Claude");
    expect(screen.queryByTestId("plan-archive")).toBeNull();
    await user.click(screen.getByTestId("plan-restore"));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/api/v1/plans/pl4", body: { archived: false } }));
  });

  it("offers neither for a plan that is still in progress", async () => {
    open("/p/0x995?plan=PL2");
    await screen.findByTestId("plan-select");
    expect(screen.queryByTestId("plan-archive")).toBeNull();
    expect(screen.queryByTestId("plan-restore")).toBeNull();
    expect(screen.queryByTestId("plan-state")).toBeNull();
  });

  it("shows a project's only plan in the picker once it is completed, so it can be archived", async () => {
    const only = makeDetail({ project: makeProject({ active_plan: { id: "pl1", code: "PL1", title: "Stripe migration", status: "done", progress: { done: 2, total: 2 } } }), plans: [completed] });
    open("/p/0x995", only);
    expect((await screen.findByTestId("plan-state")).textContent).toContain("Completed 3d ago");
    expect(screen.getByTestId("plan-archive")).toBeTruthy();
  });

  it("never opens an archived plan by itself, and says so when every plan is archived", async () => {
    const none = makeDetail({ project: makeProject({ active_plan: null }), plans: [archived] });
    const { user } = open("/p/0x995", none);
    const empty = await screen.findByTestId("plans-archived");
    expect(empty.textContent).toContain("Every plan of this project is archived");
    await user.click(within(empty).getByTestId("plan-select"));
    await user.click(await screen.findByTestId("plan-select-option-PL4"));
    expect((await screen.findByTestId("plan-header")).getAttribute("data-plan")).toBe("PL4");
  });
});
