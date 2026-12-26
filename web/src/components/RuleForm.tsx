import { useEffect, useState, type ReactNode } from "react";
import { Checkbox, CheckboxGroup } from "@ui-sdk/react/checkbox";
import { Radio, RadioGroup } from "@ui-sdk/react/radio";
import { ApiError, errorMessage, type HouseRules, type Project, type RuleScope } from "../api/client";
import { useRulesPreview } from "../api/queries";
import { cx } from "../lib/cx";
import { AGENTS, forWhom, listed, listToSave, reachWords, sameRule, type RuleDraft } from "../lib/rules";
import { Button, ErrorNote } from "./ui";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "w-full rounded-xl edge border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";
const CHOICE =
  "sticker-sm pressable group inline-flex max-w-full items-center gap-2 rounded-xl bg-panel px-3 py-1 text-left text-sm text-fg max-md:min-h-11 " +
  "classic:data-checked:bg-primary classic:data-checked:text-onprimary clear:data-checked:border-accent clear:data-checked:bg-accent-soft";

const FOR: { value: RuleScope["to"]; label: string }[] = [
  { value: "everyone", label: "Every project" },
  { value: "stacks", label: "Projects built with…" },
  { value: "agents", label: "Only some agents" },
  { value: "projects", label: "Only some projects" },
];

/** What there is to choose from, and what the rule names although it is gone. */
function choices(to: RuleScope["to"], projects: Project[], chosen: string[]): { value: string; label: string; ref?: string }[] {
  const all =
    to === "agents"
      ? AGENTS
      : to === "projects"
        ? projects.map((p) => ({ value: p.handle, label: p.name, ref: p.handle })).sort((a, b) => a.label.localeCompare(b.label))
        : to === "stacks"
          ? [...new Set(projects.flatMap((p) => p.stacks))].sort().map((s) => ({ value: s, label: s }))
          : [];
  return [...all, ...chosen.filter((v) => !all.some((o) => o.value === v)).map((v) => ({ value: v, label: v }))];
}

function Labelled({ name, hint, children }: { name: string; hint?: string; children: ReactNode }) {
  return (
    <label className="block space-y-1 text-xs">
      <span className="block text-muted">
        <span className="font-medium text-fg">{name}</span>
        {hint && ` ${hint}`}
      </span>
      {children}
    </label>
  );
}

/** The same value, once it has not changed for a moment. */
function useSettled<T>(value: T, after = 300): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), after);
    return () => clearTimeout(timer);
  }, [value, after]);
  return settled;
}

/** What is in the form. The page keeps it, so that it outlives the form moving to another place. */
export interface RuleFields {
  title: string;
  text: string;
  to: RuleScope["to"];
  /** Kept per kind, so that looking at another one loses nothing. */
  chosen: Record<string, string[]>;
  note: string;
}

export const fieldsOf = (rule: RuleDraft): RuleFields => ({
  title: rule.title,
  text: rule.text,
  to: rule.scope.to,
  chosen: { [rule.scope.to]: rule.scope.values ?? [] },
  note: "",
});

export const draftOf = (fields: RuleFields, code?: string): RuleDraft => ({
  code,
  title: fields.title,
  text: fields.text,
  scope: { to: fields.to, values: fields.to === "everyone" ? [] : (fields.chosen[fields.to] ?? []) },
});

/** Writes or changes one rule. Before it is saved it says whom that reaches, and what does not belong in a rule. */
export function RuleForm({
  opened,
  fields,
  onChange,
  current,
  projects,
  names,
  saving,
  error,
  onSave,
  onTakeTheirs,
  onRemove,
  onClose,
}: {
  /** The rule as it was when the form was opened. */
  opened: RuleDraft;
  fields: RuleFields;
  onChange: (fields: RuleFields) => void;
  current: HouseRules;
  projects: Project[];
  names: Record<string, string>;
  saving: boolean;
  error: unknown;
  onSave: (draft: RuleDraft, note: string) => void;
  onTakeTheirs: (rule: RuleDraft) => void;
  onRemove?: () => void;
  onClose: () => void;
}) {
  const { title, text, to, chosen, note } = fields;
  const set = (part: Partial<RuleFields>) => onChange({ ...fields, ...part });
  const draft = draftOf(fields, opened.code);
  const values = draft.scope.values ?? [];
  // Somebody else worked on it since: what they did is not written over unseen.
  const now = opened.code ? current.rules.find((r) => r.code === opened.code) : undefined;
  const theirs = now && !sameRule(now, opened) ? now : undefined;
  const isGone = opened.code !== undefined && !now;
  const complete = title.trim() !== "" && (to === "everyone" || values.length > 0);

  const list = JSON.stringify(complete ? { base_version: current.version, rules: listToSave(current.rules, draft) } : null);
  const preview = useRulesPreview(JSON.parse(useSettled(list)) as { base_version: number; rules: ReturnType<typeof listToSave> } | null);
  const conflict = error instanceof ApiError && error.status === 409;
  const save = () => complete && !saving && onSave(draft, note.trim());
  // The warnings are about the whole list; here only this rule is written.
  const place = opened.code ? current.rules.findIndex((r) => r.code === opened.code) : -1;
  const warnings = (preview.data?.warnings ?? []).filter((w) => w.rule === (place >= 0 ? place : current.rules.length));

  return (
    <form
      data-testid="rule-form"
      className="max-w-2xl space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <Labelled name="The rule" hint="in one line, as you would say it to an agent">
        <input
          autoFocus
          value={title}
          maxLength={120}
          onChange={(e) => set({ title: e.target.value })}
          data-testid="rule-title"
          className={cx(FIELD, "font-medium max-md:min-h-11")}
        />
      </Labelled>
      <Labelled name="More about it" hint="(optional): when it holds, why, an example">
        <textarea value={text} maxLength={2000} rows={3} onChange={(e) => set({ text: e.target.value })} data-testid="rule-text" className={cx(FIELD, "resize-y")} />
      </Labelled>
      <div className="space-y-2">
        <p id="rule-for" className="text-xs font-medium">
          Who it is for
        </p>
        <RadioGroup aria-labelledby="rule-for" value={to} onValueChange={(next) => set({ to: next as RuleScope["to"] })} className="flex flex-wrap gap-2">
          {FOR.map((f) => (
            <Radio key={f.value} value={f.value} data-testid={`rule-for-${f.value}`} className={CHOICE}>
              <span aria-hidden className="grid size-4 shrink-0 place-items-center rounded-full edge border-current">
                <span className="size-1.5 rounded-full bg-current opacity-0 group-data-checked:opacity-100" />
              </span>
              {f.label}
            </Radio>
          ))}
        </RadioGroup>
        {to !== "everyone" && (
          <CheckboxGroup
            aria-label={FOR.find((f) => f.value === to)!.label}
            value={values}
            onValueChange={(next) => set({ chosen: { ...chosen, [to]: next } })}
            className="-mx-1 flex max-h-64 flex-wrap gap-2 overflow-y-auto px-1 pt-0.5 pb-1"
          >
            {choices(to, projects, values).map((o) => (
              <Checkbox key={o.value} value={o.value} aria-label={o.ref ? `${o.label} (${o.ref})` : o.label} className={CHOICE}>
                <span aria-hidden className="grid size-4 shrink-0 place-items-center rounded-sm edge border-current text-2xs leading-none font-bold">
                  <span className="opacity-0 group-data-checked:opacity-100">✓</span>
                </span>
                <span className="min-w-0 truncate">{o.label}</span>
                {o.ref && <span className="font-mono text-2xs opacity-80">{o.ref}</span>}
              </Checkbox>
            ))}
          </CheckboxGroup>
        )}
      </div>
      {now && (
        <Labelled name="Why it changes" hint="(optional), for the history">
          <input value={note} maxLength={200} onChange={(e) => set({ note: e.target.value })} data-testid="rule-note" className={cx(FIELD, "max-md:min-h-11")} />
        </Labelled>
      )}
      <div role="status" className="space-y-1 text-sm">
        {warnings.length > 0 && (
          <p data-testid="rule-warning" className="font-medium text-bad">
            Something in it looks like {listed(warnings.map((w) => w.found), "and")}. Every agent reads the rules, and they may stand in repositories: say where it is kept instead.
          </p>
        )}
        {complete && preview.data && (
          <div data-testid="rule-reach" className="text-muted">
            {reachWords(preview.data.reach).map((line) => (
              <p key={line}>{line}</p>
            ))}
          </div>
        )}
        {complete && preview.isError && <p className="text-bad">{errorMessage(preview.error)}</p>}
      </div>
      {theirs && (
        <div role="alert" data-testid="rule-changed" className="space-y-2 rounded-xl edge border-line bg-panel2 px-3 py-2.5 text-sm">
          <p>
            <span className="font-semibold">This rule was changed meanwhile.</span> It is now:
          </p>
          <p className="whitespace-pre-wrap wrap-anywhere">
            <span className="font-medium">{theirs.title}</span>
            {theirs.text && `\n${theirs.text}`}
            {theirs.scope.to !== "everyone" && `\nfor ${forWhom(theirs.scope, names)}`}
          </p>
          <Button small data-testid="rule-take-theirs" className="max-md:min-h-11 max-md:px-3.5" onClick={() => onTakeTheirs(theirs)}>
            Start from these words
          </Button>
        </div>
      )}
      {isGone && (
        <p role="alert" className="text-sm">
          <span className="font-semibold">This rule was taken out meanwhile.</span> What you wrote is saved as a new rule.
        </p>
      )}
      {conflict && (theirs || isGone) ? null : conflict ? (
        <div data-testid="rule-conflict">
          <ErrorNote>Another version was saved meanwhile. The rules on this page are those now; what you wrote is still here. Save again to add it to them.</ErrorNote>
        </div>
      ) : (
        error != null && <ErrorNote>{errorMessage(error)}</ErrorNote>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" kind="primary" data-testid="rule-save" className="max-md:min-h-11" disabled={!complete || saving}>
          {saving ? "Saving…" : theirs ? `Replace it with mine, as version ${current.version + 1}` : `Save as version ${current.version + 1}`}
        </Button>
        <Button kind="ghost" data-testid="rule-cancel" className="max-md:min-h-11" onClick={onClose}>
          Cancel
        </Button>
        {onRemove && (
          <Button kind="ghost" data-testid="rule-remove" className="ml-auto text-bad hover:text-bad max-md:min-h-11" disabled={saving} onClick={onRemove}>
            Take it out
          </Button>
        )}
      </div>
    </form>
  );
}
