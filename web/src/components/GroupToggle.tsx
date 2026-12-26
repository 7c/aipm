import { Toggle } from "@ui-sdk/react/toggle";
import { useGrouped } from "../lib/prefs";

/** Parts the lists of projects into those where an agent is at work and those that are silent. */
export function GroupToggle({ className, testId }: { className: string; testId: string }) {
  const { grouped, setGrouped } = useGrouped();
  return (
    <Toggle
      pressed={grouped}
      onPressedChange={setGrouped}
      aria-label="Group by who is at work"
      title={
        grouped
          ? "Back to one list"
          : "Group the projects: in progress, where an agent uses AIPM now, and silent, where none gave a sign in the last 15 minutes"
      }
      data-testid={testId}
      className={className}
    >
      <svg viewBox="0 0 20 20" className="size-4 shrink-0" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" aria-hidden>
        <path d="M3 4h5M6 7.5h11M3 12h5M6 15.5h11" />
      </svg>
      Group
    </Toggle>
  );
}
