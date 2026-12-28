import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";

/** A checkbox with a 44 px tap target. */
export function Tick({
  checked,
  onChange,
  label,
  testId,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  testId?: string;
}) {
  return (
    <Checkbox
      checked={checked}
      onCheckedChange={(next) => onChange(next === true)}
      aria-label={label}
      data-testid={testId}
      className="group grid size-11 shrink-0 cursor-pointer place-items-center rounded-xl focus-visible:outline-3 focus-visible:outline-offset-1 focus-visible:outline-accent"
    >
      <span
        aria-hidden
        className="grid size-7 place-items-center rounded-lg border-[1.5px] border-ink bg-panel transition-transform group-active:translate-x-px group-active:translate-y-px group-data-checked:bg-ok-fill"
      >
        <CheckboxIndicator className="text-onfill">
          <svg viewBox="0 0 16 16" className="size-4" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
            <path d="M3 8.5 6.5 12 13 4.5" />
          </svg>
        </CheckboxIndicator>
      </span>
    </Checkbox>
  );
}
