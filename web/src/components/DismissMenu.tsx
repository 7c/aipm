import { Menu, MenuContent, MenuItem, MenuTrigger } from "@ui-sdk/react/menu";
import type { Decision } from "../api/client";
import { DISMISS, type DismissReason } from "../lib/dismiss";
import { Chevron } from "./kit";
import { buttonClass } from "./ui";

/**
 * Closes a question that is not answered here: the human said it in the chat already, or it
 * needs no answer any more. Two presses, as with an answer: nothing is sent by a stray tap.
 */
export function DismissMenu({
  decision,
  openInProject,
  disabled,
  onDismiss,
}: {
  decision: Decision;
  /** Ids of all open questions of the project, this one included. */
  openInProject: string[];
  disabled?: boolean;
  onDismiss: (ids: string[], reason: DismissReason) => void;
}) {
  const several = openInProject.length > 1;
  const entry = "popup-item max-md:min-h-11";
  const words = (title: string, hint: string) => (
    <span className="min-w-0">
      <span className="block font-display font-semibold">{title}</span>
      <span className="block text-xs opacity-85">{hint}</span>
    </span>
  );
  return (
    <Menu
      onAction={(value: string) => {
        if (value === "all") onDismiss(openInProject, "in_chat");
        else if (value === "in_chat" || value === "not_needed") onDismiss([decision.id], value);
      }}
    >
      <MenuTrigger
        aria-label={`Dismiss: ${decision.question} (${decision.code})`}
        data-testid="dismiss-menu"
        disabled={disabled}
        className={buttonClass("ghost", false, "max-md:min-h-11 max-sm:w-full")}
      >
        Dismiss <Chevron className="rotate-90" />
      </MenuTrigger>
      <MenuContent align="end" sideOffset={6} className="popup max-w-[calc(100vw-1.5rem)] min-w-60">
        {(["in_chat", "not_needed"] as const).map((reason) => (
          <MenuItem key={reason} value={reason} data-testid={`dismiss-${reason}`} className={entry}>
            {words(DISMISS[reason].label, DISMISS[reason].hint)}
          </MenuItem>
        ))}
        {several && (
          <>
            <div className="my-1 border-t-2 border-dashed border-line" />
            <MenuItem value="all" data-testid="dismiss-all" className={entry}>
              {words(`I answered all ${openInProject.length} in the chat`, `Every open question of ${decision.project_name}`)}
            </MenuItem>
          </>
        )}
      </MenuContent>
    </Menu>
  );
}
