import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Dialog } from "@ui-sdk/react/dialog";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import type { Overview } from "../api/client";
import { makeDecision, makeDetail, makeMatch, makeMessage, makeProject } from "../test/fixtures";
import { mockApi, renderApp } from "../test/harness";
import { themeScope } from "../lib/themes";
import { matchEntries, Palette, quickEntries, type PalettePrefs } from "./Palette";

/** A style object as React writes it into the style attribute. */
function styleOf(vars: Record<string, string>): string {
  return Object.entries(vars).map(([k, v]) => `${k}: ${v};`).join(" ");
}

const overview: Overview = {
  projects: [
    makeProject(),
    makeProject({ id: "p2", handle: "0x7aa", name: "search", location: "root@build1:/opt/search", now: null }),
  ],
  decisions: [],
  waiting: [],
  vault_asks: [],
  untracked_sessions: [],
  last_seq: 10,
};

describe("palette entries", () => {
  it("offers every project and the three top pages when nothing is typed", () => {
    expect(quickEntries(overview.projects).map((e) => [e.kind, e.title, e.address, e.url])).toEqual([
      ["project", "payments-api", "0x995", "/p/0x995"],
      ["project", "search", "0x7aa", "/p/0x7aa"],
      ["page", "Home: needs you and all projects", undefined, "/"],
      ["page", "Board across all projects", undefined, "/board"],
      ["page", "Heatmap: which agents are at work, and when", undefined, "/heatmap"],
    ]);
  });

  it("keeps the server's order of matches", () => {
    const matches = [
      makeMatch({ address: "0x995/M20/P8", project_handle: "0x995" }),
      makeMatch({ address: "0x7aa/M20/P8", project_handle: "0x7aa", project_name: "search", url: "/p/0x7aa?item=M20/P8" }),
    ];
    expect(matchEntries(matches).map((e) => e.address)).toEqual(["0x995/M20/P8", "0x7aa/M20/P8"]);
  });

  it("puts matches from the project being looked at first", () => {
    const matches = [
      makeMatch({ address: "0x995/M20/P8", project_handle: "0x995" }),
      makeMatch({ address: "0x7aa/M20/P8", project_handle: "0x7aa", project_name: "search" }),
      makeMatch({ address: "0x7aa/D4", kind: "decision", project_handle: "0x7aa", project_name: "search" }),
    ];
    expect(matchEntries(matches, "0x7aa").map((e) => e.address)).toEqual(["0x7aa/M20/P8", "0x7aa/D4", "0x995/M20/P8"]);
  });

  it("shows the project a match belongs to, and the resolver's own URL", () => {
    const [entry] = matchEntries([makeMatch()]);
    expect(entry).toMatchObject({
      kind: "item",
      title: "Retry logic",
      address: "0x995/M20/P8",
      context: "payments-api",
      status: "working",
      url: "/p/0x995?plan=PL1&item=M20/P8",
    });
  });
});

interface OpenOptions {
  overview?: Overview;
  prefs?: PalettePrefs;
  api?: Parameters<typeof mockApi>[0];
}

function openPalette(route = "/", options: OpenOptions = {}) {
  const onDone = vi.fn();
  const calls = mockApi({
    "GET /api/v1/overview": { json: options.overview ?? overview },
    "GET /api/v1/resolve": (call) => {
      const q = call.search.get("q") ?? "";
      if (q === "nothing") return { json: { matches: [] } };
      return {
        json: {
          matches: [
            makeMatch({ address: "0x995/M20/P8", title: "Retry logic", project_handle: "0x995", url: "/p/0x995?plan=PL1&item=M20/P8" }),
            makeMatch({
              address: "0x7aa/M20/P8",
              title: "Index shards",
              project_handle: "0x7aa",
              project_name: "search",
              url: "/p/0x7aa?plan=PL1&item=M20/P8",
            }),
          ],
        },
      };
    },
    ...options.api,
  });
  const view = renderApp(
    <Dialog open>
      <Palette onDone={onDone} prefs={options.prefs} />
    </Dialog>,
    { route },
  );
  return { onDone, calls, view, user: userEvent.setup() };
}

const results = () => screen.queryAllByTestId("palette-result");
const where = () => screen.getByTestId("where").textContent;

describe("the resolver palette", () => {
  it("is a named dialog with a named search field", async () => {
    openPalette();
    expect(screen.getByRole("dialog", { name: "Quick actions" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "Find a project, plan, item or decision" })).toBe(
      screen.getByTestId("palette-input"),
    );
  });

  it("lists the projects before anything is typed", async () => {
    openPalette();
    await waitFor(() => expect(results()).toHaveLength(5));
    expect(results().map((r) => r.getAttribute("data-url"))).toEqual(["/p/0x995", "/p/0x7aa", "/", "/board", "/heatmap"]);
    expect(results()[0]!.textContent).toContain("payments-api");
    expect(results()[0]!.textContent).toContain("0x995");
  });

  it("asks the server to resolve what is typed and shows the matches", async () => {
    const { user, calls } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results().map((r) => r.getAttribute("data-url"))).toEqual([
      "/p/0x995?plan=PL1&item=M20/P8",
      "/p/0x7aa?plan=PL1&item=M20/P8",
    ]));
    const resolves = calls.filter((c) => c.path === "/api/v1/resolve");
    expect(resolves.at(-1)!.search.get("q")).toBe("M20 P8");
    expect(results()[0]!.textContent).toContain("Retry logic");
    expect(results()[0]!.textContent).toContain("0x995/M20/P8");
  });

  it("opens the highlighted match with Enter and closes", async () => {
    const { user, onDone } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results()).toHaveLength(2));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/p/0x995?plan=PL1&item=M20/P8");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("moves the highlight with the arrow keys", async () => {
    const { user } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results()).toHaveLength(2));
    await user.keyboard("{ArrowDown}{Enter}");
    expect(where()).toBe("/p/0x7aa?plan=PL1&item=M20/P8");
  });

  it("says each time anew where it leads, so that a page that shows the thing already opens it once more", async () => {
    const { user } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results()).toHaveLength(2));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(where()).toBe("/p/0x995?plan=PL1&item=M20/P8"));
    const state = JSON.parse(screen.getByTestId("where").getAttribute("data-state") ?? "null") as { again?: number } | null;
    expect(typeof state?.again).toBe("number");
  });

  it("opens a result on click", async () => {
    const { user, onDone } = openPalette();
    await waitFor(() => expect(results()).toHaveLength(5));
    await user.click(results()[1]!);
    expect(where()).toBe("/p/0x7aa");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("shows matches from the open project first", async () => {
    const { user } = openPalette("/p/0x7aa/board");
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results()).toHaveLength(2));
    expect(results()[0]!.getAttribute("data-url")).toBe("/p/0x7aa?plan=PL1&item=M20/P8");
  });

  it("says so when nothing matches", async () => {
    const { user } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "nothing");
    await waitFor(() =>
      expect(screen.getByTestId("palette-empty").textContent).toContain("Nothing matches “nothing”."),
    );
    expect(results()).toHaveLength(0);
  });

  // The palette finds things by their name. What stands in them is the search's to find, and
  // the way there is offered under whatever is typed.
  it("offers to search everything for what is typed, and goes there with Enter when no name matches", async () => {
    const { user, onDone } = openPalette();
    expect(screen.queryByTestId("palette-search-all")).toBeNull();
    await user.type(screen.getByTestId("palette-input"), "nothing");
    const everywhere = await screen.findByTestId("palette-search-all");
    expect(everywhere.textContent).toContain("Search everything for “nothing”");
    expect(everywhere.getAttribute("href")).toBe("/search?q=nothing");
    await waitFor(() => expect(screen.getByTestId("palette-empty").textContent).toContain("Enter searches everything for it"));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/search?q=nothing");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("searches everything with Cmd+Enter while names match, and leaves Enter to the match", async () => {
    const { user, onDone } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M20 P8");
    await waitFor(() => expect(results()).toHaveLength(2));
    // It is no result of the list: the arrows and Enter go on choosing among the names.
    expect(screen.getByTestId("palette-search-all").getAttribute("href")).toBe("/search?q=M20%20P8");
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(where()).toBe("/search?q=M20%20P8");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("waits for the names before Enter means the search: a name may still match", async () => {
    const { user, onDone } = openPalette();
    // Typed and Enter at once, before the server was asked for names.
    await user.type(screen.getByTestId("palette-input"), "M20 P8{Enter}");
    expect(where()).not.toContain("/search");
    expect(onDone).not.toHaveBeenCalled();
    expect(screen.getByTestId("palette-empty").textContent).not.toContain("Enter searches everything");
    await waitFor(() => expect(results()).toHaveLength(2));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/p/0x995?plan=PL1&item=M20/P8");
  });

  it("does not offer the search for one letter, nor where actions are asked for", async () => {
    const { user } = openPalette();
    await user.type(screen.getByTestId("palette-input"), "M");
    expect(screen.queryByTestId("palette-search-all")).toBeNull();
    await user.clear(screen.getByTestId("palette-input"));
    await user.type(screen.getByTestId("palette-input"), ">theme");
    expect(screen.queryByTestId("palette-search-all")).toBeNull();
  });
});

// The human asked for one language for the search and for Cmd+K (2026-12-31). A question mark in
// front, or a qualifier, asks the palette for what stands in things, and not for a name.
describe("the palette searches the words", () => {
  const hit = (over: Record<string, unknown> = {}) => ({
    kind: "decision", project_handle: "0x995", project_name: "payments-api", title: "May the web server open more files?", code: "D4", where: "answer",
    snippet: "Yes, more files: worker_rlimit_nofile 65536", by: "human", at: "2026-11-19T09:40:00Z", fact: "you answered: Yes, more files", url: "/p/0x995/decisions?d=D4", ...over,
  });
  const wordsApi = (answer: (q: string) => { status?: number; json: unknown }) => ({ "GET /api/v1/search": (call: { search: URLSearchParams }) => answer(call.search.get("q") ?? "") });
  const found = (q: string, hits: unknown[], more = false) => ({ json: { query: q, words: [], understood: [], hits, counts: { decision: more ? 40 : hits.length }, projects: [], more } });
  const asked = (calls: { path: string; search: URLSearchParams }[], path: string) => calls.filter((c) => c.path === path);

  it("lists what the search found after a question mark, and opens a hit with Enter", async () => {
    const { user, calls, onDone } = openPalette("/", {
      api: wordsApi((q) => found(q, [hit(), hit({ kind: "todo", title: "Let the web server open more files", code: "T7", url: "/p/0x7aa/todos?q=T7&list=all", project_name: "search" }), hit({ kind: "audit", title: "POST /api/v1/projects/0x995/todos", url: "" })])),
    });
    await user.type(screen.getByTestId("palette-input"), "?worker_rlimit_nofile");
    await waitFor(() => expect(results()).toHaveLength(2));
    // The server gets the search without the question mark, and is asked for a few hits only.
    const sent = asked(calls, "/api/v1/search").at(-1)!;
    expect(sent.search.get("q")).toBe("worker_rlimit_nofile");
    expect(sent.search.get("limit")).toBe("12");
    // Names are not asked for: the question mark is no part of a name.
    expect(asked(calls, "/api/v1/resolve")).toHaveLength(0);
    const first = results()[0]!;
    expect(first.getAttribute("data-kind")).toBe("decision");
    expect(first.textContent).toContain("May the web server open more files?");
    expect(first.textContent).toContain("D4");
    expect(first.textContent).toContain("payments-api");
    expect(first.textContent).toContain("worker_rlimit_nofile 65536");
    // A line of the audit log is nowhere to go to: it is on the search page only.
    expect(results().map((r) => r.getAttribute("data-url"))).toEqual(["/p/0x995/decisions?d=D4", "/p/0x7aa/todos?q=T7&list=all"]);
    expect(screen.getByTestId("palette-search-all").getAttribute("href")).toBe("/search?q=worker_rlimit_nofile");
    await user.keyboard("{Enter}");
    expect(where()).toBe("/p/0x995/decisions?d=D4");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("searches the words as soon as a qualifier is typed, with the search as it was typed", async () => {
    const { user, calls } = openPalette("/", { api: wordsApi((q) => found(q, [hit()])) });
    await user.type(screen.getByTestId("palette-input"), "nginx in:payments kind:question");
    await waitFor(() => expect(results()).toHaveLength(1));
    expect(asked(calls, "/api/v1/search").at(-1)!.search.get("q")).toBe("nginx in:payments kind:question");
    expect(screen.getByTestId("palette-search-all").getAttribute("href")).toBe(`/search?q=${encodeURIComponent("nginx in:payments kind:question")}`);
    // What was typed before the qualifier was asked of the names, as ever; with it, no more.
    expect(asked(calls, "/api/v1/resolve").every((c) => !(c.search.get("q") ?? "").includes("in:"))).toBe(true);
  });

  it("goes to the search page with Enter when nothing was found, and with Cmd+Enter always", async () => {
    const { user, onDone } = openPalette("/", { api: wordsApi((q) => found(q, [])) });
    await user.type(screen.getByTestId("palette-input"), "?zebra");
    await waitFor(() => expect(screen.getByTestId("palette-empty").textContent).toBe("Nothing on the board has “zebra”. Enter opens the search page."));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/search?q=zebra");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("says how many hits there are when it lists only the newest", async () => {
    const { user } = openPalette("/", { api: wordsApi((q) => found(q, [hit()], true)) });
    await user.type(screen.getByTestId("palette-input"), "?worker");
    await waitFor(() => expect(screen.getByTestId("palette-search-all").textContent).toContain("All 40 hits: search everything for “worker”"));
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(where()).toBe("/search?q=worker");
  });

  it("says what the server cannot read of a search, and what to type after a bare question mark", async () => {
    const { user, calls } = openPalette("/", {
      api: wordsApi(() => ({ status: 400, json: { error: { code: "bad_request", message: "is: takes open, closed or answered, not \"pending\"" } } })),
    });
    await user.type(screen.getByTestId("palette-input"), "?");
    expect(screen.getByTestId("palette-empty").textContent).toContain("Type what to find in every project");
    expect(screen.queryByTestId("palette-search-all")).toBeNull();
    expect(asked(calls, "/api/v1/search")).toHaveLength(0);
    await user.type(screen.getByTestId("palette-input"), "nginx is:pending");
    await waitFor(() => expect(screen.getByTestId("palette-empty").textContent).toContain("is: takes open, closed or answered"));
    // Enter does not leave for a search that cannot be read... it goes to the page, which says the same.
    expect(results()).toHaveLength(0);
  });

  it("names the question mark where the keys are explained", () => {
    openPalette();
    expect(screen.getByTestId("palette-words-hint").textContent).toBe("? search the words");
  });
});

const search = overview.projects[1]!;
const inSearch = { "GET /api/v1/projects/0x7aa": { json: makeDetail({ project: search }) } };
const palette = () => screen.getByTestId("palette");
const input = () => screen.getByTestId("palette-input") as HTMLInputElement;
const titles = () => results().map((r) => r.querySelector("[data-title]")?.textContent ?? "");

function prefs(over: Partial<PalettePrefs> = {}): PalettePrefs {
  return { theme: "system", setTheme: vi.fn(), alerts: "off", toggleAlerts: vi.fn(), ...over };
}

describe("quick actions", () => {
  it("changes the theme without touching the mouse", async () => {
    const p = prefs();
    const { user, onDone } = openPalette("/", { prefs: p });
    await user.type(input(), "dark");
    await waitFor(() => expect(titles()).toEqual(["Switch to dark mode"]));
    await user.keyboard("{Enter}");
    expect(p.setTheme).toHaveBeenCalledWith("dark");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("turns browser alerts on", async () => {
    const p = prefs();
    const { user } = openPalette("/", { prefs: p });
    await user.type(input(), "alerts");
    await waitFor(() => expect(titles()).toEqual(["Turn browser alerts on"]));
    await user.keyboard("{Enter}");
    expect(p.toggleAlerts).toHaveBeenCalledTimes(1);
  });

  it("lists what can be done in the open project, under its name", async () => {
    openPalette("/p/0x7aa", { api: inSearch });
    await waitFor(() => expect(titles()).toContain("Tell the agent…"));
    await waitFor(() => expect(screen.getByTestId("palette-group-here").textContent).toContain("search"));
    expect(titles().slice(0, 7)).toEqual(["Roadmap", "Board", "Decisions", "Todos", "Activity", "Plan document", "Sessions"]);
  });

  it("switches to a tab of the open project", async () => {
    const { user } = openPalette("/p/0x7aa", { api: inSearch });
    await user.type(input(), "decisions");
    await waitFor(() => expect(titles()[0]).toBe("Decisions"));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/p/0x7aa/decisions");
  });

  it("filters the roadmap to what is not done", async () => {
    const { user } = openPalette("/p/0x7aa/board", { api: inSearch });
    await user.type(input(), "not done");
    await waitFor(() => expect(titles()).toEqual(["Roadmap: Not done"]));
    await user.keyboard("{Enter}");
    expect(where()).toBe("/p/0x7aa?status=open");
  });

  it("shows only things to do after a >", async () => {
    const { user } = openPalette("/p/0x7aa", { api: inSearch, prefs: prefs() });
    await user.type(input(), ">");
    await waitFor(() =>
      expect(titles()).toEqual([
        "Tell the agent…",
        "Line it up for when the agent finishes…",
        "Copy a prompt for the agent",
        "Archive this project",
        "Switch to light mode",
        "Switch to dark mode",
        "Turn browser alerts on",
      ]),
    );
  });

  it("tells the agent something in two steps: pick the action, type the note", async () => {
    const { user, calls, onDone } = openPalette("/p/0x7aa/board", {
      api: { ...inSearch, "POST /api/v1/projects/0x7aa/notes": { status: 201, json: makeMessage({ kind: "note", body: "run the tests" }) } },
    });
    await user.type(input(), "tell");
    await waitFor(() => expect(titles()).toEqual(["Tell the agent…"]));
    await user.keyboard("{Enter}");

    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    expect(input().value).toBe("");
    expect(screen.getByTestId("palette-mode").textContent).toContain("search");
    expect(onDone).not.toHaveBeenCalled();

    await user.type(input(), "run the tests");
    await waitFor(() => expect(titles()[0]).toBe("Send: run the tests"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    const sent = calls.find((c) => c.method === "POST" && c.path === "/api/v1/projects/0x7aa/notes");
    expect(sent!.body).toEqual({ body: "run the tests" });
    // The next time the palette opens it starts from the list again, not inside the note.
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    expect(input().value).toBe("");
  });

  it("goes back to the list with Backspace on an empty field", async () => {
    const { user } = openPalette("/p/0x7aa", { api: inSearch });
    await user.type(input(), "tell");
    await waitFor(() => expect(titles()).toEqual(["Tell the agent…"]));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    // What was typed in the list is there again, so the next try is one key away.
    expect(input().value).toBe("tell");
    expect(titles()).toContain("Tell the agent…");
  });

  it("puts open decisions first and answers one from the keyboard", async () => {
    const decision = makeDecision();
    const { user, calls, onDone } = openPalette("/", {
      overview: { ...overview, decisions: [decision] },
      api: { "POST /api/v1/decisions/d4/answer": { json: makeDecision({ status: "answered", answer_option: "drop" }) } },
    });
    await waitFor(() => expect(titles()[0]).toBe("Keep Stripe v1 webhooks?"));
    expect(screen.getByTestId("palette-group-needs").textContent).toContain("Needs you");
    await user.keyboard("{Enter}");

    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("answer"));
    expect(screen.getByTestId("palette-mode").textContent).toContain("Keep Stripe v1 webhooks?");
    expect(titles()).toEqual(["Drop v1", "Keep both", "Open the full question"]);
    expect(results()[0]!.textContent).toContain("agent recommends");
    await user.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    const sent = calls.find((c) => c.method === "POST" && c.path === "/api/v1/decisions/d4/answer");
    expect(sent!.body).toEqual({ option: "keep" });
    // Answering leaves the palette ready for the next thing, not stuck on this question.
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    expect(input().value).toBe("");
  });

  it("answers a question that has no options by typing the answer", async () => {
    const decision = makeDecision({ options: [], question: "When do we ship?" });
    const { user, calls, onDone } = openPalette("/", {
      overview: { ...overview, decisions: [decision] },
      api: { "POST /api/v1/decisions/d4/answer": { json: makeDecision({ status: "answered" }) } },
    });
    await waitFor(() => expect(titles()[0]).toBe("When do we ship?"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("answer"));
    await user.type(input(), "on Friday");
    await waitFor(() => expect(titles()[0]).toBe("Send answer: on Friday"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(calls.find((c) => c.path === "/api/v1/decisions/d4/answer")!.body).toEqual({ text: "on Friday" });
  });

  it("keeps the question and the typed answer when the answer does not get through", async () => {
    const decision = makeDecision({ options: [], question: "When do we ship?" });
    const { user, onDone } = openPalette("/", {
      overview: { ...overview, decisions: [decision] },
      api: { "POST /api/v1/decisions/d4/answer": { status: 409, json: { error: { code: "conflict", message: "already answered" } } } },
    });
    await waitFor(() => expect(titles()[0]).toBe("When do we ship?"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("answer"));
    // Title first, the ref beside it.
    expect(screen.getByTestId("palette-mode").textContent).toContain("When do we ship? (D4)");
    await user.type(input(), "on Friday");
    await waitFor(() => expect(titles()[0]).toBe("Send answer: on Friday"));
    await user.keyboard("{Enter}");
    expect((await screen.findByTestId("toast")).textContent).toContain("already answered");
    expect(palette().getAttribute("data-mode")).toBe("answer");
    expect(input().value).toBe("on Friday");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("copies a prompt for the agent", async () => {
    // user-event installs its own clipboard, so read back what was written to it.
    const { user, onDone } = openPalette("/p/0x7aa", { api: inSearch });
    await user.type(input(), "copy");
    await waitFor(() => expect(titles()).toEqual(["Copy a prompt for the agent"]));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(await navigator.clipboard.readText()).toBe("Check AIPM for project 0x7aa: there are messages waiting for you.");
  });

  it("lists an open decision once when the search finds it too", async () => {
    const decision = makeDecision();
    const { user } = openPalette("/", {
      overview: { ...overview, decisions: [decision] },
      api: {
        "GET /api/v1/resolve": {
          json: {
            matches: [
              makeMatch({
                kind: "decision",
                address: "0x995/D4",
                title: decision.question,
                status: "open",
                url: "/p/0x995/decisions?d=D4",
              }),
              makeMatch({ address: "0x995/M3", title: "Webhook handlers", url: "/p/0x995?plan=PL1&item=M3" }),
            ],
          },
        },
      },
    });
    await user.type(input(), "webhook");
    await waitFor(() => expect(titles()).toContain("Webhook handlers"));
    // The question is offered as something to answer; the search does not repeat it.
    expect(titles().filter((t) => t === decision.question)).toHaveLength(1);
    expect(titles()[0]).toBe(decision.question);
  });

  it("still resolves agent shorthand next to the matching actions", async () => {
    const { user } = openPalette("/p/0x7aa", { api: inSearch });
    await user.type(input(), "board");
    // Resolver matches arrive a moment later and follow the local ones.
    await waitFor(() => expect(titles()).toContain("Retry logic"));
    expect(titles()[0]).toBe("Board");
    expect(titles().indexOf("Retry logic")).toBeGreaterThan(titles().indexOf("Board across all projects"));
  });
});

describe("colour themes from the palette", () => {
  it("changes the theme of the whole app", async () => {
    const setPalette = vi.fn();
    const { user, onDone } = openPalette("/", { prefs: prefs({ palette: "sunny", setPalette }) });
    await waitFor(() => expect(results().length).toBeGreaterThan(0));
    // The seven themes are not listed until asked for.
    expect(titles().join()).not.toContain("Theme:");
    await user.type(input(), "ocean");
    await waitFor(() => expect(titles()).toEqual(["Theme: Ocean"]));
    await user.keyboard("{Enter}");
    expect(setPalette).toHaveBeenCalledWith("ocean");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("gives the project being looked at a theme of its own", async () => {
    const { user, calls, onDone } = openPalette("/p/0x7aa", {
      prefs: prefs({ palette: "sunny", setPalette: vi.fn() }),
      api: { ...inSearch, "PATCH /api/v1/projects/0x7aa": { json: { ...search, theme: "berry" } } },
    });
    await user.type(input(), "project theme berry");
    await waitFor(() => expect(titles()).toEqual(["This project's theme: Berry"]));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    expect(calls.find((c) => c.method === "PATCH")!.body).toEqual({ theme: "berry" });
    expect(onDone).toHaveBeenCalledTimes(1);
  });
});

describe("acting on what is found: Tab, or the › of a row", () => {
  const said = [
    { body: "Run the tests first", times: 3, projects: 2, here: 2, last_at: "2026-11-19T10:00:00Z" },
    { body: "Commit when green", times: 1, projects: 1, here: 0, last_at: "2026-11-19T09:00:00Z" },
  ];
  const noteSent = { status: 201, json: makeMessage({ kind: "note", body: "x" }) };
  const queued = (body: string) => ({
    json: { project_handle: "0x995", paused: false, holding: null, entries: [{ id: "q1", body, position: 1, created_at: "2026-11-19T10:00:00Z" }] },
  });
  const typeAndWait = async (user: ReturnType<typeof userEvent.setup>, text: string) => {
    await user.type(input(), text);
    await waitFor(() => expect(titles()).toContain("Retry logic"));
  };

  it("opens, on Tab, what can be done to the highlighted phase, without going there", async () => {
    const { user, onDone } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await typeAndWait(user, "m20 p8");
    expect(results()[0]!.getAttribute("data-actions")).toBe("true");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    const bar = screen.getByTestId("palette-mode").textContent;
    expect(bar).toContain("Retry logic (P8) of Billing webhooks (M20)");
    expect(bar).toContain("payments-api (0x995)");
    expect(titles()).toEqual(["Tell the agent about it", "Line it up for when the agent finishes", "Copy a reference for the chat", "Open on the roadmap"]);
    expect(where()).toBe("/");
    expect(document.activeElement).toBe(input());
    expect(onDone).not.toHaveBeenCalled();
  });

  it("acts on the row that is highlighted, not the first", async () => {
    const { user } = openPalette("/");
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(screen.getByTestId("palette-mode").textContent).toContain("Index shards (P8) of Billing webhooks (M20)");
    expect(screen.getByTestId("palette-mode").textContent).toContain("search (0x7aa)");
  });

  it("tells the agent of another project about exactly that item, in its plan", async () => {
    const { user, calls, onDone } = openPalette("/p/0x7aa", {
      api: { ...inSearch, "GET /api/v1/said-before": { json: [] }, "POST /api/v1/projects/0x995/notes": noteSent },
    });
    await typeAndWait(user, "m20 p8");
    // The open project's match comes first; the other one is a key away.
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    expect(screen.getByTestId("palette-mode").textContent).toContain("Tell the agent in payments-api (0x995) about Retry logic (P8)");
    await user.type(input(), "check the retries");
    await waitFor(() => expect(titles()[0]).toBe("Send: check the retries"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    const sent = calls.find((c) => c.method === "POST" && c.path === "/api/v1/projects/0x995/notes");
    expect(sent!.body).toEqual({ body: "check the retries", item: "M20/P8", plan: "PL1" });
    expect((await screen.findByTestId("toast")).textContent).toContain("Note sent to payments-api (0x995)");
  });

  it("lines it up for when the agent finishes", async () => {
    const { user, calls, onDone } = openPalette("/", {
      api: { "GET /api/v1/said-before": { json: [] }, "POST /api/v1/projects/0x995/queue": queued("after the deploy") },
    });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[1]).toBe("Line it up for when the agent finishes"));
    await user.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("queue"));
    await user.type(input(), "after the deploy");
    await waitFor(() => expect(titles()[0]).toBe("Line it up: after the deploy"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    const sent = calls.find((c) => c.method === "POST" && c.path === "/api/v1/projects/0x995/queue");
    expect(sent!.body).toEqual({ body: "after the deploy", item: "M20/P8", plan: "PL1" });
    const toastText = (await screen.findByTestId("toast")).textContent;
    expect(toastText).toContain("Lined up for payments-api (0x995)");
    expect(toastText).toContain("About Retry logic (P8) of Billing webhooks (M20)");
  });

  it("offers what the human said before, this project's first; picking one fills the field and sends nothing", async () => {
    let now = 1_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const { user, calls } = openPalette("/", {
      api: { "GET /api/v1/said-before": { json: said }, "POST /api/v1/projects/0x995/notes": noteSent },
    });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(titles()).toEqual(["Run the tests first", "Commit when green"]));
    expect(calls.find((c) => c.path === "/api/v1/said-before")!.search.get("project")).toBe("0x995");
    expect(screen.getByTestId("palette-said").textContent).toContain("You said before");
    expect(results()[0]!.textContent).toContain("3 times, 2 here");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(input().value).toBe("Run the tests first"));
    expect(palette().getAttribute("data-mode")).toBe("note");
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    await waitFor(() => expect(titles()[0]).toBe("Send: Run the tests first"));
    now += 2_000; // the human reads it first
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/projects/0x995/notes")).toBe(true));
  });

  it("fills an earlier instruction on Tab too", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: said } } });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(titles()).toEqual(["Run the tests first", "Commit when green"]));
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(input().value).toBe("Commit when green"));
  });

  it("goes back one step at a time, and finds what was typed in the list again", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    expect(input().value).toBe("m20 p8");
    await waitFor(() => expect(titles()).toContain("Index shards"));
  });

  it("still clears typed words with Escape after coming back a step", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.type(input(), "lin");
    await waitFor(() => expect(titles()).toEqual(["Line it up for when the agent finishes"]));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(input().value).toBe(""));
    expect(palette().getAttribute("data-mode")).toBe("act");
  });

  it("does nothing special on Tab for rows it cannot act on", async () => {
    const { user, onDone } = openPalette("/p/0x7aa", { api: inSearch });
    await user.type(input(), "board");
    await waitFor(() => expect(titles()[0]).toBe("Board"));
    expect(results()[0]!.getAttribute("data-actions")).toBeNull();
    expect(results()[0]!.querySelector("[data-testid=palette-act]")).toBeNull();
    fireEvent.keyDown(input(), { key: "Tab" });
    fireEvent.keyDown(input(), { key: "Tab", shiftKey: true });
    expect(palette().getAttribute("data-mode")).toBe("list");
    expect(input().value).toBe("board");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("leaves Shift+Tab alone on a row it could act on", async () => {
    const { user } = openPalette("/");
    await typeAndWait(user, "m20 p8");
    fireEvent.keyDown(input(), { key: "Tab", shiftKey: true });
    expect(palette().getAttribute("data-mode")).toBe("list");
  });

  it("opens the actions from the › of a row, without going anywhere", async () => {
    const { user, onDone } = openPalette("/");
    await typeAndWait(user, "m20 p8");
    await user.click(results()[0]!.querySelector("[data-testid=palette-act]")!);
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(where()).toBe("/");
    expect(onDone).not.toHaveBeenCalled();
  });

  // A row of the list is one thing to a screen reader, so the › inside is hidden from it. On a
  // touch screen there is no Tab either: the same way stands beside the list, as buttons.
  it("offers the actions of what was found to a screen reader on a touch screen", async () => {
    const { user } = openPalette("/");
    await typeAndWait(user, "m20 p8");
    const ways = screen.getByRole("group", { name: "Actions for what was found" });
    expect(ways.closest("[role=listbox]")).toBeNull();
    const way = within(ways).getByRole("button", { name: /^Actions for Retry logic/ });
    expect(way.tabIndex).toBe(-1); // Tab already does this from the keyboard, for the row it is on
    await user.click(way);
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(document.activeElement).toBe(input());
    expect(screen.queryByRole("group", { name: "Actions for what was found" })).toBeNull();
  });

  it("copies the same reference the roadmap's copy button does", async () => {
    const { user, onDone } = openPalette("/");
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[2]).toBe("Copy a reference for the chat"));
    await user.keyboard("{ArrowDown}{ArrowDown}{Enter}");
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(await navigator.clipboard.readText()).toBe("Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8");
  });

  it("keeps the step and the words when the note does not get through", async () => {
    const { user, onDone } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "POST /api/v1/projects/0x995/notes": { status: 404, json: { error: { code: "not_found", message: "item M20/P8 not found" } } },
      },
    });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await user.type(input(), "check the retries");
    await waitFor(() => expect(titles()[0]).toBe("Send: check the retries"));
    await user.keyboard("{Enter}");
    expect((await screen.findByTestId("toast")).textContent).toContain("item M20/P8 not found");
    expect(palette().getAttribute("data-mode")).toBe("note");
    expect(input().value).toBe("check the retries");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("acts on a project the list offers, and tells its agent without naming an item", async () => {
    const { user, calls } = openPalette("/", {
      api: { "GET /api/v1/said-before": { json: [] }, "POST /api/v1/projects/0x7aa/notes": noteSent },
    });
    await waitFor(() => expect(titles()).toContain("search"));
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(screen.getByTestId("palette-mode").textContent).toContain("search (0x7aa)");
    expect(titles()).toEqual(["Tell the agent…", "Line it up for when the agent finishes", "Copy a prompt for the agent", "Open"]);
    await user.keyboard("{Enter}");
    await user.type(input(), "pull first");
    await waitFor(() => expect(titles()[0]).toBe("Send: pull first"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/projects/0x7aa/notes")).toBe(true));
    expect(calls.find((c) => c.path === "/api/v1/projects/0x7aa/notes")!.body).toEqual({ body: "pull first" });
  });

  const toNote = async (user: ReturnType<typeof userEvent.setup>) => {
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(titles()[0]).toBe("Tell the agent about it"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
  };

  it("keeps the words in the field when Tab is pressed while writing, and completes from what was said before", async () => {
    const { user, calls } = openPalette("/", { api: { "GET /api/v1/said-before": { json: said } } });
    await toNote(user);
    await user.type(input(), "Run");
    await waitFor(() => expect(titles()).toEqual(["Send: Run", "Run the tests first"]));
    await user.keyboard("{Tab}");
    await waitFor(() => expect(input().value).toBe("Run the tests first"));
    expect(document.activeElement).toBe(input());
    await user.clear(input());
    await user.type(input(), "zzz");
    await waitFor(() => expect(titles()).toEqual(["Send: zzz"]));
    await user.keyboard("{Tab}");
    expect(input().value).toBe("zzz");
    expect(document.activeElement).toBe(input());
    expect(palette().getAttribute("data-mode")).toBe("note");
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("offers an earlier instruction of several lines as one line, and sends what the field shows", async () => {
    let now = 1_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const { user, calls } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [{ ...said[0]!, body: "Run the tests.\n  Then commit." }] },
        "POST /api/v1/projects/0x995/notes": noteSent,
      },
    });
    await toNote(user);
    await waitFor(() => expect(titles()).toEqual(["Run the tests. Then commit."]));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(input().value).toBe("Run the tests. Then commit."));
    await waitFor(() => expect(titles()[0]).toBe("Send: Run the tests. Then commit."));
    now += 2_000;
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ body: "Run the tests. Then commit.", item: "M20/P8", plan: "PL1" });
  });

  it("does not send on a second tap right after an earlier instruction was put in the field", async () => {
    let now = 1_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const { user, calls } = openPalette("/", {
      api: { "GET /api/v1/said-before": { json: said }, "POST /api/v1/projects/0x995/notes": noteSent },
    });
    await toNote(user);
    await waitFor(() => expect(titles()[0]).toBe("Run the tests first"));
    await user.click(results()[0]!);
    await waitFor(() => expect(titles()[0]).toBe("Send: Run the tests first"));
    await user.click(results()[0]!);
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    now += 2_000;
    await user.click(results()[0]!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
  });

  it("goes back one step with the Back button, and to the list with what was typed there", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await toNote(user);
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    expect(input().value).toBe("m20 p8");
  });

  it("gives the bar no mark when the target has no theme of its own, whatever project is open", async () => {
    const themed = { ...overview, projects: [overview.projects[0]!, { ...overview.projects[1]!, theme: "ocean" }] };
    const { user } = openPalette("/p/0x7aa", {
      overview: themed,
      prefs: prefs({ palette: "forest" }),
      api: { "GET /api/v1/projects/0x7aa": { json: makeDetail({ project: themed.projects[1]! }) } },
    });
    await typeAndWait(user, "m20 p8");
    // The open project's (themed) match is first; act on the other one.
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(screen.getByTestId("palette-mode").getAttribute("data-handle")).toBe("0x995"));
    // As in the lists.
    expect(screen.queryByTestId("palette-mark")).toBeNull();
  });

  it("says Tab acts, on a keyboard", async () => {
    openPalette("/");
    expect((await screen.findByTestId("palette-tab-hint")).textContent).toContain("act on it");
  });

  it("marks the bar with the target project's own colour when it has one", async () => {
    const themed = { ...overview, projects: [{ ...overview.projects[0]!, theme: "berry" }, { ...overview.projects[1]!, theme: "ocean" }] };
    const { user } = openPalette("/p/0x7aa", {
      overview: themed,
      prefs: prefs({ palette: "forest" }),
      api: { "GET /api/v1/projects/0x7aa": { json: makeDetail({ project: themed.projects[1]! }) } },
    });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{ArrowDown}{Tab}");
    await waitFor(() => expect(screen.getByTestId("palette-mode").getAttribute("data-handle")).toBe("0x995"));
    expect(screen.getByTestId("palette-mode").getAttribute("style")).toBe(styleOf(themeScope("berry")));
    expect(screen.getByTestId("palette-mark")).toBeTruthy();
  });

  it("acts with Tab on the highlighted row after coming back to the list a while later", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await new Promise((r) => setTimeout(r, 300)); // longer than the search waits for typing to stop
    await user.keyboard("{Escape}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    // What was found is there again at once, not "Nothing matches" first.
    expect(screen.queryByTestId("palette-empty")).toBeNull();
    await waitFor(() => expect(titles()).toContain("Retry logic"));
    await user.keyboard("{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(screen.getByTestId("palette-mode").textContent).toContain("Retry logic (P8)");
  });

  it("keeps the keyboard in the field when Back is clicked", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await toNote(user);
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(document.activeElement).toBe(input());
    // Enter chooses the highlighted action; it does not press Back again.
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("list"));
    expect(document.activeElement).toBe(input());
    await user.keyboard("x");
    expect(input().value).toBe("m20 p8x");
  });

  it("does not send an earlier instruction while Enter is held down", async () => {
    let now = 1_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const { user, calls } = openPalette("/", {
      api: { "GET /api/v1/said-before": { json: said }, "POST /api/v1/projects/0x995/notes": noteSent },
    });
    await toNote(user);
    await waitFor(() => expect(titles()[0]).toBe("Run the tests first"));
    fireEvent.keyDown(input(), { key: "Enter" });
    await waitFor(() => expect(titles()[0]).toBe("Send: Run the tests first"));
    now += 2_000; // the key is still down, long after the fill
    fireEvent.keyDown(input(), { key: "Enter", repeat: true });
    fireEvent.keyDown(input(), { key: "Enter", repeat: true });
    await new Promise((r) => setTimeout(r, 50));
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    // Let go and press again: that sends.
    fireEvent.keyDown(input(), { key: "Enter" });
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
  });

  it("leaves alone what the human went on to when a slow note gets through", async () => {
    let arrive = () => {};
    const { user, onDone } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "POST /api/v1/projects/0x995/notes": () => new Promise((done) => (arrive = () => done(noteSent))),
      },
    });
    await toNote(user);
    await user.type(input(), "first");
    await waitFor(() => expect(titles()[0]).toBe("Send: first"));
    await user.keyboard("{Enter}");
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("queue"));
    await user.type(input(), "second half");
    arrive();
    expect((await screen.findByTestId("toast")).textContent).toContain("Note sent to payments-api (0x995)");
    expect(palette().getAttribute("data-mode")).toBe("queue");
    expect(input().value).toBe("second half");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("does not close the palette for a note that gets through after it was closed", async () => {
    let arrive = () => {};
    const onDone = vi.fn();
    mockApi({
      "GET /api/v1/overview": { json: overview },
      "GET /api/v1/resolve": { json: { matches: [makeMatch()] } },
      "GET /api/v1/said-before": { json: [] },
      "POST /api/v1/projects/0x995/notes": () => new Promise((done) => (arrive = () => done(noteSent))),
    });
    // As in the app: the palette closes, and the next one is a new one with the same onDone.
    function Closable() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog open={open} onOpenChange={(next) => setOpen(next)}>
            <Palette onDone={onDone} />
          </Dialog>
          <button type="button" data-testid="close-it">
            outside
          </button>
        </>
      );
    }
    renderApp(<Closable />);
    const user = userEvent.setup();
    await toNote(user);
    await user.type(input(), "first");
    await waitFor(() => expect(titles()[0]).toBe("Send: first"));
    await user.keyboard("{Enter}");
    await user.click(screen.getByTestId("close-it")); // a press outside closes it
    await waitFor(() => expect(screen.queryByTestId("palette")).toBeNull());
    arrive();
    expect((await screen.findByTestId("toast")).textContent).toContain("Note sent to payments-api (0x995)");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("lets the next step send while an earlier send is still on its way", async () => {
    let arrive = () => {};
    const { user, calls } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "POST /api/v1/projects/0x995/notes": () => new Promise((done) => (arrive = () => done(noteSent))),
        "POST /api/v1/projects/0x995/queue": queued("second"),
      },
    });
    await toNote(user);
    await user.type(input(), "first");
    await waitFor(() => expect(titles()[0]).toBe("Send: first"));
    await user.keyboard("{Enter}");
    await user.click(screen.getByTestId("palette-back"));
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    await user.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("queue"));
    await user.type(input(), "second");
    await waitFor(() => expect(titles()[0]).toBe("Line it up: second"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/projects/0x995/queue")).toBe(true));
    // The first one still gets through, within this test.
    arrive();
    await waitFor(() => expect(screen.getAllByTestId("toast").some((t) => t.textContent?.includes("Note sent"))).toBe(true));
  });

  it("keeps what was typed while a send was on its way, and says what went", async () => {
    let arrive = () => {};
    const { user, calls, onDone } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "POST /api/v1/projects/0x995/notes": () => new Promise((done) => (arrive = () => done(noteSent))),
      },
    });
    await toNote(user);
    await user.type(input(), "deploy");
    await waitFor(() => expect(titles()[0]).toBe("Send: deploy"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    await user.type(input(), " only after review");
    arrive();
    await waitFor(() => expect(screen.getAllByTestId("toast").some((t) => t.textContent?.includes("“deploy” went"))).toBe(true));
    expect(palette().getAttribute("data-mode")).toBe("note");
    expect(input().value).toBe("deploy only after review");
    expect(onDone).not.toHaveBeenCalled();
    expect(calls.filter((c) => c.method === "POST").map((c) => (c.body as { body: string }).body)).toEqual(["deploy"]);
  });

  it("closes once a slow note gets through when the field was emptied meanwhile", async () => {
    let arrive = () => {};
    const { user, onDone } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "POST /api/v1/projects/0x995/notes": () => new Promise((done) => (arrive = () => done(noteSent))),
      },
    });
    await toNote(user);
    await user.type(input(), "deploy");
    await waitFor(() => expect(titles()[0]).toBe("Send: deploy"));
    await user.keyboard("{Enter}");
    await user.clear(input());
    arrive();
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(screen.getAllByTestId("toast").some((t) => t.textContent?.includes("still in the field"))).toBe(false);
  });

  it("closes once a slow answer gets through, also when the human typed on: a question is answered once", async () => {
    let arrive = () => {};
    const decision = makeDecision({ options: [], question: "When do we ship?" });
    const { user, calls, onDone } = openPalette("/", {
      overview: { ...overview, decisions: [decision] },
      api: {
        "POST /api/v1/decisions/d4/answer": () =>
          new Promise((done) => (arrive = () => done({ json: makeDecision({ status: "answered" }) }))),
      },
    });
    await waitFor(() => expect(titles()[0]).toBe("When do we ship?"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("answer"));
    await user.type(input(), "on Friday");
    await waitFor(() => expect(titles()[0]).toBe("Send answer: on Friday"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    await user.type(input(), " after lunch");
    arrive();
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("goes back one step for a held Backspace, not through all of them", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await toNote(user);
    await user.type(input(), "ab");
    await user.keyboard("{Backspace>6/}");
    await waitFor(() => expect(input().value).toBe(""));
    expect(palette().getAttribute("data-mode")).toBe("note");
    // A new press, once the field is empty, goes back one.
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
  });

  it("answers in the colours, and under the name, of the question's own project", async () => {
    const decision = makeDecision({ id: "d9", code: "D9", project_handle: "0x7aa", project_name: "search", question: "Shard by tenant?" });
    const themed = { ...overview, decisions: [decision], projects: [overview.projects[0]!, { ...overview.projects[1]!, theme: "ocean" }] };
    const { user } = openPalette("/", { overview: themed, prefs: prefs({ palette: "forest" }) });
    await waitFor(() => expect(titles()[0]).toBe("Shard by tenant?"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("answer"));
    const bar = screen.getByTestId("palette-mode");
    expect(bar.getAttribute("data-handle")).toBe("0x7aa");
    expect(bar.textContent).toContain("search (0x7aa)");
    expect(bar.getAttribute("style")).toBe(styleOf(themeScope("ocean")));
  });

  it("names the plan of an item that is not in the current plan, before anything is sent", async () => {
    const { user } = openPalette("/", {
      api: {
        "GET /api/v1/said-before": { json: [] },
        "GET /api/v1/resolve": { json: { matches: [makeMatch({ address: "0x995/PL1/M20/P8", plan_current: false })] } },
      },
    });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    const label = "Retry logic (P8) of Billing webhooks (M20) in the plan Stripe migration (PL1)";
    expect(screen.getByTestId("palette-mode").textContent).toContain(label);
    await user.keyboard("{Enter}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("note"));
    expect(screen.getByTestId("palette-mode").textContent).toContain(label);
  });

  it("names nothing more for an item of the current plan", async () => {
    const { user } = openPalette("/", { api: { "GET /api/v1/said-before": { json: [] } } });
    await typeAndWait(user, "m20 p8");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(palette().getAttribute("data-mode")).toBe("act"));
    expect(screen.getByTestId("palette-mode").textContent).not.toContain("in the plan");
  });
});

