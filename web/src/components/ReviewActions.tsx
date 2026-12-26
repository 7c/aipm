import { useEffect, useRef, useState } from "react";
import { errorMessage, type Item } from "../api/client";
import { useCreateNote, useReviewItem } from "../api/queries";
import { ITEM_STATUS } from "../lib/status";
import { toast } from "./kit";
import { Button, ErrorNote } from "./ui";

/**
 * Work that an agent put in review, on its row of the roadmap: accept it, or send it back and say
 * why. When the agent goes on with it while the human writes, the words stay (`onWriting` says that
 * there are any) and go as a note about the item.
 */
export function ReviewActions({ item, handle, planCode, onWriting }: { item: Item; handle: string; planCode: string; onWriting: (writing: boolean) => void }) {
  const review = useReviewItem();
  const note = useCreateNote(handle);
  const [words, setWords] = useState<string | null>(null);
  const tap = "max-md:min-h-11 max-md:px-3.5";
  const movedOn = item.status !== "review";

  // Answered once is answered, until it comes to review again.
  const { reset } = review;
  useEffect(() => reset(), [item.status_since, reset]);
  const answered = review.isPending || review.isSuccess;

  const write = (next: string | null) => {
    setWords(next);
    onWriting(!!next?.trim());
  };
  // Without the field the keyboard is where it came from.
  const back = useRef<HTMLButtonElement>(null);
  const returning = useRef(false);
  useEffect(() => {
    if (words !== null || !returning.current) return;
    returning.current = false;
    back.current?.focus();
  }, [words]);
  const drop = () => {
    returning.current = true;
    write(null);
  };

  const answer = (accept: boolean, why?: string) => {
    if (answered) return;
    review.mutate(
      { id: item.id, accept, note: why },
      {
        onSuccess: () => {
          write(null);
          toast.success(accept ? `Accepted: ${item.title}` : `Sent back: ${item.title}`, { description: "The agent is told at its next checkpoint." });
        },
      },
    );
  };
  const tell = (body: string) => {
    if (note.isPending) return;
    note.mutate(
      { body, item: item.path, plan: planCode },
      {
        onSuccess: () => {
          write(null);
          toast.success("Note sent", { description: "The agent is told at its next checkpoint." });
        },
      },
    );
  };
  const failed = movedOn ? note.error : review.error;

  return (
    <form
      data-testid="review-actions"
      className="space-y-2"
      onSubmit={(e) => {
        e.preventDefault();
        const said = words?.trim();
        if (!said) return;
        if (movedOn) tell(said);
        else answer(false, said);
      }}
    >
      {movedOn && (
        <p role="status" className="text-sm text-muted" data-testid="review-moved-on">
          This moved on while you were writing: it is {ITEM_STATUS[item.status].label} now. Your words are kept here and can go as a note.
        </p>
      )}
      {words !== null && (
        <textarea
          autoFocus
          rows={2}
          value={words}
          aria-label="What is missing or wrong"
          placeholder="What is missing or wrong; Enter sends it back"
          data-testid="review-note"
          onChange={(e) => write(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              if (!e.repeat) e.currentTarget.form?.requestSubmit();
            } else if (e.key === "Escape") drop();
          }}
          className="w-full max-w-prose resize-y rounded-xl edge border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint clear:max-md:text-[1rem]"
        />
      )}
      {failed && <ErrorNote>{errorMessage(failed)}</ErrorNote>}
      <div className="flex flex-wrap items-center gap-2">
        {words === null ? (
          <>
            <Button small kind="primary" data-testid="review-accept" className={tap} disabled={answered} onClick={() => answer(true)}>
              Accept
            </Button>
            <Button ref={back} small data-testid="review-back" className={tap} disabled={answered} onClick={() => setWords("")}>
              Send back
            </Button>
          </>
        ) : (
          <>
            <Button small type="submit" kind="primary" data-testid="review-send" className={tap} disabled={answered || note.isPending || !words.trim()}>
              {movedOn ? "Send as a note" : "Send back"}
            </Button>
            <Button small kind="ghost" data-testid="review-cancel" className={tap} onClick={drop}>
              Cancel
            </Button>
          </>
        )}
      </div>
    </form>
  );
}
