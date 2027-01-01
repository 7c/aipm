import type { Decision, Project, ProjectDetail, Schemas, Session } from "../api/client";
import { referenceText, visibleOnly } from "./items";
import type { NotifyState, ThemeChoice } from "./prefs";
import { nudgePrompt } from "./projects";
import { agentLabel } from "./status";
import { STATUS_FILTERS } from "./statusFilter";
import { THEMES as COLOUR_THEMES } from "./themes";

/** What choosing a palette entry does. */
export type CommandRun =
  | { type: "go"; url: string }
  | { type: "theme"; value: ThemeChoice }
  | { type: "palette"; scope: "global"; value: string }
  | { type: "palette"; scope: "project"; handle: string; value: string }
  | { type: "alerts" }
  | { type: "copy"; text: string; done: string }
  | { type: "note"; target: ActTarget }
  | { type: "queue"; target: ActTarget }
  | { type: "answer"; decision: Decision }
  | { type: "archive"; handle: string; name: string }
  | { type: "wake"; sessionId: string };

/** One entry of the Cmd+K palette: somewhere to switch to, or something to do. */
export interface PaletteCommand {
  key: string;
  /** needs: open decisions. here: the project being looked at. go: switch elsewhere. action: global actions. */
  group: "needs" | "here" | "go" | "action";
  kind: string;
  title: string;
  address?: string;
  context?: string;
  status?: string | null;
  /** Extra words a person might type for this entry. */
  keywords?: string;
  /** Offered only once something is typed: too many to list up front. */
  quiet?: boolean;
  /** What Tab in the palette acts on: a project the entry stands for. */
  target?: ActTarget;
  run: CommandRun;
}

/**
 * Something the palette can act on from anywhere: a project, or a module or phase of one of its
 * plans. An item's ref is the last part of its path; parents are nearest first.
 */
export interface ActTarget {
  handle: string;
  name: string;
  url: string;
  /** planTitle only when the item is not in the project's current plan, which then needs naming. */
  item?: { path: string; plan: string; planTitle?: string; title: string; parents: Schemas["ItemName"][] };
}

/**
 * What a target is called in the palette, title first: "Retry logic (P8) of Billing webhooks (M20)",
 * "… in the plan Stripe migration (PL1)" when that is not the current plan, or "shop (0x995)".
 */
export function targetLabel(t: ActTarget): string {
  if (!t.item) return visibleOnly(`${t.name} (${t.handle})`);
  const names = [{ title: t.item.title, ref: refOf(t.item.path) }, ...t.item.parents].map((n) => `${n.title} (${n.ref})`).join(" of ");
  return visibleOnly(t.item.planTitle ? `${names} in the plan ${t.item.planTitle} (${t.item.plan})` : names);
}

const refOf = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/**
 * What can be done to a target without going there, in the order offered. sessions are the
 * project's, for waking one that ended.
 */
export function actionsFor(t: ActTarget, sessions: Session[] = []): PaletteCommand[] {
  const act = (key: string, title: string, keywords: string, run: CommandRun): PaletteCommand => ({
    key: `act:${key}`,
    group: "action",
    kind: "do",
    title,
    keywords,
    run,
  });
  const tell = "note message write send say instruct";
  const later = "up next queue later when done finished";
  if (t.item) {
    const { item } = t;
    return [
      act("note", "Tell the agent about it", tell, { type: "note", target: t }),
      act("queue", "Line it up for when the agent finishes", later, { type: "queue", target: t }),
      act("copy", "Copy a reference for the chat", "clipboard paste chat reference", {
        type: "copy",
        text: referenceText([{ title: item.title, ref: refOf(item.path) }, ...item.parents], t.handle, item.plan, item.path),
        done: "Paste it into the chat with the agent.",
      }),
      act("open", "Open on the roadmap", "go show roadmap", { type: "go", url: t.url }),
    ];
  }
  return [
    act("note", "Tell the agent…", tell, { type: "note", target: t }),
    act("queue", "Line it up for when the agent finishes", later, { type: "queue", target: t }),
    ...sessions
      .filter((s) => s.resumable)
      .map((s) => act(`wake:${s.id}`, `Wake the ended ${agentLabel(s.agent)} session`, "resume restart headless continue", { type: "wake", sessionId: s.id })),
    act("copy", "Copy a prompt for the agent", "clipboard nudge paste check inbox", {
      type: "copy",
      text: nudgePrompt(t.handle),
      done: "Prompt copied. Paste it into the agent's session.",
    }),
    act("open", "Open", "go show switch", { type: "go", url: t.url }),
  ];
}

export interface CommandContext {
  projects: Project[];
  /** Open decisions across all projects, oldest first. */
  decisions: Decision[];
  /** The project page being looked at, if any. */
  here?: { handle: string; detail?: ProjectDetail };
  /** Left out when the host cannot change them; then the entries are not offered. */
  theme?: ThemeChoice;
  alerts?: NotifyState;
  /** Name of the global colour theme; left out when the host cannot change it. */
  palette?: string;
  /** How the pages are drawn; left out when the host cannot change it. */
}

const TABS: { title: string; path: string; keywords: string }[] = [
  { title: "Roadmap", path: "", keywords: "plan modules phases timeline" },
  { title: "Board", path: "/board", keywords: "kanban columns cards" },
  { title: "Decisions", path: "/decisions", keywords: "questions answers needs you" },
  { title: "Todos", path: "/todos", keywords: "todo list tasks chores recurring to do" },
  { title: "Activity", path: "/activity", keywords: "events log feed history" },
  { title: "Plan document", path: "/document", keywords: "markdown text read" },
  { title: "Sessions", path: "/sessions", keywords: "agents messages wake servers" },
  { title: "Rules", path: "/rules", keywords: "house rules instructions agents.md" },
];

const FILTER_WORDS: Record<string, string> = {
  open: "unfinished remaining left open todo",
  attention: "blocked waiting stuck review needs you",
  working: "in progress active now",
  todo: "not started pending backlog",
  done: "finished complete skipped",
};

// Light or dark is a "mode"; a "theme" is a set of colours.
const THEMES: { value: ThemeChoice; title: string }[] = [
  { value: "light", title: "Switch to light mode" },
  { value: "dark", title: "Switch to dark mode" },
  { value: "system", title: "Follow the system for light or dark" },
];

/** Everything the palette offers before anything is typed, in the order it is shown. */
export function buildCommands(ctx: CommandContext): PaletteCommand[] {
  const out: PaletteCommand[] = [];

  for (const d of ctx.decisions) {
    out.push({
      key: `decision:${d.id}`,
      group: "needs",
      kind: "decision",
      title: d.question,
      address: `${d.project_handle}/${d.code}`,
      context: d.project_name,
      keywords: "answer decide needs you question",
      run: { type: "answer", decision: d },
    });
  }
  if (ctx.decisions.length > 0) {
    // After the questions themselves, so Enter on an open palette still answers the oldest one.
    out.push({
      key: "rounds",
      group: "needs",
      kind: "action",
      title: "Start rounds: go through everything that needs you",
      keywords: "catch up answer all queue one by one review",
      run: { type: "go", url: "/rounds" },
    });
  }

  if (ctx.here) {
    const { handle, detail } = ctx.here;
    const name = detail?.project.name ?? ctx.projects.find((p) => p.handle === handle)?.name ?? handle;
    const base = `/p/${handle}`;
    const here = (c: Omit<PaletteCommand, "group" | "context">): PaletteCommand => ({ ...c, group: "here", context: name });

    for (const tab of TABS) {
      out.push(here({ key: `tab:${tab.path}`, kind: "tab", title: tab.title, keywords: tab.keywords, run: { type: "go", url: base + tab.path } }));
    }
    for (const f of STATUS_FILTERS) {
      if (f.key === "all") continue;
      out.push(
        here({
          key: `filter:${f.key}`,
          kind: "filter",
          title: `Roadmap: ${f.label}`,
          keywords: `show only status ${FILTER_WORDS[f.key] ?? ""}`,
          run: { type: "go", url: `${base}?status=${f.key}` },
        }),
      );
    }
    if (detail && detail.plans.length > 1) {
      for (const plan of detail.plans) {
        out.push(
          here({
            key: `plan:${plan.id}`,
            kind: "plan",
            title: plan.title,
            address: plan.code,
            status: plan.archived_at ? "archived" : plan.status,
            keywords: plan.archived_at ? "switch plan archived" : plan.status === "done" ? "switch plan completed" : "switch plan",
            run: { type: "go", url: `${base}?plan=${plan.code}` },
          }),
        );
      }
    }
    const target: ActTarget = { handle, name, url: base };
    out.push(
      here({
        key: "do:note",
        kind: "action",
        title: "Tell the agent…",
        keywords: "note message write send say instruct",
        run: { type: "note", target },
      }),
      here({
        key: "do:queue",
        kind: "action",
        title: "Line it up for when the agent finishes…",
        keywords: "up next queue later when done finished",
        run: { type: "queue", target },
      }),
      here({
        key: "do:copy",
        kind: "action",
        title: "Copy a prompt for the agent",
        keywords: "clipboard nudge paste check inbox",
        run: { type: "copy", text: nudgePrompt(handle), done: "Prompt copied. Paste it into the agent's session." },
      }),
    );
    for (const s of detail?.sessions ?? []) {
      if (!s.resumable) continue;
      out.push(
        here({
          key: `do:wake:${s.id}`,
          kind: "action",
          title: `Wake the ended ${agentLabel(s.agent)} session`,
          keywords: "resume restart headless continue",
          run: { type: "wake", sessionId: s.id },
        }),
      );
    }
    if (ctx.palette !== undefined) {
      const own = detail?.project.theme ?? null;
      for (const theme of COLOUR_THEMES) {
        if (theme.name === own) continue;
        out.push(
          here({
            key: `colours:project:${theme.name}`,
            kind: "action",
            title: `This project's theme: ${theme.label}`,
            keywords: "colours colors palette look",
            quiet: true,
            run: { type: "palette", scope: "project", handle, value: theme.name },
          }),
        );
      }
      if (own) {
        out.push(
          here({
            key: "colours:project:",
            kind: "action",
            title: "This project's theme: follow the global one",
            keywords: "colours colors palette look reset default",
            quiet: true,
            run: { type: "palette", scope: "project", handle, value: "" },
          }),
        );
      }
    }
    out.push(
      here({
        key: "do:archive",
        kind: "action",
        title: "Archive this project",
        keywords: "hide remove close",
        run: { type: "archive", handle, name },
      }),
    );
  }

  for (const p of ctx.projects) {
    if (p.handle === ctx.here?.handle) continue;
    out.push({
      key: `project:${p.handle}`,
      group: "go",
      kind: "project",
      title: p.name,
      address: p.handle,
      context: p.stacks.length > 0 ? `${p.location} · ${p.stacks.join(", ")}` : p.location,
      status: p.now ?? null,
      keywords: `switch open ${p.stacks.join(" ")}`,
      target: { handle: p.handle, name: p.name, url: `/p/${p.handle}` },
      run: { type: "go", url: `/p/${p.handle}` },
    });
  }
  out.push(
    { key: "page:home", group: "go", kind: "page", title: "Home: needs you and all projects", keywords: "overview inbox start", run: { type: "go", url: "/" } },
    { key: "page:board", group: "go", kind: "page", title: "Board across all projects", keywords: "kanban columns", run: { type: "go", url: "/board" } },
    { key: "page:heatmap", group: "go", kind: "page", title: "Heatmap: which agents are at work, and when", keywords: "activity working busy hours days week overview who", run: { type: "go", url: "/heatmap" } },
    { key: "page:rules", group: "go", kind: "page", title: "House rules for every agent", keywords: "instructions system prompt policy conventions always never", quiet: true, run: { type: "go", url: "/rules" } },
  );
  out.push(
    { key: "page:docs", group: "go", kind: "page", title: "Docs: how AIPM works (concepts)", keywords: "help manual guide documentation explain", quiet: true, run: { type: "go", url: "/docs" } },
    { key: "page:tokens", group: "go", kind: "page", title: "Agent tokens for other machines", keywords: "remote access credentials connect token revoke", quiet: true, run: { type: "go", url: "/tokens" } },
    { key: "page:versions", group: "go", kind: "page", title: "Versions: which AIPM each machine runs", keywords: "version map plugin behind update outdated machines hosts install heatmap", quiet: true, run: { type: "go", url: "/heatmap/versions" } },
    { key: "page:security", group: "go", kind: "page", title: "Security: what agents found in things of third parties", keywords: "findings vulnerability vulnerabilities cve advisory package service image docker severity report weakness", quiet: true, run: { type: "go", url: "/security" } },
    { key: "page:security-tokens", group: "go", kind: "page", title: "Security: tokens for agents that check findings", keywords: "token tokens credentials scope read write validate validator checker prompt api access", quiet: true, run: { type: "go", url: "/security/tokens" } },
    { key: "page:feedback", group: "go", kind: "page", title: "Feedback: what agents would improve in the things we use", keywords: "feedbacks improvement improvements bug bugs request suggestion skill tool package service server product docs", quiet: true, run: { type: "go", url: "/feedback" } },
    { key: "page:search", group: "go", kind: "page", title: "Search: every word on the board, in all projects", keywords: "find full text everything grep who ordered history audit log look for where", quiet: true, run: { type: "go", url: "/search" } },
    { key: "page:vault", group: "go", kind: "page", title: "Vault: temporary accounts for projects", keywords: "access database login password credentials mysql mariadb postgres redis valkey ssh secret connect", quiet: true, run: { type: "go", url: "/vault" } },
    { key: "page:docs-api", group: "go", kind: "page", title: "Docs: API reference", keywords: "help documentation openapi endpoints rest contract", quiet: true, run: { type: "go", url: "/docs/api" } },
  );
  if (ctx.decisions.length === 0) {
    // Nothing is asked, but an agent may be stuck or have work to review: found by typing.
    out.push({
      key: "rounds",
      group: "go",
      kind: "page",
      title: "Rounds: what needs you, one at a time",
      keywords: "catch up answer queue review start",
      quiet: true,
      run: { type: "go", url: "/rounds" },
    });
  }
  out.push({
    key: "page:todo-rounds",
    group: "go",
    kind: "page",
    title: "Your open todos in all projects, one at a time",
    keywords: "rounds todo backlog go through later not needed answer",
    quiet: true,
    run: { type: "go", url: "/rounds/todos" },
  });
  out.push({
    key: "page:sendoff",
    group: "go",
    kind: "page",
    title: "Heading out? Send-off: what each agent does while you are away",
    keywords: "leave leaving away night meeting break before you go sendoff instruction all projects line up",
    quiet: true,
    run: { type: "go", url: "/sendoff" },
  });

  if (ctx.theme) {
    for (const t of THEMES) {
      if (t.value === ctx.theme) continue;
      out.push({ key: `theme:${t.value}`, group: "action", kind: "action", title: t.title, keywords: "appearance brightness night day", run: { type: "theme", value: t.value } });
    }
  }
  if (ctx.palette !== undefined) {
    for (const theme of COLOUR_THEMES) {
      if (theme.name === ctx.palette) continue;
      out.push({
        key: `colours:${theme.name}`,
        group: "action",
        kind: "action",
        title: `Theme: ${theme.label}`,
        keywords: "colours colors palette look global",
        quiet: true,
        run: { type: "palette", scope: "global", value: theme.name },
      });
    }
  }
  if (ctx.alerts === "on" || ctx.alerts === "off") {
    out.push({
      key: "alerts",
      group: "action",
      kind: "action",
      title: ctx.alerts === "on" ? "Turn browser alerts off" : "Turn browser alerts on",
      keywords: "notifications notify decisions",
      run: { type: "alerts" },
    });
  }
  return out;
}

const DOES_SOMETHING = new Set(["action"]);

/**
 * Narrows the entries to what was typed. Every word must appear somewhere in the entry;
 * entries whose title holds every word come first, and among them those whose title starts
 * with the first word. A leading ">" keeps only things to do.
 */
export function filterCommands(commands: PaletteCommand[], query: string): PaletteCommand[] {
  let q = query.trim().toLowerCase();
  let pool = commands;
  if (q.startsWith(">")) {
    q = q.slice(1).trim();
    pool = commands.filter((c) => DOES_SOMETHING.has(c.kind));
  }
  // Entries marked quiet (the long list of themes) only show once something is typed.
  if (q === "") return pool.filter((c) => !c.quiet);
  const words = q.split(/\s+/);
  const hits = pool.filter((c) => {
    const hay = `${c.title} ${c.kind} ${c.address ?? ""} ${c.context ?? ""} ${c.keywords ?? ""}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  const first = words[0]!;
  // A title that holds every typed word comes before one that only shares the first: "act 2"
  // means the project Act 2, not Act 1 whose location happens to hold a 2.
  const rank = (c: PaletteCommand) => {
    const title = c.title.toLowerCase();
    const all = words.every((w) => title.includes(w)) ? 0 : 3;
    return all + (title.startsWith(first) ? 0 : title.includes(first) ? 1 : 2);
  };
  return hits
    .map((c, i) => ({ c, i }))
    .sort((a, b) => rank(a.c) - rank(b.c) || a.i - b.i)
    .map((x) => x.c);
}
