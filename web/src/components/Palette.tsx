import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useMatch, useNavigate } from "react-router-dom";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
  Command,
  createCommandController,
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
  useQueueActions,
  useSaidBefore,
  useSearch,
  useWakeSession,
} from "../api/queries";
import { copyToClipboard } from "../lib/clipboard";
import {
  actionsFor,
  buildCommands,
  filterCommands,
  targetLabel,
  type ActTarget,
  type CommandRun,
  type PaletteCommand,
} from "../lib/commands";
import { newVisit } from "../lib/named";
import type { NotifyState, ThemeChoice } from "../lib/prefs";
import { asksForWords, wordsOf } from "../lib/searchlang";
import { saidBeforeWords } from "../lib/sendoff";
import { statusWords } from "../lib/status";
import { themeScope } from "../lib/themes";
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
  /** What Tab acts on: the project, or the module or phase, the entry is. */
  target?: ActTarget;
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
  /** How the pages are drawn, when the host lets the palette change it. */
}

/** How many hits of a search for words the palette lists. The search page has them all. */
const WORD_HITS = 12;

/** value, once it has stood still for ms; the setter takes one at once, when waiting is wrong. */
function useDebounced<T>(value: T, ms: number): [T, (now: T) => void] {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return [v, setV];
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
    target: matchTarget(m),
  }));
}

/** Text of several lines as the one line a field shows. */
function oneLine(text: string): string {
  return text.replace(/\s*[\r\n]+\s*/g, " ").trim();
}

/** A project, or an item whose plan and path the server named, can be acted on. */
function matchTarget(m: ResolveMatch): ActTarget | undefined {
  const at = { handle: m.project_handle, name: m.project_name, url: m.url };
  if (m.kind === "project") return at;
  if (m.kind === "item" && m.item_path && m.plan_code) {
    const planTitle = m.plan_current === false && m.plan_title ? m.plan_title : undefined;
    return { ...at, item: { path: m.item_path, plan: m.plan_code, planTitle, title: m.title, parents: m.parents ?? [] } };
  }
  return undefined;
}

/* ---- what is on screen ---- */

/**
 * The palette is a list, or steps into it: what can be done to something found (act), a note or
 * an Up next entry for its agent, or an answer. Steps stack; going back pops one.
 */
type StepOf =
  | { type: "act"; target: ActTarget }
  | { type: "note"; target: ActTarget }
  | { type: "queue"; target: ActTarget }
  | { type: "answer"; decision: Decision };
/** id is the step's own: its rows are not those of an earlier step, whose send may still be on its way. */
type Step = StepOf & { id: number };
type Mode = { type: "list" } | Step;

type Run =
  | CommandRun
  | { type: "fill"; text: string }
  | { type: "send-note"; target: ActTarget; body: string }
  | { type: "send-queue"; target: ActTarget; body: string }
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
  target?: ActTarget;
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
      data-actions={e.target ? "true" : undefined}
      aria-keyshortcuts={e.target ? "Tab" : undefined}
      className="popup-item group items-start max-md:min-h-11"
    >
      {/* The title comes first, which is what is looked for, and at the end what it is. */}
      <span className="order-1 shrink-0 pt-0.5 text-2xs text-muted">
        {e.kind}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-1.5">
          <span className="truncate font-medium" data-title>
            {e.title}
          </span>
          {e.address && <Ref className="shrink-0">{e.address}</Ref>}
          {e.tag && (
            <span className="shrink-0 text-xs font-normal whitespace-nowrap text-muted">
              {e.tag}
            </span>
          )}
        </span>
        {detail && <span className="block truncate text-xs text-muted">{detail}</span>}
      </span>
      {e.target && (
        // Tab does the same from the keyboard; on a phone this is the way to the actions.
        <span
          data-palette-act
          data-testid="palette-act"
          aria-hidden="true"
          title="What can be done to it (Tab)"
          className="-my-1 grid size-7 shrink-0 place-items-center self-center rounded-lg border-current text-base leading-none opacity-0 group-hover:opacity-100 group-data-[highlighted]:opacity-100 max-md:size-11 max-md:opacity-100 [@media(hover:none)]:opacity-100 [@media(pointer:coarse)]:size-11 order-2 border-0 font-normal text-muted hover:bg-neutral-fill hover:text-fg"
        >
          ›
        </span>
      )}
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
  const [stack, setStack] = useState<Step[]>([]);
  const mode: Mode = stack.at(-1) ?? { type: "list" };
  useEffect(() => onMode(mode.type), [mode.type, onMode]);
  const [q, setQState] = useState("");
  // What the field holds, at once: a send that gets through after the human typed on reads it.
  const field = useRef("");
  const setQ = (text: string) => {
    field.current = text;
    setQState(text);
  };
  // What was typed in the list, for when the human comes back to it.
  const listQuery = useRef("");
  // Set while the list widget goes back a step: the text it sets then is not the one we keep.
  const popping = useRef(false);
  // The list widget's own state, read where it matters: the row it highlights is the one Tab acts
  // on, also when it highlighted it by itself (on coming back) without saying so.
  const [controller] = useState(createCommandController);
  // Each step, and each way back, is a new one: a send that gets through late leaves later ones alone.
  const steps = useRef(0);
  // A send that gets through after the palette closed must not close the next one.
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  // When an earlier instruction was last put in the field: a second press right after it lands
  // on the Send row that took its place, and must not send what the human has not read yet.
  const filledAt = useRef(0);
  const fill = (text: string) => {
    setQ(text);
    filledAt.current = Date.now();
  };
  const justFilled = () => Date.now() - filledAt.current < 600;
  const typed = q.trim();
  const [term, setTerm] = useDebounced(typed, 140);
  const here = useMatch("/p/:handle/*")?.params.handle;
  const overview = useOverview();
  const detail = useProject(here ?? "", { enabled: !!here });

  const target = mode.type === "act" || mode.type === "note" || mode.type === "queue" ? mode.target : undefined;
  const answer = useAnswerDecision();
  const note = useCreateNote(target?.handle ?? here ?? "");
  const queue = useQueueActions(target?.handle ?? here ?? "");
  const said = useSaidBefore(target?.handle ?? "", mode.type === "note" || mode.type === "queue");
  const patch = usePatchProject(here ?? "");
  const wake = useWakeSession();

  const push = (step: StepOf) => {
    if (stack.length === 0) listQuery.current = q;
    setStack([...stack, { ...step, id: ++steps.current }]);
    setQ("");
  };
  const popTo = (depth: number) => {
    const next = stack.slice(0, depth);
    steps.current++;
    setStack(next);
    setQ(next.length === 0 ? listQuery.current : "");
    // What was found for it is shown again at once, without waiting as for typing.
    if (next.length === 0) setTerm(listQuery.current.trim());
  };
  const reset = () => {
    steps.current++;
    setStack([]);
    setQ("");
    listQuery.current = "";
  };
  // After a send: back to an empty list, and closed, unless the human went on meanwhile: to
  // another step, or on writing in this one (sent, the words that went; an emptied field is not
  // writing). An answer passes none: a question is answered once, so there is nothing to go on with.
  const finished = (step: number, sent?: string): "closed" | "moved on" | "writing" => {
    if (!alive.current || steps.current !== step) return "moved on";
    const now = field.current.trim();
    if (sent !== undefined && now !== "" && now !== sent) return "writing";
    reset();
    onDone();
    return "closed";
  };
  const keptWords = (sent: string) => `“${sent}” went. What you typed since is still in the field.`;

  // A question mark in front, or a qualifier of the search language, asks for the words and not
  // for a name: what stands in things, in every project, as the search page finds it.
  const wantsWords = mode.type === "list" && !typed.startsWith(">") && asksForWords(typed);
  const words = useSearch(wantsWords && asksForWords(term) ? wordsOf(term) : "", "", "", false, WORD_HITS, wantsWords);
  // Agent shorthand ("M20 P8", "D4") is resolved by the server; a leading ">" asks for actions only.
  const wantsResolve = mode.type === "list" && term.length > 0 && !term.startsWith(">") && !wantsWords;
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
    if (mode.type === "act") {
      const sessions = overview.data?.projects.find((p) => p.handle === mode.target.handle)?.sessions ?? [];
      return filterCommands(actionsFor(mode.target, sessions), typed).map((c) => ({ ...c, group: "step" as const }));
    }
    if (mode.type === "note" || mode.type === "queue") {
      // The human's own earlier words, to use again: picking one fills the field, never sends.
      // The field is one line: an instruction of several is offered as the line it becomes.
      const words = typed.toLowerCase();
      const earlier: Entry[] = (said.data ?? [])
        .map((sb) => ({ sb, text: oneLine(sb.body) }))
        .filter(({ text }) => !typed || (text.toLowerCase().includes(words) && text !== typed))
        .map(({ sb, text }, i) => ({
          key: `said:${i}`,
          group: "step",
          kind: "said",
          title: text,
          context: saidBeforeWords(sb),
          run: { type: "fill", text },
        }));
      if (!typed) return earlier;
      const key = `send:${mode.id}`;
      const send: Entry =
        mode.type === "note"
          ? { key, group: "step", kind: "send", title: `Send: ${typed}`, run: { type: "send-note", target: mode.target, body: typed } }
          : { key, group: "step", kind: "send", title: `Line it up: ${typed}`, run: { type: "send-queue", target: mode.target, body: typed } };
      return [send, ...earlier];
    }
    if (mode.type === "answer") {
      const d = mode.decision;
      const out: Entry[] = [];
      if (d.options.length > 0) {
        const words = typed.toLowerCase();
        for (const o of d.options) {
          if (words && !`${o.label} ${o.key} ${o.description ?? ""}`.toLowerCase().includes(words)) continue;
          out.push({
            key: `option:${mode.id}:${o.key}`,
            group: "step",
            kind: "option",
            title: o.label,
            context: o.description ?? undefined,
            tag: o.recommended ? "agent recommends" : undefined,
            run: { type: "send-answer", decision: d, option: o.key },
          });
        }
      } else if (typed) {
        out.push({ key: `send:${mode.id}`, group: "step", kind: "send", title: `Send answer: ${typed}`, run: { type: "send-answer", decision: d, text: typed } });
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
    if (wantsWords) {
      // What the search found, the newest first. A line of the audit log is nowhere to go to.
      return (words.data?.hits ?? [])
        .filter((h) => h.url)
        .map((h, i) => ({
          key: `hit:${i}:${h.url}`,
          group: "found",
          kind: h.kind,
          title: h.title,
          address: h.code ?? undefined,
          context: h.project_name ?? undefined,
          status: h.snippet,
          run: { type: "go", url: h.url },
        }));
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
  }, [mode, typed, commands, wantsResolve, wantsWords, words.data, resolved.data, here, said.data, overview.data]);

  const fail = (what: string) => (err: unknown) => toast.error(what, { description: errorMessage(err) });

  const run = async (entry: Entry) => {
    const r = entry.run;
    switch (r.type) {
      case "go":
        reset();
        onDone();
        // Said as a new visit: a page that shows the thing already opens it once more.
        navigate(r.url, { state: newVisit() });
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
        if (await copyToClipboard(r.text)) {
          toast.success("Copied", { description: r.done });
        } else {
          toast.error("Could not copy", { description: `Select it and copy it by hand: ${r.text}`, duration: 30_000 });
        }
        reset();
        onDone();
        return;
      case "note":
      case "queue":
        push({ type: r.type, target: r.target });
        return;
      case "fill":
        fill(r.text);
        return;
      case "answer":
        push({ type: "answer", decision: r.decision });
        return;
      case "send-note": {
        const { target: t, body } = r;
        if (justFilled()) return;
        const step = steps.current;
        try {
          await note.mutateAsync(t.item ? { body, item: t.item.path, plan: t.item.plan } : { body });
        } catch (err) {
          // The words stay, and so does the step: nothing typed is lost to a failed send.
          fail("The note was not sent")(err);
          return;
        }
        const after = finished(step, body);
        toast.success(`Note sent to ${t.name} (${t.handle})`, {
          description:
            after === "writing"
              ? keptWords(body)
              : t.item
                ? `About ${targetLabel(t)}. Delivered at the agent's next checkpoint.`
                : "Delivered at the agent's next checkpoint.",
        });
        return;
      }
      case "send-queue": {
        const { target: t, body } = r;
        if (justFilled()) return;
        const step = steps.current;
        let lined;
        try {
          lined = await queue.add.mutateAsync(t.item ? { body, item: t.item.path, plan: t.item.plan } : { body });
        } catch (err) {
          fail("It was not lined up")(err);
          return;
        }
        const waits = lined.entries.some((e) => e.body === body);
        const after = finished(step, body);
        const about = t.item ? `About ${targetLabel(t)}. ` : "";
        toast.success(`Lined up for ${t.name} (${t.handle})`, {
          description:
            after === "writing"
              ? keptWords(body)
              : about + (waits ? (lined.holding ?? "The agent gets it when it finishes its current work.") : "The agent was not working, so it has it already."),
        });
        return;
      }
      case "send-answer": {
        const step = steps.current;
        try {
          await answer.mutateAsync({ id: r.decision.id, option: r.option, text: r.text });
        } catch (err) {
          // As with a note: the question and the typed answer stay.
          fail("The answer was not sent")(err);
          return;
        }
        finished(step);
        toast.success(`Answered: ${r.decision.question} (${r.decision.code})`, {
          description: `It is on its way to the agent in ${r.decision.project_name} (${r.decision.project_handle}).`,
        });
        return;
      }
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

  // Tab acts on the highlighted row when it is something to act on (in the list), or fills in
  // an earlier instruction (in a note). Otherwise it is the browser's, like Shift+Tab always.
  // The palette finds things by their name. What stands in them (the background of a question,
  // the details of a todo, a note) is the search's to find: the way there is offered under
  // whatever is typed, and Enter takes it when no name matches.
  const asked = wantsWords ? wordsOf(typed) : typed.trim();
  const everywhere = mode.type === "list" && !typed.startsWith(">") && asked.length >= 2 ? asked : "";
  const everywhereUrl = `/search?q=${encodeURIComponent(everywhere)}`;
  // What was typed has been asked of the server, and the server has answered.
  const answered = wantsWords ? words : resolved;
  const namesAreBack = term === typed && !answered.isFetching && (answered.isSuccess || answered.isError);
  const searchEverything = () => {
    reset();
    onDone();
    navigate(everywhereUrl);
  };

  const onInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    // Without a name that matches, and only once the names are back: until then one may still match.
    if (e.key === "Enter" && everywhere && !e.nativeEvent.isComposing && (e.metaKey || e.ctrlKey || (entries.length === 0 && namesAreBack))) {
      e.preventDefault();
      e.stopPropagation();
      searchEverything();
      return;
    }
    if (e.key !== "Tab" || e.shiftKey || e.altKey || e.ctrlKey || e.metaKey || e.nativeEvent.isComposing) return;
    const entry = entries.find((x) => x.key === controller.getValue());
    if (mode.type === "list") {
      if (entry?.target) {
        e.preventDefault();
        push({ type: "act", target: entry.target });
      }
      return;
    }
    // In a step Tab never leaves the field, where Back would be one key from losing the words.
    // While writing it completes from the earlier instruction highlighted, or else the first shown.
    e.preventDefault();
    const earlier = entry?.run.type === "fill" ? entry.run : entries.map((x) => x.run).find((run) => run.type === "fill");
    if (earlier?.type === "fill") fill(earlier.text);
  };

  const waiting = (wantsResolve || (wantsWords && everywhere !== "")) && (answered.isFetching || term !== typed);
  const emptyText =
    mode.type === "act"
      ? "Nothing to do matches."
      : mode.type === "note"
        ? "Type the note. Enter sends it."
        : mode.type === "queue"
          ? "Type the instruction. Enter lines it up."
          : mode.type === "answer"
            ? "Type your answer. Enter sends it."
            : wantsWords && !everywhere
              ? "Type what to find in every project: words, and in: kind: by: to narrow down."
              : answered.isError
                ? errorMessage(answered.error)
                : waiting
                  ? "Searching…"
                  : wantsWords
                    ? `Nothing on the board has “${everywhere}”. Enter opens the search page.`
                    : typed.length > 0
                      ? `Nothing matches “${typed}”.${everywhere && namesAreBack ? " Enter searches everything for it." : ""}`
                      : "No projects yet.";

  const placeholder =
    mode.type === "act"
      ? "What to do with it…"
      : mode.type === "note"
        ? "Write the note for the agent…"
        : mode.type === "queue"
          ? "Write what the agent gets when it finishes…"
          : mode.type === "answer"
            ? mode.decision.options.length > 0
              ? "Pick an option…"
              : "Type your answer…"
            : "Switch or act: a project, a tab, M20 P8, D4, theme… (> actions, ? words)";
  const where = target ? `${target.name} (${target.handle})` : "";
  const about = target?.item ? ` about ${targetLabel(target)}` : "";
  const inputLabel =
    mode.type === "act"
      ? `What to do with ${targetLabel(mode.target)}`
      : mode.type === "note"
        ? `Note for the agent in ${where}${about}`
        : mode.type === "queue"
          ? `Line up for the agent in ${where}${about}`
          : mode.type === "answer"
            ? `Answer: ${mode.decision.question} (${mode.decision.code}), in ${mode.decision.project_name} (${mode.decision.project_handle})`
            : "Find a project, plan, item or decision";
  const barTitle =
    mode.type === "act"
      ? targetLabel(mode.target)
      : mode.type === "note"
        ? `Tell the agent in ${where}${about}`
        : mode.type === "queue"
          ? `Line up for the agent in ${where}${about}`
          : mode.type === "answer"
            ? `Answer: ${mode.decision.question} (${mode.decision.code})`
            : "";
  const barDetail =
    mode.type === "act" && mode.target.item
      ? `in ${where}`
      : mode.type === "answer"
        ? `in ${mode.decision.project_name} (${mode.decision.project_handle})`
        : undefined;
  // The bar has the mark of the project the words go to, so a slip shows before sending.
  const barHandle = target?.handle ?? (mode.type === "answer" ? mode.decision.project_handle : undefined);
  const ownTheme = overview.data?.projects.find((p) => p.handle === barHandle)?.theme;

  // With nothing typed the list is shown in its sections; once something is typed it is one ranked list.
  const sections = useMemo(() => {
    if (mode.type !== "list" || typed.length > 0) return null;
    const order: Entry["group"][] = ["needs", "here", "go", "action"];
    return order.map((g) => ({ group: g, items: entries.filter((e) => e.group === g) })).filter((s) => s.items.length > 0);
  }, [mode.type, typed, entries]);
  const hereName = detail.data?.project.name ?? overview.data?.projects.find((p) => p.handle === here)?.name;
  const saidList = (mode.type === "note" || mode.type === "queue") && !typed && entries.length > 0;

  return (
    <Command
      filter={false}
      loop
      query={q}
      onQueryChange={(next, details) => {
        // Going back, the step's own text comes from popTo; the widget's would empty it.
        if (popping.current && (details.reason === "back" || details.reason === "escape-key")) return;
        setQ(next);
      }}
      controller={controller}
      pages={stack.map((m) => m.type)}
      onPagesChange={(pages, details) => {
        // A key held down goes back one step at most: its repeats would run back through every step.
        if (details.event instanceof KeyboardEvent && details.event.repeat) {
          details.cancel();
          return;
        }
        if (pages.length < stack.length) {
          // The widget sets its text in the same go, right after this; only that is ignored.
          popping.current = true;
          queueMicrotask(() => (popping.current = false));
          popTo(pages.length);
        }
      }}
      onAction={(value, details) => {
        // A key held down runs one thing: its repeats would run through the steps, and send.
        if (details.event instanceof KeyboardEvent && details.event.repeat) return;
        const entry = entries.find((e) => e.key === value);
        if (!entry) return;
        const clicked = details.event?.target;
        if (entry.target && clicked instanceof Element && clicked.closest("[data-palette-act]")) {
          push({ type: "act", target: entry.target });
          return;
        }
        return run(entry);
      }}
    >
      {mode.type !== "list" && (
        <div
          data-testid="palette-mode"
          data-handle={barHandle}
          data-theme-name={ownTheme ?? undefined}
          style={themeScope(ownTheme)}
          className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-line px-4 py-1.5 text-xs text-fg bg-panel2"
        >
          {ownTheme && <span aria-hidden data-testid="palette-mark" className="size-2.5 shrink-0 rounded-[2px] bg-mark" />}
          <span className="min-w-0 font-semibold break-words">{barTitle}</span>
          {barDetail && <span className="min-w-0 truncate text-muted">{barDetail}</span>}
          <button
            type="button"
            data-testid="palette-back"
            // The keyboard stays in the field, so the next Enter or letter goes where it is looked for.
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => {
              popTo(stack.length - 1);
              controller.focus();
            }}
            className="ml-auto shrink-0 border border-ink bg-panel px-2 font-semibold max-md:min-h-11 max-md:px-3 rounded-lg"
          >
            Back
          </button>
        </div>
      )}
      <CommandInput
        aria-label={inputLabel}
        placeholder={placeholder}
        data-testid="palette-input"
        onKeyDown={onInputKeyDown}
        className="w-full border-b border-line bg-transparent px-4 py-3 text-base text-fg caret-accent outline-none! placeholder:text-faint focus-visible:border-accent"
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
        {sections ? (
          sections.map((s) => (
            <CommandGroup key={s.group} data-testid={`palette-group-${s.group}`}>
              <CommandGroupLabel className="text-muted px-2.5 pt-3 pb-1 text-xs font-normal">
                {s.group === "here" && hereName ? hereName : GROUP_LABEL[s.group]}
              </CommandGroupLabel>
              {s.items.map((e) => (
                <Item key={e.key} e={e} bare={s.group === "here"} />
              ))}
            </CommandGroup>
          ))
        ) : saidList ? (
          <CommandGroup data-testid="palette-said">
            <CommandGroupLabel className="text-muted px-2.5 pt-3 pb-1 text-xs font-normal">
              You said before · Enter puts it in the field
            </CommandGroupLabel>
            {entries.map((e) => (
              <Item key={e.key} e={e} />
            ))}
          </CommandGroup>
        ) : (
          entries.map((e) => <Item key={e.key} e={e} />)
        )}
      </CommandList>
      {entries.some((e) => e.target) && (
        // For a screen reader a row is one thing, and the › in it cannot be reached; on a touch
        // screen there is no Tab either. These are the same way in, only read out.
        <div role="group" aria-label="Actions for what was found" data-testid="palette-act-spoken" className="sr-only">
          {entries.map(
            (e) =>
              e.target && (
                <button
                  key={e.key}
                  type="button"
                  tabIndex={-1}
                  onClick={() => {
                    push({ type: "act", target: e.target! });
                    controller.focus();
                  }}
                >
                  Actions for {e.title} {e.address && <Ref>{e.address}</Ref>}
                </button>
              ),
          )}
        </div>
      )}
      {everywhere && (
        <Link
          to={everywhereUrl}
          data-testid="palette-search-all"
          onClick={() => {
            reset();
            onDone();
          }}
          className="flex items-center gap-2 border-t border-line px-4 py-2 text-sm text-muted hover:bg-neutral-fill hover:text-fg max-md:min-h-11"
        >
          <span className="min-w-0 truncate">
            {wantsWords && words.data?.more && namesAreBack ? `All ${Object.values(words.data.counts).reduce((n, c) => n + c, 0)} hits: search` : "Search"} everything for “{everywhere}”
          </span>
          <span className="ml-auto shrink-0 text-2xs max-md:hidden">{entries.length === 0 ? "↵" : "⌘↵ or ctrl ↵"}</span>
        </Link>
      )}
      <div className="flex flex-wrap items-center gap-x-3 border-t border-line px-4 py-1.5 text-2xs text-muted">
        <span className="max-md:hidden">↑↓ move</span>
        <span className="max-md:hidden">↵ choose</span>
        {mode.type === "list" ? (
          <>
            <span data-testid="palette-tab-hint" className="max-md:hidden">
              ⇥ act on it
            </span>
            <span>&gt; actions only</span>
            <span data-testid="palette-words-hint">? search the words</span>
          </>
        ) : (
          <span className="max-md:hidden">⌫ back</span>
        )}
        <span className="max-md:hidden">esc {mode.type === "list" ? "close" : "back"}</span>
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

