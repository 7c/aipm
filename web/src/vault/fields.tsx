import { useState, type ReactNode } from "react";
import { Picker } from "../components/kit";
import { TextArea, TextField } from "../components/TextField";
import { Tick } from "../components/Tick";
import { Button } from "../components/ui";
import { span } from "../lib/time";
import type { Driver, Field, Values } from "./api";
import { lengths } from "./words";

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
        className="min-h-11 w-full justify-between"
      />
    </Labelled>
  );
}

/** A checkbox with its words beside it, all of which can be pressed. */
export function Choice({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (on: boolean) => void }) {
  return (
    <label className="-ml-2 flex min-h-11 cursor-pointer items-start gap-1 text-sm">
      <Tick label={label} checked={checked} onChange={onChange} />
      <span className="pt-3">
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
    </label>
  );
}

/** Taking something back needs no passkey: it only takes power away. */
export function TakeAway({ says, also, confirm, onCancel, onTake }: { says: string; also: string; confirm: string; onCancel: () => void; onTake: (end: boolean) => Promise<unknown> }) {
  const [end, setEnd] = useState(false);
  return (
    <div className="mt-2 basis-full space-y-2">
      <p className="text-sm">{says}</p>
      <Choice label={also} checked={end} onChange={setEnd} />
      <div className="flex justify-end gap-2">
        <Button className="min-h-11" onClick={onCancel}>
          Cancel
        </Button>
        <Button kind="danger" className="min-h-11" onClick={() => onTake(end)}>
          {confirm}
        </Button>
      </div>
    </div>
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
            className="min-h-11 w-full justify-between"
          />
        </Labelled>
      );
    if (f.long)
      return (
        <TextArea key={f.name} label={label} hint={f.help} mono autoComplete="off" autoCapitalize="none" spellCheck={false} value={values[f.name] ?? ""} onChange={(e) => set(e.target.value)} />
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
