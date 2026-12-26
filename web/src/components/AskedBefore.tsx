import { Link } from "react-router-dom";
import type { Decision } from "../api/client";
import { sameAnswer } from "../lib/askedBefore";
import { fmtDateTime } from "../lib/time";
import { Button, Ref, TAP } from "./ui";

/** An agent asks what the human answered before: what they said, and one press to say it again. */
export function AskedBefore({ decision, label, onSame }: { decision: Decision; label: string; onSame: (answer: { option?: string; text: string }) => void }) {
  const b = decision.asked_before;
  if (!b) return null;
  const same = sameAnswer(decision);
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm" data-testid="asked-before">
      <p className="min-w-0 break-words">
        <span className="text-muted">
          You answered this before (
          <Link to={`/p/${decision.project_handle}/decisions?d=${b.code}`} title={b.question} className={`hover:underline ${TAP}`}>
            <Ref strong>{b.code}</Ref>
          </Link>
          , {fmtDateTime(b.answered_at)}):
        </span>{" "}
        {b.answer}
      </p>
      {same && (
        <Button small data-testid="same-answer" className="shrink-0 max-md:min-h-11 max-md:px-3.5" onClick={() => onSame(same)}>
          {label}
        </Button>
      )}
    </div>
  );
}
