import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { routes } from "../router";
import { mockApi, newQueryClient } from "../test/harness";

function open(route: string, more: Parameters<typeof mockApi>[0] = {}) {
  mockApi({ "GET /api/v1/overview": { json: { projects: [], decisions: [], waiting: [], untracked_sessions: [], last_seq: 0 } }, ...more });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { router, user: userEvent.setup() };
}

afterEach(() => {
  vi.unstubAllGlobals();
  delete document.documentElement.dataset.look;
});

describe("the docs section", () => {
  it("is reachable from the main navigation", async () => {
    const { user, router } = open("/");
    await user.click(await screen.findByTestId("nav-docs"));
    await screen.findByTestId("docs-concepts");
    expect(router.state.location.pathname).toBe("/docs");
  });

  it("opens on the concepts, written in plain words", async () => {
    open("/docs");
    const page = await screen.findByTestId("docs-concepts");
    const headings = within(page).getAllByRole("heading").map((h) => h.textContent);
    for (const want of ["The things in AIPM", "How your words reach the agent", "Catching up and rounds", "Up next", "Todos", "Who may do what"]) {
      expect(headings).toContain(want);
    }
    expect(page.textContent).toContain("0x995/M20/P8");
    expect(screen.getByTestId("docs-tab-concepts").getAttribute("aria-current")).toBe("page");
  });

  it("says which version of AIPM the server runs, once it is known", async () => {
    open("/docs", { "GET /api/v1/health": { json: { status: "ok", version: "0.4.2", time: "2026-12-15T22:00:00Z" } } });
    expect((await screen.findByTestId("server-version")).textContent).toBe("This server runs AIPM 0.4.2.");
  });

  it("leaves the version out when the server does not tell it", async () => {
    open("/docs");
    await screen.findByTestId("docs-concepts");
    expect(screen.queryByTestId("server-version")).toBeNull();
  });

  it("has a table of contents that jumps to a section", async () => {
    open("/docs");
    const toc = await screen.findByTestId("docs-toc");
    const link = within(toc).getByText("Todos");
    expect(link.getAttribute("href")).toBe("#todos");
    expect(document.getElementById("todos")?.textContent).toBe("Todos");
  });

  it("folds the table of contents where it would stand above the text, and keeps its links", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: false, media: query, addEventListener: () => {}, removeEventListener: () => {} }));
    open("/docs");
    const toc = await screen.findByTestId("docs-toc");
    const fold = toc.querySelector("details")!;
    expect(fold.open).toBe(false);
    expect(fold.querySelector("summary")?.textContent).toBe("On this page");
    expect(within(toc).getByText("Todos").getAttribute("href")).toBe("#todos");
  });

  it("has the table of contents open beside the text where there is room, and always in the classic look", async () => {
    open("/docs");
    expect((await screen.findByTestId("docs-toc")).querySelector("details")).toBeNull();
    cleanup();
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: false, media: query, addEventListener: () => {}, removeEventListener: () => {} }));
    document.documentElement.dataset.look = "classic";
    open("/docs");
    expect((await screen.findByTestId("docs-toc")).querySelector("details")).toBeNull();
  });

  it("documents the API from the contract, grouped by area", async () => {
    const { user } = open("/docs");
    await user.click(await screen.findByTestId("docs-tab-api"));
    const page = await screen.findByTestId("docs-api");
    const groups = within(page).getAllByTestId("api-group").map((g) => g.getAttribute("data-tag"));
    expect(groups).toEqual(expect.arrayContaining(["projects", "plans", "decisions", "todos", "queue", "rounds"]));
    const op = screen.getByTestId("op-answerDecision");
    expect(op.textContent).toContain("POST");
    expect(op.textContent).toContain("/api/v1/decisions/{decision}/answer");
    expect(op.textContent).toContain("only you");
    expect(page.textContent).toContain("/api/openapi.yaml");
  });

  it("shows parameters, the body and the answers of an endpoint when it is opened", async () => {
    const { user } = open("/docs/api");
    const op = await screen.findByTestId("op-createTodo");
    await user.click(within(op).getByTestId("op-summary"));
    const detail = within(op).getByTestId("op-detail");
    expect(detail.textContent).toContain("project");
    expect(detail.textContent).toContain("X-AIPM-Session");
    expect(detail.textContent).toContain("TodoCreate");
    expect(detail.textContent).toContain("201");
    // The body's fields are spelled out, with what is required.
    expect(within(detail).getByTestId("fields-TodoCreate").textContent).toContain("title");
    expect(within(detail).getByTestId("fields-TodoCreate").textContent).toContain("required");
    expect(within(detail).getByTestId("fields-TodoCreate").textContent).toContain("recurrence");
  });

  it("narrows the endpoints to what is typed", async () => {
    const { user } = open("/docs/api");
    await screen.findByTestId("docs-api");
    const all = screen.getAllByTestId("op-summary").length;
    await user.type(screen.getByTestId("docs-filter"), "snooze");
    await waitFor(() => expect(screen.getAllByTestId("op-summary")).toHaveLength(1));
    expect(screen.getByTestId("op-snoozeDecision")).toBeTruthy();
    await user.clear(screen.getByTestId("docs-filter"));
    await user.type(screen.getByTestId("docs-filter"), "no such thing at all");
    await waitFor(() => expect(screen.getByTestId("docs-api-none").textContent).toContain("Nothing matches"));
    await user.click(screen.getByTestId("docs-filter-clear"));
    await waitFor(() => expect(screen.getAllByTestId("op-summary")).toHaveLength(all));
    expect(screen.queryByTestId("docs-filter-clear")).toBeNull();
  });

  it("keeps every type link working while the endpoints are narrowed", async () => {
    const { user } = open("/docs/api");
    await screen.findByTestId("docs-api");
    await user.type(screen.getByTestId("docs-filter"), "snooze");
    await waitFor(() => expect(screen.getAllByTestId("op-summary")).toHaveLength(1));
    const links = [...screen.getByTestId("docs-api").querySelectorAll<HTMLAnchorElement>('a[href^="#schema-"]')];
    expect(links.map((a) => a.getAttribute("href"))).toEqual(expect.arrayContaining(["#schema-Decision", "#schema-Error"]));
    for (const a of links) expect(document.getElementById(a.getAttribute("href")!.slice(1)), a.getAttribute("href")!).not.toBeNull();
    // Only the shapes that matter here are listed.
    expect(screen.queryByTestId("schema-Todo")).toBeNull();
  });

  it("lists the data shapes with their fields", async () => {
    open("/docs/api");
    const shape = await screen.findByTestId("schema-Todo");
    expect(shape.textContent).toContain("owner");
    expect(shape.textContent).toContain("TodoState");
    expect(screen.getByTestId("schema-TodoState").textContent).toContain("resting");
  });
});
