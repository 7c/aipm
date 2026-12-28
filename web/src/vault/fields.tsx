import { useId, type ComponentProps, type ReactNode } from "react";
import { Picker } from "../components/kit";
import { cx } from "../lib/cx";
import type { Driver, Field, Values } from "./api";
import { lengths, span } from "./words";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "min-h-11 w-full rounded-xl border border-ink bg-panel px-3 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";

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

/** A label over something that is no input of its own, such as a select. */
export function Labelled({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <div className="space-y-1">
      <p className="text-sm font-medium" aria-hidden>
        {label}
      </p>
      {children}
      {hint && <p className="text-xs text-muted">{hint}</p>}
    </div>
  );
}

export function HoursPicker({ label, value, most, onChange, testId, hint }: { label: string; value: number; most: number; onChange: (hours: number) => void; testId: string; hint?: string }) {
  return (
    <Labelled label={label} hint={hint}>
      <Picker
        label={label}
        testId={testId}
        value={String(value)}
        onChange={(v) => onChange(Number(v))}
        options={lengths(most, value).map((h) => ({ value: String(h), label: span(h) }))}
        className="w-full justify-between"
      />
    </Labelled>
  );
}

/** The fields that a kind of service asks for: they come from its driver, so a new kind needs nothing here. */
export function DriverFields({ fields, values, onChange, testId }: { fields: Field[]; values: Values; onChange: (values: Values) => void; testId: string }) {
  return fields.map((f) => {
    const label = f.required || f.choices ? f.title : `${f.title} (optional)`;
    const set = (value: string) => onChange({ ...values, [f.name]: value });
    if (f.choices)
      return (
        <Labelled key={f.name} label={label} hint={f.help}>
          <Picker
            label={label}
            testId={`${testId}-${f.name}`}
            value={values[f.name] ?? ""}
            onChange={set}
            placeholder="Choose…"
            options={f.choices.map((c) => ({ value: c.value, label: c.title }))}
            className="w-full justify-between"
          />
        </Labelled>
      );
    return (
      <TextField
        key={f.name}
        label={label}
        hint={f.help}
        mono={!f.secret}
        // An admin login is typed here for the vault alone: the browser is not to keep it.
        type={f.secret ? "password" : "text"}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        value={values[f.name] ?? ""}
        onChange={(e) => set(e.target.value)}
      />
    );
  });
}

/** Only what was filled in is sent. */
export function filled(values: Values): Values {
  return Object.fromEntries(Object.entries(values).filter(([, value]) => value !== ""));
}

export const missing = (fields: Field[], values: Values) => fields.some((f) => f.required && !values[f.name]?.trim());

export const kindOf = (drivers: Driver[] | undefined, kind: string) => drivers?.find((d) => d.kind === kind);
