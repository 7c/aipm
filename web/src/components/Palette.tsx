import { useEffect, useMemo, useState } from "react";
import { useMatch, useNavigate } from "react-router-dom";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandGroupLabel,
  CommandInput,
  CommandItem,
  CommandList,
} from "@ui-sdk/react/command";
import { DialogBackdrop, DialogContent, DialogTitle } from "@ui-sdk/react/dialog";
import { errorMessage, type Decision, type Project, type ResolveMatch } from "../api/client";
import {
  resolveQuery,
  useAnswerDecision,
  useCreateNote,
  useOverview,
  usePatchProject,
  useProject,
  useWakeSession,
} from "../api/queries";
import { buildCommands, filterCommands, type CommandRun, type PaletteCommand } from "../lib/commands";
import type { NotifyState, ThemeChoice } from "../lib/prefs";
import { statusWords } from "../lib/status";
import { askConfirm, confirmWake, toast } from "./kit";
import { Ref } from "./ui";

export interface PaletteEntry {
  key: string;
  kind: string;
  title: string;
  address?: string;
  context?: string;
  status?: string | null;
  url: string;
}

/** What the palette may change in the app around it. */
export interface PalettePrefs {
  theme: ThemeChoice;
  setTheme: (next: ThemeChoice) => void;
  alerts: NotifyState;
  toggleAlerts: () => void | Promise<void>;
  /** The global colour theme, when the host lets the palette change it. */
  palette?: string;
  setPalette?: (next: string) => void;
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** With nothing typed, the palette is a quick jump list: every project, then the two top pages. */
export function quickEntries(projects: Project[]): PaletteEntry[] {
  return buildCommands({ projects, decisions: [] }).flatMap((c) =>
    c.run.type === "go" && !c.quiet
      ? [{ key: c.key, kind: c.kind, title: c.title, address: c.address, context: c.context, status: c.status, url: c.run.url }]
      : [],
  );
}

/**
 * Resolver matches as palette entries. Shorthand usually refers to the project being looked
 * at, so matches from that project come first; otherwise the server's order is kept.
 */
export function matchEntries(matches: ResolveMatch[], currentProject?: string): PaletteEntry[] {
  const ordered = currentProject
    ? [...matches].sort(
        (a, b) => Number(b.project_handle === currentProject) - Number(a.project_handle === currentProject),
      )
    : matches;
  return ordered.map((m) => ({
    key: `${m.kind}:${m.address}`,
    kind: m.kind,
    title: m.title,
    address: m.address,
    context: m.kind === "project" ? (m.summary ?? undefined) : m.project_name,
    status: m.status ? statusWords(m.status) : null,
    url: m.url,
  }));
}

/* ---- what is on screen ---- */

/** The palette is a list, or one step into an action that needs a second input. */
type Mode =
  | { type: "list" }
  | { type: "note"; handle: string; name: string }
  | { type: "answer"; decision: Decision };

type Run =
  | CommandRun
  | { type: "send-note"; handle: string; body: string }
  | { type: "send-answer"; decision: Decision; option?: string; text?: string };

interface Entry {
  key: string;
  group: PaletteCommand["group"] | "found" | "step";
  kind: string;
  title: string;
  address?: string;
  context?: string;
  status?: string | null;
  tag?: string;
  run: Run;
}

const GROUP_LABEL: Record<Entry["group"], string> = {
  needs: "Needs you",
  here: "This project",
  go: "Go to",
  action: "Actions",
  found: "Found",
  step: "",
};

function Item({ e, bare }: { e: Entry; bare?: boolean }) {
  // Under its own heading an entry does not repeat the project name.
  const detail = [bare ? undefined : e.context, e.status].filter(Boolean).join(" · ");
  return (
    <CommandItem
      value={e.key}
      label={e.title}
      data-testid="palette-result"
      data-kind={e.kind}
      data-url={e.run.type === "go" ? e.run.url : undefined}
      className="popup-item items-start"
    >
      <span className="w-16 shrink-0 pt-0.5 font-display text-[11px] font-semibold tracking-wide uppercase opacity-75">
        {e.kind}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-1.5">
          <span className="truncate font-display font-semibold" data-title>
            {e.title}
          </span>
          {e.address && <Ref className="shrink-0">{e.address}</Ref>}
          {e.tag && (
            <span className="shrink-0 rounded-full border-[1.5px] border-current px-1.5 text-[10px] font-semibold whitespace-nowrap">
              {e.tag}
            </span>
          )}
        </span>
        {detail && <span className="block truncate text-xs opacity-80">{detail}</span>}
      </span>
    </CommandItem>
  );
}

function PaletteBody({
  onDone,
  prefs,
  onMode,
}: {
  onDone: () => void;
  prefs?: PalettePrefs;
  onMode: (mode: Mode["type"]) => void;
}) {
  const navigate = useNavigate();
  const [mode, setMode] = useState<Mode>({ type: "list" });
  useEffect(() => onMode(mode.type), [mode.type, onMode]);
  const [q, setQ] = useState("");
  const typed = q.trim();
  const term = useDebounced(typed, 140);
  const here = useMatch("/p/:handle/*")?.params.handle;
  const overview = useOverview();
  const detail = useProject(here ?? "", { enabled: !!here });

  const answer = useAnswerDecision();
  const note = useCreateNote(mode.type === "note" ? mode.handle : (here ?? ""));
  const patch = usePatchProject(here ?? "");
  const wake = useWakeSession();

  // Agent shorthand ("M20 P8", "D4") is resolved by the server; a leading ">" asks for actions only.
  const wantsResolve = mode.type === "list" && term.length > 0 && !term.startsWith(">");
  const resolved = useQuery({
    queryKey: ["resolve", term],
    queryFn: () => resolveQuery(term),
    enabled: wantsResolve,
    staleTime: 5_000,
    retry: false,
    // Keep the last matches on screen while the next ones load, so the list does not blink.
    placeholderData: keepPreviousData,
  });

  const commands = useMemo(
    () =>
      buildCommands({
        projects: overview.data?.projects ?? [],
        decisions: overview.data?.decisions ?? [],
        here: here ? { handle: here, detail: detail.data } : undefined,
        theme: prefs?.theme,
        alerts: prefs?.alerts,
        palette: prefs?.setPalette ? prefs.palette : undefined,
      }),
    [overview.data, detail.data, here, prefs?.theme, prefs?.alerts, prefs?.palette, prefs?.setPalette],
  );

  const entries = useMemo<Entry[]>(() => {
    if (mode.type === "note") {
      return typed
        ? [{ key: "send", group: "step", kind: "send", title: `Send: ${typed}`, run: { type: "send-note", handle: mode.handle, body: typed } }]
        : [];
    }
    if (mode.type === "answer") {
      const d = mode.decision;
      const out: Entry[] = [];
      if (d.options.length > 0) {
        const words = typed.toLowerCase();
        for (const o of d.options) {
          if (words && !`${o.label} ${o.key} ${o.description ?? ""}`.toLowerCase().includes(words)) continue;
          out.push({
            key: `option:${o.key}`,
            group: "step",
            kind: "option",
            title: o.label,
            context: o.description ?? undefined,
            tag: o.recommended ? "agent recommends" : undefined,
            run: { type: "send-answer", decision: d, option: o.key },
          });
        }
      } else if (typed) {
        out.push({ key: "send", group: "step", kind: "send", title: `Send answer: ${typed}`, run: { type: "send-answer", decision: d, text: typed } });
      }
      out.push({
        key: "open",
        group: "step",
        kind: "open",
        title: "Open the full question",
        context: "Read the background and answer with a note",
        run: { type: "go", url: `/p/${d.project_handle}/decisions?d=${d.code}` },
      });
      return out;
    }
    const local: Entry[] = filterCommands(commands, typed);
    if (!wantsResolve) return local;
    // What is already offered is not repeated by the search: the same place to go to, or the
    // same thing by its address (an open decision is already there as something to answer).
    const seen = new Set(local.flatMap((c) => (c.run.type === "go" ? [c.run.url] : [])));
    const offered = new Set(local.flatMap((c) => (c.address ? [`${c.kind}:${c.address}`] : [])));
    const found: Entry[] = matchEntries(resolved.data?.matches ?? [], here)
      .filter((m) => !seen.has(m.url) && !offered.has(`${m.kind}:${m.address}`))
      .map((m) => ({ ...m, group: "found", run: { type: "go", url: m.url } }));
    return [...local, ...found];
  }, [mode, typed, commands, wantsResolve, resolved.data, here]);

  const back = () => {
    setMode({ type: "list" });
    setQ("");
  };

  const fail = (what: string) => (err: unknown) => toast.error(what, { description: errorMessage(err) });

  const run = async (entry: Entry) => {
    const r = entry.run;
    switch (r.type) {
      case "go":
        onDone();
        navigate(r.url);
        return;
      case "theme":
        prefs?.setTheme(r.value);
        onDone();
        return;
      case "alerts":
        void prefs?.toggleAlerts();
        onDone();
        return;
      case "palette":
        if (r.scope === "global") {
          prefs?.setPalette?.(r.value);
        } else {
          patch.mutate({ theme: r.value }, { onError: fail("The theme was not changed") });
        }
        onDone();
        return;
      case "copy":
        try {
          await navigator.clipboard.writeText(r.text);
          toast.success("Copied", { description: r.done });
        } catch {
          toast.error("Could not copy", { description: r.text });
        }
        onDone();
        return;
      case "note":
        setMode({ type: "note", handle: r.handle, name: r.name });
        setQ("");
        return;
      case "answer":
        setMode({ type: "answer", decision: r.decision });
        setQ("");
        return;
      case "send-note":
        await note.mutateAsync({ body: r.body }).then(
          () => toast.success("Note sent", { description: "Delivered at the agent's next checkpoint." }),
          fail("The note was not sent"),
        );
        back();
        onDone();
        return;
      case "send-answer":
        await answer.mutateAsync({ id: r.decision.id, option: r.option, text: r.text }).then(
          () => toast.success(`Answered ${r.decision.code}`, { description: "It is on its way to the agent." }),
          fail("The answer was not sent"),
        );
        back();
        onDone();
        return;
      case "archive":
        onDone();
        if (
          await askConfirm({
            title: `Archive ${r.name}?`,
            description: "It leaves the home screen and the board. Nothing is deleted, and you can bring it back from Archived projects.",
            confirmLabel: "Archive",
          })
        ) {
          patch.mutate({ archived: true }, { onSuccess: () => navigate("/"), onError: fail("The project was not archived") });
        }
        return;
      case "wake":
        onDone();
        if (await confirmWake("this session")) {
          wake.mutate(r.sessionId, {
            onSuccess: () => toast.success("Session resumed", { description: "It is picking up its messages." }),
            onError: fail("The session was not resumed"),
          });
        }
        return;
    }
  };

  const waiting = wantsResolve && (resolved.isFetching || term !== typed);
  const emptyText =
    mode.type === "note"
      ? "Type the note. Enter sends it."
      : mode.type === "answer"
        ? "Type your answer. Enter sends it."
        : resolved.isError
          ? errorMessage(resolved.error)
          : waiting
            ? "Searching…"
            : typed.length > 0
              ? `Nothing matches “${typed}”.`
              : "No projects yet.";

  const placeholder =
    mode.type === "note"
      ? "Write the note for the agent…"
      : mode.type === "answer"
        ? mode.decision.options.length > 0
          ? "Pick an option…"
          : "Type your answer…"
        : "Switch or act: a project, a tab, M20 P8, D4, theme… (> for actions)";
  const inputLabel =
    mode.type === "note"
      ? `Note for the agent in ${mode.name}`
      : mode.type === "answer"
        ? `Answer: ${mode.decision.question}`
        : "Find a project, plan, item or decision";

  // With nothing typed the list is shown in its sections; once something is typed it is one ranked list.
  const sections = useMemo(() => {
    if (mode.type !== "list" || typed.length > 0) return null;
    const order: Entry["group"][] = ["needs", "here", "go", "action"];
    return order.map((g) => ({ group: g, items: entries.filter((e) => e.group === g) })).filter((s) => s.items.length > 0);
  }, [mode.type, typed, entries]);
  const hereName = detail.data?.project.name ?? overview.data?.projects.find((p) => p.handle === here)?.name;

  return (
    <Command
      filter={false}
      loop
      query={q}
      onQueryChange={(next) => setQ(next)}
      pages={mode.type === "list" ? [] : [mode.type]}
      onPagesChange={(pages) => {
        if (pages.length === 0) back();
      }}
      onAction={(value) => {
        const entry = entries.find((e) => e.key === value);
        if (entry) return run(entry);
      }}
    >
      {mode.type !== "list" && (
        <div
          data-testid="palette-mode"
          className="flex items-center gap-2 border-b-2 border-dashed border-line bg-accent-soft px-4 py-1.5 text-xs"
        >
          <span className="font-display font-semibold">
            {mode.type === "note" ? `Tell the agent in ${mode.name}` : `Answer ${mode.decision.code}`}
          </span>
          {mode.type === "answer" && <span className="min-w-0 truncate text-muted">{mode.decision.question}</span>}
          <button
            type="button"
            data-testid="palette-back"
            onClick={back}
            className="ml-auto shrink-0 rounded-full border-[1.5px] border-ink bg-panel px-2 font-display font-semibold max-md:min-h-9"
          >
            Back
          </button>
        </div>
      )}
      <CommandInput
        aria-label={inputLabel}
        placeholder={placeholder}
        data-testid="palette-input"
        className="w-full border-b-2 border-ink bg-transparent px-4 py-3 text-[15px] text-fg outline-none placeholder:text-faint"
      />
      {entries.length === 0 && (
        <CommandEmpty data-testid="palette-empty" className="px-4 py-6 text-center text-sm text-muted">
          {emptyText}
        </CommandEmpty>
      )}
      <CommandList
        aria-label="Results"
        data-testid="palette-results"
        className="max-h-[min(56vh,28rem)] overflow-y-auto p-1.5"
      >
        {sections
          ? sections.map((s) => (
              <CommandGroup key={s.group} data-testid={`palette-group-${s.group}`}>
                <CommandGroupLabel className="px-2 pt-2 pb-0.5 font-display text-[11px] font-semibold tracking-wide text-muted uppercase">
                  {s.group === "here" && hereName ? hereName : GROUP_LABEL[s.group]}
                </CommandGroupLabel>
                {s.items.map((e) => (
                  <Item key={e.key} e={e} bare={s.group === "here"} />
                ))}
              </CommandGroup>
            ))
          : entries.map((e) => <Item key={e.key} e={e} />)}
      </CommandList>
      <div className="flex flex-wrap items-center gap-x-3 border-t-2 border-dashed border-line px-4 py-1.5 text-[11px] text-muted">
        <span>↑↓ move</span>
        <span>↵ choose</span>
        {mode.type === "list" ? <span>&gt; actions only</span> : <span>⌫ back</span>}
        <span>esc {mode.type === "list" ? "close" : "back"}</span>
        {waiting && entries.length > 0 && <span className="ml-auto">Searching…</span>}
      </div>
    </Command>
  );
}

/**
 * The Cmd+K palette, placed inside the layout's Dialog. It switches (projects, tabs, plans,
 * roadmap filters), acts (answer a decision, tell the agent, theme, alerts) and resolves what
 * an agent said ("P8 of M20", "0x995", "D4") to the thing it meant.
 */
export function Palette({ onDone, prefs }: { onDone: () => void; prefs?: PalettePrefs }) {
  const [mode, setModeAttr] = useState<Mode["type"]>("list");
  return (
    <>
      <DialogBackdrop className="backdrop" />
      <DialogContent
        data-testid="palette"
        data-mode={mode}
        className="popup popup-top w-[min(38rem,calc(100vw-1.5rem))] overflow-hidden p-0"
      >
        <DialogTitle className="sr-only">Quick actions</DialogTitle>
        <PaletteBody onDone={onDone} prefs={prefs} onMode={setModeAttr} />
      </DialogContent>
    </>
  );
}

