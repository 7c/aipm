import { useMemo, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { errorMessage, type HouseRule, type RulesStanding, type RulesVersion, type Schemas } from "../api/client";
import { type RulesToSave, useOverview, useRuleActions, useRuleProjects, useRules, useRuleSuggestions, useRuleVersions } from "../api/queries";
import { askConfirm, Fold, toast } from "../components/kit";
import { draftOf, fieldsOf, RuleForm, type RuleFields } from "../components/RuleForm";
import { Button, Empty, ErrorNote, formatTitled, Loading, Panel, Ref, SectionTitle, TAP, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { forWhom, listToSave, needsSync, projectList, reachWords, sameRule, standingWords, unheard, type RuleDraft } from "../lib/rules";
import { Ago } from "../lib/time";

/** Rows with lines and no box around them, as the other lists of the clear look have. */
const LIST = "divide-rows divide-line clear:rounded-none clear:border-x-0 clear:bg-transparent";
const ROW = "px-3.5 py-3 clear:px-0";
const SMALL = "max-md:min-h-11 max-md:px-3.5";

/** What another page hands over to be made a rule: words the human said there. */
export interface RuleFromElsewhere {
  rule?: { title: string; text: string };
}

interface Editing {
  /** The rule as it was when the form was opened. */
  opened: RuleDraft;
  fields: RuleFields;
  /** The suggestion it was made from: a rule now, so it need not be suggested again. */
  suggestion?: string;
}

const fresh = (title = "", text = ""): RuleDraft => ({ title, text, scope: { to: "everyone", values: [] } });

const starting = (rule: RuleDraft, suggestion?: string): Editing => ({ opened: rule, fields: fieldsOf(rule), suggestion });
/** Whether something was typed that would be lost. */
const isTyped = ({ opened, fields }: Editing) => !sameRule(draftOf(fields), opened) || fields.note.trim() !== "";

/** The text of a rule as it was written, its lines kept. */
export function RuleText({ text }: { text: string }) {
  return text ? <p className="mt-1 max-w-[75ch] text-sm whitespace-pre-wrap wrap-anywhere text-muted">{text}</p> : null;
}

/** One side of a change: only what differs from the other side. */
function Side({ rule, other, names, testId, label }: { rule: HouseRule; other: HouseRule; names: Record<string, string>; testId: string; label: string }) {
  const lines = [
    rule.title !== other.title && rule.title,
    rule.text !== other.text && (rule.text || "nothing more about it"),
    JSON.stringify(rule.scope) !== JSON.stringify(other.scope) && `for ${forWhom(rule.scope, names)}`,
  ].filter(Boolean);
  return (
    <div data-testid={testId} className="flex gap-2 text-sm">
      <span className="w-10 shrink-0 text-muted">{label}</span>
      <span className="min-w-0 max-w-[75ch] whitespace-pre-wrap wrap-anywhere">{lines.join("\n")}</span>
    </div>
  );
}

function Change({ change, names }: { change: Schemas["RuleChange"]; names: Record<string, string> }) {
  const word = { added: "New", changed: "Changed", removed: "Taken out" }[change.kind];
  return (
    <li className="space-y-1">
      <p className="text-sm">
        <span className="text-muted">{word}: </span>
        <Titled title={change.title} code={change.code} className="font-medium" />
      </p>
      {change.kind === "changed" && change.before && change.after && (
        <div className="space-y-1 border-l-2 border-line pl-3">
          <Side rule={change.before} other={change.after} names={names} testId="rule-before" label="was" />
          <Side rule={change.after} other={change.before} names={names} testId="rule-after" label="now" />
        </div>
      )}
    </li>
  );
}

function Version({ version, current, names, onRestore }: { version: RulesVersion; current: boolean; names: Record<string, string>; onRestore: () => void }) {
  return (
    <div data-testid={`rules-version-${version.version}`} className={cx(ROW, "space-y-2")}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-display font-semibold">Version {version.version}</span>
        <span className="text-xs text-muted">
          <Ago iso={version.saved_at} />
          {version.restored_from != null && `, version ${version.restored_from} brought back`}
          {current && ", the one that holds"}
        </span>
        {!current && (
          <Button small data-testid="rules-restore" className={cx("ml-auto", SMALL)} onClick={onRestore}>
            Bring it back
          </Button>
        )}
      </div>
      {version.note && <p className="text-sm">“{version.note}”</p>}
      <ul className="space-y-2">
        {version.changes.map((c) => (
          <Change key={c.kind + c.code} change={c} names={names} />
        ))}
      </ul>
    </div>
  );
}

function Standing({ standing: s }: { standing: RulesStanding }) {
  return (
    <div data-testid={`standing-${s.project}`} data-state={s.state} className={cx(ROW, "gap-x-4 py-2.5 sm:flex sm:items-baseline")}>
      <Link to={`/p/${s.project}/rules`} className={cx("min-w-0 text-sm font-medium hover:underline sm:w-64 sm:shrink-0", TAP)}>
        <Titled title={s.name} code={s.project} />
      </Link>
      <p className="min-w-0 text-sm text-muted">
        {[standingWords(s) + (needsSync(s) && s.told ? "; its agents were asked" : ""), unheard(s)].filter(Boolean).join(" · ")}
      </p>
    </div>
  );
}

/** Where the projects stand: those with something to do in sight, the others behind one line. */
function Standings({ all, onTell, telling }: { all: RulesStanding[]; onTell: () => void; telling: boolean }) {
  const behind = all.filter((s) => needsSync(s) || s.sessions_current < s.sessions);
  const fine = all.filter((s) => !behind.includes(s));
  const untold = all.some((s) => needsSync(s) && !s.told);
  if (all.length === 0) return null;
  return (
    <section aria-label="Where the projects stand">
      <SectionTitle
        aside={
          untold && (
            <Button small data-testid="rules-tell" className={SMALL} disabled={telling} onClick={onTell}>
              Ask their agents to write them
            </Button>
          )
        }
      >
        Where the projects stand
      </SectionTitle>
      {behind.length > 0 && (
        <Panel className={cx(LIST, "mb-3")}>
          {behind.map((s) => (
            <Standing key={s.project} standing={s} />
          ))}
        </Panel>
      )}
      {fine.length > 0 && (
        <Fold
          testId="standing-fine"
          triggerClassName={cx("text-sm", TAP)}
          summary={`${behind.length === 0 && fine.length > 1 ? "All " : ""}${fine.length} ${fine.length === 1 ? "project is" : "projects are"} up to date`}
        >
          <Panel className={cx(LIST, "mt-1.5")}>
            {fine.map((s) => (
              <Standing key={s.project} standing={s} />
            ))}
          </Panel>
        </Fold>
      )}
    </section>
  );
}

/** The house rules: what the human wants every agent to do, with their history and how far they reach. */
export function Rules() {
  const location = useLocation();
  const navigate = useNavigate();
  const handed = (location.state as RuleFromElsewhere | null)?.rule;
  const rules = useRules();
  const actions = useRuleActions();
  const overview = useOverview();
  const suggestions = useRuleSuggestions();
  const [editing, setEditing] = useState<Editing | null>(handed ? starting(fresh(handed.title, handed.text)) : null);
  const [history, setHistory] = useState(false);
  const written = (rules.data?.version ?? 0) > 0;
  const standings = useRuleProjects(written);
  const versions = useRuleVersions(history && written);

  const projects = useMemo(() => overview.data?.projects ?? [], [overview.data]);
  const names = useMemo(() => Object.fromEntries(projects.map((p) => [p.handle, p.name])), [projects]);

  if (rules.isPending) return <Loading />;
  if (!rules.data) return <ErrorNote>{errorMessage(rules.error)}</ErrorNote>;
  const current = rules.data;

  const open = async (next: Editing) => {
    if (editing && isTyped(editing)) {
      const title = editing.fields.title.trim() || editing.opened.title;
      const yes = await askConfirm({
        title: "Leave what you wrote?",
        description: title ? `Your words for “${title}” are not saved.` : "Your rule is not saved.",
        confirmLabel: "Leave it",
        danger: true,
      });
      if (!yes) return;
    }
    actions.save.reset();
    setEditing(next);
  };
  const close = () => {
    actions.save.reset();
    setEditing(null);
    // Words from another page are not brought up again by a reload.
    if (handed) navigate("/rules", { replace: true, state: null });
  };
  // One note, also when versions follow each other: a second would lie over the history on a phone.
  const sayItIsSaved = (done: Schemas["HouseRulesSaved"]) =>
    toast.success(`Version ${done.house_rules.version} is saved`, { id: "rules-saved", description: reachWords(done.reach).join(" ") });
  const put = (list: RulesToSave) =>
    actions.save.mutate(list, {
      onSuccess: (done) => {
        if (editing?.suggestion) actions.dismiss.mutate(editing.suggestion);
        close();
        if (done.saved) sayItIsSaved(done);
      },
    });
  const remove = async (rule: HouseRule) => {
    const yes = await askConfirm({
      title: `Take out “${rule.title}”?`,
      description: "Agents are told that it does not hold any more. It stays in the history, where you can bring it back.",
      confirmLabel: "Take it out",
      danger: true,
    });
    if (yes) put({ base_version: current.version, rules: listToSave(current.rules, undefined, rule.code) });
  };
  const restore = async (version: number) => {
    const yes = await askConfirm({
      title: `Bring version ${version} back?`,
      description: "Its rules become the newest version. Nothing of the history is lost, and agents are told what changes for them.",
      confirmLabel: "Bring it back",
    });
    if (!yes) return;
    actions.restore.mutate(version, {
      onSuccess: (done) =>
        done.saved
          ? sayItIsSaved(done)
          : toast.success("These rules hold already", { id: "rules-saved", description: `Version ${version} and the one that holds now have the same rules.` }),
      onError: (err) => toast.error("Could not bring it back", { description: errorMessage(err) }),
    });
  };
  const tell = () =>
    actions.tell.mutate(undefined, {
      onSuccess: ({ told }) => toast.success(told.length === 1 ? "The agents of 1 project were asked" : `The agents of ${told.length} projects were asked`),
      onError: (err) => toast.error("Could not ask them", { description: errorMessage(err) }),
    });
  const form = (e: Editing, onRemove?: () => void) => (
    <RuleForm
      key={e.suggestion ?? e.opened.code ?? "new"}
      opened={e.opened}
      fields={e.fields}
      onChange={(fields) => setEditing((was) => was && { ...was, fields })}
      onTakeTheirs={(rule) => setEditing(starting(rule))}
      current={current}
      projects={projects}
      names={names}
      saving={actions.save.isPending}
      error={actions.save.error}
      onSave={(draft, note) => put({ base_version: current.version, ...(note ? { note } : {}), rules: listToSave(current.rules, draft) })}
      onRemove={onRemove}
      onClose={close}
    />
  );
  const isNew = editing && !current.rules.some((r) => r.code === editing.opened.code);

  return (
    <div className="mx-auto max-w-4xl space-y-8" data-testid="rules-page">
      <header className="flex flex-wrap items-start gap-x-4 gap-y-3">
        <div className="min-w-0 flex-1 basis-72">
          <h1 className="text-2xl leading-tight font-bold tracking-tight">House rules</h1>
          <p className="mt-1 max-w-[65ch] text-sm text-muted">
            What you want every agent to do, in your words. AIPM tells them when a session starts, and tells a running one what changed.
            {written && (
              <span data-testid="rules-version">
                {" "}
                This is version {current.version}
                {current.saved_at && (
                  <>
                    , saved <Ago iso={current.saved_at} />
                  </>
                )}
                .
              </span>
            )}
          </p>
        </div>
        {!isNew && (
          <Button kind="primary" data-testid="rule-new" className="max-md:min-h-11" onClick={() => void open(starting(fresh()))}>
            Write a rule
          </Button>
        )}
      </header>

      {isNew && <Panel className="p-4">{form(editing)}</Panel>}

      {(suggestions.data?.length ?? 0) > 0 && (
        <section aria-label="Said in several projects">
          <SectionTitle>You said this in several projects</SectionTitle>
          <Panel className={LIST}>
            {suggestions.data!.map((s) => (
              <div key={s.id} data-testid={`suggestion-${s.id}`} className={cx(ROW, "flex flex-wrap items-start gap-x-4 gap-y-2")}>
                <div className="min-w-0 flex-1 basis-72">
                  {s.kind === "answer" && <p className="text-sm text-muted">{s.title}</p>}
                  <p className="max-w-[75ch] text-sm font-medium whitespace-pre-wrap wrap-anywhere">“{s.text}”</p>
                  <p className="mt-0.5 text-xs text-muted">to {projectList(s.projects)}</p>
                </div>
                <div className="flex gap-2">
                  <Button
                    small
                    data-testid="suggestion-use"
                    className={SMALL}
                    onClick={() => void open(starting(fresh(s.title, s.text === s.title ? "" : s.text), s.id))}
                  >
                    Make it a rule
                  </Button>
                  <Button small kind="ghost" data-testid="suggestion-dismiss" className={SMALL} disabled={actions.dismiss.isPending} onClick={() => actions.dismiss.mutate(s.id)}>
                    Don't suggest it
                  </Button>
                </div>
              </div>
            ))}
          </Panel>
        </section>
      )}

      <section aria-label="The rules">
        {current.rules.length === 0 ? (
          !isNew && (
            <Empty title={written ? "No rule holds now" : "No house rules yet"} doodle="plan">
              Write down what you tell every agent anyway, such as “Commit after every tested step”. It then reaches all of them, in every project or
              only where you want it.
            </Empty>
          )
        ) : (
          <>
            <SectionTitle count={current.rules.length}>The rules</SectionTitle>
            <Panel className={LIST}>
              {current.rules.map((r) => (
                <div key={r.code} data-testid={`rule-${r.code}`} className={ROW}>
                  {editing?.opened.code === r.code ? (
                    form(editing, () => void remove(r))
                  ) : (
                    <div className="flex items-start gap-3">
                      <div className="min-w-0 flex-1">
                        <h3 className="text-base leading-snug font-semibold">
                          <Titled title={r.title} code={r.code} />
                        </h3>
                        <RuleText text={r.text} />
                        {r.scope.to !== "everyone" && <p className="mt-1 text-xs text-muted">for {forWhom(r.scope, names)}</p>}
                      </div>
                      <Button small aria-label={`Change ${formatTitled(r.title, r.code)}`} data-testid="rule-edit" className={SMALL} onClick={() => void open(starting(r))}>
                        Change
                      </Button>
                    </div>
                  )}
                </div>
              ))}
            </Panel>
          </>
        )}
      </section>

      <Standings all={standings.data ?? []} onTell={tell} telling={actions.tell.isPending} />

      {written && (
        <section aria-label="History">
          <Fold testId="rules-history-toggle" triggerClassName={cx("text-sm", TAP)} summary="History" onOpenChange={setHistory}>
            {versions.isError ? (
              <ErrorNote>{errorMessage(versions.error)}</ErrorNote>
            ) : (
              <Panel className={cx(LIST, "mt-1.5")}>
                {(versions.data ?? []).map((v) => (
                  <Version key={v.version} version={v} current={v.version === current.version} names={names} onRestore={() => void restore(v.version)} />
                ))}
              </Panel>
            )}
          </Fold>
          <p className="mt-2 text-xs text-muted">
            Agents read the rules that hold for them with <Ref className="clear:text-xs">aipm rules</Ref>; only you can change them.
          </p>
        </section>
      )}
    </div>
  );
}
