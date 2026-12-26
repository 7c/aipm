import { useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { errorMessage, type Session, type SendoffProject } from "../api/client";
import { useQueueActions, useWakeSession } from "../api/queries";
import { cx } from "../lib/cx";
import { OUTLOOK, previewWords, stopsWithoutYou } from "../lib/sendoff";
import { agentLabel } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Since } from "../lib/time";
import { DecisionCard } from "./DecisionCard";
import { confirmWake, toast } from "./kit";
import { Button, ErrorNote, Pill, Ref } from "./ui";

/** A chunky checkbox with a 44 px tap target, drawn as a sticker. */
export function Tick({
  checked,
  onChange,
  label,
  testId,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  testId?: string;
}) {
  return (
    <Checkbox
      checked={checked}
      onCheckedChange={(next) => onChange(next === true)}
      aria-label={label}
      data-testid={testId}
      className="group grid size-11 shrink-0 cursor-pointer place-items-center rounded-xl focus-visible:outline-3 focus-visible:outline-offset-1 focus-visible:outline-accent"
    >
      <span
        aria-hidden
        className="grid size-7 place-items-center rounded-lg edge-thick border-ink bg-panel lift transition-transform group-active:translate-x-px group-active:translate-y-px group-data-checked:bg-ok-fill"
      >
        <CheckboxIndicator className="text-onfill">
          <svg viewBox="0 0 16 16" className="size-4" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
            <path d="M3 8.5 6.5 12 13 4.5" />
          </svg>
        </CheckboxIndicator>
      </span>
    </Checkbox>
  );
}

const FIX_BUTTON = "max-md:min-h-11 max-md:px-3.5 max-sm:w-full";

function ResumeFix({ handle }: { handle: string }) {
  const { pause } = useQueueActions(handle);
  return (
    <>
      <Button small kind="primary" data-testid="sendoff-resume" className={FIX_BUTTON} disabled={pause.isPending} onClick={() => pause.mutate(false)}>
        {pause.isPending ? "Resuming…" : "Resume Up next"}
      </Button>
      {pause.isError && <ErrorNote>{errorMessage(pause.error)}</ErrorNote>}
    </>
  );
}

function WakeFix({ session }: { session: Session }) {
  const wake = useWakeSession();
  const name = agentLabel(session.agent);
  const onWake = async () => {
    if (!(await confirmWake(name))) return;
    wake.mutate(session.id, {
      onSuccess: () => toast.success(`${name} is waking up`, { description: "It reads its messages, then carries on with the plan." }),
      onError: (err) => toast.error("Could not wake the agent", { description: errorMessage(err) }),
    });
  };
  return (
    <Button small kind="primary" data-testid="sendoff-wake" className={FIX_BUTTON} disabled={wake.isPending} onClick={() => void onWake()}>
      {wake.isPending ? "Waking…" : `Wake ${name}`}
    </Button>
  );
}

interface RowProps {
  row: SendoffProject;
  ticked: boolean;
  onTick: (ticked: boolean) => void;
}

function Fix({ row, ticked, onTick, answering, onAnswer }: RowProps & { answering: boolean; onAnswer: () => void }) {
  switch (OUTLOOK[row.outlook].fix) {
    case "answer":
      return row.decision ? (
        <Button small kind="answer" data-testid="sendoff-answer" aria-expanded={answering} className={FIX_BUTTON} onClick={onAnswer}>
          {answering ? "Hide the question" : "Answer it here"}
        </Button>
      ) : null;
    case "terminal":
      return (
        <p data-testid="sendoff-terminal" className="text-xs text-muted">
          This can only be answered at its terminal.
        </p>
      );
    case "resume":
      return <ResumeFix handle={row.handle} />;
    case "wake":
      return row.session ? <WakeFix session={row.session} /> : null;
    case "tick":
      return ticked ? null : (
        <Button small data-testid="sendoff-tick-fix" className={FIX_BUTTON} onClick={() => onTick(true)}>
          Give it something to do
        </Button>
      );
    case "none":
      return null;
  }
}

/** One project's row: what happens to its agent as of now, since when, and its one fix. */
export function SendoffRow({ row, ticked, onTick }: RowProps) {
  const [answering, setAnswering] = useState(false);
  const meta = OUTLOOK[row.outlook];
  const muted = row.outlook === "finished";
  return (
    <li
      data-testid="sendoff-row"
      data-project={row.handle}
      data-outlook={row.outlook}
      data-ticked={ticked ? "true" : undefined}
      data-muted={muted ? "true" : undefined}
      data-theme-name={row.theme ?? undefined}
      style={themeScope(row.theme) as CSSProperties}
      className={cx(
        "rounded-2xl bg-panel py-2 pr-3 pl-1.5 sm:pr-3.5",
        meta.tone === "warn" ? "sticker-warn" : "sticker",
        muted && "opacity-70",
        ticked && "outline-3 outline-offset-2 outline-ok",
      )}
    >
      <div className="flex items-start gap-1.5">
        <Tick checked={ticked} onChange={onTick} label={`Line the instruction up in ${row.name}`} />
        <div className="min-w-0 flex-1 space-y-1.5 pt-2">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Link
              to={`/p/${row.handle}`}
              className="inline-flex min-w-0 items-baseline gap-1.5 font-display font-semibold hover:underline max-md:min-h-11 max-md:items-center"
            >
              <span className="truncate">{row.name}</span>
              <Ref>{row.handle}</Ref>
            </Link>
            <Pill tone={meta.tone} data-testid="sendoff-outlook">
              {meta.label}
            </Pill>
            {row.since && (
              <span className="ml-auto text-xs text-muted tabular-nums">
                for <Since iso={row.since} />
              </span>
            )}
          </div>
          <p data-testid="sendoff-line" className={cx("text-sm break-words", stopsWithoutYou(row.outlook) ? "text-fg" : "text-muted")}>
            {row.line}
          </p>
          {ticked && (
            <p data-testid="sendoff-preview" className="font-display text-xs font-semibold text-ok">
              {previewWords(row.next)}
            </p>
          )}
          <Fix row={row} ticked={ticked} onTick={onTick} answering={answering} onAnswer={() => setAnswering((a) => !a)} />
        </div>
      </div>
      {answering && row.decision && (
        <div className="mt-3 pl-1.5 clear:[&_.bubble]:border-0 clear:[&_.bubble]:bg-transparent">
          <DecisionCard decision={row.decision} theme={row.theme} />
        </div>
      )}
    </li>
  );
}
