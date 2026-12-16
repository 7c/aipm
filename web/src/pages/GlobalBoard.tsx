import { useMemo } from "react";
import { errorMessage } from "../api/client";
import { useBoard } from "../api/queries";
import { BoardColumns, cardsForPlan, type BoardCard } from "../components/BoardColumns";
import { Empty, ErrorNote, Loading, SectionTitle } from "../components/ui";

/** Every project's current plan on one board, loaded in one request. */
export function GlobalBoard() {
  const board = useBoard();

  const cards = useMemo<BoardCard[]>(
    () =>
      (board.data?.projects ?? []).flatMap(({ project, plan, decisions }) =>
        cardsForPlan(plan, decisions, { handle: project.handle, name: project.name, theme: project.theme }),
      ),
    [board.data],
  );

  if (board.isPending) return <Loading />;
  if (board.isError) return <ErrorNote>{errorMessage(board.error)}</ErrorNote>;

  return (
    <div data-testid="global-board">
      <SectionTitle count={cards.length}>Board</SectionTitle>
      <p className="-mt-1 mb-3 text-xs text-muted">
        The modules of each project's current plan. Agents move the cards as they work.
      </p>
      {board.data.projects.length === 0 ? (
        <Empty title="No plans to show" doodle="plan">
          The board fills up once an agent uploads a plan for a project. Each module of the plan becomes a card.
        </Empty>
      ) : (
        <BoardColumns cards={cards} />
      )}
    </div>
  );
}
