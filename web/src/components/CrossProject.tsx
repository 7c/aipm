import { useId } from "react";
import { Switch, SwitchThumb } from "@ui-sdk/react/switch";
import { errorMessage } from "../api/client";
import { usePatchSettings, useSettings } from "../api/queries";
import { ErrorNote, Rows, SectionTitle } from "./ui";

/** Whether agents may work across projects. AIPM holds them to it: this is no rule they read. */
export function CrossProject() {
  const settings = useSettings();
  const patch = usePatchSettings();
  const id = useId();
  if (!settings.data) return null;
  // What was asked for shows at once; what the server answered stays.
  const on = patch.isPending ? patch.variables.cross_project === true : settings.data.cross_project;
  return (
    <section aria-label="Between projects" data-testid="cross-project">
      <SectionTitle>Between projects</SectionTitle>
      <Rows>
        <div className="flex items-start gap-3 py-3">
          <div className="min-w-0 flex-1">
            <h3 id={`${id}-name`} className="text-base leading-snug font-semibold">
              Agents may work across projects
            </h3>
            <p id={`${id}-now`} className="mt-1 max-w-[65ch] text-sm text-muted">
              {on
                ? "On. Every agent can read and change every project on this board."
                : "Off. Every agent stays in its own project: AIPM refuses what it asks of another one, and tells it to talk to you."}
            </p>
            {patch.isError && <ErrorNote>{errorMessage(patch.error)}</ErrorNote>}
          </div>
          <Switch
            checked={on}
            disabled={patch.isPending}
            onCheckedChange={(next) => patch.mutate({ cross_project: next })}
            aria-labelledby={`${id}-name`}
            aria-describedby={`${id}-now`}
            data-testid="cross-project-switch"
            className="group -my-1 grid h-11 w-14 shrink-0 cursor-pointer place-items-center rounded-xl focus-visible:outline-3 focus-visible:outline-offset-1 focus-visible:outline-accent"
          >
            <span aria-hidden className="flex h-7 w-12 items-center rounded-full border-[1.5px] border-ink bg-panel px-0.5 transition-colors group-data-checked:bg-ok-fill">
              <SwitchThumb className="size-5 rounded-full border-[1.5px] border-ink bg-panel transition-transform data-checked:translate-x-5" />
            </span>
          </Switch>
        </div>
      </Rows>
    </section>
  );
}
