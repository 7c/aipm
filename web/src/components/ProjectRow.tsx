import type { CSSProperties } from "react";
import { Link } from "react-router-dom";
import type { Project, RoundStop } from "../api/client";
import { weekWords } from "../lib/scope";
import { ATTENTION, PLAN_STATUS } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago, Since } from "../lib/time";
import { AgentFace, moodOfAttention } from "./Bot";
import { SessionChip } from "./SessionChip";
import { Pill, ProgressBar, quiet, Ref, StackChips, Titled } from "./ui";

/** How many of one thing, as words. */
function many(n: number, one: string, more = `${one}s`): string {
  return `${n} ${n === 1 ? one : more}`;
}

/** A project: one row, so that a long list can be read down its columns. */
export function ProjectRow({ project, waiting = [], asks = 0 }: { project: Project; waiting?: RoundStop[]; asks?: number }) {
  const meta = ATTENTION[project.attention];
  const plan = project.active_plan;
  const week = weekWords(project.week);
  const live = project.sessions.filter((s) => s.state !== "ended");
  const plans = project.plan_count ?? 0;
  const answered = waiting.filter((w) => w.kind === "todo_answered").length;
  const items = waiting.length - answered;
  return (
    <Link
      to={`/p/${project.handle}`}
      data-testid={`project-${project.handle}`}
      data-attention={project.attention}
      data-theme-name={project.theme ?? undefined}
      style={themeScope(project.theme) as CSSProperties}
      className="grid min-w-0 gap-x-6 gap-y-2 px-3 py-3 text-sm hover:bg-panel2 md:grid-cols-2 xl:grid-cols-[minmax(0,1.1fr)_minmax(0,1.3fr)_minmax(0,1.3fr)_12rem]"
    >
      <span className="flex min-w-0 items-start gap-2.5">
        <AgentFace mood={moodOfAttention(project.attention)} size={26} still={project.attention !== "working"} title={`Agent ${meta.label}`} />
        <span className="min-w-0 flex-1 space-y-1">
          <span className="flex min-w-0 items-baseline gap-2">
            {/* The colour of the project's own theme, as its page has it. */}
            {project.theme && <span aria-hidden className="size-2.5 shrink-0 self-center rounded-[2px] bg-mark" />}
            <span className="min-w-0 font-semibold break-words" title={project.location}>
              {project.name}
            </span>
            <Ref className="shrink-0">{project.handle}</Ref>
          </span>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            {/* That there is no plan is said beside it. */}
            {project.attention !== "empty" && (
              <Pill tone={meta.tone} pulse={meta.pulse} flush={quiet(meta.tone)} data-testid="attention-pill" data-attention={project.attention}>
                {meta.label}
              </Pill>
            )}
            <StackChips stacks={project.stacks} />
          </span>
        </span>
      </span>

      <span className="min-w-0 space-y-1.5 max-md:pl-9">
        {plan ? (
          <>
            <span className="block">
              <Titled title={plan.title} code={plan.code} />
              {plan.status !== "active" && <span className="text-xs text-muted"> ({PLAN_STATUS[plan.status].label})</span>}
            </span>
            <span className="flex max-w-72 items-center gap-2">
              <ProgressBar done={plan.progress.done} total={plan.progress.total} />
              <span className="shrink-0 text-xs text-muted tabular-nums">
                {plan.progress.done}/{plan.progress.total} modules
              </span>
            </span>
            {week && (
              <span className="block text-xs text-muted" data-testid="week-line">
                Last 7 days: {week}
              </span>
            )}
          </>
        ) : (
          <span className="text-muted">
            {plans > 0 ? `No current plan: ${plans === 1 ? "its plan is" : `its ${plans} plans are`} archived or abandoned.` : "No plan uploaded yet."}
          </span>
        )}
      </span>

      <span className="min-w-0 space-y-1 max-xl:pl-9">
        {project.open_decisions > 0 && (
          <span className="block font-semibold text-warn" data-testid="open-decisions-line">
            {many(project.open_decisions, "decision")} waiting on you
            {project.waiting_since && (
              <>
                {" "}
                for <Since iso={project.waiting_since} />
              </>
            )}
          </span>
        )}
        {waiting.length > 0 && (
          <span className="block font-semibold text-warn" data-testid="waiting-line">
            {[
              items > 0 && `${many(items, "module or phase waits", "modules or phases wait")} on you`,
              answered > 0 && `${many(answered, "todo")} answered for you`,
            ]
              .filter(Boolean)
              .join(", ")}
          </span>
        )}
        {asks > 0 && (
          <span className="block font-semibold text-warn" data-testid="vault-line">
            {many(asks, "request for access waits", "requests for access wait")} on you
          </span>
        )}
        {project.now && (
          <span className="line-clamp-2" data-testid="now-line">
            <span className="text-muted">Now: </span>
            {project.now}
          </span>
        )}
        <span className="flex flex-wrap gap-x-3 text-xs text-muted">
          {(project.todos_human ?? 0) > 0 && <span data-testid="card-todos">{many(project.todos_human ?? 0, "todo")} for you</span>}
          {(project.up_next ?? 0) > 0 && <span data-testid="card-up-next">{project.up_next} lined up next</span>}
        </span>
      </span>

      <span className="flex min-w-0 flex-col gap-1 text-xs text-muted max-xl:flex-row max-xl:flex-wrap max-xl:gap-x-3 max-md:pl-9">
        {live.map((s) => (
          <SessionChip key={s.id} session={s} />
        ))}
        {project.last_activity_at && (
          <span>
            updated <Ago iso={project.last_activity_at} />
          </span>
        )}
      </span>
    </Link>
  );
}
