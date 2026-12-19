import { useEffect, useState } from "react";
import { copyToClipboard } from "../lib/clipboard";
import { toast } from "./kit";

/**
 * A small button that copies a reference to a module or phase, for the human to name it in the
 * chat with an agent. `name` is how the button speaks of it ("Retry logic (P2)").
 */
export function CopyRef({ text, name }: { text: string; name: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const done = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(done);
  }, [copied]);

  return (
    <button
      type="button"
      data-testid="copy-ref"
      data-copied={copied ? "true" : "false"}
      aria-label={`Copy a reference to ${name} for the chat`}
      title="Copy a reference to paste into the chat"
      onClick={async () => {
        const ok = await copyToClipboard(text);
        setCopied(ok);
        if (ok) toast.success("Reference copied", { description: text });
        // Long enough to select it by hand on a phone, where touching the toast does not hold it.
        else toast.error("Could not copy", { description: `Select it and copy it by hand: ${text}`, duration: 30_000 });
      }}
      className="inline-flex size-7 shrink-0 items-center justify-center rounded-lg text-muted hover:bg-neutral-fill hover:text-fg data-[copied=true]:text-ok max-md:size-11"
    >
      <svg viewBox="0 0 20 20" className="size-4" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        {copied ? (
          <path d="M4 10.5l4 4 8-9" />
        ) : (
          <>
            <rect x="7" y="7" width="10" height="10" rx="2" />
            <path d="M13 4.5V4a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v8a1 1 0 0 0 1 1h.5" />
          </>
        )}
      </svg>
    </button>
  );
}
