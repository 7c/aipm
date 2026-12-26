import { useCallback, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { errorMessage, type NewsItem, type Project, type ProjectNews } from "../api/client";
import { useCatchup, useMarkCaughtUp } from "../api/queries";
import { measured } from "../lib/measured";
import { newsKey, newsWords, nextNews } from "../lib/news";
import { dialogIsOpen, inOverlay, isTyping } from "../lib/pageKeys";
import { fmtAgo, useNow } from "../lib/time";
import { Fold } from "./kit";
import { Button, buttonClass, ErrorNote, Titled } from "./ui";

function Key() {
  return <kbd className="hidden rounded-md edge-thin border-current px-1 font-mono text-2xs leading-4 font-medium opacity-80 md:inline clear:font-normal clear:opacity-100">N</kbd>;
}

const TAP = "max-md:min-h-11 max-md:px-3.5";
const measure = measured("--news-bar");

/**
 * Goes through what agents changed since the human last looked, from one module or phase to the
 * next, and ends in "I'm caught up", for this project alone. N is always the next step.
 */
export function NewsBar({ project, news, planCode }: { project: Project; news: ProjectNews; planCode: string }) {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const catchup = useCatchup();
  const mark = useMarkCaughtUp(project.handle);
  const now = useNow();
  // Up to which event the human has looked at each. An agent may well go on meanwhile.
  const [seen, setSeen] = useState<ReadonlyMap<string, number>>(new Map());

  const path = params.get("item");
  const at = path ? `${planCode}/${path}` : null;
  const here = news.items.find((it) => newsKey(it) === at);
  const next = nextNews(news.items, seen, at);
  const empty = news.items.length === 0 && news.questions.length === 0;
  // The catch-up also counts what is in no plan: a todo that was added, a new plan document.
  const smaller = empty && (catchup.data?.projects.some((p) => p.handle === project.handle) ?? false);
  const nothing = empty && !smaller;
  const caughtUp = nothing && mark.isSuccess;
  const allSeen = news.items.length > 0 && next === null;
  const onward = catchup.data?.projects.find((p) => p.handle !== project.handle);

  const look = useCallback(
    (item: NewsItem) => {
      setSeen((prev) => new Map(prev).set(newsKey(item), item.seq));
      setParams(
        (prev) => {
          const q = new URLSearchParams(prev);
          q.set("status", "new");
          q.set("item", item.path);
          if (item.plan_code !== planCode) q.set("plan", item.plan_code);
          return q;
        },
        { replace: true },
      );
    },
    [planCode, setParams],
  );

  // The button that is pressed goes once all is seen, or cannot be pressed while that is sent: the
  // keyboard is given to what stands there then.
  const buttons = useRef<HTMLDivElement>(null);
  const refocus = useRef(false);
  const markSeen = () => {
    refocus.current = buttons.current?.contains(document.activeElement) ?? false;
    mark.mutate(news.seq);
  };
  useEffect(() => {
    if (!refocus.current || (!nothing && !mark.isError)) return;
    refocus.current = false;
    buttons.current?.querySelector<HTMLElement>("[data-step]")?.focus();
  }, [nothing, mark.isError]);

  // One press, one step: to the next, then caught up, then to the next project with news.
  const step = () => {
    if (mark.isPending) return;
    if (next) look(next);
    else if (!nothing) markSeen();
    else if (onward) navigate(`/p/${onward.handle}?status=new`);
  };
  const latest = useRef(step);
  useEffect(() => {
    latest.current = step;
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== "n" || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || e.repeat) return;
      if (isTyping(e.target) || inOverlay(e.target) || dialogIsOpen()) return;
      e.preventDefault();
      latest.current();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const since = news.since ? `since you last looked, ${fmtAgo(news.since, now)}` : "so far";
  let words: ReactNode;
  if (caughtUp) words = <>You are caught up with {project.name}.</>;
  else if (smaller)
    words = (
      <>
        Only smaller updates {since}: see the{" "}
        <Link to={`/p/${project.handle}/activity`} className="font-medium text-accent underline">
          Activity
        </Link>
        .
      </>
    );
  else if (nothing && !catchup.isPending) words = <>Nothing is new {since}.</>;
  else if (here)
    words = (
      <>
        <span className="text-muted tabular-nums">
          {news.items.indexOf(here) + 1} of {news.items.length}
        </span>{" "}
        <Titled title={here.title} code={here.ref} className="font-semibold" /> <span className="text-muted">{newsWords(here)}</span>
        {allSeen && <span className="block">That was everything new in {project.name}.</span>}
      </>
    );
  else if (news.items.length === 0) words = <>No module or phase changed {since}.</>;
  else
    words = (
      <>
        {news.items.length} {news.items.length === 1 ? "change" : "changes"} {since}
      </>
    );

  const markTitle = `Everything in ${project.name} up to now is seen; other projects keep their news`;

  return (
    <div
      ref={measure}
      data-testid="news-bar"
      data-left={news.items.filter((it) => seen.get(newsKey(it)) !== it.seq).length}
      className="sticky bottom-[calc(4rem+env(safe-area-inset-bottom))] z-20 mt-4 space-y-2 rounded-2xl edge border-ink bg-panel px-3.5 py-2.5 text-sm shadow-lg sm:bottom-3"
    >
      {mark.isError && <ErrorNote>{errorMessage(mark.error)}</ErrorNote>}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <p aria-live="polite" className="min-w-0 flex-1 max-sm:basis-full">
          {words}
        </p>
        <div ref={buttons} className="flex flex-wrap items-center gap-2 max-sm:w-full max-sm:justify-end">
          {next && (
            <Button small kind="ghost" data-testid="news-mark" title={markTitle} className={TAP} disabled={mark.isPending} onClick={markSeen}>
              I'm caught up
            </Button>
          )}
          {/* One button for the next step to the end, so that the keyboard stays on it. Held down, it takes one. */}
          {!nothing && (
            <Button
              key="step"
              small
              kind="primary"
              data-step
              data-testid={next ? "news-next" : "news-mark"}
              title={next ? undefined : markTitle}
              className={TAP}
              disabled={mark.isPending}
              onKeyDown={(e: ReactKeyboardEvent) => e.repeat && e.preventDefault()}
              onClick={step}
            >
              {next ? (here ? "Next" : "Go through them") : "I'm caught up"} <Key />
            </Button>
          )}
          {nothing &&
            (onward ? (
              <Link to={`/p/${onward.handle}?status=new`} data-step data-testid="news-onward" className={buttonClass("primary", true, TAP)}>
                New in {onward.name} <Key />
              </Link>
            ) : (
              <Link to="/" data-step data-testid="news-home" className={buttonClass("default", true, TAP)}>
                Home
              </Link>
            ))}
        </div>
      </div>
    </div>
  );
}

/** This many questions are named; who never said they are caught up may have every question ever asked. */
const NAMED = 5;

/** Questions that were asked meanwhile, which can belong to nothing in the plan: the latest first. */
export function NewsQuestions({ handle, questions }: { handle: string; questions: ProjectNews["questions"] }) {
  if (questions.length === 0) return null;
  const list = (some: ProjectNews["questions"]) =>
    some.map((q, i) => (
      <span key={q.code}>
        {i > 0 && ", "}
        <Link to={`/p/${handle}/decisions?d=${q.code}`} className="text-fg underline-offset-2 hover:underline max-md:inline-flex max-md:min-h-11 max-md:items-center">
          <Titled title={q.question} code={q.code} />
        </Link>
        {q.status !== "open" && ` (${q.status})`}
      </span>
    ));
  const latest = [...questions].reverse();
  const rest = latest.slice(NAMED);
  return (
    <div data-testid="news-questions" className="mb-3 text-sm text-muted">
      <p>Asked meanwhile: {list(latest.slice(0, NAMED))}</p>
      {rest.length > 0 && (
        <Fold summary={`${rest.length} more`} triggerClassName="max-md:min-h-11">
          <p>{list(rest)}</p>
        </Fold>
      )}
    </div>
  );
}
