import { useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import type { Decision } from "../api/client";
import { byTime } from "../lib/time";
import { DecisionCard, sentBackForRevision } from "../components/DecisionCard";
import { Code, Empty, SectionTitle } from "../components/ui";
import { useProjectContext } from "./ProjectLayout";

function closedAt(d: Decision): string {
  return d.answered_at ?? d.dismissed_at ?? d.created_at;
}

/** Open decisions first (oldest waiting longest), then the history with delivery trails. */
export function Decisions() {
  const { detail } = useProjectContext();
  const [params] = useSearchParams();
  const focus = params.get("d")?.toUpperCase() ?? null;

  const messages = useMemo(() => new Map(detail.messages.map((m) => [m.id, m])), [detail.messages]);
  const planCode = (d: Decision) => detail.plans.find((p) => p.id === d.plan_id)?.code;

  // What was sent back for a revision is open, and the agent has it: it stands apart from what waits on the human.
  const open = useMemo(
    () => detail.decisions.filter((d) => d.status === "open" && !sentBackForRevision(d)).sort((a, b) => byTime(a.created_at, b.created_at)),
    [detail.decisions],
  );
  const revising = useMemo(
    () => detail.decisions.filter(sentBackForRevision).sort((a, b) => byTime(a.created_at, b.created_at)),
    [detail.decisions],
  );
  const past = useMemo(
    () =>
      detail.decisions
        .filter((d) => d.status !== "open")
        .sort((a, b) => closedAt(b).localeCompare(closedAt(a))),
    [detail.decisions],
  );

  const openIds = [...open, ...revising].map((d) => d.id);

  if (detail.decisions.length === 0) {
    return (
      <Empty title="No decisions yet" doodle="clear">
        When the agent needs you to choose, it raises a decision with the <Code>decision_ask</Code> tool. It shows up
        here and on the home screen, and your answer is pushed back into the agent's session.
      </Empty>
    );
  }

  const card = (d: Decision) => (
    <DecisionCard
      key={d.id}
      decision={d}
      planCode={planCode(d)}
      openInProject={openIds}
      message={d.delivery ? messages.get(d.delivery.message_id) : undefined}
      focused={focus !== null && d.code.toUpperCase() === focus}
    />
  );

  return (
    <div className="space-y-7" data-testid="decisions-page">
      <section aria-label="Open decisions" data-testid="decisions-open">
        <SectionTitle tone={open.length > 0 ? "warn" : undefined} count={open.length}>
          Waiting on you
        </SectionTitle>
        {open.length === 0 ? (
          <p className="text-sm text-muted">Nothing is waiting on you in this project.</p>
        ) : (
          <div className="space-y-4">{open.map(card)}</div>
        )}
      </section>
      {revising.length > 0 && (
        <section aria-label="Decisions sent back for a revision" data-testid="decisions-revising">
          <SectionTitle count={revising.length}>With the agent for a revision</SectionTitle>
          <div className="space-y-4">{revising.map(card)}</div>
        </section>
      )}
      {past.length > 0 && (
        <section aria-label="Past decisions" data-testid="decisions-past">
          <SectionTitle count={past.length}>Answered and closed</SectionTitle>
          <div className="space-y-4">{past.map(card)}</div>
        </section>
      )}
    </div>
  );
}
