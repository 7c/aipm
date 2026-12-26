import { useRef, type RefObject } from "react";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@ui-sdk/react/menu";
import { useSaidBefore } from "../api/queries";
import { saidBeforeWords } from "../lib/sendoff";
import { Chevron } from "./kit";
import { buttonClass } from "./ui";

/** The earlier words in a field: alone in an empty one, on a line of their own after what is there. */
export function withSaidBefore(written: string, words: string): string {
  return written.trim() === "" ? words : `${written.trimEnd()}\n${words}`;
}

/**
 * "You said before": the human's own earlier instructions, those said in this project first.
 * Picking one puts it into the field, with the keyboard, and sends nothing. Not there while
 * nothing was said.
 */
export function SaidBeforeMenu({
  handle,
  field,
  onPick,
}: {
  handle: string;
  field: RefObject<HTMLTextAreaElement | null>;
  onPick: (words: string) => void;
}) {
  const said = useSaidBefore(handle, true).data ?? [];
  const picked = useRef(false);
  if (said.length === 0) return null;
  return (
    <Menu
      onOpenChange={(open) => {
        if (open) picked.current = false;
      }}
      onAction={(value: string) => {
        const chosen = said[Number(value)];
        if (!chosen) return;
        picked.current = true;
        onPick(chosen.body);
      }}
    >
      <MenuTrigger data-testid="said-before" className={buttonClass("ghost", true, "max-md:min-h-11 clear:-ml-2.5")}>
        You said before <Chevron className="rotate-90" />
      </MenuTrigger>
      <MenuContent
        align="start"
        sideOffset={6}
        // After a choice the human goes on in the field; without one, where they were.
        finalFocus={() => (picked.current ? field.current : undefined)}
        className="popup max-h-(--available-height) max-w-[min(28rem,calc(100vw-1.5rem))] min-w-60 overflow-y-auto"
      >
        {said.map((s, i) => (
          <MenuItem key={s.body} value={String(i)} data-testid={`said-before-${i}`} className="popup-item max-md:min-h-11">
            <span className="min-w-0">
              <span className="line-clamp-2 break-words">{s.body}</span>
              <span className="block text-xs font-normal opacity-85">{saidBeforeWords(s)}</span>
            </span>
          </MenuItem>
        ))}
      </MenuContent>
    </Menu>
  );
}
