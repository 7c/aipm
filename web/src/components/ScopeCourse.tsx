import { useState, type KeyboardEvent, type PointerEvent } from "react";
import type { Schemas } from "../api/client";
import { dayAt, hasCourse, plot, weekWords } from "../lib/scope";
import { Fold } from "./kit";

type Day = Schemas["ScopeDay"];

const WIDTH = 640;
const HEIGHT = 120;
const date = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });

/** A short piece of a line, drawn as the line it stands for. */
function Key({ of }: { of: "planned" | "done" }) {
  return <span aria-hidden className={of === "done" ? "inline-block h-[3px] w-4 rounded-full bg-accent align-middle" : "inline-block h-0.5 w-4 rounded-full bg-muted align-middle"} />;
}

/**
 * How many modules were planned and how many done, day by day: the space between the two lines is
 * what is left. Pointing at it, or the arrow keys, read off a day; at rest it says today.
 */
function Course({ days }: { days: Day[] }) {
  const last = days.length - 1;
  const [picked, setPicked] = useState<number | null>(null);
  const at = Math.min(picked ?? last, last);
  const day = days[at]!;
  const p = plot(days, WIDTH, HEIGHT);
  const max = Math.max(...days.map((d) => d.planned));
  const point = (e: PointerEvent<SVGSVGElement>) => {
    const box = e.currentTarget.getBoundingClientRect();
    if (box.width > 0) setPicked(dayAt(days, (e.clientX - box.left) / box.width));
  };
  const key = (e: KeyboardEvent) => {
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: last }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    setPicked(Math.min(last, Math.max(0, to)));
  };
  const when = at === last ? "Now" : date.format(new Date(day.at));
  const left = day.planned - day.done;
  return (
    <figure className="mt-2 max-w-2xl" data-testid="scope-course">
      <figcaption className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted tabular-nums" data-testid="scope-readout">
        <span className="min-w-12 font-medium text-fg">{when}</span>
        <span>
          <Key of="planned" /> <b className="font-semibold text-fg">{day.planned}</b> planned
        </span>
        <span>
          <Key of="done" /> <b className="font-semibold text-fg">{day.done}</b> done
        </span>
        <span>
          <b className="font-semibold text-fg">{left}</b> to do
        </span>
      </figcaption>
      <div className="mt-1.5 flex gap-2">
        <div aria-hidden className="flex flex-col justify-between text-right text-2xs text-muted tabular-nums">
          <span>{max}</span>
          <span>0</span>
        </div>
        <div
          role="slider"
          tabIndex={0}
          aria-label="Modules planned and done, by day"
          aria-valuemin={0}
          aria-valuemax={last}
          aria-valuenow={at}
          aria-valuetext={`${when}: ${day.planned} planned, ${day.done} done, ${left} to do`}
          data-testid="scope-plot"
          onKeyDown={key}
          onBlur={() => setPicked(null)}
          className="min-w-0 flex-1 rounded-sm"
        >
          <svg
            viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
            preserveAspectRatio="none"
            className="block h-28 w-full touch-pan-y"
            onPointerMove={point}
            onPointerDown={point}
            onPointerLeave={(e) => e.pointerType === "mouse" && setPicked(null)}
          >
            <line x1="0" x2={WIDTH} y1={p.y(max)} y2={p.y(max)} className="stroke-line" strokeWidth="1" vectorEffect="non-scaling-stroke" />
            <line x1="0" x2={WIDTH} y1={p.y(0)} y2={p.y(0)} className="stroke-line" strokeWidth="1" vectorEffect="non-scaling-stroke" />
            <path d={p.area} className="fill-accent opacity-10" />
            <path d={p.planned} fill="none" className="stroke-muted" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
            <path d={p.done} fill="none" className="stroke-accent" strokeWidth="3" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
            {picked !== null && <line x1={p.x[at]} x2={p.x[at]} y1="0" y2={HEIGHT} className="stroke-fg" strokeWidth="1" vectorEffect="non-scaling-stroke" data-testid="scope-hair" />}
          </svg>
          <div aria-hidden className="mt-1 flex justify-between text-2xs text-muted">
            <span>{date.format(new Date(days[0]!.at))}</span>
            <span>now</span>
          </div>
        </div>
      </div>
    </figure>
  );
}

/** How much came into the project's plans against how much got done: the last 7 days in words, all of it as two lines. */
export function ScopeCourse({ week, days }: { week?: Schemas["WorkFlow"]; days?: Day[] }) {
  const words = weekWords(week);
  const text = words ? `Last 7 days in this project: ${words}` : "Planned and done in this project";
  if (!hasCourse(days))
    return words ? (
      <p className="mt-1.5 text-xs text-muted" data-testid="scope-week">
        {text}
      </p>
    ) : null;
  return (
    <Fold className="mt-1.5" triggerClassName="max-md:min-h-11" testId="scope-week" summary={text}>
      <Course days={days} />
    </Fold>
  );
}
