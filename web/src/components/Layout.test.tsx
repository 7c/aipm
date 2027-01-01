import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { routes } from "../router";
import { makeDecision, makeProject, makeSession } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient } from "../test/harness";

const quiet = Array.from({ length: 20 }, (_, i) =>
  makeProject({ id: `q${i}`, handle: `0x1${String(i).padStart(2, "0")}`, name: `quiet-${i}`, attention: "offline", open_decisions: 0, now: null, sessions: [], last_activity_at: `2026-11-${String(28 - i).padStart(2, "0")}T09:00:00Z` }),
);
const overview: Overview = {
  projects: [
    ...quiet,
    makeProject({ id: "p3", handle: "0x7aa", name: "search", attention: "working", open_decisions: 0, sessions: [makeSession()] }),
    makeProject({ id: "p1", handle: "0x995", name: "payments-api", attention: "needs_you", open_decisions: 2 }),
  ],
  decisions: [makeDecision(), makeDecision({ id: "d5", code: "D5" })],
  waiting: [],
  vault_asks: [],
  untracked_sessions: [],
  last_seq: 12,
};

/** A window this wide; the tests' own has no width. */
function windowOf(width: number) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: width >= Number(/min-width: (\d+)px/.exec(query)?.[1] ?? 0),
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
}

function open(route = "/board", start: Partial<Schemas["Settings"]> = {}, authRequired = false, seen: Overview = overview) {
  let settings = { theme: "ocean", themes: [], ...start };
  const calls = mockApi({
    "GET /api/v1/me": { json: { role: "human", auth_required: authRequired } },
    "GET /api/v1/pairings": { json: [] },
    "GET /api/v1/overview": { json: seen },
    "GET /api/v1/settings": () => ({ json: settings }),
    "PATCH /api/v1/settings": (call) => ({ json: (settings = { ...settings, ...(call.body as object) }) }),
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}

const names = (nav: HTMLElement) => within(nav).getAllByRole("link").map((l) => l.textContent);

describe("the frame of the app", () => {
  it("leads to the house rules from every page, also from the bar of a phone", async () => {
    for (const width of [1280, 390]) {
      windowOf(width);
      const { router, user } = open();
      await user.click(await screen.findByTestId("nav-rules"));
      expect(router.state.location.pathname).toBe("/rules");
      cleanup();
    }
  });

  it("leads to the heatmap from the side and from the bar of a phone", async () => {
    for (const width of [1280, 390]) {
      windowOf(width);
      const { router, user } = open();
      await user.click(await screen.findByTestId("nav-heatmap"));
      expect(router.state.location.pathname).toBe("/heatmap");
      cleanup();
    }
  });

  it("lists the projects at the side, those that need the human first, with how much waits", async () => {
    const { user, router } = open();
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    await waitFor(() => expect(names(projects)[0]).toBe("payments-api2need you"));
    expect(names(projects)[1]).toBe("search");
    // Not all of a long list at once.
    expect(names(projects)).toHaveLength(16);
    const all = within(projects).getByTestId("rail-all");
    expect(all.textContent).toBe("Show all 22");
    await user.click(all);
    expect(names(projects)).toHaveLength(22);
    await user.click(screen.getByTestId("rail-0x7aa"));
    expect(router.state.location.pathname).toBe("/p/0x7aa");
    expect(screen.getByTestId("rail-0x7aa").getAttribute("aria-current")).toBe("page");
  });

  it("puts a project on top when only a module of it waits on the human", async () => {
    const waiting = [{ id: "item:i1", kind: "waiting", project_handle: "0x119", project_name: "quiet-19", title: "Look at the site", waiting_seconds: 60, url: "/p/0x119" }] as Overview["waiting"];
    open("/board", {}, false, { ...overview, waiting });
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    await waitFor(() => expect(names(projects).slice(0, 3)).toEqual(["payments-api2need you", "quiet-191need you", "search"]));
  });

  it("keeps amber for what needs the human: neither an agent at work nor the line to the server is", async () => {
    open("/p/0x7aa");
    await screen.findByTestId("rail-0x7aa");
    expect(screen.getByTestId("live-indicator").dataset.state).toBe("connecting");
    expect(amberIn(screen.getByTestId("live-indicator"))).toEqual([]);
    expect(amberIn(screen.getByTestId("rail-0x7aa"))).toEqual([]);
  });

  it("gives the keyboard back to its button when a theme was chosen in the menu of a phone", async () => {
    windowOf(390);
    const { user } = open("/board");
    await user.click(await screen.findByTestId("frame-more"));
    await user.click(await screen.findByTestId("colour-theme"));
    await user.click(await screen.findByTestId("colour-theme-option-forest"));
    await waitFor(() => expect(document.documentElement.dataset.palette).toBe("forest"));
    expect(screen.getByTestId("frame-menu").contains(document.activeElement)).toBe(true);
  });

  it("groups the projects at the side by whether an agent is there, with a button, and remembers it", async () => {
    const seen: Overview = {
      ...overview,
      projects: [
        ...quiet.map((p) => ({ ...p, presence: "silent" as const, last_sign_at: "2026-11-01T09:00:00Z" })),
        makeProject({ id: "p3", handle: "0x7aa", name: "search", attention: "working", presence: "in_progress", open_decisions: 0 }),
        makeProject({ id: "p1", handle: "0x995", name: "payments-api", attention: "needs_you", presence: "silent", open_decisions: 2 }),
      ],
    };
    const { user } = open("/board", {}, false, seen);
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    const button = await within(projects).findByRole("button", { name: "Group by who is at work" });
    expect(button.getAttribute("aria-pressed")).toBe("false");
    expect(within(projects).queryByRole("list", { name: "Silent" })).toBeNull();
    await user.click(button);
    expect(button.getAttribute("aria-pressed")).toBe("true");
    expect(names(within(projects).getByRole("list", { name: "In progress" }))).toEqual(["search"]);
    // What needs the human is on top of its group, however silent the agent is.
    const silent = within(projects).getByRole("list", { name: "Silent" });
    expect(names(silent)[0]).toBe("payments-api2need you");
    expect(within(projects).getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual(["In progress 1", "Silent 21"]);
    expect(names(projects)).toHaveLength(16);
    await user.click(within(projects).getByTestId("rail-all"));
    expect(names(projects)).toHaveLength(22);
    expect(screen.getByTestId("rail-0x100").title).toMatch(/last sign of an agent \d+d .*ago/);
    expect(amberIn(button)).toEqual([]);

    cleanup();
    open("/board", {}, false, seen);
    expect(await screen.findByRole("list", { name: "Silent" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Group by who is at work" }));
    expect(screen.queryByRole("list", { name: "Silent" })).toBeNull();
  });

  it("shows a few of the silent ones however many are in progress", async () => {
    localStorage.setItem("aipm.grouped", "1");
    open("/board", {}, false, { ...overview, projects: quiet.concat(quiet.map((p) => ({ ...p, id: `w${p.id}`, handle: `0x2${p.handle.slice(3)}`, presence: "silent" as const }))) });
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    await waitFor(() => expect(names(within(projects).getByRole("list", { name: "In progress" }))).toHaveLength(20));
    expect(names(within(projects).getByRole("list", { name: "Silent" }))).toHaveLength(5);
  });

  it("says so when no agent is at work anywhere", async () => {
    localStorage.setItem("aipm.grouped", "1");
    open("/board", {}, false, { ...overview, projects: quiet.map((p) => ({ ...p, presence: "silent" as const })) });
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    await waitFor(() => expect(projects.textContent).toContain("In progress 0No agent is at work."));
  });

  it("always lists the project being looked at", async () => {
    open("/p/0x119");
    const projects = await screen.findByRole("navigation", { name: "Projects" });
    await waitFor(() => expect(names(projects)).toHaveLength(17));
    expect(screen.getByTestId("rail-0x119").getAttribute("aria-current")).toBe("page");
  });

  it("has a bar at the top where there is no room at the side, with the rest behind one button", async () => {
    windowOf(390);
    const { user } = open("/p/0x7aa", {}, true);
    const bar = await screen.findByRole("banner");
    expect(screen.queryByTestId("rail")).toBeNull();
    // Six places and the search make the seven that a phone has room for: Docs is behind the three dots.
    const main = within(bar).getByRole("navigation", { name: "Main" });
    expect(main.textContent).toContain("HomeBoardHeatmapSecurityFeedbackRulesFind");
    expect(within(main).queryByTestId("nav-docs")).toBeNull();
    // The name of the project is in sight however far the page is scrolled.
    await screen.findByTestId("frame-more");
    expect(bar.textContent).not.toContain("search");
    vi.stubGlobal("scrollY", 400);
    fireEvent.scroll(window);
    await waitFor(() => expect(bar.textContent).toContain("search0x7aa"));
    expect(screen.queryByTestId("sign-out")).toBeNull();
    await user.click(within(bar).getByTestId("frame-more"));
    const more = await screen.findByTestId("frame-menu");
    for (const id of ["mode-toggle", "colour-theme", "nav-docs", "account-tokens", "sign-out"]) expect(within(more).getByTestId(id)).toBeTruthy();
  });

  it("leads to the feedback and to the docs from the side, and on a phone to the docs through the button with the three dots", async () => {
    windowOf(1280);
    const wide = open();
    await wide.user.click(await screen.findByTestId("nav-feedback"));
    expect(wide.router.state.location.pathname).toBe("/feedback");
    await wide.user.click(screen.getByTestId("nav-docs"));
    expect(wide.router.state.location.pathname).toBe("/docs");
    cleanup();

    windowOf(390);
    const phone = open();
    await phone.user.click(await screen.findByTestId("nav-feedback"));
    expect(phone.router.state.location.pathname).toBe("/feedback");
    expect(screen.queryByTestId("nav-docs")).toBeNull();
    await phone.user.click(screen.getByTestId("frame-more"));
    await phone.user.click(await screen.findByTestId("nav-docs"));
    expect(phone.router.state.location.pathname).toBe("/docs");
  });
});
