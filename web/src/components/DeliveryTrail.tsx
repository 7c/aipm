import type { Schemas } from "../api/client";
import { cx } from "../lib/cx";
import { wentOn } from "../lib/unheeded";
import { mechanismLabel, sessionIdLabel } from "../lib/status";
import { fmtDateTime } from "../lib/time";
import { Fold } from "./kit";
import { UnheededActions } from "./Unheeded";

type Attempt = Schemas["DeliveryAttempt"];
type Status = Schemas["DeliveryStatus"];

interface Props {
  /** First step, for example "Answered" or "Sent". */
  startLabel: string;
  startAt?: string | null;
  status: Status;
  via?: string | null;
  session?: string | null;
  deliveredAt?: string | null;
  ackedAt?: string | null;
  /** What the agent said it did with it. */
  reply?: string | null;
  attempts?: Attempt[];
  /** The message, and how long the agent went on without acknowledging it. */
  message?: string;
  unheeded?: Schemas["Unheeded"];
}

function Step({
  state,
  label,
  at,
  step,
}: {
  state: "done" | "current" | "pending";
  label: string;
  at?: string | null;
  step: string;
}) {
  return (
    <li className="flex items-baseline gap-1.5" data-testid={`trail-${step}`} data-state={state}>
      <span
        aria-hidden
        className={cx(
          "inline-block size-2.5 shrink-0 rounded-full edge-thin border-ink",
          state === "done" && "bg-ok-fill",
          state === "current" && "breathe bg-warn-fill clear:bg-accent",
          state === "pending" && "border-dashed bg-transparent",
        )}
      />
      <span className={cx(state === "pending" ? "text-muted" : state === "current" ? "font-medium text-warn clear:text-fg" : "text-fg")}>
        {label}
      </span>
      {at && <span className="whitespace-nowrap text-muted tabular-nums">{fmtDateTime(at)}</span>}
    </li>
  );
}

/** "via idle wake to Claude 3f9a1c2e": how and where a message was delivered. */
export function deliveryPhrase(via?: string | null, session?: string | null): string {
  return [via && `via ${mechanismLabel(via)}`, session && `to ${sessionIdLabel(session)}`].filter(Boolean).join(" ");
}

/** What happened to a message after the human sent it: queued, delivered via which rung, acknowledged. */
export function DeliveryTrail({ startLabel, startAt, status, via, session, deliveredAt, ackedAt, reply, attempts, message, unheeded }: Props) {
  const delivered = status === "delivered" || status === "acked";
  const acked = status === "acked";
  const how = deliveryPhrase(via, session);
  return (
    <div className="text-xs" data-testid="delivery-trail" data-status={status}>
      <ol className="flex flex-col gap-1 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-4">
        <Step step="start" state="done" label={startLabel} at={startAt} />
        {delivered ? (
          <Step step="delivered" state="done" label={how ? `Delivered ${how}` : "Delivered"} at={deliveredAt} />
        ) : (
          <Step step="delivered" state="current" label="Queued, waiting for the agent's next checkpoint" />
        )}
        {acked ? (
          <Step step="acked" state="done" label="Acknowledged by the agent" at={ackedAt} />
        ) : (
          <Step step="acked" state="pending" label={unheeded ? `Not acknowledged, though it ${wentOn(unheeded)}` : "Not acknowledged yet"} />
        )}
      </ol>
      {unheeded && message && <UnheededActions id={message} className="mt-2" />}
      {reply && (
        <p className="mt-1.5 max-w-prose text-sm break-words" data-testid="trail-reply">
          <span className="text-muted">{session ? sessionIdLabel(session) : "The agent"}:</span> {reply}
        </p>
      )}
      {attempts && attempts.length > 0 && (
        <Fold
          className="mt-1"
          testId="trail-attempts"
          summary={`${attempts.length} delivery ${attempts.length === 1 ? "attempt" : "attempts"}`}
        >
          <ul className="mt-1 space-y-0.5 border-l-2 border-dashed border-line pl-3 clear:border-l-0 clear:pl-4.5">
            {attempts.map((a) => (
              <li key={`${a.at}-${a.mechanism}-${a.session ?? ""}`} className="flex flex-wrap gap-x-2 text-muted">
                <span className="tabular-nums">{fmtDateTime(a.at)}</span>
                <span className="text-fg">{mechanismLabel(a.mechanism)}</span>
                {a.session && <span>to {sessionIdLabel(a.session)}</span>}
                <span className={cx("font-medium", a.ok ? "text-ok" : "text-bad")}>{a.ok ? "ok" : "failed"}</span>
                {a.detail && <span>{a.detail}</span>}
              </li>
            ))}
          </ul>
        </Fold>
      )}
    </div>
  );
}
