import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import type { Overview, ProjectDetail } from "../api/client";
import { routes } from "../router";
import { makeDetail, makeMessage, makeProject, makeSession } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient } from "../test/harness";

const project = makeProject();
const overview: Overview = { projects: [project], decisions: [], waiting: [], untracked_sessions: [], last_seq: 3 };
const detail: ProjectDetail = makeDetail({
  project,
  sessions: [
    makeSession({ id: "claude:a", native_id: "aaaaaaaa-1", state: "attention", attention_reason: "Allow npm install?", activity: "Installing" }),
    makeSession({ id: "claude:b", native_id: "bbbbbbbb-1", state: "ended", ended_at: "2026-11-19T10:00:00Z", resumable: true }),
  ],
  messages: [makeMessage({ id: "msg_1", kind: "answer" }), makeMessage({ id: "msg_2", kind: "note", status: "acked" })],
});

async function open() {
  mockApi({ "GET /api/v1/overview": { json: overview }, "GET /api/v1/projects/0x995": { json: detail } });
  const router = createMemoryRouter(routes, { initialEntries: ["/p/0x995/sessions"] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByTestId("sessions-page");
}

const inOrder = (first: Element, second: Element) => (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

describe("the sessions tab", () => {
  afterEach(() => {
    delete document.documentElement.dataset.look;
  });

  it("says what a session waits for before where it runs", async () => {
    await open();
    const row = within(screen.getAllByTestId("session-row")[0]!);
    expect(inOrder(row.getByText(/Waiting in the terminal/), row.getByText(/last seen/))).toBe(true);
    expect(inOrder(row.getByText(/Waiting in the terminal/), row.getByText(/Installing/))).toBe(true);
  });

  it("has the prompt for an agent that does not listen with the sessions", async () => {
    await open();
    expect(screen.getByRole("region", { name: "Agent sessions" }).contains(screen.getByTestId("copy-prompt-box"))).toBe(true);
    expect(screen.getAllByTestId("copy-prompt-box")).toHaveLength(1);
  });

  it("keeps amber for what needs the human: neither an answer given nor an ended session does", async () => {
    await open();
    for (const row of screen.getAllByTestId("message-row")) expect(amberIn(row)).toEqual([]);
    expect(screen.getByTestId("wake-session").className).toContain("bg-panel");
  });

  it("is in the order it always had in the classic look", async () => {
    document.documentElement.dataset.look = "classic";
    await open();
    expect(screen.getByRole("region", { name: "Agent sessions" }).contains(screen.getByTestId("copy-prompt-box"))).toBe(false);
    expect(inOrder(screen.getByTestId("up-next"), screen.getByTestId("copy-prompt-box"))).toBe(true);
    const row = within(screen.getAllByTestId("session-row")[0]!);
    expect(inOrder(row.getByText(/Installing/), row.getByText(/Waiting in the terminal/))).toBe(true);
    expect(screen.getByTestId("wake-session").className).toContain("bg-primary");
    expect(screen.getAllByTestId("message-row").some((r) => amberIn(r, "classic").includes("bg-warn-fill"))).toBe(true);
  });
});
