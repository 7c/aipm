import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { cx } from "../lib/cx";

/** The colour of a step, from nothing to the most. */
export const LEVEL = ["bg-(--heat-0)", "bg-(--heat-1)", "bg-(--heat-2)", "bg-(--heat-3)", "bg-(--heat-4)"];
/** Name, steps, sum. On a phone the steps have a line of their own. */
export const COLUMNS = "grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_4.5rem] md:items-center";
export const STEPS = "grid auto-cols-fr grid-flow-col gap-[2px]";

/**
 * One row of steps of equal length in time. The whole of it takes the pointer, the finger and the
 * arrow keys, as one step is too small to hit on a phone; what the step under them stands for is
 * said above it.
 */
export function StepStrip({
  count,
  level,
  words,
  label,
  testId,
  stepTestId,
  tipTestId,
}: {
  count: number;
  /** How strong the colour of a step is, 0 to 4. */
  level: (step: number) => number;
  /** What a step stands for, and when it was. */
  words: (step: number) => { what: string; when: string };
  /** What the row is, for who cannot see it. */
  label: string;
  testId: string;
  stepTestId: string;
  tipTestId: string;
}) {
  const last = count - 1;
  const [at, setAt] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const open = at !== null;
  useEffect(() => {
    if (!open) return;
    const elsewhere = (e: Event) => {
      if (!box.current?.contains(e.target as Node)) setAt(null);
    };
    document.addEventListener("pointerdown", elsewhere);
    return () => document.removeEventListener("pointerdown", elsewhere);
  }, [open]);

  const point = (e: PointerEvent<HTMLElement>) => {
    const { left, width } = e.currentTarget.getBoundingClientRect();
    const i = Math.floor(((e.clientX - left) / width) * count);
    setAt(Math.min(last, Math.max(0, i)));
  };
  const keys = (e: KeyboardEvent<HTMLElement>) => {
    if (e.key === "Escape") return setAt(null);
    const by = { ArrowLeft: -1, ArrowDown: -1, ArrowRight: 1, ArrowUp: 1, Home: -Infinity, End: Infinity }[e.key];
    if (by === undefined) return;
    e.preventDefault();
    setAt((was) => Math.min(last, Math.max(0, (was ?? last) + by)));
  };

  const value = words(Math.min(at ?? last, last));
  const middle = at === null ? 0 : ((at + 0.5) / count) * 100;
  return (
    <div
      ref={box}
      role="slider"
      tabIndex={0}
      aria-label={label}
      aria-valuemin={1}
      aria-valuemax={count}
      aria-valuenow={(at ?? last) + 1}
      aria-valuetext={`${value.when}: ${value.what}`}
      data-testid={testId}
      onPointerDown={point}
      onPointerMove={point}
      // A finger is gone after every tap; what it asked for stays.
      onPointerLeave={(e) => e.pointerType !== "touch" && setAt(null)}
      onPointerCancel={() => setAt(null)}
      onFocus={() => setAt((was) => was ?? last)}
      onBlur={() => setAt(null)}
      onKeyDown={keys}
      className="relative col-span-full cursor-default touch-pan-y rounded-sm max-md:pb-3 md:col-span-1 md:py-1"
    >
      <div className={STEPS}>
        {Array.from({ length: count }, (_, i) => {
          const strength = level(i);
          return <span key={i} data-testid={stepTestId} data-level={strength} className={cx("h-8 rounded-[3px] md:h-6", LEVEL[strength], i === at && "outline-2 outline-fg")} />;
        })}
      </div>
      {at !== null && (
        // Moved to the left by the same share, so that it stays within the row at both ends.
        <div
          data-testid={tipTestId}
          className="popup pointer-events-none absolute bottom-full z-20 mb-0.5 w-max max-w-full px-2.5 py-1.5 text-xs"
          style={{ left: `${middle}%`, transform: `translateX(-${middle}%)` }}
        >
          <b className="font-semibold">{value.what}</b>
          <span className="block text-muted">{value.when}</span>
        </div>
      )}
    </div>
  );
}

/** The marks of time above the steps; the last one is "now". */
export function StepMarks({ marks, steps }: { marks: { step: number; label: string }[]; steps: number }) {
  return (
    <div className="relative h-5 text-2xs text-muted">
      {/* A mark right before "now" would run into it. */}
      {marks
        .filter((m) => m.step < steps - 3)
        .map((m) => (
          <span key={m.step} className="absolute whitespace-nowrap" style={{ left: `${(m.step / steps) * 100}%` }}>
            {m.label}
          </span>
        ))}
      <span className="absolute right-0">now</span>
    </div>
  );
}
