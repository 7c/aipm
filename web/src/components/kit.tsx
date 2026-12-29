/*
 * Small wrappers that dress the behaviour library's parts (@ui-sdk/react) in AIPM's
 * style: a select, a disclosure, one shared confirm dialog and the toast stack.
 */
import type { ReactNode } from "react";
import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  createConfirm,
} from "@ui-sdk/react/alert-dialog";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectGroupLabel,
  SelectItem,
  SelectItemIndicator,
  SelectTrigger,
  SelectValue,
} from "@ui-sdk/react/select";
import { Toast, ToastAction, ToastDescription, ToastRegion, ToastTitle, toast } from "@ui-sdk/react/toast";
import { cx } from "../lib/cx";
import { AgentFace } from "./Bot";
import { buttonClass } from "./ui";

export { toast };

export function Chevron({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 12 12" className={cx("size-3 shrink-0", className)} aria-hidden>
      <path d="M4 2l4 4-4 4" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export interface PickerOption {
  value: string;
  label: string;
  hint?: string;
  /** Options with a group are listed under its label, groups in the order they first appear. */
  group?: { key: string; label: string };
  /** Shown before the label in the list, for example a check mark. */
  mark?: ReactNode;
}

/** The options in groups of consecutive keys, in the order the groups first appear. */
function grouped(options: PickerOption[]): { key: string; label: string; options: PickerOption[] }[] {
  const out: { key: string; label: string; options: PickerOption[] }[] = [];
  for (const o of options) {
    const key = o.group?.key ?? "";
    let g = out.find((x) => x.key === key);
    if (!g) out.push((g = { key, label: o.group?.label ?? "", options: [] }));
    g.options.push(o);
  }
  return out;
}

/** A select: trigger shows the chosen label, the list opens in the top layer. */
export function Picker({
  label,
  value,
  onChange,
  options,
  testId,
  className,
  small,
  onRail,
  placeholder,
}: {
  /** Accessible name; the trigger itself only shows the chosen option. */
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: PickerOption[];
  testId: string;
  className?: string;
  small?: boolean;
  /** On the dark bar at the side. */
  onRail?: boolean;
  /** What the trigger says while nothing is chosen. */
  placeholder?: string;
}) {
  const item = (o: PickerOption) => (
    <SelectItem key={o.value} value={o.value} label={o.label} data-testid={`${testId}-option-${o.value}`} className="popup-item max-md:min-h-11">
      {o.mark}
      <span className="min-w-0 flex-1">
        <span className="block">{o.label}</span>
        {o.hint && <span className="block text-xs font-normal opacity-80">{o.hint}</span>}
      </span>
      <SelectItemIndicator className="font-bold">✓</SelectItemIndicator>
    </SelectItem>
  );
  const groups = options.some((o) => o.group) ? grouped(options) : null;
  return (
    <Select
      items={options.map((o) => ({ value: o.value, label: o.label }))}
      value={value}
      onValueChange={(next: unknown) => {
        if (typeof next === "string") onChange(next);
      }}
    >
      <SelectTrigger
        aria-label={label}
        data-testid={testId}
        data-value={value}
        className={cx(
          "control pressable inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-xl text-left",
          onRail ? "justify-between border-rail-on text-rail-muted hover:text-white" : "bg-panel font-semibold text-fg",
          small ? "px-2 py-0.5 text-xs" : "px-3 py-1.5 text-sm max-md:min-h-11",
          className,
        )}
      >
        <span className="min-w-0 truncate">
          {value === "" && placeholder ? <span className="text-muted">{placeholder}</span> : <SelectValue />}
        </span>
        <Chevron className="rotate-90" />
      </SelectTrigger>
      <SelectContent
        sideOffset={6}
        align="start"
        className="popup max-h-(--available-height) max-w-[min(24rem,calc(100vw-1.5rem))] min-w-(--anchor-width) overflow-y-auto"
      >
        {groups
          ? groups.map((g) => (
              <SelectGroup key={g.key} data-testid={`${testId}-group-${g.key}`} className="not-first:mt-1 not-first:border-t not-first:border-line not-first:pt-1">
                <SelectGroupLabel className="px-3 pt-1.5 pb-0.5 text-2xs font-semibold text-muted">
                  {g.label}
                </SelectGroupLabel>
                {g.options.map(item)}
              </SelectGroup>
            ))
          : options.map(item)}
      </SelectContent>
    </Select>
  );
}

/** A disclosure: one line that opens to show more. */
export function Fold({
  summary,
  children,
  defaultOpen,
  testId,
  className,
  triggerClassName,
  onOpenChange,
}: {
  summary: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  testId?: string;
  className?: string;
  triggerClassName?: string;
  onOpenChange?: (open: boolean) => void;
}) {
  return (
    <Collapsible defaultOpen={defaultOpen} onOpenChange={onOpenChange} className={className}>
      <CollapsibleTrigger
        data-testid={testId}
        className={cx(
          "group inline-flex items-center gap-1.5 rounded-lg text-left text-xs font-medium text-muted hover:text-fg",
          triggerClassName,
        )}
      >
        <Chevron className="transition-transform group-data-open:rotate-90" />
        {summary}
      </CollapsibleTrigger>
      <CollapsiblePanel>{children}</CollapsiblePanel>
    </Collapsible>
  );
}

interface Question {
  title: string;
  description: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  /** Agreeing counts only after a moment, as a tap may have been meant for what was there before. */
  careful?: boolean;
}

const ask = createConfirm<Question>();
/** Until when a careful question does not take yes for an answer. */
let tooSoon = 0;
const READING = 600;

/** Ask a yes/no question in the one shared alert dialog. Resolves true only on the agreeing button. */
export function askConfirm(question: Question): Promise<boolean> {
  tooSoon = question.careful ? Date.now() + READING : 0;
  return ask(question);
}

/** The question asked before an ended session is resumed headlessly; `who` names it ("Claude"). */
export function confirmWake(who: string): Promise<boolean> {
  return askConfirm({
    title: `Wake ${who}?`,
    description:
      "This resumes the ended session without a terminal, so the agent works unattended until it stops. It starts by reading the messages waiting for it.",
    confirmLabel: "Wake agent",
  });
}

export function ConfirmHost() {
  return (
    <AlertDialog
      controller={ask.controller}
      onOpenChange={(open, details) => {
        // A double click on the button that asks: its second click may land on an answer, as the
        // dialog opens wherever there is room. Nobody has read the question by then.
        // A phone may report it as two single clicks, hence the moment a careful question takes.
        if (open || !(details.event instanceof MouseEvent)) return;
        const agrees = details.event.target instanceof Element && details.event.target.closest("[data-testid=confirm-ok]") !== null;
        if (details.event.detail > 1 || (agrees && Date.now() < tooSoon)) details.cancel();
      }}
    >
      <AlertDialogBackdrop className="backdrop" />
      <AlertDialogContent<Question>
        data-testid="confirm-dialog"
        className="popup popup-center w-[min(26rem,calc(100vw-1.5rem))] p-4"
      >
        {(state) => (
          <>
            <div className="flex items-start gap-3">
              <AgentFace mood="asking" size={40} still />
              <div className="min-w-0 flex-1">
                <AlertDialogTitle className="text-lg leading-tight font-semibold">
                  {state.payload?.title}
                </AlertDialogTitle>
                <AlertDialogDescription className="mt-1 text-sm text-muted">
                  {state.payload?.description}
                </AlertDialogDescription>
              </div>
            </div>
            <div className="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
              <AlertDialogClose data-testid="confirm-cancel" className={buttonClass("default")}>
                Cancel
              </AlertDialogClose>
              <AlertDialogClose
                value="confirm"
                data-testid="confirm-ok"
                className={buttonClass(state.payload?.danger ? "danger" : "primary")}
              >
                {state.payload?.confirmLabel ?? "OK"}
              </AlertDialogClose>
            </div>
          </>
        )}
      </AlertDialogContent>
    </AlertDialog>
  );
}

/** The toast stack. Call `toast.success("…")` from anywhere. */
export function Toasts() {
  return (
    <ToastRegion side="bottom" align="center" aria-label="Notifications">
      {() => (
        <Toast
          data-testid="toast"
          // It floats over the page, and only what went wrong has a colour.
          className="card flex items-center gap-3 rounded-2xl bg-panel px-3.5 py-2.5 text-fg shadow-(--popup-shadow) data-[type=error]:border-bad data-[type=error]:bg-bad-soft data-[type=error]:text-bad"
        >
          <div className="min-w-0 flex-1">
            <ToastTitle className="text-sm font-semibold" />
            <ToastDescription className="text-xs break-words" />
          </div>
          {/* What it offers, such as Undo: only a toast that has an action shows one. */}
          <ToastAction data-testid="toast-action" className={buttonClass("default", true, "shrink-0 max-md:min-h-11 max-md:px-3.5")} />
        </Toast>
      )}
    </ToastRegion>
  );
}
