import type { CSSProperties } from "react";
import { Link } from "react-router-dom";
import { useCatchup, useMarkCaughtUp, useRounds } from "../api/queries";
import { catchupParts } from "../lib/rounds";
import { ATTENTION } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago } from "../lib/time";
import { Button, buttonClass, Dot, Panel, Ref } from "./ui";

/**
 * What changed since the human last looked, one line per project that changed, and the way
 * into rounds. The marker lives on the server, so the phone and the desktop agree.
 */
export function CatchupCard() {
  const catchup = useCatchup();
  const rounds = useRounds();
  const mark = useMarkCaughtUp();

  const data = catchup.data;
  if (!data) return null;
  const stops = rounds.data?.stops.length ?? 0;
  const snoozed = rounds.data?.snoozed ?? 0;
  const todos = rounds.data?.todos ?? 0;
  const hasNews = data.projects.length > 0;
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
          {stops > 0 && (
            <Link
              to="/rounds"
              data-testid="rounds-start"
              className={buttonClass("answer", true, "max-md:min-h-11 max-md:px-3.5")}
              title="Go through everything that needs you, one at a time (R)"
            >
              Start rounds
              <span className="rounded-full bg-black/15 px-1.5 text-[11px] tabular-nums">{stops}</span>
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
              <span className="rounded-full bg-black/10 px-1.5 text-[11px] tabular-nums">{todos}</span>
            </Link>
          )}
        </div>

        {hasNews && (
          <ul className="space-y-1.5">
            {data.projects.map((p) => (
              <li key={p.handle}>
                <Link
                  to={`/p/${p.handle}`}
                  data-testid={`catchup-line-${p.handle}`}
                  data-theme-name={p.theme ?? undefined}
                  style={themeScope(p.theme) as CSSProperties}
                  className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-xl border-2 border-ink bg-bg px-2.5 py-1.5 text-sm max-md:min-h-11"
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
