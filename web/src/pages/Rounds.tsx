import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { api, errorMessage, unwrap, type Decision, type RoundStop, type Todo } from "../api/client";
import { keys, useDecisionsById, useOverview, useRounds, useTodoRounds } from "../api/queries";
import { AskedBefore } from "../components/AskedBefore";
import { AgentFace, Doodle } from "../components/Bot";
import { Markdown } from "../components/Markdown";
import { Exchange } from "../components/TodoAnswer";
import { TodoTicks } from "../components/WaitsOnYou";
import { toast } from "../components/kit";
import { Button, buttonClass, ErrorNote, Loading, Panel, Pill, ProgressBar, Ref, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { DISMISS } from "../lib/dismiss";
import { useLook } from "../lib/look";
import { dialogIsOpen, inOverlay, isTyping } from "../lib/pageKeys";
import { isBack, keyAction, LATER_DAYS, recommendedOption, swipeAction, TODO_ANSWERS, todoAnswer, todosOf, type RoundAction, type TodoAnswer } from "../lib/rounds";
import { autoAnswerLine } from "../lib/standing";
import { agentLabel, mechanismLabel } from "../lib/status";
import { measured } from "../lib/measured";
import { themeScope } from "../lib/themes";
import { fmtDuration, useNow } from "../lib/time";
import { dueWords, recurrenceWords } from "../lib/todos";

type Result = "answered" | "accepted" | "sent_back" | "noted" | "ticked" | "dismissed" | "snoozed" | "skipped";

/** What the human did at one stop. */
interface Outcome {
  id: string;
  /** The stop as they answered it: of a request of several projects, only the todos it went to. */
  stop: RoundStop;
  result: Result;
  /** The answer or note in the human's words, for the summary. */
  label: string;
}

/** Whether a stop they answered is theirs again. */
function backAfter(o: Outcome, now: RoundStop): boolean {
  return o.result !== "skipped" && isBack(o.stop, now, o.result === "noted" || o.result === "snoozed" ? o.result : null);
}

/** Whether a todo is left out of the answer to this stop. */
function isOut(without: ReadonlyMap<string, string>, stop: RoundStop | undefined, t: Todo): boolean {
  const from = without.get(t.id);
  return from !== undefined && (todosOf(stop).length > 1 || from === stop?.id);
}

/** Words the human is writing at one stop. */
interface Draft {
  stop: string;
  text: string;
}

const KIND_WORDS: Record<RoundStop["kind"], string> = {
  question: "question",
  waiting: "waiting on you",
  todo_answered: "answered you",
  terminal: "waiting in the terminal",
  idle: "stopped",
  review: "for review",
  todo: "todo for you",
};

/** Beyond this many stops a row of dots says less than a bar. */
const MAX_DOTS = 30;

const TODO_LABEL: Record<TodoAnswer, string> = {
  go: "Go ahead",
  dont: "Don't",
  done: "Done",
  not_needed: "Not needed any more",
  later: `for ${LATER_DAYS === 7 ? "1 week" : `${LATER_DAYS} days`}`,
};
function doneLabel(stop: RoundStop): string {
  const about = todosOf(stop);
  return about.length === 1 ? `${stop.title} (${about[0]!.code})` : stop.title;
}
const TODO_RESULT: Record<TodoAnswer, Result> = { go: "answered", dont: "answered", done: "ticked", not_needed: "dismissed", later: "snoozed" };

const measureBar = measured("--round-bar");

function Key({ children }: { children: string }) {
  return (
    <kbd className="hidden rounded-md edge-thin border-current px-1 font-mono text-2xs leading-4 font-medium opacity-80 md:inline clear:border-current/35 clear:font-normal clear:opacity-100">
      {children}
    </kbd>
  );
}

/** The number of an option, which is also its key. */
function OptionKey({ n }: { n: number }) {
  return (
    <span className="mt-0.5 grid size-6 shrink-0 place-items-center rounded-md edge border-ink bg-warn-fill font-mono text-xs font-bold text-onfill clear:mt-px clear:size-5 clear:border-line clear:bg-transparent clear:text-2xs clear:font-normal clear:text-muted clear:max-md:hidden">
      {n}
    </span>
  );
}

/** The colour of a project with a theme of its own, as its page has it; the clear look does not paint the card. */
function ProjectMark({ theme }: { theme?: string | null }) {
  return theme ? <span aria-hidden className="size-2.5 shrink-0 self-center rounded-[2px] bg-mark" /> : null;
}

function isControl(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.closest("button, a, [role=button]") !== null;
}

function deliveryWords(decision: Decision | undefined): string {
  const d = decision?.delivery;
  if (!d || d.status === "queued") return "on its way to the agent";
  if (d.status === "acked") return "acknowledged by the agent";
  const via = mechanismLabel(d.via);
  return via ? `delivered via ${via}` : "delivered to the agent";
}

/**
 * Rounds: everything that needs the human, one thing at a time, one key per answer.
 *
 * An answer is not sent the instant its key is pressed: it waits a few seconds (undoMs)
 * during which Z takes it back, because what is sent goes straight into an agent's session.
 * Going on to the next answer, finishing or leaving (also hiding or closing the tab) sends it
 * at once.
 *
 * With `todos` it goes through every open todo of the human instead, in all projects or in the
 * one of `?project=`: the same page, keys and way to take an answer back.
 */
export function RoundsPage({ undoMs = 4000, todos: overTodos = false }: { undoMs?: number; todos?: boolean }) {
  const navigate = useNavigate();
  const clear = useLook() === "clear";
  const qc = useQueryClient();
  const [params] = useSearchParams();
  const only = overTodos ? (params.get("project") ?? "") : "";
  const back = only ? `/p/${only}/todos` : "/";
  const needsYou = useRounds(!overTodos);
  const openTodos = useTodoRounds(only, overTodos);
  const rounds = overTodos ? openTodos : needsYou;
  const overview = useOverview();
  const projects = overview.data?.projects;
  const projectOf = (handle: string) => projects?.find((p) => p.handle === handle);

  const [outcomes, setOutcomes] = useState<Outcome[]>([]);
  const stops = rounds.data?.stops;
  const known = useRef(new Map<string, RoundStop>());
  // A stop that is the human's again after they answered it is a new one here, with an id of its
  // own: it joins the end of the round, and the summary keeps what they answered before. That id
  // stays, whatever else comes back to the same request.
  const live = useMemo(
    () =>
      stops?.map((s) => {
        let id = s.id;
        for (let n = 2; ; n++) {
          const next = `${s.id}#${n}`;
          if (!outcomes.some((o) => o.id === id && (known.current.has(next) || backAfter(o, s)))) break;
          id = next;
        }
        return id === s.id ? s : { ...s, id };
      }),
    [stops, outcomes],
  );

  // The order is fixed when the round starts; what turns up later joins the end.
  const [order, setOrder] = useState<string[] | null>(null);
  useEffect(() => {
    if (!live) return;
    for (const s of live) known.current.set(s.id, s);
    setOrder((prev) => {
      if (prev === null) return live.map((s) => s.id);
      const added = live.filter((s) => !prev.includes(s.id)).map((s) => s.id);
      return added.length > 0 ? [...prev, ...added] : prev;
    });
  }, [live]);
  const liveIds = useMemo(() => new Set((live ?? []).map((s) => s.id)), [live]);

  const [index, setIndex] = useState(0);
  const [leaving, setLeaving] = useState(false);
  // The note being written, and one kept to go with the option chosen next, each belong to
  // the stop they were written at: the human's words never go to another stop.
  const [note, setNote] = useState<Draft | null>(null);
  const [kept, setKept] = useState<Draft | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [drag, setDrag] = useState(0);
  // Todos of a request made by several projects that the human takes out of their answer. They stay
  // out until it is sent: taken back, skipped or failed, the card returns as the human left it.
  // Each with the stop it was taken out of: once it has a card of its own, that is one to answer.
  const [without, setWithout] = useState<ReadonlyMap<string, string>>(new Map());

  const handled = useMemo(() => new Set(outcomes.filter((o) => o.result !== "skipped").map((o) => o.id)), [outcomes]);
  const isOpen = useCallback((id: string) => !handled.has(id) && liveIds.has(id), [handled, liveIds]);
  // A stop the human is writing for stays on screen even when it leaves the round meanwhile.
  const writingFor = note?.stop ?? kept?.stop ?? null;
  const at = useMemo(() => {
    if (!order) return -1;
    for (let i = index; i < order.length; i++) if (isOpen(order[i]!) || order[i] === writingFor) return i;
    return -1;
  }, [order, index, isOpen, writingFor]);
  // As the list has it now; one that left the list as it was last.
  const here = order && at >= 0 ? order[at]! : undefined;
  const stop = here ? (live?.find((s) => s.id === here) ?? known.current.get(here)) : undefined;
  // The stop as it is answered: without the projects taken out, and named by the first one left.
  const told = useMemo(() => {
    const all = todosOf(stop);
    const to = all.filter((t) => !isOut(without, stop, t));
    if (!stop || to.length === all.length) return stop;
    const first = to[0];
    if (!first || first === all[0]) return { ...stop, todos: to };
    const handle = first.project_handle;
    const project = projects?.find((p) => p.handle === handle);
    return { ...stop, todos: to, title: first.title, url: `/p/${handle}/todos`, project_handle: handle, project_name: project?.name ?? handle, theme: project?.theme };
  }, [projects, stop, without]);
  const finished = order !== null && (leaving || at === -1);
  const noteOpen = note !== null && note.stop === stop?.id;
  const noteText = noteOpen ? note.text : "";
  const attached = kept !== null && kept.stop === stop?.id ? kept.text : "";

  /* ---- sending, with a moment to take it back ---- */

  const pending = useRef<{ id: string; timer: number; run: () => void } | null>(null);
  const [undoable, setUndoable] = useState<{ id: string; label: string } | null>(null);

  // An answer that did not go out: the stop is open again under the id it had, and whatever came
  // back to it because of that answer did not.
  const takeBack = useCallback((id: string) => {
    const [base, n = "1"] = id.split("#");
    for (const k of [...known.current.keys()]) {
      const [b, m = "1"] = k.split("#");
      if (b === base && Number(m) > Number(n)) known.current.delete(k);
    }
    setOutcomes((prev) => prev.filter((o) => o.id !== id));
  }, []);

  const refresh = useCallback(() => {
    for (const key of [keys.rounds, keys.overview, keys.projectAll, keys.decisionAll, keys.catchup]) {
      void qc.invalidateQueries({ queryKey: key });
    }
  }, [qc]);

  const flush = useCallback(() => {
    const p = pending.current;
    if (!p) return;
    window.clearTimeout(p.timer);
    pending.current = null;
    setUndoable(null);
    p.run();
  }, []);

  const mounted = useRef(true);
  const sendLater = useCallback(
    (id: string, label: string, request: () => Promise<unknown>) => {
      flush();
      const run = () => {
        request()
          .then(refresh)
          .catch((err: unknown) => {
            // Sent on leaving: the page is gone, so say so wherever the human is now.
            if (!mounted.current) {
              toast.error(`Not sent: ${label}`, { description: errorMessage(err) });
              return;
            }
            // Not sent: the stop is open again, so nothing is silently lost.
            setFailure(`${label}: ${errorMessage(err)}`);
            takeBack(id);
            setLeaving(false);
          });
      };
      const timer = window.setTimeout(() => {
        pending.current = null;
        setUndoable(null);
        run();
      }, undoMs);
      pending.current = { id, timer, run };
      setUndoable({ id, label });
    },
    [flush, refresh, takeBack, undoMs],
  );

  // Leaving the page sends what is still waiting: going elsewhere in the app, and hiding,
  // reloading or closing the tab, where nothing is unmounted and only a keepalive request
  // outlives the page.
  useEffect(() => {
    mounted.current = true;
    const hidden = () => {
      if (document.visibilityState === "hidden") flush();
    };
    window.addEventListener("pagehide", flush);
    document.addEventListener("visibilitychange", hidden);
    return () => {
      window.removeEventListener("pagehide", flush);
      document.removeEventListener("visibilitychange", hidden);
      mounted.current = false;
      flush();
    };
  }, [flush]);
  useEffect(() => {
    if (finished) flush();
  }, [finished, flush]);

  /* ---- what can be done at a stop ---- */

  const record = useCallback((s: RoundStop, result: Result, label: string) => {
    setOutcomes((prev) => [...prev.filter((o) => o.id !== s.id), { id: s.id, stop: s, result, label }]);
  }, []);

  const closeNote = useCallback(() => setNote(null), []);
  const forgetDrafts = useCallback(() => {
    setNote(null);
    setKept(null);
  }, []);

  const advance = useCallback(() => {
    setIndex(at + 1);
    setFailure(null);
    setDrag(0);
    forgetDrafts();
  }, [at, forgetDrafts]);

  const answer = useCallback(
    (s: RoundStop, option: string | undefined, text: string) => {
      const d = s.decision;
      if (!d) return;
      const chosen = d.options.find((o) => o.key === option);
      const label = [chosen?.label, text].filter(Boolean).join(" — ");
      record(s, "answered", label);
      sendLater(s.id, label, () =>
        unwrap(
          api.POST("/api/v1/decisions/{decision}/answer", {
            params: { path: { decision: d.id } },
            body: { option, text: text || undefined },
            keepalive: true,
          }),
        ),
      );
      advance();
    },
    [advance, record, sendLater],
  );

  // A todo is answered with a change to it, with or without words; a request of several projects
  // with the same change to each of theirs.
  const changeTodos = useCallback(
    (result: Result, label: string, change: ReturnType<typeof todoAnswer>) => {
      const chosen = todosOf(told);
      if (!told || chosen.length === 0) return;
      const asked = new Set(todosOf(stop).map((t) => t.id));
      record(told, result, chosen.length > 1 ? `${label} · for ${chosen.length} projects` : label);
      sendLater(told.id, `${label} (${told.title})`, async () => {
        const sent = await Promise.allSettled(
          chosen.map((t) => unwrap(api.PATCH("/api/v1/todos/{todo}", { params: { path: { todo: t.id } }, body: change, keepalive: true }))),
        );
        const failed = sent.find((r) => r.status === "rejected");
        if (failed) {
          refresh();
          throw failed.reason;
        }
        // Those taken out get an answer of their own now.
        setWithout((prev) => new Map([...prev].filter(([id, from]) => !asked.has(id) && from !== told.id)));
      });
      advance();
    },
    [advance, record, refresh, sendLater, stop, told],
  );

  // Work in review is accepted, with or without a word, or goes back with what is missing.
  const review = useCallback(
    (s: RoundStop, accept: boolean, words: string) => {
      if (!s.item_id) return;
      const item = s.item_id;
      record(s, accept ? "accepted" : "sent_back", words);
      // With the words: should it not go out, they are in what is said about it.
      sendLater(s.id, [`${accept ? "Accepted" : "Sent back"}: ${s.title}`, words].filter(Boolean).join(" — "), () =>
        unwrap(
          api.POST("/api/v1/items/{item}/review", {
            params: { path: { item } },
            body: { accept, note: words || undefined },
            keepalive: true,
          }),
        ),
      );
      advance();
    },
    [advance, record, sendLater],
  );

  const act = useCallback(
    (action: RoundAction) => {
      if (action.type === "undo") {
        const p = pending.current;
        if (!p || !order) return;
        window.clearTimeout(p.timer);
        pending.current = null;
        setUndoable(null);
        takeBack(p.id);
        setIndex(Math.max(0, order.indexOf(p.id)));
        // A note written at the next stop belongs there, not with the answer taken back.
        forgetDrafts();
        return;
      }
      if (action.type === "leave") {
        flush();
        if (outcomes.length === 0 || finished) navigate(back);
        else setLeaving(true);
        return;
      }
      if (!stop || !order) return;
      switch (action.type) {
        case "choose":
          answer(stop, action.option, attached);
          break;
        case "note":
          setNote({ stop: stop.id, text: "" });
          break;
        case "accept":
          review(stop, true, noteText.trim());
          break;
        case "dismiss": {
          const d = stop.decision;
          if (!d) break;
          const { reason } = action;
          const label = [DISMISS[reason].label, attached].filter(Boolean).join(" — ");
          record(stop, "dismissed", label);
          sendLater(stop.id, label, () =>
            unwrap(
              api.POST("/api/v1/decisions/dismiss", {
                body: { decisions: [d.id], reason, note: attached || undefined },
                keepalive: true,
              }),
            ),
          );
          advance();
          break;
        }
        case "snooze": {
          const d = stop.decision;
          if (!d) break;
          record(stop, "snoozed", "for 1 hour");
          unwrap(api.POST("/api/v1/decisions/{decision}/snooze", { params: { path: { decision: d.id } }, body: { minutes: 60 } }))
            .then(refresh)
            .catch((err: unknown) => {
              setFailure(errorMessage(err));
              setOutcomes((prev) => prev.filter((o) => o.id !== stop.id));
            });
          advance();
          break;
        }
        case "todo": {
          const words = noteText.trim();
          const label = [action.how === "done" ? doneLabel(told ?? stop) : TODO_LABEL[action.how], words].filter(Boolean).join(" — ");
          changeTodos(TODO_RESULT[action.how], label, todoAnswer(action.how, words));
          break;
        }
        case "skip":
          if (!outcomes.some((o) => o.id === stop.id)) record(stop, "skipped", "");
          advance();
          break;
        case "back":
          for (let i = at - 1; i >= 0; i--) {
            if (isOpen(order[i]!)) {
              setIndex(i);
              forgetDrafts();
              break;
            }
          }
          break;
      }
    },
    [advance, answer, at, attached, back, changeTodos, finished, flush, forgetDrafts, isOpen, navigate, noteText, order, outcomes, record, refresh, review, sendLater, stop, takeBack, told],
  );

  const submitNote = useCallback(() => {
    const text = noteText.trim();
    if (!stop || !text) return;
    const d = stop.decision;
    if (d && d.options.length > 0) {
      // Goes along with the option chosen next.
      setKept({ stop: stop.id, text });
      closeNote();
      return;
    }
    if (d) {
      answer(stop, undefined, text);
      return;
    }
    if (todosOf(stop).length > 0) {
      changeTodos("noted", text, { reply: text });
      return;
    }
    if (stop.kind === "review") {
      review(stop, false, text);
      return;
    }
    record(stop, "noted", text);
    sendLater(stop.id, text, () =>
      unwrap(
        api.POST("/api/v1/projects/{project}/notes", {
          params: { path: { project: stop.project_handle } },
          body: { body: text, item: stop.item_path ?? undefined, plan: stop.plan_code ?? undefined },
          keepalive: true,
        }),
      ),
    );
    advance();
  }, [advance, answer, changeTodos, closeNote, noteText, record, review, sendLater, stop]);

  // A todo the item waits on, ticked off: like an answer, it goes out a moment later and Z takes it back.
  const tick = useCallback(
    (todo: Todo) => {
      if (!stop) return;
      record(stop, "ticked", `${todo.title} (${todo.code})`);
      sendLater(stop.id, `Ticked off ${todo.title}`, () =>
        unwrap(api.PATCH("/api/v1/todos/{todo}", { params: { path: { todo: todo.id } }, body: { done: true }, keepalive: true })),
      );
      advance();
    },
    [advance, record, sendLater, stop],
  );

  /* ---- keys ---- */

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // One press, one action: a key held down must not answer the questions that follow.
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || e.repeat) return;
      if (isTyping(e.target) || inOverlay(e.target) || dialogIsOpen()) return;
      if ((e.key === "Enter" || e.key === " ") && isControl(e.target)) return;
      // Finishing sent the last answer, so the summary has nothing to take back.
      if (finished) {
        if (e.key === "Enter" || e.key === "Escape") {
          e.preventDefault();
          navigate(back);
        }
        return;
      }
      const action = stop ? keyAction(e.key, stop) : e.key === "Escape" ? ({ type: "leave" } as RoundAction) : null;
      if (!action) return;
      e.preventDefault();
      act(action);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [act, back, finished, navigate, stop]);

  /* ---- swipes (touch only; every swipe also has a button) ---- */

  const swipeFrom = useRef<number | null>(null);
  const onPointerDown = (e: ReactPointerEvent) => {
    if (e.pointerType === "mouse" || isTyping(e.target) || isControl(e.target)) return;
    swipeFrom.current = e.clientX;
  };
  const onPointerMove = (e: ReactPointerEvent) => {
    if (swipeFrom.current !== null) setDrag(e.clientX - swipeFrom.current);
  };
  const onPointerUp = (e: ReactPointerEvent) => {
    if (swipeFrom.current === null) return;
    const dx = e.clientX - swipeFrom.current;
    swipeFrom.current = null;
    setDrag(0);
    const action = stop ? swipeAction(dx, stop) : null;
    if (action) act(action);
  };

  const answeredIds = useMemo(
    () => outcomes.flatMap((o) => (o.result === "answered" && o.stop.decision ? [o.stop.decision.id] : [])),
    [outcomes],
  );
  const decisions = useDecisionsById(finished ? answeredIds : []);
  const now = useNow();

  /* ---- screens ---- */

  if (rounds.isError && !order) return <ErrorNote>{errorMessage(rounds.error)}</ErrorNote>;
  if (!order) return <Loading label="Collecting what needs you…" />;

  const undoBar = undoable && (
    <div
      data-testid="round-undo"
      role="status"
      className={cx(
        "sticker-sm flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl bg-panel px-3 py-2 text-sm",
        // Below a card longer than the window it would not be seen in time.
        "clear:sticky clear:bottom-4 clear:z-10 clear:max-sm:bottom-[calc(var(--bar-bottom)+var(--round-bar,0px)+0.5rem)]",
      )}
    >
      <span className="min-w-0 flex-1">
        Sending <span className="font-display font-semibold">“{undoable.label}”</span> in a moment…
      </span>
      <Button small data-testid="round-undo-button" className="max-md:min-h-11 max-md:px-3.5" onClick={() => act({ type: "undo" })}>
        Take it back <Key>Z</Key>
      </Button>
    </div>
  );

  const todosLeft = overTodos ? 0 : (rounds.data?.todos ?? 0);
  const goThroughTodos = todosLeft > 0 && (
    <Link to="/rounds/todos" data-testid="round-todos" className={buttonClass("default", false, "max-md:min-h-11")}>
      Go through your {todosLeft} open {todosLeft === 1 ? "todo" : "todos"}
    </Link>
  );

  // An answer that could not be sent leaves no outcome, but its stop is open again.
  const remaining = order.filter((id) => isOpen(id)).length;
  if (finished && outcomes.length === 0 && remaining === 0 && !failure) {
    return (
      <div className="mx-auto max-w-2xl space-y-4" data-testid="round-empty">
        <Panel className="flex flex-col items-center gap-3 px-4 py-8 text-center clear:border-0 clear:bg-transparent clear:sm:py-16">
          <Doodle kind="clear" className="h-24 w-auto" />
          <h1 className="text-xl font-semibold">All clear</h1>
          <p className="text-sm text-muted">
            {overTodos
              ? `No open todos for you${only ? " in this project" : ""}${(rounds.data?.snoozed ?? 0) > 0 ? ` but ${rounds.data?.snoozed} put off for later` : ""}.`
              : "Nothing needs you right now. Questions from your agents will show up here."}
          </p>
          <div className="flex flex-wrap justify-center gap-2">
            <Link to={back} className={buttonClass("primary", false, "max-md:min-h-11")}>
              {only ? "Back to the project" : "Back to home"}
            </Link>
            {goThroughTodos}
          </div>
        </Panel>
      </div>
    );
  }

  if (finished) {
    const by = (result: Result) => outcomes.filter((o) => o.result === result);
    const projectsOf = (s: RoundStop) =>
      [...new Set([s.project_handle, ...todosOf(s).map((t) => t.project_handle)])].map((handle) => ({
        handle,
        name: handle === s.project_handle ? s.project_name : (projectOf(handle)?.name ?? handle),
      }));
    const group = (title: string, list: Outcome[], testId: string, line: (o: Outcome) => string) =>
      list.length > 0 && (
        <section data-testid={testId} aria-label={title}>
          <h2 className="mb-1.5 font-display text-sm font-semibold text-muted clear:mb-1 clear:text-base clear:text-fg">
            {title} <span className="tabular-nums clear:font-normal clear:text-muted">({list.length})</span>
          </h2>
          <ul className="classic:space-y-1.5 clear:divide-rows clear:divide-line">
            {list.map((o) => {
              const named = projectsOf(o.stop);
              // As on the card, a request of several projects has the colours of none of them.
              const theme = named.length > 1 ? undefined : o.stop.theme;
              return (
                <li
                  key={o.id}
                  style={themeScope(theme) as CSSProperties}
                  data-theme-name={theme ?? undefined}
                  className="rounded-xl bg-bg px-3 py-2 text-sm classic:edge classic:border-ink clear:rounded-none clear:bg-transparent clear:px-0 clear:py-2.5"
                >
                  <div className="flex flex-wrap items-baseline gap-x-2">
                    {named.map((p) => (
                      <span key={p.handle} className="inline-flex min-w-0 items-baseline gap-x-2">
                        {clear && named.length === 1 && <ProjectMark theme={theme} />}
                        <span className="min-w-0 font-display font-semibold break-words">{p.name}</span>
                        <Ref>{p.handle}</Ref>
                      </span>
                    ))}
                    <Link to={o.stop.url} className="min-w-0 hover:underline max-md:inline-flex max-md:min-h-11 max-md:items-center">
                      {o.stop.title}
                    </Link>
                  </div>
                  {line(o) && <div className="mt-0.5 text-muted">{line(o)}</div>}
                </li>
              );
            })}
          </ul>
        </section>
      );
    return (
      <div className="mx-auto max-w-2xl space-y-4" data-testid="round-summary">
        <Panel className="space-y-4 px-4 py-4 clear:space-y-7 clear:border-0 clear:bg-transparent clear:px-0 clear:py-0">
          <div className="flex items-center gap-3">
            <Doodle kind="clear" className="!mx-0 h-16 w-auto shrink-0" />
            <div>
              <h1 className="text-xl leading-tight font-semibold clear:text-2xl clear:font-bold">{overTodos ? "Round done" : "Rounds done"}</h1>
              <p className="text-sm text-muted">
                {(["answered", "accepted", "sent_back", "noted", "ticked"] as const).reduce((n, r) => n + by(r).length, 0)} sent,{" "}
                {by("dismissed").length > 0 && `${by("dismissed").length} ${overTodos ? "not needed" : "dismissed"}, `}
                {by("snoozed").length} {overTodos ? "put off" : "snoozed"}, {by("skipped").length} skipped.
              </p>
            </div>
          </div>
          {failure && <ErrorNote>{failure}</ErrorNote>}
          {group("Answered", by("answered"), "round-summary-answered", (o) => {
            const d = o.stop.decision ? decisions.get(o.stop.decision.id) : undefined;
            return o.stop.decision ? `You answered: ${o.label} · ${deliveryWords(d)}` : `You answered: ${o.label}`;
          })}
          {group("Accepted", by("accepted"), "round-summary-accepted", (o) => (o.label ? `You wrote: ${o.label}` : ""))}
          {group("Sent back", by("sent_back"), "round-summary-sent-back", (o) => `You wrote: ${o.label}`)}
          {group("Notes sent", by("noted"), "round-summary-noted", (o) => `You wrote: ${o.label}`)}
          {group("Ticked off", by("ticked"), "round-summary-ticked", (o) => `You ticked off: ${o.label}`)}
          {group(overTodos ? "Not needed" : "Closed without an answer here", by("dismissed"), "round-summary-dismissed", (o) => o.label)}
          {group(overTodos ? "Put off" : "Snoozed", by("snoozed"), "round-summary-snoozed", (o) => `Comes back ${o.label.replace("for", "in")}`)}
          {group("Skipped, still waiting", by("skipped"), "round-summary-skipped", () => "")}
          <div className="flex flex-wrap gap-2">
            <Link to={back} data-testid="round-done" className={buttonClass("primary", false, "max-md:min-h-11")}>
              Done <Key>Enter</Key>
            </Link>
            {remaining > 0 && (
              <Button
                data-testid="round-again"
                className="max-md:min-h-11"
                onClick={() => {
                  setLeaving(false);
                  setIndex(0);
                }}
              >
                Go through the {remaining} still waiting
              </Button>
            )}
            {goThroughTodos}
          </div>
        </Panel>
      </div>
    );
  }

  if (!stop) return <Loading label="Collecting what needs you…" />;

  const d = stop.kind === "question" ? stop.decision : undefined;
  const recommended = recommendedOption(d);
  const who = agentLabel(stop.agent ?? "agent");
  const canNote = !d || d.allow_text;
  // A module or phase that waits on the human without a question: they answer it with a reply.
  const waits = stop.kind === "waiting";
  const inReview = stop.kind === "review";
  // An open todo of theirs, or the same request of several projects.
  const todos = todosOf(stop);
  const todo = todos[0];
  const shared = todos.length > 1;
  // One that is left alone keeps its tick while it is taken out: the words meant for the others are not for it.
  const ticks = shared || (todo !== undefined && isOut(without, stop, todo));
  const chosen = todosOf(told).length;
  const due = todo ? dueWords(todo, now) : null;
  const notePlaceholder = d
    ? d.options.length > 0
      ? "A note to go with your answer; Enter, then choose an option"
      : "Your answer; Enter sends it"
    : todo
      ? "A question back, or what they need to know; Enter sends it, or a button sends it along"
      : waits
      ? `Reply about this: what you decided, did or need; Enter sends it to ${who}`
      : inReview
      ? "What is missing or wrong; Enter sends it back"
      : `Tell ${who} what to do next; Enter sends it`;

  const face = (
    <AgentFace
      mood={d || waits || todo ? "asking" : stop.kind === "review" ? "happy" : "idle"}
      size={clear ? 32 : 44}
      still={clear}
      title={who}
    />
  );
  const meta = (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted clear:min-w-0 clear:flex-1">
      {shared ? (
        <span className="font-display text-sm font-semibold text-fg">{todos.length} projects</span>
      ) : (
        <Link to={stop.url} className="inline-flex items-baseline gap-1.5 font-display text-sm font-semibold text-fg hover:underline max-md:min-h-11 max-md:items-center">
          {clear && <ProjectMark theme={stop.theme} />}
          {stop.project_name}
          <Ref>{stop.project_handle}</Ref>
        </Link>
      )}
      <Pill tone={d || waits || todo ? "warn" : stop.kind === "review" ? "rev" : "neutral"}>{KIND_WORDS[stop.kind]}</Pill>
      {d && !d.blocking && <span>not blocking</span>}
      <span className="ml-auto">waiting {fmtDuration(stop.waiting_seconds)}</span>
    </div>
  );

  // What can be done here. The clear look has them in two rows: answering and going on, then the rest.
  const rest = clear ? "ghost" : "default";
  const restClass = "max-md:min-h-11 clear:px-2.5 clear:font-normal clear:max-sm:text-xs";
  const accept = inReview ? (
    <Button kind={noteOpen ? "default" : clear ? "primary" : "answer"} data-testid="round-review-accept" className="max-md:min-h-11 clear:max-sm:w-full" onClick={() => act({ type: "accept" })}>
      {noteText.trim() ? "Accept, with this note" : "Accept"} {!noteOpen && <Key>Enter</Key>}
    </Button>
  ) : recommended && (
    <Button
      kind={clear ? "primary" : "answer"}
      data-testid="round-accept"
      className="max-md:min-h-11 clear:max-sm:w-full"
      onClick={() => act({ type: "choose", option: recommended.key })}
    >
      Take the recommendation <Key>Enter</Key>
    </Button>
  );
  const reply =
    canNote &&
    (noteOpen ? (
      <Button kind="primary" data-testid="round-send-note" className="max-md:min-h-11" disabled={!noteText.trim() || (todo !== undefined && chosen === 0)} onClick={submitNote}>
        {d && d.options.length > 0 ? "Keep this note" : inReview ? "Send back" : "Send"} <Key>Enter</Key>
      </Button>
    ) : (
      <Button data-testid="round-add-note" className="max-md:min-h-11" onClick={() => act({ type: "note" })}>
        {d ? (d.options.length > 0 ? "Add a note" : "Write the answer") : waits || todo ? "Reply" : inReview ? "Send back" : `Tell ${who}`} <Key>N</Key>
      </Button>
    ));
  const tickOff = (
    <Button data-testid="round-todo-done" className="max-md:min-h-11" disabled={chosen === 0} onClick={() => act({ type: "todo", how: "done" })}>
      Done <Key>D</Key>
    </Button>
  );
  const later = (
    <Button kind={rest} data-testid="round-todo-later" className={restClass} disabled={chosen === 0} onClick={() => act({ type: "todo", how: "later" })}>
      Later, in 1 week <Key>S</Key>
    </Button>
  );
  const notNeeded = (
    <Button kind={rest} data-testid="round-todo-not-needed" className={restClass} disabled={chosen === 0} onClick={() => act({ type: "todo", how: "not_needed" })}>
      Not needed <Key>X</Key>
    </Button>
  );
  const inChat = (
    <Button
      kind={rest}
      data-testid="round-in-chat"
      title={DISMISS.in_chat.hint}
      className={restClass}
      onClick={() => act({ type: "dismiss", reason: "in_chat" })}
    >
      Answered in the chat <Key>C</Key>
    </Button>
  );
  const dismiss = (
    <Button
      kind={rest}
      data-testid="round-not-needed"
      title={DISMISS.not_needed.hint}
      className={restClass}
      onClick={() => act({ type: "dismiss", reason: "not_needed" })}
    >
      Not needed <Key>X</Key>
    </Button>
  );
  const snooze = (
    <Button kind={rest} data-testid="round-snooze" className={restClass} onClick={() => act({ type: "snooze" })}>
      Snooze 1 hour <Key>S</Key>
    </Button>
  );
  const onward = (
    <span className="ml-auto flex gap-2">
      {at > 0 && (
        <Button kind="ghost" data-testid="round-back" className="max-md:min-h-11" onClick={() => act({ type: "back" })}>
          <Key>←</Key> Back
        </Button>
      )}
      <Button data-testid="round-skip" className="max-md:min-h-11" onClick={() => act({ type: "skip" })}>
        Skip <Key>→</Key>
      </Button>
    </span>
  );

  return (
    <div className="mx-auto max-w-2xl space-y-3">
      <div className="flex items-center gap-3 clear:flex-wrap clear:gap-y-1.5">
        <h1 className="text-lg leading-none font-semibold clear:text-base">{overTodos ? "Your todos" : "Rounds"}</h1>
        <span data-testid="round-progress" className="font-display text-sm font-semibold text-muted tabular-nums clear:font-normal">
          {at + 1} of {order.length}
        </span>
        {order.length > MAX_DOTS ? (
          <ProgressBar done={order.filter((id) => handled.has(id) || !liveIds.has(id)).length} total={order.length} className="min-w-0 flex-1 clear:order-last clear:h-1 clear:flex-none clear:[&>div]:bg-accent" />
        ) : (
          <div aria-hidden className="flex min-w-0 flex-1 flex-wrap gap-1 clear:order-last clear:flex-none clear:basis-full clear:flex-nowrap">
            {order.map((id, i) => (
              <span
                key={id}
                className={cx(
                  "h-2 w-5 rounded-full edge-thin border-ink clear:h-1 clear:w-auto clear:max-w-16 clear:flex-1 clear:border-0",
                  i === at
                    ? "bg-warn-fill clear:bg-accent"
                    : handled.has(id) || !liveIds.has(id)
                      ? "bg-ok-fill clear:bg-accent/45"
                      : "bg-panel clear:bg-neutral-fill",
                )}
              />
            ))}
          </div>
        )}
        <Button small kind="ghost" data-testid="round-leave" className="max-md:min-h-11 clear:-mr-2.5 clear:ml-auto" onClick={() => act({ type: "leave" })}>
          Leave <Key>Esc</Key>
        </Button>
      </div>

      {failure && <ErrorNote>{failure}</ErrorNote>}

      <div
        // A new card for every stop: a button focused at the last stop (an option that was
        // clicked) must not carry over, or Enter would press it here instead of taking the
        // recommendation.
        key={stop.id}
        data-testid="round-stop"
        data-kind={stop.kind}
        data-stop={stop.id}
        data-theme-name={shared ? undefined : (stop.theme ?? undefined)}
        style={{ ...(themeScope(shared ? undefined : stop.theme) as CSSProperties), transform: drag ? `translateX(${drag}px) rotate(${drag / 40}deg)` : undefined, touchAction: "pan-y" }}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={() => {
          swipeFrom.current = null;
          setDrag(0);
        }}
        className={cx("rounded-3xl bg-bg p-3.5 sm:p-5 clear:border-line clear:bg-panel", d || waits || todo ? "sticker-warn" : "sticker")}
      >
        {clear ? (
          <div className="flex items-center gap-2.5">
            {face}
            {meta}
          </div>
        ) : (
          meta
        )}

        {!liveIds.has(stop.id) && (
          <p data-testid="round-moved-on" role="status" className="mt-2 rounded-xl edge border-dashed border-line px-3 py-1.5 text-sm clear:border-0 clear:bg-neutral-fill">
            This moved on while you were writing. Your words are kept here: send them anyway, or skip.
          </p>
        )}

        <div className="mt-3 flex items-start gap-3">
          {!clear && face}
          <div className="min-w-0 flex-1 space-y-2">
            <h2 className="text-xl leading-snug font-semibold break-words">
              {stop.title} {!shared && (d ?? todo) && <Ref strong className="align-middle">{(d ?? todo)?.code}</Ref>}
            </h2>
            {todo && !shared && (todo.item_path || due || todo.recurrence) && (
              <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted">
                {todo.item_path && (
                  <span>
                    about <Titled title={todo.item_title ?? todo.item_path} code={todo.item_path} className="text-fg" />
                  </span>
                )}
                {todo.recurrence && <Pill tone="info">{recurrenceWords(todo.recurrence)}</Pill>}
                {due && <Pill tone={due.late ? "warn" : "neutral"}>{due.text}</Pill>}
              </p>
            )}
            {d?.item_path && d.item_title && (
              <p className="text-sm text-muted">
                {d.blocking ? "blocks" : "about"} <Titled title={d.item_title} code={d.item_path} className="text-fg" />
              </p>
            )}
            {stop.kind === "review" && stop.item_path && (
              <p className="text-sm text-muted">
                marked for your review <Ref strong>{stop.item_path}</Ref>
              </p>
            )}
            {waits && stop.item_path && (
              <p className="text-sm text-muted">
                waits on you <Ref strong>{stop.item_path}</Ref>
                {stop.plan_code && (
                  <>
                    {" "}
                    in plan <Titled title={stop.plan_title ?? stop.plan_code} code={stop.plan_code} className="text-fg" />
                  </>
                )}
              </p>
            )}
            {d?.context ? <Markdown className="text-sm text-muted clear:max-w-prose">{d.context}</Markdown> : null}
            {d && <AskedBefore decision={d} label="Same answer" onSame={(same) => answer(stop, same.option, [same.text, attached, noteText.trim()].filter(Boolean).join(" — "))} />}
            {d && autoAnswerLine(d) && (
              <p className="text-xs font-medium text-info" data-testid="round-auto-at">
                {autoAnswerLine(d)}
              </p>
            )}
            {todo && !shared && todo.notes && <Markdown className="text-sm text-muted clear:max-w-prose">{todo.notes}</Markdown>}
            {todo && todo.replies.length > 0 && <Exchange replies={todo.replies.slice(-4)} />}
            {!d && !todo && stop.detail && <p className="text-sm text-muted clear:max-w-prose">{stop.detail}</p>}
            {waits && stop.todos && <TodoTicks handle={stop.project_handle} todos={stop.todos} onTick={tick} />}
          </div>
        </div>

        {ticks && (
          <div className="mt-3 space-y-2" role="group" aria-label="Projects your answer goes to">
            <p className="text-sm font-medium">
              {shared ? "They ask for the same. Your answer goes to each one that is ticked:" : "You took this one out of your answer. Tick it to answer it:"}
            </p>
            <ul className="classic:space-y-1.5 clear:divide-rows clear:divide-line clear:border-y clear:border-line">
              {todos.map((t) => {
                const on = !isOut(without, stop, t);
                const project = projectOf(t.project_handle);
                return (
                  <li key={t.id} style={themeScope(project?.theme) as CSSProperties} data-theme-name={project?.theme ?? undefined}>
                    <button
                      type="button"
                      role="checkbox"
                      aria-checked={on}
                      data-testid={`round-for-${t.code}`}
                      data-project={t.project_handle}
                      onClick={() =>
                        setWithout((prev) => {
                          const next = new Map(prev);
                          if (on) next.set(t.id, stop.id);
                          else next.delete(t.id);
                          return next;
                        })
                      }
                      className="flex min-h-11 w-full items-start gap-2.5 rounded-xl edge border-ink bg-panel px-2.5 py-2 text-left text-sm clear:border-0 clear:px-1"
                    >
                      <span
                        aria-hidden
                        className={cx(
                          "mt-0.5 grid size-6 shrink-0 place-items-center rounded-md edge border-ink font-bold clear:mt-0 clear:size-5.5 clear:text-xs",
                          on ? "bg-ok-fill text-onfill clear:border-primary clear:bg-primary clear:text-onprimary" : "bg-panel text-transparent",
                        )}
                      >
                        ✓
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="font-display font-semibold">{project?.name ?? t.project_handle}</span> <Ref>{t.project_handle}</Ref>
                        <span className="block break-words">
                          <Titled title={t.title} code={t.code} />
                        </span>
                      </span>
                    </button>
                    {shared && t.notes && <Markdown className="mt-1 px-2.5 text-xs text-muted clear:mt-0 clear:pb-2.5 clear:pl-9">{t.notes}</Markdown>}
                  </li>
                );
              })}
            </ul>
          </div>
        )}

        {todo && (
          <div className="mt-4 grid gap-2 sm:grid-cols-2" role="group" aria-label="Options">
            {TODO_ANSWERS.map((o, i) => (
              <button
                key={o.how}
                type="button"
                data-testid={`round-todo-${o.how}`}
                disabled={chosen === 0}
                onClick={() => act({ type: "todo", how: o.how })}
                className="sticker-sm pressable flex min-h-11 w-full items-start gap-2.5 rounded-xl bg-panel px-3 py-2 text-left disabled:opacity-50"
              >
                <OptionKey n={i + 1} />
                <span className="min-w-0 flex-1">
                  <span className="font-display font-semibold">{o.label}</span>
                  <span className="mt-0.5 block text-xs text-muted">{o.hint}</span>
                </span>
              </button>
            ))}
          </div>
        )}

        {d && d.options.length > 0 && (
          <div className="mt-4 flex flex-col gap-2" role="group" aria-label="Options">
            {d.options.map((o, i) => (
              <button
                key={o.key}
                type="button"
                data-testid="round-option"
                data-key={o.key}
                onClick={() => act({ type: "choose", option: o.key })}
                className={cx("sticker-sm pressable flex min-h-11 w-full items-start gap-2.5 rounded-xl bg-panel px-3 py-2 text-left", !o.description && "clear:items-center")}
              >
                <OptionKey n={i + 1} />
                <span className="min-w-0 flex-1">
                  <span className="font-display font-semibold">{o.label}</span>
                  {o.recommended && (
                    <span className="ml-2 rounded-full edge-thin border-current px-1.5 text-2xs font-medium whitespace-nowrap clear:border-0 clear:px-0 clear:text-xs clear:font-normal clear:text-muted">
                      agent recommends
                    </span>
                  )}
                  {o.description && <span className="mt-0.5 block text-xs text-muted">{o.description}</span>}
                </span>
              </button>
            ))}
          </div>
        )}

        {attached && (
          <p data-testid="round-attached" className="mt-3 rounded-xl edge border-dashed border-line px-3 py-1.5 text-sm clear:border-0 clear:bg-panel2">
            <span className="text-muted">Your note, sent with the option you choose: </span>
            {attached}
          </p>
        )}

        {noteOpen && (
          <textarea
            data-testid="round-note"
            autoFocus
            rows={2}
            value={noteText}
            placeholder={notePlaceholder}
            aria-label={notePlaceholder}
            onChange={(e) => setNote({ stop: stop.id, text: e.target.value })}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                submitNote();
              } else if (e.key === "Escape") {
                e.preventDefault();
                closeNote();
              }
            }}
            className="mt-3 w-full resize-y rounded-xl edge border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint clear:max-md:text-[1rem]"
          />
        )}

        {clear ? (
          <>
            {/* On a phone answering and going on stay under the thumb, however long the question is. */}
            <div ref={measureBar} className="mt-5 flex flex-wrap items-center gap-2 max-sm:before:pointer-events-none max-sm:before:absolute max-sm:before:inset-x-0 max-sm:before:bottom-full max-sm:before:h-5 max-sm:before:bg-linear-to-t max-sm:before:from-panel max-sm:before:to-transparent max-sm:sticky max-sm:bottom-(--bar-bottom) max-sm:z-10 max-sm:-mx-3.5 max-sm:mt-3 max-sm:border-t max-sm:border-line max-sm:bg-panel max-sm:px-3.5 max-sm:py-2.5">
              {accept}
              {reply}
              {todo && tickOff}
              {onward}
            </div>
            {(d || todo) && (
              <div className="mt-3 -ml-2.5 flex flex-wrap items-center max-sm:mt-1">
                {todo ? (
                  <>
                    {later}
                    {notNeeded}
                  </>
                ) : (
                  <>
                    {inChat}
                    {dismiss}
                    {snooze}
                  </>
                )}
              </div>
            )}
          </>
        ) : (
          <div className="mt-4 flex flex-wrap items-center gap-2">
            {accept}
            {reply}
            {todo && (
              <>
                {tickOff}
                {later}
                {notNeeded}
              </>
            )}
            {d && (
              <>
                {inChat}
                {dismiss}
                {snooze}
              </>
            )}
            {onward}
          </div>
        )}
      </div>

      {undoBar}

      <p className="text-xs text-muted md:hidden">{recommended ? "Swipe right to take the recommendation, left to skip." : inReview ? "Swipe right to accept, left to skip." : "Swipe left to skip."}</p>
    </div>
  );
}
