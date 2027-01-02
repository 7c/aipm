import { SegmentedControl, SegmentedControlItem } from "@ui-sdk/react/segmented-control";
import { memo, useMemo, type CSSProperties } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { errorMessage, type Schemas, type Session } from "../api/client";
import { useHeatmap } from "../api/queries";
import { AgentFace, moodOfSession } from "../components/Bot";
import { HeatViews } from "../components/HeatViews";
import { Fold } from "../components/kit";
import { COLUMNS, LEVEL, StepMarks, StepStrip } from "../components/StepStrip";
import { Empty, ErrorNote, Loading, Ref } from "../components/ui";
import { cx } from "../lib/cx";
import { edgesBefore, heatLevel, heatRange, hoursWords, limitWords, RANGES, stepWords, ticks, untilFor, workedWords, type HeatRange } from "../lib/heat";
import { agentLabel, SESSION_STATE } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago, useAnswerTime, useNow } from "../lib/time";

type HeatmapProject = Schemas["HeatmapProject"];
type Heat = Schemas["Heat"];

const FACES = 4;

const count = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

/** When agents were at work in each project, and who is at work now. */
export function Heatmap() {
  const [params, setParams] = useSearchParams();
  const range = heatRange(params.get("range"));
  // The clock ticks every second, the steps end once an hour: below here nothing is drawn again for it.
  const until = untilFor(range, useNow()).toISOString();
  const choose = (next: string) =>
    setParams(
      (was) => {
        const out = new URLSearchParams(was);
        if (next === RANGES[0]!.value) out.delete("range");
        else out.set("range", next);
        return out;
      },
      { replace: true },
    );
  return (
    <div data-testid="heatmap">
      <div className="mb-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <h1 className="text-2xl font-bold">Heatmap</h1>
        <SegmentedControl value={range.value} onValueChange={(next) => choose(String(next))} aria-label="How far back" data-testid="heat-range" className="-mx-1 flex gap-1.5 px-1">
          {RANGES.map((r) => (
            <SegmentedControlItem
              key={r.value}
              value={r.value}
              data-testid={`heat-range-${r.value}`}
              data-active={range === r ? "true" : undefined}
              className={cx(
                "inline-flex shrink-0 items-center rounded-lg px-2.5 py-1 text-xs font-medium whitespace-nowrap max-md:min-h-11 max-md:px-3.5",
                range === r ? "bg-accent-soft text-accent" : "text-muted hover:bg-neutral-fill hover:text-fg",
              )}
            >
              {r.label}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      </div>
      <HeatViews />
      <Rows range={range} until={until} />
    </div>
  );
}

const Rows = memo(function Rows({ range, until }: { range: HeatRange; until: string }) {
  // The steps of this browser's calendar, which the server cannot know: a day here may have 23 or 25 hours.
  const asked = useMemo(() => edgesBefore(range, new Date(until)).map((e) => e.toISOString()), [range, until]);
  const map = useHeatmap(range.stepMinutes, asked);
  const data = map.data;
  // Each step is named by what was counted: what is shown may still be the answer to the question before.
  const edges = useMemo(() => (data?.edges ?? asked).map((e) => new Date(e)), [data?.edges, asked]);
  const asOf = useAnswerTime(map);

  if (map.isPending) return <Loading />;
  if (!data) return <ErrorNote>{errorMessage(map.error)}</ErrorNote>;
  if (data.projects.length === 0) {
    return (
      <Empty title="No projects yet" doodle="plan">
        Once an agent works in a project, its hours show up here.
      </Empty>
    );
  }

  const strip = { range, edges, asOf };
  const shown = data.projects.filter((p) => p.heat.total_minutes > 0 || p.sessions.length > 0);
  const rest = data.projects.filter((p) => !shown.includes(p));
  const working = data.projects.map((p) => p.sessions.filter((s) => s.state === "working").length).filter((n) => n > 0);
  const agents = working.reduce((a, b) => a + b, 0);
  return (
    <>
      <p className="mb-5 text-sm text-muted" data-testid="heat-now">
        {agents > 0 ? (
          <>
            <b className="font-semibold text-fg">{count(agents, "agent")} at work</b> in {count(working.length, "project")} now
          </>
        ) : (
          "No agent is at work now"
        )}
      </p>
      <Legend range={range} />
      <div className={cx(COLUMNS, "max-md:block")} aria-hidden>
        <span className="max-md:hidden" />
        <StepMarks marks={ticks(range, edges)} steps={edges.length - 1} />
      </div>
      <div className="divide-y divide-line border-y border-line">
        <div className={cx(COLUMNS, "max-md:pt-3 md:py-2")} data-testid="heat-row-all">
          <span className="text-sm font-semibold max-md:pb-1">All projects</span>
          <Total heat={data.together} />
          <Strip {...strip} name="All projects" id="all" heat={data.together} />
        </div>
        {shown.map((p) => (
          <ProjectLine key={p.id} project={p}>
            <Strip {...strip} name={p.name} id={p.handle} heat={p.heat} />
          </ProjectLine>
        ))}
      </div>
      {rest.length > 0 && (
        <Fold className="mt-4" triggerClassName="max-md:min-h-11" testId="heat-rest" summary={`${count(rest.length, "project")} without work ${range.inWords.toLowerCase()}`}>
          <ul className="mt-1 grid gap-x-6 text-sm sm:grid-cols-2 lg:grid-cols-3">
            {rest.map((p) => (
              <li key={p.id} className="flex min-w-0 items-baseline gap-2">
                <NameLink project={p} />
                <span className="ml-auto shrink-0 text-xs text-muted">{p.last_sign_at ? <Ago iso={p.last_sign_at} /> : "no agent yet"}</span>
              </li>
            ))}
          </ul>
        </Fold>
      )}
    </>
  );
});

function NameLink({ project }: { project: HeatmapProject }) {
  return (
    <Link to={`/p/${project.handle}`} className="flex min-w-0 items-center gap-2 py-1 hover:underline max-md:min-h-11 max-md:items-end">
      {project.theme && <span aria-hidden style={themeScope(project.theme) as CSSProperties} className="size-2.5 shrink-0 rounded-[2px] bg-mark max-md:mb-1.5" />}
      <span className="min-w-0 truncate font-semibold" title={project.name}>
        {project.name}
      </span>
      <Ref className="shrink-0">{project.handle}</Ref>
    </Link>
  );
}

function ProjectLine({ project, children }: { project: HeatmapProject; children: React.ReactNode }) {
  return (
    <div className={cx(COLUMNS, "text-sm md:py-1")} data-testid={`heat-row-${project.handle}`} data-presence={project.presence}>
      <span className="flex min-w-0 items-center gap-2 max-md:items-end">
        <NameLink project={project} />
        <Faces sessions={project.sessions} />
      </span>
      <Total heat={project.heat} />
      {children}
    </div>
  );
}

/** The agents that are there now, those at work first. */
function Faces({ sessions }: { sessions: Session[] }) {
  if (sessions.length === 0) return null;
  return (
    <span className="ml-auto flex shrink-0 items-center gap-0.5 max-md:mb-1" data-testid="heat-faces">
      {sessions.slice(0, FACES).map((s) => (
        <AgentFace key={s.id} mood={moodOfSession(s.state)} size={18} still={s.state !== "working"} title={`${agentLabel(s.agent)}: ${SESSION_STATE[s.state].label}`} />
      ))}
      {sessions.length > FACES && <span className="pl-0.5 text-xs text-muted tabular-nums">+{sessions.length - FACES}</span>}
    </span>
  );
}

function Total({ heat }: { heat: Heat }) {
  return (
    <span data-testid="heat-total" className="text-right text-xs text-muted tabular-nums max-md:self-end max-md:pb-1.5 md:order-last">
      {heat.total_minutes > 0 ? hoursWords(heat.total_minutes) : "–"}
    </span>
  );
}

const PER_STEP = { day: "an hour", week: "6 hours", month: "a day" };

function Legend({ range }: { range: HeatRange }) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted" data-testid="heat-legend">
      <span>Agents at work in {PER_STEP[range.value]}:</span>
      {limitWords(range).map((words, level) => (
        <span key={words} className="inline-flex items-center gap-1.5 whitespace-nowrap">
          <span aria-hidden className={cx("size-3 rounded-[3px]", LEVEL[level])} />
          {words}
        </span>
      ))}
    </div>
  );
}

/** One row of steps: when agents were at work there. Step i is from edges[i] up to edges[i + 1]. */
const Strip = memo(function Strip({ range, edges, asOf, name, id, heat }: { range: HeatRange; edges: Date[]; asOf: number; name: string; id: string; heat: Heat }) {
  const last = heat.minutes.length - 1;
  const start = (i: number) => edges[i] ?? edges.at(-1)!;
  const end = (i: number) => edges[i + 1] ?? edges.at(-1)!;
  return (
    <StepStrip
      count={heat.minutes.length}
      // The step that is going on is measured by the part of it that has passed.
      level={(i) => heatLevel(range, heat.minutes[i] ?? 0, i === last ? (asOf - start(i).getTime()) / Math.max(1, end(i).getTime() - start(i).getTime()) : 1)}
      words={(i) => ({ when: stepWords(range, start(i), end(i), asOf), what: workedWords(heat.minutes[i] ?? 0, heat.most[i] ?? 0) })}
      label={`${name}: when agents were at work`}
      testId={`heat-strip-${id}`}
      stepTestId="heat-step"
      tipTestId="heat-tip"
    />
  );
});
