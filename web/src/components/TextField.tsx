import { useId, type ComponentProps } from "react";
import { cx } from "../lib/cx";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "min-h-11 w-full rounded-xl border border-ink bg-panel px-3 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";

/** The same for a text of several lines. */
export function TextArea({ label, hint, className, mono, ...input }: { label: string; hint?: string; mono?: boolean } & ComponentProps<"textarea">) {
  const id = useId();
  return (
    <div className={cx("space-y-1", className)}>
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <textarea rows={3} {...input} id={id} aria-describedby={hint && `${id}-hint`} className={cx(FIELD, "block resize-y", mono && "font-mono")} />
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
    </div>
  );
}

export function TextField({ label, hint, className, mono, ...input }: { label: string; hint?: string; mono?: boolean } & ComponentProps<"input">) {
  const id = useId();
  return (
    <div className={cx("space-y-1", className)}>
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <input {...input} id={id} aria-describedby={hint && `${id}-hint`} className={cx(FIELD, mono && "font-mono")} />
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
    </div>
  );
}
