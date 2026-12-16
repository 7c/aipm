import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { errorMessage, type AipmEvent } from "../api/client";
import { EVENTS_PAGE, fetchOlderEvents, keys, useEvents } from "../api/queries";
import { Button, Empty, ErrorNote, Loading, Panel } from "../components/ui";
import { sessionIdLabel } from "../lib/status";
import { fmtClock, fmtDay } from "../lib/time";
import { useProjectContext } from "./ProjectLayout";

/** Newest first, split into days. */
export function groupByDay(events: AipmEvent[]): Array<{ day: string; events: AipmEvent[] }> {
  const groups: Array<{ day: string; events: AipmEvent[] }> = [];
  for (const ev of events) {
    const day = new Date(ev.ts).toDateString();
    const last = groups[groups.length - 1];
    if (last && last.day === day) last.events.push(ev);
    else groups.push({ day, events: [ev] });
  }
  return groups;
}

/** The project's event log. New events arrive at the top through the live stream. */
export function Activity() {
  const { handle } = useProjectContext();
  const qc = useQueryClient();
  const events = useEvents(handle);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [exhausted, setExhausted] = useState(false);
  const [olderError, setOlderError] = useState<unknown>(null);

  if (events.isPending) return <Loading />;
  if (events.isError) return <ErrorNote>{errorMessage(events.error)}</ErrorNote>;

  const list = events.data;
  if (list.length === 0) {
    return (
      <Empty title="No activity yet" doodle="sleep">
        Everything agents report for this project is logged here as it happens: plans, status changes, decisions,
        deliveries and session starts.
      </Empty>
    );
  }

  const loadOlder = async () => {
    const oldest = list[list.length - 1];
    if (!oldest) return;
    setLoadingOlder(true);
    setOlderError(null);
    try {
      const older = await fetchOlderEvents(handle, oldest.seq);
      qc.setQueryData<AipmEvent[]>(keys.events(handle), (old) => {
        const seen = new Set((old ?? []).map((e) => e.seq));
        return [...(old ?? []), ...older.filter((e) => !seen.has(e.seq))];
      });
      if (older.length < EVENTS_PAGE) setExhausted(true);
    } catch (err) {
      setOlderError(err);
    } finally {
      setLoadingOlder(false);
    }
  };

  const mayHaveMore = !exhausted && list.length >= EVENTS_PAGE;

  return (
    <div className="space-y-5" data-testid="activity">
      {groupByDay(list).map((group) => (
        <section key={group.day} aria-label={fmtDay(group.events[0]!.ts)}>
          <h2 className="mb-2 text-sm font-semibold text-muted">{fmtDay(group.events[0]!.ts)}</h2>
          <Panel className="divide-y-2 divide-dashed divide-line">
            {group.events.map((ev) => (
              <div
                key={ev.seq}
                data-testid="activity-row"
                data-seq={ev.seq}
                data-type={ev.type}
                className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3 gap-y-0.5 px-3 py-1.5 text-sm sm:grid-cols-[auto_minmax(0,1fr)_auto]"
              >
                <time dateTime={ev.ts} className="font-mono text-xs text-muted tabular-nums">
                  {fmtClock(ev.ts)}
                </time>
                <span className="min-w-0">{ev.summary}</span>
                <span className="col-start-2 text-xs text-muted sm:col-start-3 sm:text-right">
                  {sessionIdLabel(ev.actor) || ev.actor}
                </span>
              </div>
            ))}
          </Panel>
        </section>
      ))}
      {olderError !== null && <ErrorNote>{errorMessage(olderError)}</ErrorNote>}
      {mayHaveMore && (
        <div className="text-center">
          <Button onClick={() => void loadOlder()} disabled={loadingOlder} data-testid="activity-older">
            {loadingOlder ? "Loading…" : "Load older activity"}
          </Button>
        </div>
      )}
    </div>
  );
}
