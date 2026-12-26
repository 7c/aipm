import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Overview, RoundStop } from "../api/client";
import { keys } from "../api/queries";
import { routes } from "../router";
import { makeDecision, makeDetail, makePlan, makeProject, makeSession, makeTodo } from "../test/fixtures";
import { mockApi, newQueryClient } from "../test/harness";

const project = makeProject({ open_decisions: 1 });
const decision = makeDecision({ project_handle: project.handle, project_id: project.id });
const answered: RoundStop = {
  id: "todo_answered:td_9:2026-11-19T10:00:00Z",
  kind: "todo_answered",
  project_handle: project.handle,
  project_name: project.name,
  title: "Choose the machine",
  waiting_seconds: 60,
  url: `/p/${project.handle}/todos`,
  todos: [makeTodo({ id: "td_9", code: "T9", title: "Choose the machine", owner: "human" })],
};
const overview: Overview = { projects: [project], decisions: [decision], waiting: [answered], untracked_sessions: [], last_seq: 3 };

/** Opens a page, and returns how to give the server another look, as from another browser. */
function open(route: string) {
  const settings = { theme: "ocean", look: "clear", themes: [] };
  mockApi({
    "GET /api/v1/me": { json: { role: "human", auth_required: false } },
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/settings": { json: settings },
    [`GET /api/v1/projects/${project.handle}`]: {
      json: makeDetail({ project, plan: makePlan(), decisions: [decision], sessions: [makeSession()], todos: [makeTodo({ code: "T1", title: "Write the guide" }), makeTodo({ id: "td_2", code: "T2", title: "Update the dependencies" })] } as never),
    },
    "GET /api/v1/rounds": { json: { stops: [{ id: `decision:${decision.id}`, kind: "decision", project_handle: project.handle, project_name: project.name, title: decision.question, waiting_seconds: 60, url: "/", decision }], snoozed: 0, todos: 0 } },
  });
  const client = newQueryClient();
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return async (look: "clear" | "classic") => {
    act(() => client.setQueryData(keys.settings, { ...settings, look }));
    await waitFor(() => expect(document.documentElement.dataset.look).toBe(look));
  };
}

type Field = HTMLInputElement | HTMLTextAreaElement;
const fields = () => [...document.querySelectorAll<Field>("main textarea, main input:not([type]), main input[type=text]")].filter((f) => f.tabIndex >= 0 && !f.closest("[aria-hidden=true]"));

/** Writes something else into each field, and expects it there in both looks, with the keyboard still in the last one. */
async function staysWritten(switchTo: (look: "clear" | "classic") => Promise<void>, atLeast: number) {
  const all = fields();
  expect(all.length).toBeGreaterThanOrEqual(atLeast);
  const user = userEvent.setup();
  for (const [i, f] of all.entries()) {
    await user.clear(f);
    await user.type(f, `half a sentence ${i}`);
  }
  const writing = all[all.length - 1]!;
  for (const look of ["classic", "clear"] as const) {
    await switchTo(look);
    expect(fields().map((f) => f.value).sort()).toEqual(all.map((_, i) => `half a sentence ${i}`).sort());
    expect(document.activeElement).toBe(writing);
  }
}

describe("another look, chosen here or in another browser", () => {
  it("keeps the answers being written on Home", async () => {
    const to = open("/");
    await screen.findByTestId("answer-text");
    fireEvent.click(screen.getByTestId("todo-reply"));
    await staysWritten(to, 2);
  });

  it("keeps a note to the agent, and a new instruction", async () => {
    const to = open(`/p/${project.handle}/sessions`);
    fireEvent.click(await screen.findByTestId("note-toggle"));
    await staysWritten(to, 2);
  });

  it("keeps a new todo, one being changed and a reply", async () => {
    const to = open(`/p/${project.handle}/todos`);
    fireEvent.click((await screen.findAllByTestId("todo-edit"))[0]!);
    fireEvent.click(screen.getAllByTestId("todo-reply").at(-1)!);
    await staysWritten(to, 4);
  });

  it("keeps an answer in a project's decisions", async () => {
    const to = open(`/p/${project.handle}/decisions`);
    await screen.findByTestId("answer-text");
    await staysWritten(to, 1);
  });

  it("keeps a note in the rounds", async () => {
    const to = open("/rounds");
    await screen.findByText(decision.question);
    fireEvent.keyDown(window, { key: "n" });
    await staysWritten(to, 1);
  });
});
