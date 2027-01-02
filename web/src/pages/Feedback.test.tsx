import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { feedbackMarkdown, type Feedback } from "../lib/feedback";
import { routes } from "../router";
import { makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

const BODY = [
  "## What happened",
  "",
  "`plugkit install` printed **done** and left the folder empty. See [its documents](https://tools.example.com/plugkit/docs).",
  "",
  "| Step | Result |",
  "|---|---|",
  "| install | nothing written |",
  "",
  "```sh",
  "plugkit install ./plugin",
  "```",
  "",
  "![a screenshot](https://pictures.example.com/shot.png)",
].join("\n");

const feedback = (over: Partial<Feedback> = {}): Feedback => ({
  id: "fb_1",
  code: "F1",
  project_id: "p1",
  project_handle: "0x995",
  project_name: "payments-api",
  title: "The install command says done although nothing was written",
  kind: "bug",
  about: "tool",
  name: "plugkit",
  impact: "blocking",
  benefit: "Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes.",
  body: BODY,
  version: "3.2.0",
  component: "install",
  where: "https://tools.example.com/plugkit",
  frequency: "always",
  workaround: "Copied the files by hand.",
  links: ["https://tools.example.com/plugkit/docs/install"],
  stack: [{ name: "node", version: "22.3.0" }],
  labels: ["install"],
  state: "open",
  waits_on: "human",
  reported_by: "claude:s1",
  words: [],
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  ...over,
  name_key: over.name_key ?? `${over.about ?? "tool"}:${(over.name ?? "plugkit").toLowerCase()}`,
});

const skill = feedback({ id: "fb_2", code: "F2", title: "Say in the skill how to run its checks", kind: "improvement", about: "skill", name: "page-review", impact: "minor", version: null, component: null, where: null,
  frequency: undefined, workaround: null, links: [], stack: [], labels: ["skills"], body: "The skill names the checks and not the command that runs them.",
  project_id: "p2", project_handle: "0x222", project_name: "blog", created_at: "2026-12-02T10:00:00Z", waits_on: "agent", seen_at: "2026-12-02T11:00:00Z", state: "accepted", state_at: "2026-12-02T11:00:00Z",
  words: [
    { id: "w1", kind: "state", by: "human", human: true, text: "Accepted: I will pass it on.", created_at: "2026-12-02T11:00:00Z" },
    { id: "w2", kind: "asked", by: "human", human: true, text: "Which checks?", created_at: "2026-12-02T11:05:00Z", message_id: "msg_1", delivery: { message_id: "msg_1", status: "delivered", session: "claude:s9", at: "2026-12-02T11:06:00Z" } },
  ] });
const server = feedback({ id: "fb_3", code: "F3", title: "The build server has no swap and kills long builds", kind: "request", about: "server", name: "build1.example.com", impact: "slowing", version: null,
  component: null, where: null, frequency: undefined, workaround: null, links: [], stack: [], labels: [], body: "A build of an hour is killed when it runs out of memory.",
  created_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-03T11:00:00Z", state: "done", state_at: "2026-12-04T10:00:00Z", state_note: "It has 8 GB of swap now." });
const all = [server, skill, feedback()];

function open(route: string, list: Feedback[] = all, more: Parameters<typeof mockApi>[0] = {}) {
  const overview: Overview = { projects: [makeProject({ attention: "idle", now: null })], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3,
    feedback_new: list.filter((f) => f.waits_on === "human").length };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/feedback": { json: list },
    "PATCH /api/v1/feedback/fb_1": (call) => {
      const sent = (call.body ?? {}) as Schemas["FeedbackVerdict"];
      return { json: feedback({ waits_on: null, seen_at: "2026-12-05T10:00:00Z", ...(sent.state ? { state: sent.state, state_note: sent.note, state_at: "2026-12-05T10:00:00Z" } : {}), ...(sent.labels ? { labels: sent.labels } : {}) }) };
    },
    "PATCH /api/v1/feedback/fb_3": { json: { ...server, state: "open", state_at: null, state_note: null } },
    "POST /api/v1/feedback/fb_1/words": (call) => {
      const sent = call.body as Schemas["FeedbackSay"];
      return { status: 201, json: feedback({ waits_on: sent.ask ? "agent" : null, seen_at: "2026-12-05T10:00:00Z",
        words: [{ id: "w9", kind: sent.ask ? "asked" : "said", by: "human", human: true, text: sent.text, created_at: "2026-12-05T10:00:00Z" }] }) };
    },
    "DELETE /api/v1/feedback/fb_1": { status: 204 },
    ...more,
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  const client = newQueryClient();
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, client, user: userEvent.setup() };
}
const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method);
const text = (e: Element) => e.textContent ?? "";
const rows = () => screen.getAllByTestId(/^feedback-F\d+$/).map((r) => r.getAttribute("data-testid")!.slice(9));

describe("the Feedback page", () => {
  it("lists what is open or accepted, the newest first, with what each is and is about", async () => {
    open("/feedback");
    const row = await screen.findByTestId("feedback-F1");
    expect(rows()).toEqual(["F2", "F1"]);
    expect(text(within(row).getByTestId("feedback-kind"))).toBe("Bug");
    expect(text(row)).toContain("The install command says done although nothing was written");
    expect(text(row)).toContain("F1");
    expect(text(within(row).getByTestId("feedback-about"))).toMatch(/tool\s*plugkit\s*3\.2\.0/);
    expect(text(within(row).getByTestId("feedback-impact"))).toBe("Blocking");
    expect(within(row).getByRole("link", { name: /payments-api/ }).getAttribute("href")).toBe("/p/0x995");
    expect(text(within(row).getByTestId("feedback-state"))).toBe("New");
    expect(text(within(row).getByTestId("feedback-labels"))).toBe("install");
    const other = screen.getByTestId("feedback-F2");
    expect(text(within(other).getByTestId("feedback-kind"))).toBe("Improvement");
    expect(text(within(other).getByTestId("feedback-state"))).toBe("Waiting for an agent");
    expect(within(other).queryByTestId("feedback-impact")).toBeNull();
    expect(text(screen.getByTestId("feedback-count"))).toBe("Showing 2 of 3");
  });

  it("asks nothing of the human: nothing on it is amber, new or not, and the navigation counts it quietly", async () => {
    open("/feedback?show=all");
    await screen.findByTestId("feedback-F1");
    expect(amberIn(screen.getByTestId("feedback-page"))).toEqual([]);
    const nav = await screen.findAllByTestId("nav-feedback");
    await waitFor(() => expect(nav.some((n) => within(n).queryByTestId("feedback-new") !== null)).toBe(true));
    const count = nav.map((n) => within(n).queryByTestId("feedback-new")).find(Boolean)!;
    expect(text(count)).toBe("1new");
    expect(count.getAttribute("title")).toBe("1 new in Feedback: handed in or written on since you looked");
    expect(amberIn(count)).toEqual([]);
    // It is not among what needs the human.
    expect(screen.queryByTestId("needs-you-count")).toBeNull();
  });

  it("shows the body as the page its markdown describes, and fetches nothing for it", async () => {
    const { user, calls } = open("/feedback");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(within(row).getByTestId("feedback-open"));
    const body = await within(row).findByTestId("feedback-body");
    expect(within(body).getByRole("heading", { level: 2, name: "What happened" })).toBeTruthy();
    expect(within(body).getByRole("table")).toBeTruthy();
    expect(within(body).getAllByRole("columnheader").map(text)).toEqual(["Step", "Result"]);
    expect(text(body.querySelector("pre code")!)).toContain("plugkit install ./plugin");
    expect(body.querySelector("strong")?.textContent).toBe("done");
    // A link is followed beside the board, and tells where it leads nothing of where it was followed from.
    const link = within(body).getByRole("link", { name: "its documents" });
    expect(link.getAttribute("href")).toBe("https://tools.example.com/plugkit/docs");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.getAttribute("rel")).toContain("noreferrer");
    // A picture from elsewhere would be fetched by opening the row: it stands there as its words and its address.
    expect(body.querySelector("img")).toBeNull();
    expect(text(body)).toContain("a screenshot (https://pictures.example.com/shot.png)");
    // What it gives, and the rest an agent said of it.
    expect(text(within(row).getByTestId("feedback-benefit"))).toContain("each one loses the same ten minutes");
    const meta = text(within(row).getByTestId("feedback-meta"));
    for (const part of ["install", "tools.example.com", "always", "Copied the files by hand.", "node 22.3.0", "by Claude"]) expect(meta).toContain(part);
    // Whoever opens it has looked at it.
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/feedback/fb_1", { seen: true }]));
  });

  it("is narrowed down by words, what it is, what it is about and how it stands, and the address keeps it", async () => {
    const { user, router } = open("/feedback");
    await screen.findByTestId("feedback-F1");
    await user.type(screen.getByTestId("feedback-search"), "swap");
    await waitFor(() => expect(screen.queryByTestId("feedback-F1")).toBeNull());
    expect(text(screen.getByTestId("feedback-none"))).toContain("Nothing matches");
    await user.click(screen.getByTestId("feedback-filter-show"));
    await user.click(await screen.findByTestId("feedback-filter-show-option-all"));
    await waitFor(() => expect(rows()).toEqual(["F3"]));
    expect(text(within(screen.getByTestId("feedback-F3")).getByTestId("feedback-state"))).toBe("Done");
    expect(router.state.location.search).toBe("?q=swap&show=all");

    await user.click(screen.getByTestId("feedback-clear"));
    await waitFor(() => expect(rows()).toEqual(["F2", "F1"]));
    expect(router.state.location.search).toBe("");

    await user.click(screen.getByTestId("feedback-filter-kind"));
    await user.click(await screen.findByTestId("feedback-filter-kind-option-improvement"));
    await waitFor(() => expect(rows()).toEqual(["F2"]));
    await user.click(screen.getByTestId("feedback-filter-kind"));
    await user.click(await screen.findByTestId("feedback-filter-kind-option-@any"));
    await user.click(screen.getByTestId("feedback-filter-about"));
    await user.click(await screen.findByTestId("feedback-filter-about-option-tool"));
    await waitFor(() => expect(rows()).toEqual(["F1"]));
    expect(router.state.location.search).toBe("?about=tool");
    await user.click(screen.getByTestId("feedback-clear"));
    await user.click(screen.getByTestId("feedback-filter-project"));
    await user.click(await screen.findByTestId("feedback-filter-project-option-0x222"));
    await waitFor(() => expect(rows()).toEqual(["F2"]));
    await user.click(screen.getByTestId("feedback-clear"));
    await user.click(screen.getByTestId("feedback-filter-label"));
    await user.click(await screen.findByTestId("feedback-filter-label-option-install"));
    await waitFor(() => expect(rows()).toEqual(["F1"]));
    expect(router.state.location.search).toBe("?label=install");
  });

  it("shows what is new to the human with one press, and groups by the thing", async () => {
    const { user } = open("/feedback", [...all, feedback({ id: "fb_4", code: "F4", title: "The update command does the same", name: "PlugKit", created_at: "2026-12-04T10:00:00Z", waits_on: null, seen_at: "2026-12-04T11:00:00Z" })]);
    await screen.findByTestId("feedback-F1");
    await user.click(screen.getByTestId("feedback-filter-group"));
    await user.click(await screen.findByTestId("feedback-filter-group-option-name"));
    await waitFor(() => expect(screen.getAllByTestId("feedback-group").map((g) => g.getAttribute("aria-label"))).toEqual(["page-review (skill)", "plugkit (tool)"]));
    expect(within(screen.getAllByTestId("feedback-group")[1]!).getAllByTestId(/^feedback-F\d+$/)).toHaveLength(2);
    await user.click(screen.getByTestId("feedback-show-new"));
    await waitFor(() => expect(rows()).toEqual(["F1"]));
  });

  it("explains itself while it is empty", async () => {
    open("/feedback", []);
    expect(text(await screen.findByTestId("feedback-empty"))).toContain("No feedback yet");
    expect(screen.queryByTestId("feedback-filters")).toBeNull();
  });

  it("is copied as a reference and as a markdown file", async () => {
    const { user } = open("/feedback?open=F1");
    const written = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const row = await screen.findByTestId("feedback-F1");
    await user.click(within(row).getByTestId("copy-ref"));
    expect(written).toHaveBeenLastCalledWith('Feedback "The install command says done although nothing was written" (F1) about the tool plugkit 3.2.0');
    await user.click(await within(row).findByTestId("feedback-copy"));
    expect(written).toHaveBeenLastCalledWith(feedbackMarkdown(feedback()));
    expect(await screen.findByText("Copied as Markdown")).toBeTruthy();
    // The body alone, as the agent wrote it, for where only that is wanted.
    await user.click(within(row).getByTestId("feedback-copy-body"));
    expect(written).toHaveBeenLastCalledWith(BODY);
  });

  it("is accepted with a note, marked as done, declined and opened again", async () => {
    const { user, calls } = open("/feedback?open=F1&show=all");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-accept"));
    await user.type(within(row).getByTestId("feedback-note"), "I will tell its makers.");
    await user.click(within(row).getByTestId("feedback-state-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "accepted", note: "I will tell its makers." }));
    expect(text(await within(row).findByTestId("feedback-stands"))).toContain("You accepted it");
    expect(text(within(row).getByTestId("feedback-stands"))).toContain("I will tell its makers.");
    // Accepted, it can still be finished or declined.
    await user.click(await within(row).findByTestId("feedback-done"));
    await user.click(within(row).getByTestId("feedback-state-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "done" }));
    // It leaves the list of what is open: a notice says what it was and offers the way back.
    const notice = await screen.findByText("Marked as done");
    const undo = within(notice.closest("[data-testid=toast], li, [role=status], [role=alert]") ?? document.body).getByRole("button", { name: "Open again" });
    await user.click(undo);
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/feedback/fb_1", { state: "open" }]));

    const done = screen.getByTestId("feedback-F3");
    await user.click(within(done).getByTestId("feedback-open"));
    expect(text(await within(done).findByTestId("feedback-stands"))).toContain("It has 8 GB of swap now.");
    expect(within(done).queryByTestId("feedback-accept")).toBeNull();
    await user.click(within(done).getByTestId("feedback-reopen"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/feedback/fb_3", { state: "open" }]));
  });

  it("is declined with why", async () => {
    const { user, calls } = open("/feedback?open=F1");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-decline"));
    expect(within(row).getByTestId("feedback-note").getAttribute("placeholder")).toContain("Why");
    await user.type(within(row).getByTestId("feedback-note"), "It is how the tool is meant to work.");
    await user.click(within(row).getByTestId("feedback-state-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "declined", note: "It is how the tool is meant to work." }));
  });

  it("takes the human's words: written on it for whoever reads it, or sent to its agents as a question", async () => {
    const { user, calls } = open("/feedback?open=F1");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-write"));
    expect(text(row)).toContain("Its agents read it when they look at the feedback");
    await user.type(within(row).getByTestId("feedback-words"), "Passed on to its makers.");
    await user.click(within(row).getByTestId("feedback-words-send"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/feedback/fb_1/words", { text: "Passed on to its makers." }]));
    const thread = await within(row).findByTestId("feedback-thread");
    expect(text(thread)).toContain("Passed on to its makers.");

    await user.click(await within(row).findByTestId("feedback-ask"));
    expect(text(row)).toContain("It goes to the agents of payments-api");
    await user.type(within(row).getByTestId("feedback-words"), "Which version was it?");
    await user.click(within(row).getByTestId("feedback-words-send"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => c.body)).toContainEqual({ text: "Which version was it?", ask: true }));
    await waitFor(() => expect(text(within(row).getByTestId("feedback-state"))).toBe("Waiting for an agent"));
  });

  it("shows its thread: what the human asked and said, what agents wrote and changed", async () => {
    const threaded = feedback({ waits_on: "human", seen_at: "2026-12-02T10:00:00Z", words: [
        { id: "w1", kind: "asked", by: "human", human: true, text: "Which version was it?", created_at: "2026-12-02T10:00:00Z" },
        { id: "w2", kind: "said", by: "claude:s1", human: false, text: "It was **3.2.0**.", created_at: "2026-12-02T11:00:00Z" },
        { id: "w3", kind: "change", by: "claude:s1", human: false, text: "Changed what it cost the work, from slowing to blocking.", before: "The old body.", created_at: "2026-12-02T12:00:00Z" },
        { id: "w4", kind: "state", by: "human", human: true, text: "Accepted: I will pass it on.", created_at: "2026-12-02T13:00:00Z" },
      ] });
    const { user } = open("/feedback", [threaded], { "PATCH /api/v1/feedback/fb_1": { json: { ...threaded, waits_on: null } } });
    const row = await screen.findByTestId("feedback-F1");
    expect(text(within(row).getByTestId("feedback-state"))).toBe("Changed by its agent");
    await user.click(within(row).getByTestId("feedback-open"));
    const thread = await within(row).findByTestId("feedback-thread");
    const bubbles = within(thread).getAllByTestId("todo-reply-bubble");
    expect(bubbles.map((b) => b.getAttribute("data-human"))).toEqual(["true", "false"]);
    // An agent's words are shown as text, never as markup.
    expect(text(bubbles[1]!)).toContain("It was **3.2.0**.");
    const lines = within(thread).getAllByTestId("feedback-record");
    expect(lines.map(text)).toEqual([expect.stringContaining("changed what it cost the work, from slowing to blocking."), expect.stringContaining("Accepted: I will pass it on.")]);
    expect(text(within(lines[0]!).getByTestId("feedback-before"))).toContain("The old body.");
    expect(text(lines[1]!)).toContain("You");
  });

  it("gets and loses labels from the human", async () => {
    const { user, calls } = open("/feedback?open=F1");
    const row = await screen.findByTestId("feedback-F1");
    const edit = await within(row).findByTestId("feedback-labels-edit");
    await user.type(within(edit).getByTestId("feedback-label-new"), "Upstream{Enter}");
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ labels: ["install", "Upstream"] }));
    await user.click(await within(edit).findByRole("button", { name: "Take the label install off" }));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ labels: ["Upstream"] }));
  });

  it("opens the one that a search hit names while the page is shown already", async () => {
    const { router } = open("/feedback?open=F1");
    const first = await screen.findByTestId("feedback-F1");
    expect(await within(first).findByTestId("feedback-body")).toBeTruthy();
    // The search leads to another one of the same page: done long ago, and still shown and opened.
    await router.navigate("/feedback?open=F3");
    const named = await screen.findByTestId("feedback-F3");
    expect(text(await within(named).findByTestId("feedback-body"))).toContain("A build of an hour is killed");
    expect(within(screen.getByTestId("feedback-F1")).queryByTestId("feedback-body")).toBeNull();
  });

  it("opens the one that the address names once more when a hit names it again, and keeps it through the filters", async () => {
    const { user, router } = open("/feedback?open=F1");
    const body = () => within(screen.getByTestId("feedback-F1")).queryByTestId("feedback-body");
    await waitFor(() => expect(body()).toBeTruthy());
    await user.click(within(screen.getByTestId("feedback-F1")).getByTestId("feedback-open"));
    await waitFor(() => expect(body()).toBeNull());
    // The quick find leads to the same address again, and says that it is a new visit.
    await router.navigate("/feedback?open=F1", { state: { again: 7 } });
    await waitFor(() => expect(body()).toBeTruthy());
    // Another order is no new visit: what was closed by hand stays closed.
    await user.click(within(screen.getByTestId("feedback-F1")).getByTestId("feedback-open"));
    await waitFor(() => expect(body()).toBeNull());
    await user.click(screen.getByTestId("feedback-filter-order"));
    await user.click(await screen.findByTestId("feedback-filter-order-option-oldest"));
    await waitFor(() => expect(router.state.location.search).toContain("order=oldest"));
    expect((router.state.location.state as { again?: number } | null)?.again).toBe(7);
    expect(body()).toBeNull();
  });

  it("stays as it is when the quick find leads to the page it shows, with nothing named to open", async () => {
    const { user, router } = open("/feedback");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(within(row).getByTestId("feedback-open"));
    await user.click(await within(row).findByTestId("feedback-write"));
    await user.type(within(row).getByTestId("feedback-words"), "Not sent yet.");
    // "Feedback" chosen in the quick find: the same page, as a new visit, and nothing to open.
    await act(async () => {
      await router.navigate("/feedback", { state: { again: 9 } });
    });
    expect(router.state.location.state).toEqual({ again: 9 });
    expect((within(screen.getByTestId("feedback-F1")).getByTestId("feedback-words") as HTMLTextAreaElement).value).toBe("Not sent yet.");
  });

  it("says that a change failed on the feedback it was for, and on no other", async () => {
    const { user } = open("/feedback?open=F1&show=all", all, { "PATCH /api/v1/feedback/fb_1": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } } });
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-accept"));
    await user.click(within(row).getByTestId("feedback-state-confirm"));
    expect(text(await within(row).findByRole("alert"))).toContain("the disk is full");
    // Another one, opened and about to be declined, says nothing of it.
    const other = screen.getByTestId("feedback-F2");
    await user.click(within(other).getByTestId("feedback-open"));
    await user.click(await within(other).findByTestId("feedback-decline"));
    expect(within(other).getByTestId("feedback-state-confirm")).toBeTruthy();
    expect(within(other).queryByRole("alert")).toBeNull();
  });

  it("says so when putting one back or opening it again failed", async () => {
    const withdrawn = feedback({ state: "withdrawn", state_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-02T10:00:00Z" });
    const { user } = open("/feedback?open=F1&show=all", [withdrawn, skill], { "PATCH /api/v1/feedback/fb_1": { status: 409, json: { error: { code: "conflict", message: "its project handed the same in again" } } } });
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-reopen"));
    expect(text(await within(row).findByRole("alert"))).toContain("its project handed the same in again");
    expect(within(screen.getByTestId("feedback-F2")).queryByRole("alert")).toBeNull();
  });

  it("does not offer to ask the agents of one that was withdrawn: they do not see it", async () => {
    const withdrawn = feedback({ state: "withdrawn", state_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-02T10:00:00Z" });
    open("/feedback?open=F1&show=all", [withdrawn, skill]);
    const row = await screen.findByTestId("feedback-F1");
    expect(await within(row).findByTestId("feedback-write")).toBeTruthy();
    expect(within(row).queryByTestId("feedback-ask")).toBeNull();
    expect(text(within(row).getByTestId("feedback-reopen"))).toBe("Put it back");
  });

  it("says that the one the address names is not there", async () => {
    open("/feedback?open=f7");
    expect(text(await screen.findByTestId("feedback-not-there"))).toContain("F7");
    expect(text(screen.getByTestId("feedback-not-there"))).toContain("removed");
    expect(screen.getByTestId("feedback-F1")).toBeTruthy();
  });

  it("says nothing of that kind when the one the address names is there", async () => {
    open("/feedback?open=F1");
    await screen.findByTestId("feedback-F1");
    expect(screen.queryByTestId("feedback-not-there")).toBeNull();
  });

  it("is removed for good only after the human said so twice", async () => {
    const { user, calls } = open("/feedback?open=F1");
    const row = await screen.findByTestId("feedback-F1");
    await user.click(await within(row).findByTestId("feedback-delete"));
    const sure = await screen.findByRole("alertdialog");
    expect(text(sure)).toContain("Remove this feedback for good?");
    expect(sent(calls, "DELETE")).toEqual([]);
    await user.click(within(sure).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(sent(calls, "DELETE").map((c) => c.path)).toEqual(["/api/v1/feedback/fb_1"]));
    await waitFor(() => expect(screen.queryByTestId("feedback-F1")).toBeNull());
  });

  it("keeps what its agent withdrew, and what a project left behind that is gone", async () => {
    const { user } = open("/feedback?show=withdrawn", [
      feedback({ state: "withdrawn", state_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-02T10:00:00Z" }),
      feedback({ id: "fb_9", code: "F9", title: "The changelog is a year behind", project_id: null, project_name: "old-shop", project_handle: "0x0aa", state: "withdrawn", waits_on: null, created_at: "2026-11-01T10:00:00Z" }),
    ]);
    const row = await screen.findByTestId("feedback-F1");
    expect(text(within(row).getByTestId("feedback-state"))).toBe("Withdrawn");
    await user.click(within(row).getByTestId("feedback-open"));
    expect(text(await within(row).findByTestId("feedback-stands"))).toContain("Its agent withdrew it");
    expect(text(within(row).getByTestId("feedback-reopen"))).toBe("Put it back");
    const old = screen.getByTestId("feedback-F9");
    expect(within(old).queryByRole("link", { name: /old-shop/ })).toBeNull();
    expect(text(old)).toContain("(gone)");
    await user.click(within(old).getByTestId("feedback-open"));
    await within(old).findByTestId("feedback-body");
    expect(within(old).queryByTestId("feedback-ask")).toBeNull();
    expect(text(old)).toContain("Its project is gone, so there is nobody to ask.");
  });
});
