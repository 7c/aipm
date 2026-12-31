import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { routes } from "../router";
import { makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

type Result = Schemas["SearchResult"];
type Hit = Schemas["SearchHit"];

// The human looked for the name of a setting, to find out who had ordered a change.
const question: Hit = {
  kind: "decision", project_handle: "0x1a1", project_name: "shop", title: "May the web server open more files at once?", code: "D4", where: "background",
  snippet: "…while the nightly report was written. The change: - `worker_rlimit_nofile 65536` - `worker_connections 16384`…", by: "claude:3f9a1c2e-0000", at: "2026-11-19T09:03:00Z",
  fact: "you answered: Yes, more files (2026-11-19 09:40 UTC)", url: "/p/0x1a1/decisions?d=D4",
};
const todo: Hit = {
  kind: "todo", project_handle: "0x2b2", project_name: "blog", title: "Let the web server open <b>more</b> files", code: "T7", where: "details",
  snippet: "In nginx.conf: `worker_rlimit_nofile 65535;`, then <i>reload</i>.", by: "claude:5b6c7d8e-0000", at: "2026-11-18T08:48:00Z",
  fact: "closed as not needed by claude:5b6c7d8e (2026-11-19 12:17 UTC)", url: "/p/0x2b2/todos?q=T7&list=all",
};
const mine: Hit = { kind: "message", project_handle: "0x2b2", project_name: "blog", title: "Your note to the agents of blog", where: "your words",
  snippet: "Leave worker_rlimit_nofile alone until I say so.", by: "human", at: "2026-11-18T10:00:00Z", url: "/p/0x2b2/sessions" };
const logged: Hit = { kind: "audit", project_handle: "0x2b2", project_name: "blog", title: "POST /api/v1/projects/0x2b2/todos", where: "request",
  snippet: '{"title":"More open files","notes":"worker_rlimit_nofile 65535;"}', by: "claude:5b6c7d8e-0000", at: "2026-11-18T08:48:00Z", url: "" };

const found = (over: Partial<Result> = {}): Result => ({ query: "worker_rlimit_nofile", words: ["worker_rlimit_nofile"], hits: [question, mine, todo], counts: { decision: 1, todo: 1, message: 1 }, more: false, ...over });

function open(route: string, answer: (call: Call) => Result = () => found()) {
  const overview: Overview = { projects: [makeProject({ attention: "idle", now: null })], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/search": (call) => ({ json: answer(call) }),
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}
const searches = (calls: Call[]) => calls.filter((c) => c.path === "/api/v1/search");
const hits = () => screen.getAllByTestId("search-hit");

describe("the search for the human", () => {
  it("says what it reads before anything is typed, and asks the server nothing", async () => {
    const { calls } = open("/search");
    const field = await screen.findByTestId("search-field");
    expect(field).toHaveProperty("value", "");
    expect(document.activeElement).toBe(field);
    expect(screen.getByTestId("search-start").textContent).toContain("every project");
    for (const part of ["background of a question", "details of a todo", "plan", "your own words"]) expect(screen.getByTestId("search-start").textContent).toContain(part);
    expect(screen.queryByTestId("search-hit")).toBeNull();
    expect(searches(calls)).toHaveLength(0);
  });

  it("finds a word in every project, and says who wrote it and what was answered", async () => {
    const { calls } = open("/search?q=worker_rlimit_nofile");
    await waitFor(() => expect(hits()).toHaveLength(3));
    expect(searches(calls)[0]!.search.get("q")).toBe("worker_rlimit_nofile");
    expect(searches(calls)[0]!.search.get("audit")).toBeNull();
    expect(screen.getByTestId("search-count").textContent).toBe("3 hits, newest first");

    const first = hits()[0]!;
    expect(first.getAttribute("data-kind")).toBe("decision");
    expect(within(first).getByTestId("search-kind").textContent).toBe("Question");
    const link = within(first).getByTestId("search-open");
    expect(link.getAttribute("href")).toBe("/p/0x1a1/decisions?d=D4");
    expect(link.textContent).toContain("May the web server open more files at once?");
    expect(link.textContent).toContain("D4");
    expect(within(first).getByTestId("search-project").textContent).toBe("shop 0x1a1");
    expect(within(first).getByTestId("search-project").getAttribute("href")).toBe("/p/0x1a1");
    // Where the word stands, with the word marked.
    expect(within(first).getByTestId("search-where").textContent).toBe("in its background");
    const marks = [...within(first).getByTestId("search-snippet").querySelectorAll("mark")].map((m) => m.textContent);
    expect(marks).toEqual(["worker_rlimit_nofile"]);
    // What became of it is the answer to "who ordered this".
    expect(within(first).getByTestId("search-fact").textContent).toBe("you answered: Yes, more files (2026-11-19 09:40 UTC)");
    expect(within(first).getByTestId("search-by").textContent).toContain("asked by Claude");
    expect(within(hits()[1]!).getByTestId("search-by").textContent).toContain("written by you");
    // Nothing here waits on the human: no amber.
    expect(amberIn(screen.getByTestId("search-page"))).toEqual([]);
  });

  it("shows what agents wrote as text, never as markup", async () => {
    open("/search?q=worker_rlimit_nofile");
    await waitFor(() => expect(hits()).toHaveLength(3));
    const row = hits()[2]!;
    expect(row.textContent).toContain("Let the web server open <b>more</b> files");
    expect(row.textContent).toContain("then <i>reload</i>.");
    expect(row.querySelector("b, i")).toBeNull();
  });

  it("looks for what is typed, and keeps it in the address", async () => {
    const { user, router, calls } = open("/search");
    await user.type(await screen.findByTestId("search-field"), "worker_rlimit{Enter}");
    await waitFor(() => expect(searches(calls).at(-1)?.search.get("q")).toBe("worker_rlimit"));
    expect(router.state.location.search).toBe("?q=worker_rlimit");
    await waitFor(() => expect(hits()).toHaveLength(3));
    // One letter is nothing to look for: it says so instead of asking.
    await user.clear(screen.getByTestId("search-field"));
    await user.type(screen.getByTestId("search-field"), "w{Enter}");
    expect(await screen.findByTestId("search-short")).toBeTruthy();
    expect(searches(calls).at(-1)?.search.get("q")).toBe("worker_rlimit");
  });

  it("narrows down to a kind, with how many each has, and keeps that in the address", async () => {
    const { user, router, calls } = open("/search?q=worker_rlimit_nofile", (call) =>
      call.search.get("kinds") === "todo" ? found({ hits: [todo] }) : found(),
    );
    await waitFor(() => expect(hits()).toHaveLength(3));
    expect(screen.getByTestId("search-kind-all").textContent).toBe("All 3");
    expect(screen.getByTestId("search-kind-decision").textContent).toBe("Questions 1");
    expect(screen.getByTestId("search-kind-todo").textContent).toBe("Todos 1");
    // A kind without a hit is not offered.
    expect(screen.queryByTestId("search-kind-finding")).toBeNull();
    await user.click(screen.getByTestId("search-kind-todo"));
    await waitFor(() => expect(searches(calls).at(-1)?.search.get("kinds")).toBe("todo"));
    expect(router.state.location.search).toBe("?q=worker_rlimit_nofile&kinds=todo");
    await waitFor(() => expect(hits()).toHaveLength(1));
    expect(screen.getByTestId("search-kind-todo").getAttribute("aria-pressed")).toBe("true");
    // The other kinds stay to choose from, with what they had.
    expect(screen.getByTestId("search-kind-decision").textContent).toBe("Questions 1");
  });

  it("reads the audit log only when asked, and says how far it got", async () => {
    const { user, router, calls } = open("/search?q=worker_rlimit_nofile", (call) =>
      call.search.get("audit") === "true" ? found({ hits: [question, mine, todo, logged], counts: { decision: 1, todo: 1, message: 1, audit: 1 }, audit_days: 7, audit_cut: true }) : found(),
    );
    await waitFor(() => expect(hits()).toHaveLength(3));
    const toggle = screen.getByTestId("search-audit");
    expect(toggle.textContent).toContain("Also read the audit log");
    await user.click(toggle);
    await waitFor(() => expect(searches(calls).at(-1)?.search.get("audit")).toBe("true"));
    expect(router.state.location.search).toBe("?q=worker_rlimit_nofile&audit=1");
    await waitFor(() => expect(hits()).toHaveLength(4));
    const line = hits()[3]!;
    expect(within(line).getByTestId("search-kind").textContent).toBe("Audit log");
    // A line of the log is nowhere on the board: it is shown, not linked.
    expect(within(line).queryByTestId("search-open")).toBeNull();
    expect(line.textContent).toContain("POST /api/v1/projects/0x2b2/todos");
    expect(screen.getByTestId("search-audit-note").textContent).toBe("The audit log of the last 7 days was read, and not to its end: add a word to narrow it down.");
  });

  it("says when nothing has the words, and offers the audit log then", async () => {
    open("/search?q=zebra", () => found({ query: "zebra", words: ["zebra"], hits: [], counts: {} }));
    const none = await screen.findByTestId("search-none");
    expect(none.textContent).toContain("Nothing on the board has “zebra”");
    expect(within(none).getByTestId("search-audit")).toBeTruthy();
  });

  it("keeps the audit log to switch off, and says how far it was read, also when nothing was found", async () => {
    const { user, router } = open("/search?q=zebra&audit=1", () => found({ query: "zebra", words: ["zebra"], hits: [], counts: {}, audit_days: 7, audit_cut: false }));
    const none = await screen.findByTestId("search-none");
    expect(none.textContent).toContain("Nothing on the board or in the audit log has “zebra”");
    expect(screen.getByTestId("search-audit-note").textContent).toBe("The audit log of the last 7 days was read.");
    const toggle = within(none).getByTestId("search-audit");
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    await user.click(toggle);
    expect(router.state.location.search).toBe("?q=zebra");
  });

  it("shows every kind again when the audit log is taken away while only its lines are shown", async () => {
    const { user, router } = open("/search?q=worker_rlimit_nofile&kinds=audit&audit=1", () => found({ hits: [logged], counts: { audit: 1 }, audit_days: 7, audit_cut: false }));
    await waitFor(() => expect(hits()).toHaveLength(1));
    await user.click(screen.getByTestId("search-audit"));
    expect(router.state.location.search).toBe("?q=worker_rlimit_nofile");
  });

  it("shows every kind again when the audit log is added: its lines are no kind that was chosen", async () => {
    const { user, router, calls } = open("/search?q=worker_rlimit_nofile&kinds=todo", (call) => (call.search.get("kinds") === "todo" ? found({ hits: [todo], counts: { todo: 1 } }) : found()));
    await waitFor(() => expect(hits()).toHaveLength(1));
    await user.click(screen.getByTestId("search-audit"));
    expect(router.state.location.search).toBe("?q=worker_rlimit_nofile&audit=1");
    await waitFor(() => expect(searches(calls).at(-1)?.search.get("kinds")).toBeNull());
    expect(searches(calls).at(-1)?.search.get("audit")).toBe("true");
  });

  it("says when there is more than it shows", async () => {
    open("/search?q=worker_rlimit_nofile", () => found({ more: true, counts: { decision: 40, todo: 31, message: 12 } }));
    await waitFor(() => expect(hits()).toHaveLength(3));
    expect(screen.getByTestId("search-count").textContent).toBe("The newest 3 of 83 hits");
    expect(screen.getByTestId("search-more").textContent).toContain("Add a word, or choose a kind");
  });
});
