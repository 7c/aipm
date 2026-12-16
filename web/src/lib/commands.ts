import type { Decision, Project, ProjectDetail } from "../api/client";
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
  | { type: "note"; handle: string; name: string }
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
  run: CommandRun;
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
}

const TABS: { title: string; path: string; keywords: string }[] = [
  { title: "Roadmap", path: "", keywords: "plan modules phases timeline" },
  { title: "Board", path: "/board", keywords: "kanban columns cards" },
  { title: "Decisions", path: "/decisions", keywords: "questions answers needs you" },
  { title: "Todos", path: "/todos", keywords: "todo list tasks chores recurring to do" },
  { title: "Activity", path: "/activity", keywords: "events log feed history" },
  { title: "Plan document", path: "/document", keywords: "markdown text read" },
  { title: "Sessions", path: "/sessions", keywords: "agents messages wake" },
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
            status: plan.status,
            keywords: "switch plan",
            run: { type: "go", url: `${base}?plan=${plan.code}` },
          }),
        );
      }
    }
    out.push(
      here({
        key: "do:note",
        kind: "action",
        title: "Tell the agent…",
        keywords: "note message write send say instruct",
        run: { type: "note", handle, name },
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
      run: { type: "go", url: `/p/${p.handle}` },
    });
  }
  out.push(
    { key: "page:home", group: "go", kind: "page", title: "Home: needs you and all projects", keywords: "overview inbox start", run: { type: "go", url: "/" } },
    { key: "page:board", group: "go", kind: "page", title: "Board across all projects", keywords: "kanban columns", run: { type: "go", url: "/board" } },
  );
  out.push(
    { key: "page:docs", group: "go", kind: "page", title: "Docs: how AIPM works (concepts)", keywords: "help manual guide documentation explain", quiet: true, run: { type: "go", url: "/docs" } },
    { key: "page:tokens", group: "go", kind: "page", title: "Agent tokens for other machines", keywords: "remote access credentials connect token revoke", quiet: true, run: { type: "go", url: "/tokens" } },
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
 * entries whose title starts with the first word come first. A leading ">" keeps only
 * things to do.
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
  const rank = (c: PaletteCommand) => (c.title.toLowerCase().startsWith(first) ? 0 : c.title.toLowerCase().includes(first) ? 1 : 2);
  return hits
    .map((c, i) => ({ c, i }))
    .sort((a, b) => rank(a.c) - rank(b.c) || a.i - b.i)
    .map((x) => x.c);
}
