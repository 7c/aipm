import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Dialog } from "@ui-sdk/react/dialog";
import { describe, expect, it, vi } from "vitest";
import type { Overview } from "../api/client";
import { makeDecision, makeDetail, makeMatch, makeMessage, makeProject } from "../test/fixtures";
import { mockApi, renderApp } from "../test/harness";
import { matchEntries, Palette, quickEntries, type PalettePrefs } from "./Palette";

const overview: Overview = {
  projects: [
    makeProject(),
    makeProject({ id: "p2", handle: "0x7aa", name: "search", location: "root@build1:/opt/search", now: null }),
  ],
  decisions: [],
  waiting: [],
  untracked_sessions: [],
  last_seq: 10,
};

describe("palette entries", () => {
  it("offers every project and the two top pages when nothing is typed", () => {
    expect(quickEntries(overview.projects).map((e) => [e.kind, e.title, e.address, e.url])).toEqual([
      ["project", "payments-api", "0x995", "/p/0x995"],
      ["project", "search", "0x7aa", "/p/0x7aa"],
      ["page", "Home: needs you and all projects", undefined, "/"],
      ["page", "Board across all projects", undefined, "/board"],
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
  renderApp(
    <Dialog open>
      <Palette onDone={onDone} prefs={options.prefs} />
    </Dialog>,
    { route },
  );
  return { onDone, calls, user: userEvent.setup() };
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
    await waitFor(() => expect(results()).toHaveLength(4));
    expect(results().map((r) => r.getAttribute("data-url"))).toEqual(["/p/0x995", "/p/0x7aa", "/", "/board"]);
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

  it("opens a result on click", async () => {
    const { user, onDone } = openPalette();
    await waitFor(() => expect(results()).toHaveLength(4));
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
    expect(titles()).toContain("Roadmap");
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
