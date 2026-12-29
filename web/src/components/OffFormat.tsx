/**
 * A quiet line on a todo or question of an agent that is from before the format and not in it.
 * It is the agent's to shorten, not the human's to do: never amber.
 */
export function OffFormat({ kind, problems, testId }: { kind: "todo" | "question"; problems?: string[]; testId: string }) {
  if (!problems?.length) return null;
  return (
    <p className="text-xs text-muted" data-testid={testId} title={problems.map(measured).join("\n")}>
      {kind === "todo" ? "Not in the format for todos yet. Its agent is asked to shorten it." : "Not in the format for questions yet. Its agent is asked to revise it."}
    </p>
  );
}

/** What it does not meet, without the advice that is meant for the agent: "the notes have 2,039 characters (at most 1,200)". */
function measured(problem: string): string {
  const at = problem.indexOf("): ");
  return at < 0 ? problem : problem.slice(0, at + 1);
}
