import type { CSSProperties } from "react";
import { Link } from "react-router-dom";
import type { Catchup } from "../api/client";
import { useCatchup, useMarkCaughtUp, useRounds } from "../api/queries";
import { useLook } from "../lib/look";
import { catchupParts } from "../lib/rounds";
import { ATTENTION } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago } from "../lib/time";
import { cx } from "../lib/cx";
import { Button, buttonClass, Dot, Panel, Ref } from "./ui";

/** The two ways to go through what waits, one thing at a time. */
export function RoundsButtons({ stops, todos }: { stops: number; todos: number }) {
  return (
    <>
      {stops > 0 && (
        <Link
          to="/rounds"
          data-testid="rounds-start"
          className={buttonClass("answer", true, "max-md:min-h-11 max-md:px-3.5")}
          title="Go through everything that needs you, one at a time (R)"
        >
          Start rounds
          <span className="rounded-full bg-black/15 px-1.5 text-2xs tabular-nums">{stops}</span>
        </Link>
      )}
      {todos > 0 && (
        <Link
          to="/rounds/todos"
          data-testid="todo-rounds-start"
          className={buttonClass("default", true, "max-md:min-h-11 max-md:px-3.5")}
          title="Go through every open todo of yours, in all projects, one at a time (T)"
        >
          Your todos
          <span className="rounded-full bg-black/10 px-1.5 text-2xs tabular-nums">{todos}</span>
        </Link>
      )}
    </>
  );
}

/**
 * What changed since the human last looked, one line per project that changed, and the way
 * into rounds. The marker lives on the server, so the phone and the desktop agree.
 */
export function CatchupCard() {
  const catchup = useCatchup();
  const rounds = useRounds();
  const mark = useMarkCaughtUp();
  const look = useLook();

  const data = catchup.data;
  if (!data) return null;
  const stops = rounds.data?.stops.length ?? 0;
  const snoozed = rounds.data?.snoozed ?? 0;
  const todos = rounds.data?.todos ?? 0;
  const hasNews = data.projects.length > 0;
  if (look === "clear") return hasNews ? <News data={data} onRead={() => mark.mutate(data.seq)} reading={mark.isPending} /> : null;
  if (!hasNews && stops === 0 && todos === 0) return null;

  return (
    <section aria-label="Catch up" data-testid="catchup" data-news={data.projects.length}>
      <Panel className="space-y-2.5 px-3.5 py-3">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h2 className="min-w-0 flex-1 text-base leading-tight font-semibold max-sm:basis-full">
            {!hasNews ? (
              <>Nothing new since you last looked</>
            ) : data.since ? (
              <>
                Since you last looked, <Ago iso={data.since} className="font-semibold" />
              </>
            ) : (
              <>So far, since AIPM started</>
            )}
          </h2>
          {hasNews && (
            <Button
              small
              data-testid="catchup-mark"
              className="max-md:min-h-11 max-md:px-3.5"
              disabled={mark.isPending}
              onClick={() => mark.mutate(data.seq)}
            >
              I'm caught up
            </Button>
          )}
          <RoundsButtons stops={stops} todos={todos} />
        </div>

        {hasNews && (
          <ul className="space-y-1.5">
            {data.projects.map((p) => (
              <li key={p.handle}>
                <Link
                  to={`/p/${p.handle}?status=new`}
                  data-testid={`catchup-line-${p.handle}`}
                  data-theme-name={p.theme ?? undefined}
                  style={themeScope(p.theme) as CSSProperties}
                  className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-xl edge border-ink bg-bg px-2.5 py-1.5 text-sm max-md:min-h-11"
                >
                  <Dot tone={ATTENTION[p.attention].tone} className="self-center" />
                  <span className="font-display font-semibold">{p.name}</span>
                  <Ref className="shrink-0">{p.handle}</Ref>
                  <span className="min-w-0 text-muted">{catchupParts(p).join(" · ")}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}

        {(data.quiet > 0 && hasNews) || snoozed > 0 ? (
          <p className="text-xs text-muted">
            {data.quiet > 0 && hasNews && (
              <span data-testid="catchup-quiet">
                {data.quiet} other {data.quiet === 1 ? "project" : "projects"}: nothing new.{" "}
              </span>
            )}
            {snoozed > 0 && (
              <span>
                {snoozed} snoozed {snoozed === 1 ? "question comes" : "questions come"} back later.
              </span>
            )}
          </p>
        ) : null}
      </Panel>
    </section>
  );
}

/** Whether nothing happened in a project but this and that, which has no words of its own. */
function minor(p: Catchup["projects"][number]): boolean {
  return p.modules_done.length + p.phases_done + p.questions_asked + p.auto_answered.length === 0 && p.worked_seconds < 60 && p.waited_seconds < 60;
}

/** The same in the clear look: what was finished or asked has a line each, the rest is only named. */
function News({ data, onRead, reading }: { data: Catchup; onRead: () => void; reading: boolean }) {
  const news = data.projects.filter((p) => !minor(p));
  const rest = data.projects.filter(minor);
  const name = "inline-flex min-w-0 items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center";
  return (
    <section aria-label="Catch up" data-testid="catchup" data-news={data.projects.length}>
      <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1">
        <h2 className="text-lg font-semibold">
          {data.since ? (
            <>
              Since you last looked, <Ago iso={data.since} className="font-semibold" />
            </>
          ) : (
            "So far, since AIPM started"
          )}
        </h2>
        <Button small data-testid="catchup-mark" className="max-md:min-h-11 max-md:px-3.5" disabled={reading} onClick={onRead}>
          I'm caught up
        </Button>
      </div>
      <ul className="divide-rows divide-line edge-t border-line text-sm">
        {news.map((p) => (
          <li key={p.handle}>
            <Link
              to={`/p/${p.handle}?status=new`}
              data-testid={`catchup-line-${p.handle}`}
              className="grid gap-x-6 py-2 hover:bg-panel2 md:grid-cols-[14rem_minmax(0,1fr)]"
            >
              <span className="flex min-w-0 items-baseline gap-1.5">
                <span className="min-w-0 font-semibold break-words">{p.name}</span>
                <Ref className="shrink-0">{p.handle}</Ref>
              </span>
              <span className="min-w-0 text-muted">{catchupParts(p).join(" · ")}</span>
            </Link>
          </li>
        ))}
      </ul>
      {rest.length > 0 && (
        <p className="edge-t border-line pt-2 text-sm text-muted">
          Smaller updates in{" "}
          {rest.map((p, i) => (
            <span key={p.handle}>
              <Link to={`/p/${p.handle}?status=new`} data-testid={`catchup-line-${p.handle}`} title={catchupParts(p).join(" · ")} className={cx(name, "text-fg")}>
                {p.name}
              </Link>
              {i < rest.length - 2 ? ", " : i === rest.length - 2 ? " and " : "."}
            </span>
          ))}
        </p>
      )}
      {data.quiet > 0 && (
        <p className="mt-1.5 text-xs text-muted" data-testid="catchup-quiet">
          {data.quiet} other {data.quiet === 1 ? "project" : "projects"}: nothing new.
        </p>
      )}
    </section>
  );
}
