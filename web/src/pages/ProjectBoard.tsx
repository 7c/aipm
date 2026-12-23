import { useMemo } from "react";
import { BoardColumns, cardsForPlan } from "../components/BoardColumns";
import { Code, Empty } from "../components/ui";
import { AllPlansArchived, PlanSwitcher, useProjectContext, useSelectedPlan } from "./ProjectLayout";

/** One plan's modules as cards. */
export function ProjectBoard() {
  const { detail } = useProjectContext();
  const plan = useSelectedPlan(detail);
  const cards = useMemo(
    () =>
      plan
        ? cardsForPlan(
            plan,
            detail.decisions.filter((d) => d.status === "open"),
          )
        : [],
    [plan, detail.decisions],
  );

  if (!plan) {
    if (detail.plans.length > 0) return <AllPlansArchived detail={detail} />;
    return (
      <Empty title="No plan yet" doodle="plan">
        Each module of a plan becomes a card here. The agent uploads a plan with the <Code>plan_submit</Code> tool.
      </Empty>
    );
  }

  return (
    <div data-testid="plan-board" data-plan={plan.code}>
      <PlanSwitcher detail={detail} selected={plan} />
      {cards.length === 0 ? (
        <Empty title="This plan has no modules yet" doodle="plan">
          Cards appear as soon as the agent adds modules to the plan.
        </Empty>
      ) : (
        <BoardColumns cards={cards} />
      )}
    </div>
  );
}
