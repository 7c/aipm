import { Fragment, memo, useMemo } from "react";
import { Link } from "react-router-dom";
import { errorMessage } from "../api/client";
import { useVersionMap } from "../api/queries";
import { HeatViews } from "../components/HeatViews";
import { toast } from "../components/kit";
import { COLUMNS, LEVEL, StepMarks, StepStrip } from "../components/StepStrip";
import { Button, Code, Empty, ErrorNote, Loading } from "../components/ui";
import { copyToClipboard } from "../lib/clipboard";
import { cx } from "../lib/cx";
import { edgesBefore, heatRange, stepWords, ticks, untilFor } from "../lib/heat";
import { Ago, useAnswerTime, useNow } from "../lib/time";
import { behindCount, dayWords, levelWords, machineName, olderIsEnough, ranWords, toRun, type Machine } from "../lib/versions";

/** Four weeks, a day each: the same steps as the widest view of when agents were at work. */
const RANGE = heatRange("month");
/** How many projects a row names before it only counts them. */
const PROJECTS = 4;

const count = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

/**
 * Which AIPM the agents on each machine ran, day by day, and who is behind: the second view of the
 * Heatmap page. A machine is behind when a newer version is out for it to install.
 */
export function Versions() {
  // The clock ticks every second, the days end once a day: below here nothing is drawn again for it.
  const until = untilFor(RANGE, useNow()).toISOString();
  return (
    <div data-testid="versions">
      <h1 className="mb-1 text-2xl font-bold">Heatmap</h1>
      <HeatViews />
      <Rows until={until} />
    </div>
  );
}

const Rows = memo(function Rows({ until }: { until: string }) {
  // The days of this browser's calendar, which the server cannot know: a day here may have 23 or 25 hours.
  const asked = useMemo(() => edgesBefore(RANGE, new Date(until)).map((e) => e.toISOString()), [until]);
  const map = useVersionMap(asked);
  const asOf = useAnswerTime(map);
  const data = map.data;
  // Each day is named by what was counted: what is shown may still be the answer to the question before.
  const edges = useMemo(() => (data?.edges ?? asked).map((e) => new Date(e)), [data?.edges, asked]);

  if (map.isPending) return <Loading />;
  if (!data) return <ErrorNote>{errorMessage(map.error)}</ErrorNote>;
  if (data.machines.length === 0) {
    return (
      <Empty title="No machine has said which AIPM it runs yet" doodle="plan">
        Agents say it with every hook call since version 0.12. The server keeps it since version 0.13, from the day it first ran that. A machine with an older AIPM shows here too, as one
        that says no version.
      </Empty>
    );
  }

  const agents = data.machines.length;
  const behind = behindCount(data.machines);
  return (
    <>
      <p className="mb-5 text-sm text-muted" data-testid="versions-now">
        AIPM is set up in {count(agents, "agent")} on {count(new Set(data.machines.map((m) => m.host)).size, "machine")}.{" "}
        {behind > 0 ? <b className="font-semibold text-fg">{behind === 1 ? "1 is behind." : `${behind} are behind.`}</b> : agents === 1 ? "It is up to date." : "All are up to date."}{" "}
        {data.newest ? (
          <>
            The newest version is <Code>{data.newest}</Code>
            {data.server !== data.newest && (
              <>
                ; this board runs <Code>{data.server}</Code>
              </>
            )}
            .
            {/* A version that changed only the board gives agents nothing: nobody is behind for it. */}
            {olderIsEnough(data.newest, data.enough) && (
              <span data-testid="versions-enough">
                {" "}
                For agents nothing changed since <Code>{data.enough}</Code>: a machine on that version or a newer one is up to date.
              </span>
            )}
          </>
        ) : (
          <>
            This server runs <Code>{data.server}</Code> and cannot say which version is the newest, so nobody is called behind.
          </>
        )}
      </p>
      <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted" data-testid="version-legend">
        <span>What it ran that day:</span>
        {levelWords(data.newest, data.enough).map((words, level) => (
          <span key={words} className="inline-flex items-center gap-1.5 whitespace-nowrap">
            <span aria-hidden className={cx("size-3 rounded-[3px]", LEVEL[level])} />
            {words}
          </span>
        ))}
      </div>
      <div className={cx(COLUMNS, "max-md:block")} aria-hidden>
        <span className="max-md:hidden" />
        <StepMarks marks={ticks(RANGE, edges)} steps={edges.length - 1} />
      </div>
      <div className="divide-y divide-line border-y border-line">
        {data.machines.map((m) => (
          <MachineLine key={`${m.host}\n${m.user}\n${m.agent}`} machine={m} name={machineName(m, data.machines)} newest={data.newest} edges={edges} asOf={asOf} />
        ))}
      </div>
    </>
  );
});

function MachineLine({ machine: m, name, newest, edges, asOf }: { machine: Machine; name: string; newest: string | null | undefined; edges: Date[]; asOf: number }) {
  const run = toRun(m, newest);
  // Day i is from edges[i] up to edges[i + 1].
  const edge = (i: number) => edges[i] ?? edges.at(-1)!;
  const copy = async () => {
    const line = run.join(" && ");
    const ok = await copyToClipboard(line);
    if (ok) toast.success("Copied", { description: line });
    else toast.error("Could not copy", { description: `Select it and copy it by hand: ${line}`, duration: 30_000 });
  };
  return (
    <div className={cx(COLUMNS, "text-sm max-md:pt-3 md:py-2")} data-testid="version-row" data-host={m.host} data-agent={m.agent} data-level={m.level}>
      <div className="min-w-0 space-y-0.5 max-md:pb-1.5">
        <p className="truncate font-semibold" title={`${m.user ? `${m.user}@` : ""}${m.host}`} data-testid="version-name">
          {name}
        </p>
        <p className="font-mono text-xs wrap-anywhere text-muted" data-testid="version-runs">
          {ranWords(m.tools, m.plugin)}
        </p>
        {m.projects.length > 0 && (
          <p className="flex flex-wrap gap-x-3 text-xs text-muted" data-testid="version-projects">
            {m.projects.slice(0, PROJECTS).map((p) => (
              <Link key={p.handle} to={`/p/${p.handle}`} className="hover:text-fg hover:underline max-md:inline-flex max-md:min-h-11 max-md:items-center">
                {p.name}
              </Link>
            ))}
            {m.projects.length > PROJECTS && <span className="max-md:inline-flex max-md:min-h-11 max-md:items-center">and {m.projects.length - PROJECTS} more</span>}
          </p>
        )}
      </div>
      <span data-testid="version-seen" className="text-right text-xs whitespace-nowrap text-muted max-md:pt-0.5 md:order-last" title="When it last gave a sign">
        <Ago iso={m.last_at} />
      </span>
      <StepStrip
        count={m.days.length}
        level={(i) => m.days[i]?.level ?? 0}
        words={(i) => ({ what: dayWords(m.days[i] ?? { level: 0 }), when: stepWords(RANGE, edge(i), edge(i + 1), asOf) })}
        label={`${name}: which AIPM it ran, day by day`}
        testId={`version-strip-${m.agent}-${m.host}`}
        stepTestId="version-day"
        tipTestId="version-tip"
      />
      {/* Below the days, over the whole width: what to run is longer than the column of names. Last in the row, after when it was last seen. */}
      {(m.behind || run.length > 0) && (
        <div className="col-span-full space-y-1 pb-2 text-xs md:order-last md:pt-0.5">
          {m.behind && (
            <p data-testid="version-behind">
              <span className="font-medium text-fg">Behind:</span> <span className="text-muted">{m.behind}</span>
            </p>
          )}
          {run.length > 0 && (
            <p data-testid="version-run" className="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted">
              <span>Run there:</span>
              {run.map((command, i) => (
                <Fragment key={command}>
                  {i > 0 && <span>then</span>}
                  <span className="font-mono text-[0.92em] wrap-anywhere text-fg">{command}</span>
                </Fragment>
              ))}
              <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" aria-label={`Copy what to run for ${name}`} onClick={() => void copy()}>
                Copy
              </Button>
            </p>
          )}
        </div>
      )}
    </div>
  );
}
