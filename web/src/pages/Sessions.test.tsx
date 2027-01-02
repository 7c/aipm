import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Overview, ProjectDetail } from "../api/client";
import { routes } from "../router";
import { makeDetail, makeMessage, makeProject, makeSession } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient } from "../test/harness";

const project = makeProject();
const overview: Overview = { projects: [project], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };
const detail: ProjectDetail = makeDetail({
  project,
  sessions: [
    makeSession({ id: "claude:a", native_id: "aaaaaaaa-1", state: "attention", attention_reason: "Allow npm install?", activity: "Installing" }),
    makeSession({ id: "claude:b", native_id: "bbbbbbbb-1", state: "ended", ended_at: "2026-11-19T10:00:00Z", resumable: true }),
  ],
  messages: [makeMessage({ id: "msg_1", kind: "answer" }), makeMessage({ id: "msg_2", kind: "note", status: "acked" })],
});

async function open(over: Partial<ProjectDetail> = {}) {
  let now = { ...detail, ...over };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/projects/0x995": () => ({ json: now }),
    "PATCH /api/v1/projects/0x995": () => {
      now = { ...now, project: { ...now.project, servers: { enabled: true, ignored: ["db1.example.com"] } } };
      return { json: now.project };
    },
  });
  const router = createMemoryRouter(routes, { initialEntries: ["/p/0x995/sessions"] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByTestId("sessions-page");
  return calls;
}

const inOrder = (first: Element, second: Element) => (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

describe("the sessions tab", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("says what a session waits for before where it runs", async () => {
    await open();
    const row = within(screen.getAllByTestId("session-row")[0]!);
    expect(inOrder(row.getByText(/Waiting in the terminal/), row.getByText(/last seen/))).toBe(true);
    expect(inOrder(row.getByText(/Waiting in the terminal/), row.getByText(/Installing/))).toBe(true);
  });

  const shared = [
    {
      server: "db1.example.com",
      called: "db1",
      with: [
        { project: "0x4eb", name: "Web shop", last_used: "2026-11-19T09:55:00Z", working: true },
        { project: "0x1ad", name: "Mobile app", last_used: "2026-11-19T08:00:00Z", working: false },
      ],
    },
  ];

  it("comes to the servers when the project's line about them is followed", async () => {
    const seen: Element[] = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: Element) {
      seen.push(this);
    });
    await open({ shared_servers: shared });
    expect(seen).toEqual([]); // a visit to the tab stays at its top
    fireEvent.click(screen.getByTestId("shared-chip"));
    await waitFor(() => expect(seen).toEqual([screen.getByTestId("shared-servers")]));
    // Again, after scrolling away: the address is the same, the wish is not.
    fireEvent.click(screen.getByTestId("shared-chip"));
    await waitFor(() => expect(seen).toHaveLength(2));
  });

  it("says which servers other projects use too, and lets the human switch the warning off for one", async () => {
    const calls = await open({ shared_servers: shared });
    expect(screen.getByTestId("shared-chip").textContent).toBe("shares db1 with Web shop and Mobile app");
    const row = screen.getByTestId("shared-db1.example.com");
    expect(row.textContent).toContain("Web shop");
    expect(row.textContent).toContain("working now");
    expect(within(row).getAllByRole("link").map((l) => l.getAttribute("href"))).toEqual(["/p/0x4eb/sessions", "/p/0x1ad/sessions"]);
    fireEvent.click(within(row).getByTestId("server-ignore"));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")?.body).toEqual({ servers: { ignore: "db1.example.com" } }));
    expect((await screen.findByTestId("ignored-db1.example.com")).textContent).toContain("db1.example.com");
  });

  it("can switch the warnings off for the whole project, and says nothing of servers where there is nothing to say", async () => {
    const calls = await open({ shared_servers: shared, project: { ...project, servers: { enabled: true, ignored: [] } } });
    fireEvent.click(screen.getByTestId("servers-watch"));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")?.body).toEqual({ servers: { enabled: false } }));
    cleanup();
    await open({ shared_servers: [] });
    expect(screen.queryByTestId("shared-servers")).toBeNull();
    expect(screen.queryByTestId("shared-chip")).toBeNull();
  });

  it("lists messages and sessions by their time and not by the text of it", async () => {
    // The API cuts the zeros at the end of a fraction: as text, ".04Z" stands behind ".049Z".
    await open({
      messages: [
        makeMessage({ id: "msg_first", created_at: "2026-11-19T10:00:00.04Z" }),
        makeMessage({ id: "msg_second", created_at: "2026-11-19T10:00:00.049Z" }),
        makeMessage({ id: "msg_before", created_at: "2026-11-19T10:00:00Z" }),
      ],
      sessions: [
        makeSession({ id: "claude:a", native_id: "aaaaaaaa-1", last_seen: "2026-11-19T10:00:00.04Z" }),
        makeSession({ id: "claude:b", native_id: "bbbbbbbb-1", last_seen: "2026-11-19T10:00:00.049Z" }),
      ],
    });
    expect(screen.getAllByTestId("message-row").map((r) => r.getAttribute("data-message"))).toEqual(["msg_second", "msg_first", "msg_before"]);
    expect(screen.getAllByTestId("session-row").map((r) => r.getAttribute("data-session"))).toEqual(["claude:b", "claude:a"]);
  });

  it("offers to make a house rule of a note in the human's words, not of an answer or of what AIPM worded", async () => {
    await open({ messages: [...detail.messages, makeMessage({ id: "msg_3", kind: "note", body: "Bring the house rules in this project's repository up to date" })] });
    const rows = screen.getAllByTestId("message-row");
    expect(rows).toHaveLength(3);
    expect(rows.map((r) => within(r).queryByTestId("make-rule") !== null)).toEqual([false, true, false]);
  });

  it("has the prompt for an agent that does not listen with the sessions", async () => {
    await open();
    expect(screen.getByRole("region", { name: "Agent sessions" }).contains(screen.getByTestId("copy-prompt-box"))).toBe(true);
    expect(screen.getAllByTestId("copy-prompt-box")).toHaveLength(1);
  });

  it("says when the AIPM of a session's machine is behind, quietly", async () => {
    await open({
      sessions: [
        makeSession({ id: "claude:a", native_id: "aaaaaaaa-1", tools: "0.11.0", plugin: "0.11.0", behind: "aipm 0.11.0, older than the newest version (0.13.0)" }),
        makeSession({ id: "claude:c", native_id: "cccccccc-1", tools: "0.13.0", plugin: "0.13.0" }),
      ],
    });
    const [old, current] = screen.getAllByTestId("session-row");
    const note = within(old).getByTestId("session-behind");
    expect(note.textContent).toBe("Its AIPM is behind: aipm 0.11.0, older than the newest version (0.13.0). It may lack tools and rules until it is updated on that machine.");
    // It is told to the agent and shown here; it is not one of the things that wait for the human.
    expect(amberIn(note)).toEqual([]);
    expect(within(current).queryByTestId("session-behind")).toBeNull();
    expect(within(current).getByTestId("session-tools").textContent).toBe("aipm 0.13.0");
  });

  it("keeps amber for what needs the human: neither an answer given nor an ended session does", async () => {
    await open();
    for (const row of screen.getAllByTestId("message-row")) expect(amberIn(row)).toEqual([]);
    expect(screen.getByTestId("wake-session").className).toContain("bg-panel");
  });

});
