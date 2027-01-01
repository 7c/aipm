import { describe, expect, it } from "vitest";
import { makeDecision, makeDetail, makePlan, makeProject, makeSession } from "../test/fixtures";
import { actionsFor, buildCommands, filterCommands, targetLabel, type ActTarget, type CommandContext, type PaletteCommand } from "./commands";

const shop = makeProject();
const search = makeProject({ id: "p2", handle: "0x7aa", name: "search", location: "root@build1:/opt/search" });
const base: CommandContext = { projects: [shop, search], decisions: [], theme: "system", alerts: "off" };

const brief = (cmds: PaletteCommand[]) => cmds.map((c) => `${c.kind}:${c.title}`);
const find = (cmds: PaletteCommand[], title: string) => cmds.find((c) => c.title === title);

describe("what the palette offers", () => {
  it("on the home page: switch project or page, then global actions", () => {
    expect(brief(buildCommands(base))).toEqual([
      "project:payments-api",
      "project:search",
      "page:Home: needs you and all projects",
      "page:Board across all projects",
      "page:Heatmap: which agents are at work, and when",
      "page:House rules for every agent",
      "page:Docs: how AIPM works (concepts)",
      "page:Agent tokens for other machines",
      "page:Versions: which AIPM each machine runs",
      "page:Security: what agents found in things of third parties",
      "page:Security: tokens for agents that check findings",
      "page:Feedback: what agents would improve in the things we use",
      "page:Search: every word on the board, in all projects",
      "page:Vault: temporary accounts for projects",
      "page:Docs: API reference",
      "page:Rounds: what needs you, one at a time",
      "page:Your open todos in all projects, one at a time",
      "page:Heading out? Send-off: what each agent does while you are away",
      "action:Switch to light mode",
      "action:Switch to dark mode",
      "action:Turn browser alerts on",
    ]);
  });

  it("offers rounds after the open decisions, and only on typing when nothing is asked", () => {
    const d = makeDecision();
    const asked = buildCommands({ ...base, decisions: [d] });
    expect(asked[1]).toMatchObject({ key: "rounds", group: "needs", run: { type: "go", url: "/rounds" } });
    const calm = buildCommands(base).find((c) => c.key === "rounds")!;
    expect(calm.quiet).toBe(true);
    expect(filterCommands(buildCommands(base), "").some((c) => c.key === "rounds")).toBe(false);
    expect(filterCommands(buildCommands(base), "rounds")[0]!.key).toBe("rounds");
  });

  it("offers the send-off to someone typing heading out, leave or away", () => {
    expect(filterCommands(buildCommands(base), "").some((c) => c.key === "page:sendoff")).toBe(false);
    for (const q of ["heading out", "leave", "away", "send-off"]) {
      expect(filterCommands(buildCommands(base), q).find((c) => c.key === "page:sendoff"), q).toMatchObject({
        run: { type: "go", url: "/sendoff" },
      });
    }
  });

  it("puts open decisions first, ready to be answered", () => {
    const d = makeDecision({ code: "D4", question: "Keep v1 webhooks?", project_handle: "0x995", project_name: "payments-api" });
    const cmds = buildCommands({ ...base, decisions: [d] });
    expect(cmds[0]).toMatchObject({ group: "needs", kind: "decision", title: "Keep v1 webhooks?", address: "0x995/D4", context: "payments-api" });
    expect(cmds[0]!.run).toEqual({ type: "answer", decision: d });
  });

  it("inside a project: its tabs, roadmap filters and things to do there", () => {
    const cmds = buildCommands({ ...base, here: { handle: "0x7aa" } });
    const mine = cmds.filter((c) => c.group === "here");
    expect(brief(mine)).toEqual([
      "tab:Roadmap",
      "tab:Board",
      "tab:Decisions",
      "tab:Todos",
      "tab:Activity",
      "tab:Plan document",
      "tab:Sessions",
      "tab:Rules",
      "filter:Roadmap: Not done",
      "filter:Roadmap: Needs attention",
      "filter:Roadmap: Working",
      "filter:Roadmap: Not started",
      "filter:Roadmap: Done",
      "action:Tell the agent…",
      "action:Line it up for when the agent finishes…",
      "action:Copy a prompt for the agent",
      "action:Archive this project",
    ]);
    expect(find(mine, "Decisions")!.run).toEqual({ type: "go", url: "/p/0x7aa/decisions" });
    expect(find(mine, "Roadmap: Not done")!.run).toEqual({ type: "go", url: "/p/0x7aa?status=open" });
    const searchTarget = { handle: "0x7aa", name: "search", url: "/p/0x7aa" };
    expect(find(mine, "Tell the agent…")!.run).toEqual({ type: "note", target: searchTarget });
    expect(find(mine, "Line it up for when the agent finishes…")!.run).toEqual({ type: "queue", target: searchTarget });
    expect(find(mine, "Copy a prompt for the agent")!.run).toMatchObject({ type: "copy" });
    expect(mine.every((c) => c.context === "search")).toBe(true);
    // The project being looked at is not offered as a place to switch to.
    expect(brief(cmds)).not.toContain("project:search");
    expect(brief(cmds)).toContain("project:payments-api");
  });

  it("offers the other plans and a resumable session when the project has them", () => {
    const detail = makeDetail({
      project: search,
      plans: [makePlan({ id: "a", code: "PL1", title: "Index rebuild" }), makePlan({ id: "b", code: "PL2", title: "Query cache" })],
      sessions: [makeSession({ id: "claude:old", state: "ended", resumable: true })],
    });
    const mine = buildCommands({ ...base, here: { handle: "0x7aa", detail } }).filter((c) => c.group === "here");
    expect(find(mine, "Index rebuild")).toMatchObject({ kind: "plan", address: "PL1", run: { type: "go", url: "/p/0x7aa?plan=PL1" } });
    expect(find(mine, "Query cache")).toBeTruthy();
    expect(find(mine, "Wake the ended Claude session")!.run).toEqual({ type: "wake", sessionId: "claude:old" });
    const single = makeDetail({ project: search, plans: [makePlan()] });
    expect(brief(buildCommands({ ...base, here: { handle: "0x7aa", detail: single } }))).not.toContain("plan:Stripe migration");
  });

  it("says which plans are completed or archived, and finds archived ones by that word", () => {
    const detail = makeDetail({
      project: search,
      plans: [
        makePlan({ id: "a", code: "PL1", title: "Index rebuild", status: "done", finished_at: "2026-11-19T09:00:00Z" }),
        makePlan({ id: "b", code: "PL2", title: "Query cache", status: "done", finished_at: "2026-11-01T09:00:00Z", archived_at: "2026-11-18T09:00:00Z" }),
      ],
    });
    const mine = buildCommands({ ...base, here: { handle: "0x7aa", detail } }).filter((c) => c.group === "here");
    expect(find(mine, "Index rebuild")).toMatchObject({ status: "done" });
    expect(find(mine, "Query cache")).toMatchObject({ status: "archived", run: { type: "go", url: "/p/0x7aa?plan=PL2" } });
    expect(find(mine, "Query cache")!.keywords).toContain("archived");
  });

  it("offers only the themes that are not active, and alerts according to their state", () => {
    const titles = (ctx: Partial<CommandContext>) => brief(buildCommands({ ...base, ...ctx })).filter((t) => t.startsWith("action:"));
    expect(titles({ theme: "dark" })).toEqual(["action:Switch to light mode", "action:Follow the system for light or dark", "action:Turn browser alerts on"]);
    expect(titles({ alerts: "on" })).toContain("action:Turn browser alerts off");
    expect(titles({ alerts: "unsupported" }).join()).not.toContain("alerts");
    expect(titles({ alerts: "blocked" }).join()).not.toContain("alerts");
    expect(titles({ theme: undefined, alerts: undefined })).toEqual([]);
  });
});

describe("matching what is typed", () => {
  const cmds = buildCommands({ ...base, here: { handle: "0x7aa" } });
  const titles = (q: string) => filterCommands(cmds, q).map((c) => c.title);

  it("returns everything but the quiet entries for an empty query", () => {
    expect(filterCommands(cmds, "  ")).toEqual(cmds.filter((c) => !c.quiet));
  });

  it("matches words anywhere in the title, the kind or the context, in any order", () => {
    expect(titles("dark")).toEqual(["Switch to dark mode"]);
    expect(titles("mode dark")).toEqual(["Switch to dark mode"]);
    expect(titles("not done")).toEqual(["Roadmap: Not done"]);
    expect(titles("payments")).toEqual(["payments-api"]);
    expect(titles("0x995")).toEqual(["payments-api"]);
  });

  it("puts the title that holds every typed word before one that only starts the same", () => {
    // "Act 1" matches "act 2" only through its location; "Act 2" is what was meant.
    const one = makeProject({ id: "a1", handle: "0xa01", name: "Act 1", location: "dev@build2:/srv/act1" });
    const two = makeProject({ id: "a2", handle: "0xa02", name: "Act 2", location: "dev@build:/srv/act2" });
    const cmds = buildCommands({ ...base, projects: [one, two] });
    expect(filterCommands(cmds, "act 2").map((c) => c.title)).toEqual(["Act 2", "Act 1"]);
  });

  it("puts titles that start with what was typed first", () => {
    expect(titles("de")[0]).toBe("Decisions");
    expect(titles("board")[0]).toBe("Board");
  });

  it("a leading > shows only things to do", () => {
    expect(titles(">")).toEqual([
      "Tell the agent…",
      "Line it up for when the agent finishes…",
      "Copy a prompt for the agent",
      "Archive this project",
      "Switch to light mode",
      "Switch to dark mode",
      "Turn browser alerts on",
    ]);
    expect(titles("> tell")).toEqual(["Tell the agent…"]);
  });

  it("finds actions by what a person would call them", () => {
    expect(titles("note")).toContain("Tell the agent…");
    expect(titles("message")).toContain("Tell the agent…");
    expect(titles("notifications")).toContain("Turn browser alerts on");
    expect(titles("blocked")).toContain("Roadmap: Needs attention");
    expect(titles("zzz")).toEqual([]);
  });
});

describe("colour themes in the palette", () => {
  const ctx: CommandContext = { ...base, palette: "sunny" };

  it("keeps the theme list out of the way until asked for", () => {
    const shown = buildCommands(ctx).filter((c) => !c.quiet);
    expect(brief(shown).join()).not.toContain("Theme:");
    expect(filterCommands(buildCommands(ctx), "").map((c) => c.title).join()).not.toContain("Theme:");
  });

  it("offers every other theme for the whole app when theme is typed", () => {
    const titles = filterCommands(buildCommands(ctx), "theme").map((c) => c.title);
    expect(titles).toEqual(["Theme: Ocean", "Theme: Forest", "Theme: Berry", "Theme: Tangerine", "Theme: Grape", "Theme: Slate"]);
    const ocean = find(buildCommands(ctx), "Theme: Ocean")!;
    expect(ocean.run).toEqual({ type: "palette", scope: "global", value: "ocean" });
    expect(filterCommands(buildCommands(ctx), "ocean").map((c) => c.title)).toEqual(["Theme: Ocean"]);
  });

  it("offers a theme of its own for the project being looked at", () => {
    const detail = makeDetail({ project: { ...search, theme: "berry" } });
    const cmds = buildCommands({ ...ctx, here: { handle: "0x7aa", detail } });
    const titles = filterCommands(cmds, "project theme").map((c) => c.title);
    expect(titles).toContain("This project's theme: Ocean");
    expect(titles).not.toContain("This project's theme: Berry");
    expect(titles).toContain("This project's theme: follow the global one");
    expect(find(cmds, "This project's theme: Ocean")!.run).toEqual({ type: "palette", scope: "project", handle: "0x7aa", value: "ocean" });
    expect(find(cmds, "This project's theme: follow the global one")!.run).toEqual({ type: "palette", scope: "project", handle: "0x7aa", value: "" });
    // A project that follows the global theme is not offered to follow it again.
    const plain = buildCommands({ ...ctx, here: { handle: "0x7aa", detail: makeDetail({ project: search }) } });
    expect(find(plain, "This project's theme: follow the global one")).toBeUndefined();
  });
});

describe("stack tags in the palette", () => {
  it("finds a project by what it is built with", () => {
    const tagged = { ...search, stacks: ["rust", "wasm"] };
    const cmds = buildCommands({ ...base, projects: [shop, tagged] });
    expect(filterCommands(cmds, "rust").map((c) => c.title)).toEqual(["search"]);
    expect(find(cmds, "search")!.context).toContain("rust, wasm");
  });
});

describe("what can be done to something found (Tab in the palette)", () => {
  const phase: ActTarget = {
    handle: "0x995",
    name: "payments-api",
    url: "/p/0x995?plan=PL1&item=M20/P8",
    item: { path: "M20/P8", plan: "PL1", title: "Retry logic", parents: [{ ref: "M20", title: "Billing webhooks" }] },
  };
  const project: ActTarget = { handle: "0x7aa", name: "search", url: "/p/0x7aa" };

  it("offers, for a module or phase: tell its agent, line it up, copy a reference, open it", () => {
    const acts = actionsFor(phase);
    expect(acts.map((a) => a.title)).toEqual([
      "Tell the agent about it",
      "Line it up for when the agent finishes",
      "Copy a reference for the chat",
      "Open on the roadmap",
    ]);
    expect(acts[0]!.run).toEqual({ type: "note", target: phase });
    expect(acts[1]!.run).toEqual({ type: "queue", target: phase });
    expect(acts[2]!.run).toMatchObject({ type: "copy", text: "Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8" });
    expect(acts[3]!.run).toEqual({ type: "go", url: phase.url });
  });

  it("offers, for a project: tell, line up, wake an ended session, copy the prompt, open", () => {
    expect(actionsFor(project).map((a) => a.title)).toEqual([
      "Tell the agent…",
      "Line it up for when the agent finishes",
      "Copy a prompt for the agent",
      "Open",
    ]);
    const sessions = [makeSession({ id: "claude:old", state: "ended", resumable: true }), makeSession({ id: "claude:live" })];
    const acts = actionsFor(project, sessions);
    expect(acts.map((a) => a.title)).toEqual([
      "Tell the agent…",
      "Line it up for when the agent finishes",
      "Wake the ended Claude session",
      "Copy a prompt for the agent",
      "Open",
    ]);
    expect(find(acts, "Wake the ended Claude session")!.run).toEqual({ type: "wake", sessionId: "claude:old" });
    expect(find(acts, "Copy a prompt for the agent")!.run).toMatchObject({ type: "copy", text: "Check AIPM for project 0x7aa: there are messages waiting for you." });
  });

  it("names the target title first, with the ref beside it", () => {
    expect(targetLabel(phase)).toBe("Retry logic (P8) of Billing webhooks (M20)");
    expect(targetLabel(project)).toBe("search (0x7aa)");
    expect(targetLabel({ ...phase, item: { ...phase.item!, title: "Retry\u202E logic" } })).toBe("Retry logic (P8) of Billing webhooks (M20)");
  });

  it("names the plan, by its title, of an item that is not in the current plan", () => {
    const old: ActTarget = { ...phase, item: { ...phase.item!, planTitle: "Stripe migration" } };
    expect(targetLabel(old)).toBe("Retry logic (P8) of Billing webhooks (M20) in the plan Stripe migration (PL1)");
  });

  it("lets Tab act on the projects the list offers, and not on tabs, filters or pages", () => {
    const cmds = buildCommands({ ...base, here: { handle: "0x7aa" } });
    expect(cmds.filter((c) => c.target).map((c) => c.key)).toEqual(["project:0x995"]);
    expect(find(cmds, "payments-api")!.target).toEqual({ handle: "0x995", name: "payments-api", url: "/p/0x995" });
  });
});

