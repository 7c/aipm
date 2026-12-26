import { useNavigate } from "react-router-dom";
import type { RuleFromElsewhere } from "../pages/Rules";
import { Button } from "./ui";

/** Takes words the human said to one agent to the form for a house rule, so that every agent hears them. */
export function MakeRule({ title, text }: { title: string; text: string }) {
  const navigate = useNavigate();
  return (
    <Button
      small
      kind="ghost"
      data-testid="make-rule"
      className="clear:-ml-2.5 max-md:min-h-11 max-md:px-3.5 clear:max-md:-ml-3.5"
      onClick={() => navigate("/rules", { state: { rule: { title, text } } satisfies RuleFromElsewhere })}
    >
      Make this a house rule
    </Button>
  );
}
