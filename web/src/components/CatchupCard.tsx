import { Link } from "react-router-dom";
import type { Catchup } from "../api/client";
import { useCatchup, useMarkCaughtUp } from "../api/queries";
import { catchupParts } from "../lib/rounds";
import { Ago } from "../lib/time";
import { cx } from "../lib/cx";
import { Button, buttonClass, Ref } from "./ui";

/** The two ways to go through what waits, one thing at a time. */
export function RoundsButtons({ stops, todos }: { stops: number; todos: number }) {
  return (
    <>
      {stops > 0 && (
        <Link
          to="/rounds"
          data-testid="rounds-start"
          className={buttonClass("primary", true, "max-md:min-h-11 max-md:px-3.5")}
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
 * What changed since the human last looked. The marker lives on the server, so the phone and the
 * desktop agree.
 */
export function CatchupCard() {
  const data = useCatchup().data;
  const mark = useMarkCaughtUp();
  if (!data || data.projects.length === 0) return null;
  return <News data={data} onRead={() => mark.mutate(data.seq)} reading={mark.isPending} />;
}

/** Whether nothing happened in a project but this and that, which has no words of its own. */
function minor(p: Catchup["projects"][number]): boolean {
  return p.modules_done.length + p.phases_done + p.questions_asked + p.auto_answered.length === 0 && p.worked_seconds < 60 && p.waited_seconds < 60;
}

/** What was finished or asked has a line each, the rest is only named. */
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
      <ul className="divide-y divide-line border-t border-line text-sm">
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
        <p className="border-t border-line pt-2 text-sm text-muted">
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
