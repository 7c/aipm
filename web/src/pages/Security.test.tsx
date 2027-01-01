import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { reportText } from "../lib/security";
import { routes } from "../router";
import { makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

type Finding = Schemas["SecurityFinding"];

const finding = (over: Partial<Finding> = {}): Finding => ({
  id: "sec_1",
  code: "S1",
  project_id: "p1",
  project_handle: "0x995",
  project_name: "payments-api",
  title: "The parser runs code from a crafted archive",
  severity: "high",
  kind: "package",
  name: "tarsplit",
  version: "2.4.1",
  stack: [
    { name: "node", version: "22.3.0" },
    { name: "Debian", version: "12.8" },
  ],
  details: "Unpacking an archive with a **long path** writes outside the folder.\n\n- seen while the import tests ran",
  advisories: [],
  links: [],
  tags: [],
  state: "open",
  waits_on: "human",
  times: 1,
  reported_by: "claude:s1",
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  words: [],
  ...over,
  // What names have in common, as the server says it: here whatever the capitals.
  name_key: over.name_key ?? `${over.ecosystem ? `${over.ecosystem}:` : ""}${(over.name ?? "tarsplit").toLowerCase()}`,
});

const mail = finding({ id: "sec_2", code: "S2", title: "The admin page answers without a login", severity: "critical", kind: "service", name: "Acme Mail", version: "seen 2026-12-02",
  project_id: "p2", project_handle: "0x222", project_name: "blog", details: "Anybody reaches the admin page.", created_at: "2026-12-02T10:00:00Z", waits_on: "agent", seen_at: "2026-12-02T11:00:00Z",
  words: [{ id: "w1", kind: "question", by: "human", human: true, text: "Since when?", created_at: "2026-12-02T11:00:00Z", message_id: "msg_1", delivery: { message_id: "msg_1", status: "delivered", session: "claude:s9", at: "2026-12-02T11:01:00Z" } }] });
const tls = finding({ id: "sec_3", code: "S3", title: "An old TLS version is still offered", severity: "low", kind: "service", name: "acme mail", version: "seen 2026-12-03", details: "TLS 1.0 is accepted.",
  created_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-03T11:00:00Z", state: "addressed", closed_at: "2026-12-04T10:00:00Z", closed_note: "Told their support." });
const all = [tls, mail, finding()];

function open(route: string, list: Finding[] = all, more: Parameters<typeof mockApi>[0] = {}) {
  const overview: Overview = { projects: [makeProject({ attention: "idle", now: null })], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3,
    security_waiting: list.filter((f) => f.waits_on === "human").length };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/security": { json: list },
    "PATCH /api/v1/security/sec_1": (call) => {
      const sent = (call.body ?? {}) as Schemas["SecurityPatch"];
      return { json: finding({ waits_on: null, seen_at: "2026-12-05T10:00:00Z", ...(sent.state ? { state: sent.state, closed_note: sent.note } : {}) }) };
    },
    "PATCH /api/v1/security/sec_3": { json: { ...tls, state: "open", closed_at: null, closed_note: null } },
    "POST /api/v1/security/sec_1/questions": { status: 201, json: finding({ waits_on: "agent" }) },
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
const rows = () => screen.getAllByTestId(/^finding-S\d+$/).map((r) => r.getAttribute("data-testid")!.slice(8));

describe("the Security list", () => {
  it("lists what is not dealt with, the newest first, with what each is about and who waits", async () => {
    open("/security");
    const row = await screen.findByTestId("finding-S1");
    expect(rows()).toEqual(["S2", "S1"]);
    expect(text(within(row).getByTestId("finding-severity"))).toBe("High");
    expect(text(row)).toContain("The parser runs code from a crafted archive");
    expect(text(row)).toContain("S1");
    expect(text(within(row).getByTestId("finding-about"))).toMatch(/package\s*tarsplit\s*2\.4\.1/);
    expect(within(row).getByRole("link", { name: /payments-api/ }).getAttribute("href")).toBe("/p/0x995");
    expect(text(within(row).getByTestId("finding-waits"))).toBe("New");
    // Amber is for what needs the human, and for nothing else: not for how severe a finding is.
    expect(amberIn(row).length).toBeGreaterThan(0);
    const other = screen.getByTestId("finding-S2");
    expect(text(within(other).getByTestId("finding-severity"))).toBe("Critical");
    expect(text(within(other).getByTestId("finding-waits"))).toBe("Waiting for an agent");
    expect(amberIn(other)).toEqual([]);
    expect(text(screen.getByTestId("security-count"))).toBe("Showing 2 of 3");
  });

  it("is counted in the navigation while something waits", async () => {
    open("/security");
    const nav = await screen.findAllByTestId("nav-security");
    await waitFor(() => expect(nav.some((n) => within(n).queryByTestId("security-waiting") !== null)).toBe(true));
    const count = nav.map((n) => within(n).queryByTestId("security-waiting")).find(Boolean)!;
    expect(text(count)).toBe("1wait for you");
    expect(count.getAttribute("title")).toBe("1 security finding waits for you");
  });

  it("is narrowed down by words, severity, kind, project and how it stands, and the address keeps it", async () => {
    const { user, router } = open("/security");
    await screen.findByTestId("finding-S1");
    await user.type(screen.getByTestId("security-search"), "acme");
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    expect(router.state.location.search).toBe("?q=acme");

    await user.click(screen.getByTestId("security-filter-show"));
    await user.click(await screen.findByTestId("security-filter-show-option-all"));
    await waitFor(() => expect(rows()).toEqual(["S3", "S2"]));
    expect(text(within(screen.getByTestId("finding-S3")).getByTestId("finding-waits"))).toBe("Addressed");

    await user.click(screen.getByTestId("security-filter-severity"));
    await user.click(await screen.findByTestId("security-filter-severity-option-high"));
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    expect(router.state.location.search).toBe("?q=acme&sev=high&show=all");

    await user.click(screen.getByTestId("security-clear"));
    await waitFor(() => expect(rows()).toEqual(["S2", "S1"]));
    expect(router.state.location.search).toBe("");

    await user.click(screen.getByTestId("security-filter-kind"));
    await user.click(await screen.findByTestId("security-filter-kind-option-package"));
    await waitFor(() => expect(rows()).toEqual(["S1"]));
    await user.click(screen.getByTestId("security-filter-kind"));
    await user.click(await screen.findByTestId("security-filter-kind-option-@any"));
    await user.click(screen.getByTestId("security-filter-project"));
    await user.click(await screen.findByTestId("security-filter-project-option-0x222"));
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    expect(router.state.location.search).toBe("?in=0x222");
  });

  it("says so when nothing matches, and when nothing was ever reported", async () => {
    const { user } = open("/security?q=nothing-like-it");
    expect(text(await screen.findByTestId("security-none"))).toContain("Nothing matches");
    await user.click(within(screen.getByTestId("security-none")).getByRole("button", { name: "Show the whole list" }));
    await waitFor(() => expect(rows()).toEqual(["S2", "S1"]));
  });

  it("explains itself while it is empty", async () => {
    open("/security", []);
    expect(text(await screen.findByTestId("security-empty"))).toContain("Nothing was reported yet");
    expect(screen.queryByTestId("security-filters")).toBeNull();
  });

  it("is grouped by name, whatever the capitals, and by project", async () => {
    const { user } = open("/security?show=all&by=name");
    await screen.findByTestId("finding-S1");
    const groups = screen.getAllByTestId("security-group");
    expect(groups.map((g) => text(within(g).getByRole("heading")))).toEqual(["Acme Mail2", "tarsplit1"]);
    expect(within(groups[0]).getAllByTestId(/^finding-S\d+$/).length).toBe(2);
    await user.click(screen.getByTestId("security-filter-group"));
    await user.click(await screen.findByTestId("security-filter-group-option-project"));
    await waitFor(() => expect(screen.getAllByTestId("security-group").map((g) => text(within(g).getByRole("heading")))).toEqual(["blog1", "payments-api2"]));
  });
});

describe("a finding of the Security list", () => {
  it("opens with its details, its stack and its exchange, and counts as looked at", async () => {
    const { user, calls } = open("/security");
    const row = await screen.findByTestId("finding-S1");
    expect(within(row).queryByTestId("finding-details")).toBeNull();
    await user.click(within(row).getByTestId("finding-open"));
    const details = await within(row).findByTestId("finding-details");
    expect(within(details).getByText("long path").tagName).toBe("STRONG");
    expect(text(within(row).getByTestId("finding-stack"))).toMatch(/node\s*22\.3\.0.*Debian\s*12\.8/);
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1", { seen: true }]]));

    // One that the human has looked at is not marked again.
    const other = screen.getByTestId("finding-S2");
    await user.click(within(other).getByTestId("finding-open"));
    const bubble = await within(other).findByTestId("todo-reply-bubble");
    expect(text(bubble)).toContain("Since when?");
    expect(text(within(other).getByTestId("todo-reply-delivery"))).toContain("Delivered to");
    expect(sent(calls, "PATCH").length).toBe(1);
  });

  it("stays open when the list is put in another order or in groups", async () => {
    const { user } = open("/security");
    const row = await screen.findByTestId("finding-S2");
    await user.click(within(row).getByTestId("finding-open"));
    await within(row).findByTestId("finding-details");
    await user.click(screen.getByTestId("security-filter-group"));
    await user.click(await screen.findByTestId("security-filter-group-option-name"));
    await waitFor(() => expect(screen.getAllByTestId("security-group").length).toBe(2));
    expect(within(screen.getByTestId("finding-S2")).getByTestId("finding-details")).toBeTruthy();
    await user.click(screen.getByTestId("security-filter-order"));
    await user.click(await screen.findByTestId("security-filter-order-option-oldest"));
    expect(within(screen.getByTestId("finding-S2")).getByTestId("finding-details")).toBeTruthy();
  });

  it("stays in the list of what waits for you when it is opened there, though it waits no longer", async () => {
    // Home leads to this view. Opening a finding counts as looking at it: it must not be gone at that moment.
    const { user, calls, router } = open("/security?show=needs");
    const row = await screen.findByTestId("finding-S1");
    expect(rows()).toEqual(["S1"]);
    await user.click(within(row).getByTestId("finding-open"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toEqual([{ seen: true }]));
    await waitFor(() => expect(screen.getByTestId("finding-S1").getAttribute("data-waits")).toBe(""));
    expect(within(screen.getByTestId("finding-S1")).getByTestId("finding-details")).toBeTruthy();
    expect(screen.queryByTestId("security-none")).toBeNull();
    // Closed, it is still there to come back to. The list follows the filter again once that is changed.
    await user.click(within(screen.getByTestId("finding-S1")).getByTestId("finding-open"));
    expect(rows()).toEqual(["S1"]);
    await user.click(screen.getByTestId("security-filter-show"));
    await user.click(await screen.findByTestId("security-filter-show-option-asked"));
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    expect(router.state.location.search).toBe("?show=asked");
  });

  it("counts as looked at when you open it, not because it was open when something arrived", async () => {
    const { user, calls, client } = open("/security");
    const row = await screen.findByTestId("finding-S1");
    await user.click(within(row).getByTestId("finding-open"));
    await waitFor(() => expect(sent(calls, "PATCH").length).toBe(1));
    await waitFor(() => expect(screen.getByTestId("finding-S1").getAttribute("data-waits")).toBe(""));
    expect(within(screen.getByTestId("finding-S1")).queryByTestId("finding-seen")).toBeNull();

    // An agent writes on it while it stands open, perhaps in a tab that nobody looks at.
    act(() => {
      client.setQueryData(["security"], (old: Finding[] | undefined) =>
        old?.map((x) => (x.id === "sec_1" ? { ...x, waits_on: "human" as const, seen_at: "2026-12-05T10:00:00Z", words: [{ id: "w9", kind: "answer" as const, by: "claude:s1", human: false, text: "Fixed upstream in 2.4.3.", created_at: "2026-12-06T10:00:00Z" }] } : x)),
      );
    });
    const now = await screen.findByTestId("finding-S1");
    expect(text(within(now).getByTestId("finding-waits"))).toBe("An agent wrote");
    expect(text(now)).toContain("Fixed upstream in 2.4.3.");
    // The page does not say for the human that they read it.
    expect(sent(calls, "PATCH").length).toBe(1);
    await user.click(within(now).getByTestId("finding-seen"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toEqual([{ seen: true }, { seen: true }]));
  });

  it("fetches and follows nothing that an agent put into the details", async () => {
    open("/security?open=S1", [
      finding({ waits_on: null, seen_at: "2026-12-02T10:00:00Z", details: "See ![the proof](https://tracker.example.com/p.png) and [the advisory](https://advisories.example.com/17).\n\n<img src=x onerror=alert(1)>" }),
    ]);
    const details = await within(await screen.findByTestId("finding-S1")).findByTestId("finding-details");
    expect(details.querySelector("img")).toBeNull();
    expect(details.querySelector("a")).toBeNull();
    // What they point to stands there to be read.
    expect(text(details)).toContain("the proof");
    expect(text(details)).toContain("https://tracker.example.com/p.png");
    expect(text(details)).toContain("the advisory");
    expect(text(details)).toContain("https://advisories.example.com/17");
  });

  it("counts as looked at when the address opens it", async () => {
    const { calls } = open("/security?open=S1");
    await within(await screen.findByTestId("finding-S1")).findByTestId("finding-details");
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1", { seen: true }]]));
  });

  it("shows the finding that the address names also in a long list, before it counts as looked at", async () => {
    // Sixty findings, and the one that is named is the oldest: beyond the fifty that a list shows at first.
    const many = Array.from({ length: 60 }, (_, i) =>
      finding({ id: `sec_${i + 1}`, code: `S${i + 1}`, title: `Finding number ${i + 1}`, created_at: new Date(Date.UTC(2026, 11, 2, 0, i)).toISOString(), waits_on: i === 0 ? "human" : null, seen_at: i === 0 ? null : "2026-12-01T00:00:00Z" }),
    );
    const { calls } = open("/security?open=S1", many);
    const row = await screen.findByTestId("finding-S1");
    expect(await within(row).findByTestId("finding-details")).toBeTruthy();
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1", { seen: true }]]));
    // The rest of the list is still held back.
    expect(rows().length).toBe(51);
    expect(text(screen.getByTestId("security-more"))).toBe("Show 9 more");
  });

  it("opens by itself when the address names it", async () => {
    open("/security?open=S2");
    const row = await screen.findByTestId("finding-S2");
    expect(await within(row).findByTestId("finding-details")).toBeTruthy();
    expect(within(screen.getByTestId("finding-S1")).queryByTestId("finding-details")).toBeNull();
  });

  it("opens the one that a search hit names while the page is shown already", async () => {
    const { router } = open("/security?open=S2");
    expect(await within(await screen.findByTestId("finding-S2")).findByTestId("finding-details")).toBeTruthy();
    await router.navigate("/security?open=S1");
    // The rows are new ones then: looked up again each time.
    await waitFor(() => expect(within(screen.getByTestId("finding-S1")).getByTestId("finding-details")).toBeTruthy());
    expect(within(screen.getByTestId("finding-S2")).queryByTestId("finding-details")).toBeNull();
  });

  it("says that a change failed on the finding it was for, and on no other", async () => {
    const { user } = open("/security?open=S1", all, { "PATCH /api/v1/security/sec_1": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } } });
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-address"));
    await user.click(within(row).getByTestId("finding-close-confirm"));
    expect(text(await within(row).findByRole("alert"))).toContain("the disk is full");
    const other = screen.getByTestId("finding-S2");
    await user.click(within(other).getByTestId("finding-open"));
    await user.click(await within(other).findByTestId("finding-dismiss"));
    expect(within(other).getByTestId("finding-close-confirm")).toBeTruthy();
    expect(within(other).queryByRole("alert")).toBeNull();
  });

  it("says that a note was not kept on the finding it was for, and on no other", async () => {
    const { user } = open("/security?open=S1", all, { "POST /api/v1/security/sec_1/notes": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } } });
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-note-add"));
    await user.type(within(row).getByTestId("finding-own-note"), "Told its makers.");
    await user.click(within(row).getByTestId("finding-own-note-save"));
    expect(text(await within(row).findByRole("alert"))).toContain("the disk is full");
    const other = screen.getByTestId("finding-S2");
    await user.click(within(other).getByTestId("finding-open"));
    await user.click(await within(other).findByTestId("finding-note-add"));
    expect(within(other).getByTestId("finding-own-note")).toBeTruthy();
    expect(within(other).queryByRole("alert")).toBeNull();
  });

  it("takes a question for the agents of its project", async () => {
    const { user, calls } = open("/security?open=S1");
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-ask"));
    await user.type(within(row).getByTestId("finding-question"), "Does it need a login to reach?");
    await user.click(within(row).getByTestId("finding-question-send"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1/questions", { text: "Does it need a login to reach?" }]]));
    await waitFor(() => expect(within(row).queryByTestId("finding-question")).toBeNull());
  });

  // The human asked for "a flow where i can add notes like a forum to the findings" (2026-12-31).
  it("takes a note of the human's own, which stands in the thread and goes to no agent", async () => {
    const note = { id: "sew_n1", kind: "note" as const, by: "human", human: true, text: "Told the **maintainers** by mail.", created_at: "2026-12-06T10:00:00Z" };
    const { user, calls } = open("/security?open=S1", all, {
      "POST /api/v1/security/sec_1/notes": { status: 201, json: finding({ waits_on: null, seen_at: "2026-12-06T10:00:00Z", words: [note] }) },
    });
    const row = await screen.findByTestId("finding-S1");
    expect(within(row).queryByTestId("finding-notes-count")).toBeNull();
    await user.click(await within(row).findByTestId("finding-note-add"));
    const box = within(row).getByTestId("finding-note-box");
    expect(text(box)).toContain("Only you see it. It goes to no agent.");
    // Nothing to save until there are words.
    expect(within(box).getByTestId("finding-own-note-save")).toHaveProperty("disabled", true);
    await user.type(within(box).getByTestId("finding-own-note"), "Told the **maintainers** by mail.");
    await user.click(within(box).getByTestId("finding-own-note-save"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1/notes", { text: "Told the **maintainers** by mail." }]]));
    // No question went anywhere.
    expect(calls.some((c) => c.path.endsWith("/questions"))).toBe(false);
    const written = await within(row).findByTestId("finding-note-row");
    expect(text(written)).toContain("Your note");
    expect(text(written)).toContain("only you see it");
    // The human's own words are shown as they wrote them.
    expect(within(written).getByText("maintainers").tagName).toBe("STRONG");
    expect(within(row).queryByTestId("finding-note-box")).toBeNull();
    expect(text(within(row).getByTestId("finding-notes-count"))).toBe("1 note of yours");
  });

  it("shows questions, answers and notes in one thread, oldest first, each as what it is", async () => {
    const thread = finding({
      waits_on: null, seen_at: "2026-12-06T10:00:00Z",
      words: [
        { id: "n1", kind: "note", by: "human", human: true, text: "Looks real to me.", created_at: "2026-12-02T10:00:00Z" },
        { id: "q1", kind: "question", by: "human", human: true, text: "Does 2.4.2 have it too?", created_at: "2026-12-03T10:00:00Z", message_id: "msg_1", delivery: { message_id: "msg_1", status: "acked", session: "claude:s1", at: "2026-12-03T11:00:00Z" } },
        { id: "a1", kind: "answer", by: "claude:s1", human: false, text: "Yes, 2.4.2 as well.", created_at: "2026-12-04T10:00:00Z" },
        { id: "n2", kind: "note", by: "human", human: true, text: "Fixed in 2.4.3, they say.", created_at: "2026-12-05T10:00:00Z", edited_at: "2026-12-05T12:00:00Z" },
      ],
    });
    open("/security?open=S1", [thread]);
    const row = await screen.findByTestId("finding-S1");
    const items = [...(await within(row).findByTestId("finding-thread")).children];
    expect(items.map((li) => li.getAttribute("data-testid"))).toEqual(["finding-note-row", "todo-reply-bubble", "todo-reply-bubble", "finding-note-row"]);
    expect(items.map((li) => li.getAttribute("data-human"))).toEqual([null, "true", "false", null]);
    expect(text(items[1]!)).toContain("Does 2.4.2 have it too?");
    expect(text(within(row).getByTestId("todo-reply-delivery"))).toContain("Acknowledged");
    // A note that was changed says so; one that was not does not.
    expect(within(items[0] as HTMLElement).queryByTestId("finding-note-edited")).toBeNull();
    expect(text(within(items[3] as HTMLElement).getByTestId("finding-note-edited"))).toContain("changed");
    expect(text(within(row).getByTestId("finding-notes-count"))).toBe("2 notes of yours");
    // Nothing of it waits on the human: no amber in the thread.
    expect(amberIn(within(row).getByTestId("finding-thread"))).toEqual([]);
  });

  it("shows what the holder of a token wrote, under the whole name of the token", async () => {
    open("/security?open=S1", [finding({ waits_on: null, seen_at: "2026-12-07T10:00:00Z",
      words: [{ id: "c1", kind: "answer", by: "token:The night checker", human: false, text: "Confirmed with 2.4.1.", created_at: "2026-12-06T10:00:00Z" }] })]);
    const row = await screen.findByTestId("finding-S1");
    const bubble = await within(row).findByTestId("todo-reply-bubble");
    expect(bubble.getAttribute("data-human")).toBe("false");
    expect(text(bubble)).toContain("The token The night checker");
    expect(text(bubble)).toContain("Confirmed with 2.4.1.");
  });

  // The human, on what the write scope of a token allows (2026-12-31): "it shuold be able to CRUD
  // whole security part". What a token did is said with its name, and waits for the human.
  it("says that a token removed a finding, shows it where it waits, and opens it again", async () => {
    const removed = finding({ state: "removed", closed_by: "token:Night checker", closed_at: "2026-12-06T10:00:00Z", waits_on: "human", seen_at: "2026-12-02T10:00:00Z" });
    const { user, calls } = open("/security?show=all", [removed, mail], {
      "PATCH /api/v1/security/sec_1": (call) => {
        const sent = (call.body ?? {}) as Schemas["SecurityPatch"];
        return { json: sent.state === "open" ? finding({ waits_on: null, seen_at: "2026-12-07T10:00:00Z" }) : { ...removed, waits_on: null } };
      },
    });
    const row = await screen.findByTestId("finding-S1");
    expect(row.getAttribute("data-state")).toBe("removed");
    expect(text(within(row).getByTestId("finding-waits"))).toBe("Removed by a token");
    await user.click(within(row).getByTestId("finding-open"));
    expect(text(await within(row).findByTestId("finding-closed"))).toContain("The token Night checker removed it");
    await user.click(within(row).getByTestId("finding-reopen"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "open" }));
    await waitFor(() => expect(screen.getByTestId("finding-S1").getAttribute("data-state")).toBe("open"));
  });

  it("keeps what was removed off the list of what is not dealt with, and has a view of its own for it", async () => {
    const { user, router } = open("/security", [finding({ state: "removed", closed_by: "token:Checker", closed_at: "2026-12-06T10:00:00Z", waits_on: null, seen_at: "2026-12-07T10:00:00Z" }), mail]);
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    await user.click(screen.getByTestId("security-filter-show"));
    await user.click(await screen.findByTestId("security-filter-show-option-removed"));
    await waitFor(() => expect(rows()).toEqual(["S1"]));
    expect(router.state.location.search).toBe("?show=removed");
    expect(text(within(screen.getByTestId("finding-S1")).getByTestId("finding-waits"))).toBe("Removed");
  });

  it("says who did the last thing on a finding that waits: an agent wrote, a token wrote, a token changed it", async () => {
    const seen = "2026-12-02T10:00:00Z";
    const word = (over: Partial<Finding["words"][number]>): Finding["words"][number] => ({ id: "w", kind: "answer", by: "claude:s1", human: false, text: "Words.", created_at: "2026-12-06T10:00:00Z", ...over });
    open("/security?show=all", [
      finding({ id: "sec_1", code: "S1", waits_on: "human", seen_at: seen, words: [word({})] }),
      finding({ id: "sec_4", code: "S4", waits_on: "human", seen_at: seen, words: [word({ by: "token:Checker" })] }),
      finding({ id: "sec_5", code: "S5", waits_on: "human", seen_at: seen, words: [word({}), word({ id: "c", kind: "change", by: "token:Checker", text: "Changed how it stands from dismissed to open." })] }),
      finding({ id: "sec_6", code: "S6", waits_on: "human", seen_at: seen, words: [] }),
      finding({ id: "sec_7", code: "S7", waits_on: "human" }),
    ]);
    const says = async (code: string) => text(within(await screen.findByTestId(`finding-${code}`)).getByTestId("finding-waits"));
    expect(await says("S1")).toBe("An agent wrote");
    expect(await says("S4")).toBe("A token wrote");
    expect(await says("S5")).toBe("Changed by a token");
    expect(await says("S6")).toBe("To look at again");
    expect(await says("S7")).toBe("New");
  });

  it("says in the thread what somebody changed in a finding, with what the details said before", async () => {
    open("/security?open=S1", [finding({ waits_on: null, seen_at: "2026-12-07T10:00:00Z", severity: "critical",
      words: [
        { id: "c1", kind: "change", by: "token:Night checker", human: false, text: "Changed the severity from high to critical and the details.", before: "What the details said at first.", created_at: "2026-12-06T10:00:00Z" },
        { id: "c2", kind: "change", by: "human", human: true, text: 'Changed the title, which was "Something else".', created_at: "2026-12-06T11:00:00Z" },
      ] })]);
    const row = await screen.findByTestId("finding-S1");
    const changes = await within(row).findAllByTestId("finding-change-row");
    expect(text(changes[0]!)).toContain("The token Night checker");
    expect(text(changes[0]!)).toContain("changed the severity from high to critical and the details.");
    expect(text(within(changes[0]!).getByTestId("finding-change-before"))).toContain("What the details said at first.");
    expect(text(changes[1]!)).toMatch(/^You/);
    expect(within(changes[1]!).queryByTestId("finding-change-before")).toBeNull();
    // A line of the record is no bubble: nobody said it to anybody.
    expect(within(row).queryByTestId("todo-reply-bubble")).toBeNull();
  });

  it("says that a finding was reported with a token, which has no project to ask", async () => {
    open("/security?open=S1", [finding({ project_id: null, project_handle: "", project_name: "", reported_by: "token:Night checker", waits_on: null, seen_at: "2026-12-07T10:00:00Z" })]);
    const row = await screen.findByTestId("finding-S1");
    expect(text(within(row).getByTestId("finding-reporter"))).toBe("reported with the token Night checker");
    await within(row).findByTestId("finding-details");
    expect(within(row).queryByTestId("finding-ask")).toBeNull();
    expect(text(row)).toContain("It was reported with a token and belongs to no project, so there is nobody to ask.");
    expect(text(row)).toContain("with the token Night checker");
    // It takes notes like every finding.
    expect(within(row).getByTestId("finding-note-add")).toBeTruthy();
  });

  // The human, 2026-12-31: "in /security - we will introduce tagging from tokens".
  it("shows the tags of a finding in its row, and narrows the list down to one", async () => {
    const at = "2026-12-06T10:00:00Z";
    const { user, router } = open("/security?show=all", [
      finding({ waits_on: null, seen_at: at, tags: [{ tag: "confirmed", by: "token:Night checker", at }, { tag: "needs retest", by: "human", at }] }),
      { ...mail, tags: [{ tag: "confirmed", by: "token:Night checker", at }] },
      tls,
    ]);
    const row = await screen.findByTestId("finding-S1");
    expect(text(within(row).getByTestId("finding-tags"))).toBe("confirmedneeds retest");
    expect(within(screen.getByTestId("finding-S3")).queryByTestId("finding-tags")).toBeNull();
    // A tag asks nothing of anybody: no amber.
    expect(amberIn(within(row).getByTestId("finding-tags"))).toEqual([]);
    await user.click(screen.getByTestId("security-filter-tag"));
    expect(text(await screen.findByTestId("security-filter-tag-option-confirmed"))).toContain("2 findings");
    await user.click(screen.getByTestId("security-filter-tag-option-needs retest"));
    await waitFor(() => expect(rows()).toEqual(["S1"]));
    expect(router.state.location.search).toBe("?tag=needs+retest&show=all");
    await user.click(screen.getByTestId("security-clear"));
    await waitFor(() => expect(rows().length).toBe(2));
  });

  it("offers no choice of a tag while no finding has one", async () => {
    open("/security");
    await screen.findByTestId("finding-S1");
    expect(screen.queryByTestId("security-filter-tag")).toBeNull();
  });

  it("sets a tag on a finding and takes one off", async () => {
    const at = "2026-12-06T10:00:00Z";
    const one = finding({ waits_on: null, seen_at: at, tags: [{ tag: "confirmed", by: "token:Night checker", at }] });
    const { user, calls } = open("/security?open=S1", [one], {
      "PUT /api/v1/security/sec_1/tags/needs retest": { json: { ...one, tags: [...one.tags, { tag: "needs retest", by: "human", at }] } },
      "DELETE /api/v1/security/sec_1/tags/confirmed": { json: { ...one, tags: [] } },
    });
    const row = await screen.findByTestId("finding-S1");
    const edit = await within(row).findByTestId("finding-tags-edit");
    const set = within(edit).getAllByTestId("finding-tag-set");
    expect(set.map(text)).toEqual(["confirmed×"]);
    // A tag says who set it.
    expect(set[0]!.getAttribute("title")).toContain("Set by the token Night checker");
    // Nothing to set until there is a word.
    expect(within(edit).getByTestId("finding-tag-add")).toHaveProperty("disabled", true);
    await user.type(within(edit).getByTestId("finding-tag-new"), "needs retest{Enter}");
    await waitFor(() => expect(sent(calls, "PUT").map((c) => c.path)).toEqual(["/api/v1/security/sec_1/tags/needs retest"]));
    await waitFor(() => expect(within(edit).getAllByTestId("finding-tag-set")).toHaveLength(2));
    expect(within(edit).getByTestId("finding-tag-new")).toHaveProperty("value", "");
    await user.click(within(edit).getByRole("button", { name: "Take the tag confirmed off" }));
    await waitFor(() => expect(sent(calls, "DELETE").map((c) => c.path)).toEqual(["/api/v1/security/sec_1/tags/confirmed"]));
    await waitFor(() => expect(within(edit).queryAllByTestId("finding-tag-set")).toHaveLength(0));
  });

  it("says what the server says of a tag that is none", async () => {
    const { user } = open("/security?open=S1", [finding({ waits_on: null, seen_at: "2026-12-06T10:00:00Z" })], {
      "PUT /api/v1/security/sec_1/tags/a,b": { status: 400, json: { error: { code: "bad_request", message: 'a tag is made of letters, digits, spaces and - _ . : + #, not ","' } } },
    });
    const edit = await within(await screen.findByTestId("finding-S1")).findByTestId("finding-tags-edit");
    await user.type(within(edit).getByTestId("finding-tag-new"), "a,b{Enter}");
    expect(await within(edit).findByText(/a tag is made of letters/)).toBeTruthy();
    expect(within(edit).getByTestId("finding-tag-new")).toHaveProperty("value", "a,b");
  });

  it("changes a note and removes one, after asking", async () => {
    const first = { id: "sew_n1", kind: "note" as const, by: "human", human: true, text: "Told the maintainers.", created_at: "2026-12-06T10:00:00Z" };
    const noted = finding({ waits_on: null, seen_at: "2026-12-06T10:00:00Z", words: [first] });
    const { user, calls } = open("/security?open=S1", [noted], {
      "PATCH /api/v1/security/sec_1/notes/sew_n1": { json: { ...noted, words: [{ ...first, text: "Told the maintainers. They answered.", edited_at: "2026-12-07T10:00:00Z" }] } },
      "DELETE /api/v1/security/sec_1/notes/sew_n1": { json: { ...noted, words: [] } },
    });
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-note-edit"));
    const field = within(row).getByTestId("finding-own-note");
    expect(field).toHaveProperty("value", "Told the maintainers.");
    await user.type(field, " They answered.");
    await user.click(within(row).getByTestId("finding-own-note-save"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security/sec_1/notes/sew_n1", { text: "Told the maintainers. They answered." }]]));
    await waitFor(() => expect(text(within(row).getByTestId("finding-note-row"))).toContain("They answered."));
    expect(within(row).getByTestId("finding-note-edited")).toBeTruthy();

    // Removing asks first: a note is gone for good.
    await user.click(within(row).getByTestId("finding-note-remove"));
    const sure = await screen.findByRole("alertdialog");
    expect(text(sure)).toContain("Remove this note?");
    expect(sent(calls, "DELETE")).toHaveLength(0);
    await user.click(within(sure).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(sent(calls, "DELETE").map((c) => c.path)).toEqual(["/api/v1/security/sec_1/notes/sew_n1"]));
    await waitFor(() => expect(within(row).queryByTestId("finding-note-row")).toBeNull());
  });

  it("takes notes on a finding whose project is gone, where there is nobody to ask", async () => {
    open("/security?open=S1", [finding({ project_id: null, waits_on: null, seen_at: "2026-12-02T10:00:00Z" })]);
    const row = await screen.findByTestId("finding-S1");
    expect(await within(row).findByTestId("finding-note-add")).toBeTruthy();
    expect(within(row).queryByTestId("finding-ask")).toBeNull();
  });

  // The human asked that agents add advisories and public links, and name packages in one form.
  it("says the registry of a package, and shows advisories and links with where they lead in front", async () => {
    const withAddresses = finding({
      ecosystem: "npm", waits_on: null, seen_at: "2026-12-02T10:00:00Z", reference: "CVE-2026-0001",
      advisories: ["https://advisories.example.com/tarsplit-9", "javascript:alert(1)"],
      links: ["https://registry.example.org/package/tarsplit"],
    });
    open("/security?open=S1", [withAddresses]);
    const row = await screen.findByTestId("finding-S1");
    expect(text(within(row).getByTestId("finding-about"))).toMatch(/package\s+tarsplit\s+\(npm\)\s+2\.4\.1/);
    const advisories = await within(row).findByTestId("finding-advisories");
    const links = within(advisories).getAllByTestId("finding-link");
    // Only an address of the web is a link, and it opens beside the board, telling nothing of where from.
    expect(links).toHaveLength(1);
    expect(links[0]!.getAttribute("href")).toBe("https://advisories.example.com/tarsplit-9");
    expect(links[0]!.getAttribute("target")).toBe("_blank");
    expect(links[0]!.getAttribute("rel")).toBe("noopener noreferrer nofollow");
    expect(links[0]!.getAttribute("referrerpolicy")).toBe("no-referrer");
    expect(text(links[0]!)).toBe("advisories.example.comhttps://advisories.example.com/tarsplit-9");
    expect(text(advisories)).toContain("javascript:alert(1)");
    expect(advisories.querySelector('a[href^="javascript"]')).toBeNull();
    expect(within(within(row).getByTestId("finding-links")).getByTestId("finding-link").getAttribute("href")).toBe("https://registry.example.org/package/tarsplit");
    // The reference is a number: text.
    expect(within(row).getByTestId("finding-reference").querySelector("a")).toBeNull();
  });

  it("groups findings about the same package together, however its name was written", async () => {
    const { user } = open("/security?show=all", [
      finding({ id: "sec_5", code: "S5", ecosystem: "pypi", name: "flask-sqlalchemy", name_key: "pypi:flask-sqlalchemy", created_at: "2026-12-05T10:00:00Z" }),
      finding({ id: "sec_4", code: "S4", ecosystem: "pypi", name: "Flask_SQLAlchemy", name_key: "pypi:flask-sqlalchemy", created_at: "2026-12-04T10:00:00Z" }),
      finding({ id: "sec_6", code: "S6", ecosystem: "npm", name: "flask-sqlalchemy", name_key: "npm:flask-sqlalchemy", created_at: "2026-12-06T10:00:00Z" }),
    ]);
    await user.click(await screen.findByTestId("security-filter-group"));
    await user.click(await screen.findByTestId("security-filter-group-option-name"));
    await waitFor(() => expect(screen.getAllByTestId("security-group").map((g) => text(within(g).getByRole("heading")))).toEqual(["Flask_SQLAlchemy (pypi)2", "flask-sqlalchemy (npm)1"]));
  });

  it("has nobody to ask when its project is gone", async () => {
    open("/security?open=S1", [finding({ project_id: null, waits_on: null, seen_at: "2026-12-02T10:00:00Z" })]);
    const row = await screen.findByTestId("finding-S1");
    await within(row).findByTestId("finding-details");
    expect(within(row).queryByTestId("finding-ask")).toBeNull();
    expect(text(row)).toContain("Its project is gone, so there is nobody to ask.");
    expect(within(row).queryByRole("link", { name: /payments-api/ })).toBeNull();
  });

  it("is copied as a reference and as a whole report", async () => {
    const { user } = open("/security?open=S1");
    const written = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const row = await screen.findByTestId("finding-S1");
    await user.click(within(row).getByTestId("copy-ref"));
    expect(written).toHaveBeenLastCalledWith('Security finding "The parser runs code from a crafted archive" (S1) about the package tarsplit 2.4.1');
    await user.click(await within(row).findByTestId("finding-copy"));
    expect(written).toHaveBeenLastCalledWith(reportText(finding()));
    expect(reportText(finding())).not.toContain("payments-api");
  });

  it("is addressed with a note, dismissed, and opened again", async () => {
    const { user, calls } = open("/security?open=S1&show=all");
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-address"));
    await user.type(within(row).getByTestId("finding-note"), "Told the maintainers.");
    await user.click(within(row).getByTestId("finding-close-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "addressed", note: "Told the maintainers." }));
    // It leaves the list of what is not dealt with: a notice says what it was and offers the way back.
    const notice = await screen.findByText("Marked as addressed");
    const undo = within(notice.closest("[data-testid=toast], li, [role=status], [role=alert]") ?? document.body).getByRole("button", { name: "Open again" });
    await user.click(undo);
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/security/sec_1", { state: "open" }]));

    const done = screen.getByTestId("finding-S3");
    await user.click(within(done).getByTestId("finding-open"));
    expect(text(await within(done).findByTestId("finding-closed"))).toContain("Told their support.");
    await user.click(within(done).getByTestId("finding-reopen"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toContainEqual(["/api/v1/security/sec_3", { state: "open" }]));
  });

  it("leaves the list when it is dealt with, though it was opened there", async () => {
    const { user, calls } = open("/security");
    const row = await screen.findByTestId("finding-S1");
    await user.click(within(row).getByTestId("finding-open"));
    await user.click(await within(row).findByTestId("finding-dismiss"));
    await user.click(within(row).getByTestId("finding-close-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "dismissed" }));
    await waitFor(() => expect(rows()).toEqual(["S2"]));
    expect(await screen.findByText("Dismissed")).toBeTruthy();
  });

  it("is dismissed without a note", async () => {
    const { user, calls } = open("/security?open=S1");
    const row = await screen.findByTestId("finding-S1");
    await user.click(await within(row).findByTestId("finding-dismiss"));
    await user.click(within(row).getByTestId("finding-close-confirm"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => c.body)).toContainEqual({ state: "dismissed" }));
  });
});
