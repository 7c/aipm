/**
 * A quiet line on a todo or question of an agent that is from before the format and not in it.
 * It is the agent's to shorten, not the human's to do: never amber.
 */
export function OffFormat({ kind, problems, testId }: { kind: "todo" | "question"; problems?: string[]; testId: string }) {
  if (!problems?.length) return null;
  // A todo for the human that does not say why is the commonest of them, and reads differently:
  // nothing is too long there, something is missing.
  const noWhy = kind === "todo" && problems.some(saysNoWhy);
  const words =
    kind !== "todo"
      ? "Not in the format for questions yet. Its agent is asked to revise it."
      : !noWhy
        ? "Not in the format for todos yet. Its agent is asked to shorten it."
        : problems.every(saysNoWhy)
          ? "Does not say why yet. Its agent is asked to add that."
          : "Does not say why yet, and is not in the format for todos. Its agent is asked to put it right.";
  return (
    <p className="text-xs text-muted" data-testid={testId} title={problems.map(measured).join("\n")}>
      {words}
    </p>
  );
}

const saysNoWhy = (problem: string) => problem.startsWith("the notes do not say why") || problem.startsWith("the why has ");

/** What it does not meet, without the advice that is meant for the agent: "the notes have 2,039 characters (at most 1,200)". */
function measured(problem: string): string {
  if (problem.startsWith("the notes do not say why")) return "the notes do not say why";
  const at = problem.indexOf("): ");
  return at < 0 ? problem : problem.slice(0, at + 1);
}
