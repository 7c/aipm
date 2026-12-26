import { Link } from "react-router-dom";
import { Radio, RadioGroup } from "@ui-sdk/react/radio";
import { errorMessage, type ProjectRules as Answer, type RulesStanding } from "../api/client";
import { useOverview, usePatchProjectRules, useProjectRules, useRuleActions } from "../api/queries";
import { askConfirm, toast } from "../components/kit";
import { Button, buttonClass, Code, Empty, ErrorNote, Loading, Panel, SectionTitle, TAP, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { forWhom, needsSync, unheard } from "../lib/rules";
import { Ago } from "../lib/time";
import { useProjectContext } from "./ProjectLayout";
import { RuleText } from "./Rules";

const LIST = "divide-rows divide-line clear:rounded-none clear:border-x-0 clear:bg-transparent";
const ROW = "flex items-start gap-3 px-3.5 py-3 clear:px-0";
const SMALL = "shrink-0 max-md:min-h-11 max-md:px-3.5";
const CHOICE =
  "sticker-sm pressable group flex max-w-full flex-1 basis-72 items-start gap-2.5 rounded-xl bg-panel px-3 py-2 text-left text-sm text-fg max-md:min-h-11 " +
  "classic:data-checked:bg-primary classic:data-checked:text-onprimary clear:data-checked:border-accent clear:data-checked:bg-accent-soft";

const KEPT = [
  { value: "board", label: "On the board only", hint: "AIPM tells the agents. Nothing is written into the project." },
  { value: "repository", label: "In the repository too", hint: "A block in AGENTS.md that an agent writes and commits. Agents without AIPM read it as well." },
] as const;

/** A block without the rules it has is one that somebody changed by hand. */
const byHand = (f: Answer["files"][number]) => f.version > 0 && f.rules.length === 0;

/** How the project stands, in whole sentences. */
function standingLines(s: RulesStanding, edited: boolean): string[] {
  const kept = {
    none: "No rule is for this project.",
    current: s.kept === "repository" ? "The repository has them as they are now." : "AIPM tells every session when it starts, and what changed while it works.",
    behind: edited ? "In the repository somebody changed them by hand." : `The repository has version ${s.version}, which is not up to date.`,
    missing: "They are not in the repository yet.",
    leftover: "The repository still has them. An agent has to take them out.",
  }[s.state];
  return [
    needsSync(s) && s.told ? `${kept} Its agents were asked to do it.` : kept,
    ...(unheard(s) ? [`${unheard(s)}; that happens at the next step.`] : []),
  ];
}

function Files({ rules }: { rules: Answer }) {
  if (rules.files.length === 0) return null;
  return (
    <div data-testid="rules-files" className="text-sm text-muted">
      {rules.files.map((f) => (
        <p key={f.path}>
          {byHand(f) ? (
            <>
              In <Code>{f.path}</Code> they were changed by hand
            </>
          ) : (
            <>
              <Code>{f.path}</Code> {f.version > 0 ? `has version ${f.version}` : "does not have them"}
            </>
          )}
        </p>
      ))}
      {rules.files_seen_at && (
        <p className="mt-0.5 text-xs">
          as an agent saw it <Ago iso={rules.files_seen_at} />
        </p>
      )}
    </div>
  );
}

/** The house rules in one project: which of them hold, and where they are kept. */
export function ProjectRules() {
  const { detail, handle } = useProjectContext();
  const rules = useProjectRules(handle);
  const patch = usePatchProjectRules(handle);
  const overview = useOverview();
  const { tell } = useRuleActions();

  if (rules.isPending) return <Loading />;
  if (!rules.data) return <ErrorNote>{errorMessage(rules.error)}</ErrorNote>;
  const { standing } = rules.data;
  if (rules.data.version === 0) {
    return (
      <Empty title="No house rules yet" doodle="plan">
        <p>Rules you write once and every agent goes by, in all projects or only in some.</p>
        <Link to="/rules" className={buttonClass("primary", false, "mt-3 max-md:min-h-11")}>
          Write the first one
        </Link>
      </Empty>
    );
  }

  const names = Object.fromEntries((overview.data?.projects ?? []).map((p) => [p.handle, p.name]));
  const here = rules.data.rules.filter((r) => r.applies);
  const others = rules.data.rules.filter((r) => !r.applies);
  const change = (v: Parameters<typeof patch.mutate>[0]) =>
    patch.mutate(v, { onError: (err) => toast.error("Could not change it", { description: errorMessage(err) }) });
  const keep = async (kept: "board" | "repository") => {
    if (kept === standing.kept) return;
    if (kept === "repository") {
      const yes = await askConfirm({
        title: "Write the rules into the repository?",
        description: `An agent of ${detail.project.name} writes them into AGENTS.md and commits them. Everyone who can read the repository can read them then; if it is public, that is the whole world.`,
        confirmLabel: "Write them there",
      });
      if (!yes) return;
    }
    change({ kept });
  };

  return (
    <div className="max-w-4xl space-y-8" data-testid="project-rules">
      <section aria-label="House rules here">
        <SectionTitle
          count={here.length}
          aside={
            <Link to="/rules" className={cx("text-sm text-accent underline", TAP)}>
              All house rules
            </Link>
          }
        >
          House rules here
        </SectionTitle>
        {here.length === 0 ? (
          <p className="text-sm text-muted">None of your rules is for this project.</p>
        ) : (
          <Panel className={LIST}>
            {here.map(({ rule }) => (
              <div key={rule.code} data-testid={`here-${rule.code}`} className={ROW}>
                <div className="min-w-0 flex-1">
                  <h3 className="text-base leading-snug font-semibold">
                    <Titled title={rule.title} code={rule.code} />
                  </h3>
                  <RuleText text={rule.text} />
                  {rule.scope.to !== "everyone" && <p className="mt-1 text-xs text-muted">for {forWhom(rule.scope, names)}</p>}
                </div>
                <Button
                  small
                  kind="ghost"
                  aria-label={`Leave out ${rule.title} (${rule.code}) in this project`}
                  data-testid="rule-leave-out"
                  className={SMALL}
                  disabled={patch.isPending}
                  onClick={() => change({ leave_out: rule.code })}
                >
                  Leave out here
                </Button>
              </div>
            ))}
          </Panel>
        )}
      </section>

      {others.length > 0 && (
        <section aria-label="Not in this project">
          <SectionTitle count={others.length}>Not in this project</SectionTitle>
          <Panel className={LIST}>
            {others.map(({ rule, left_out }) => (
              <div key={rule.code} data-testid={`not-here-${rule.code}`} className={cx(ROW, "items-center py-2")}>
                <div className="min-w-0 flex-1 text-sm">
                  <Titled title={rule.title} code={rule.code} />
                  <span className="text-muted"> · {left_out ? "you left it out" : `for ${forWhom(rule.scope, names)}`}</span>
                </div>
                {left_out && (
                  <Button
                    small
                    aria-label={`Take ${rule.title} (${rule.code}) in again`}
                    data-testid="rule-take-in"
                    className={SMALL}
                    disabled={patch.isPending}
                    onClick={() => change({ take_in: rule.code })}
                  >
                    Take it in again
                  </Button>
                )}
              </div>
            ))}
          </Panel>
        </section>
      )}

      <section aria-label="Where they are kept" className="space-y-3">
        <SectionTitle>Where they are kept</SectionTitle>
        <RadioGroup
          aria-label="Where they are kept"
          value={standing.kept}
          onValueChange={(next) => void keep(next as "board" | "repository")}
          className="flex flex-wrap gap-2"
        >
          {KEPT.map((k) => (
            <Radio key={k.value} value={k.value} data-testid={`kept-${k.value}`} className={CHOICE}>
              <span aria-hidden className="mt-0.5 grid size-4 shrink-0 place-items-center rounded-full edge border-current">
                <span className="size-1.5 rounded-full bg-current opacity-0 group-data-checked:opacity-100" />
              </span>
              <span className="min-w-0">
                <span className="block font-semibold">{k.label}</span>
                <span className="block text-xs opacity-85">{k.hint}</span>
              </span>
            </Radio>
          ))}
        </RadioGroup>
        <div data-testid="rules-standing" className="text-sm">
          {standingLines(standing, rules.data.files.some(byHand)).map((line) => (
            <p key={line}>{line}</p>
          ))}
        </div>
        <Files rules={rules.data} />
        {needsSync(standing) && !standing.told && (
          <Button
            data-testid="rules-tell-project"
            className="max-md:min-h-11"
            disabled={tell.isPending}
            onClick={() =>
              tell.mutate([handle], {
                onSuccess: () => toast.success("Its agents were asked"),
                onError: (err) => toast.error("Could not ask them", { description: errorMessage(err) }),
              })
            }
          >
            Ask its agents to do it
          </Button>
        )}
      </section>
    </div>
  );
}
