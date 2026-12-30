import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { errorMessage } from "../api/client";
import { useSecurity, useSecurityActions } from "../api/queries";
import { CopyRef } from "../components/CopyRef";
import { Chevron, Picker, toast } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { PictureTray } from "../components/Pictures";
import { Exchange } from "../components/TodoAnswer";
import { Button, Empty, ErrorNote, Loading, Pill, Ref, Rows, Titled } from "../components/ui";
import { copyToClipboard } from "../lib/clipboard";
import { cx } from "../lib/cx";
import { usePictures, wordsFor } from "../lib/pictures";
import {
  filterOf,
  filterParams,
  groupFindings,
  GROUPS,
  isFiltering,
  KINDS,
  kindWord,
  matchesFilter,
  NO_FILTER,
  ORDERS,
  referenceText,
  reportText,
  SEVERITY_OPTIONS,
  severityLabel,
  SHOWS,
  sortFindings,
  waitingCount,
  type Finding,
  type SecurityFilter,
} from "../lib/security";
import type { Tone } from "../lib/status";
import { sessionIdLabel } from "../lib/status";
import { Ago } from "../lib/time";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "w-full rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";
const SMALL = "max-md:min-h-11 max-md:px-3.5";
const ANY = "@any";
/** How many rows a group shows before it is asked for more. */
const ROWS_AT_FIRST = 50;

type Actions = ReturnType<typeof useSecurityActions>;

/**
 * How severe a finding is. Red for what is serious, and no amber: on this board amber means that
 * the human is needed, and a finding can be severe and dealt with.
 */
const SEVERITY_TONE: Record<Finding["severity"], Tone> = { critical: "bad", high: "bad", medium: "neutral", low: "faint", info: "faint" };

function Severity({ severity }: { severity: Finding["severity"] }) {
  return (
    <Pill tone={SEVERITY_TONE[severity]} data-testid="finding-severity" data-severity={severity} className={cx(severity === "critical" && "font-bold uppercase")}>
      {severityLabel(severity)}
    </Pill>
  );
}

/** Who a finding waits for, or what became of it. Only what waits for the human is amber. */
function Waits({ finding }: { finding: Finding }) {
  const said = finding.words.some((w) => !w.human);
  const [tone, words]: [Tone, string] =
    finding.waits_on === "human"
      ? ["warn", finding.seen_at ? (said ? "An agent wrote" : "To look at again") : "New"]
      : finding.state === "addressed"
        ? ["ok", "Addressed"]
        : finding.state === "dismissed"
          ? ["faint", "Dismissed"]
          : finding.waits_on === "agent"
            ? ["neutral", "Waiting for an agent"]
            : ["faint", ""];
  if (!words) return null;
  return (
    <Pill tone={tone} data-testid="finding-waits">
      {words}
    </Pill>
  );
}

/** A question for the agents of the project that reported a finding. */
function AskBox({ finding, actions, onClose }: { finding: Finding; actions: Actions; onClose: () => void }) {
  const [words, setWords] = useState("");
  const pictures = usePictures(finding.project_handle);
  const trimmed = words.trim() || (pictures.ids.length > 0 ? wordsFor(pictures.ids.length) : "");
  const busy = actions.ask.isPending || pictures.busy;
  const send = () => {
    if (busy || !trimmed) return;
    actions.ask.mutate(
      { id: finding.id, text: trimmed, ...(pictures.ids.length > 0 ? { pictures: pictures.ids } : {}) },
      {
        onSuccess: () => {
          pictures.clear();
          onClose();
        },
      },
    );
  };
  return (
    <div className="space-y-2" onPaste={pictures.onPaste} onDrop={pictures.onDrop}>
      <textarea
        value={words}
        autoFocus
        onChange={(e) => setWords(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            send();
          } else if (e.key === "Escape") {
            onClose();
          }
        }}
        rows={2}
        maxLength={4000}
        placeholder="Ask the agents of its project…"
        aria-label={`Ask about ${finding.title}`}
        data-testid="finding-question"
        className={cx(FIELD, "resize-y")}
      />
      <PictureTray pictures={pictures} hint />
      <p className="text-xs text-muted">
        It goes to the agents of {finding.project_name}, with the report as it was written.
      </p>
      {actions.ask.isError && <ErrorNote>{errorMessage(actions.ask.error)}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="finding-question-send" className={SMALL} disabled={busy || !trimmed} onClick={send}>
          Ask
        </Button>
        <Button small kind="ghost" className={SMALL} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

/** What was done about a finding, or why nothing: a note is welcome and not needed. */
function CloseBox({ finding, as, actions, onClose }: { finding: Finding; as: "addressed" | "dismissed"; actions: Actions; onClose: () => void }) {
  const [note, setNote] = useState("");
  const send = () => {
    if (actions.change.isPending) return;
    actions.change.mutate(
      { id: finding.id, state: as, ...(note.trim() ? { note: note.trim() } : {}) },
      {
        onSuccess: () => {
          onClose();
          // It leaves the list of what is not dealt with: a press by mistake would be gone unseen.
          toast({
            id: `security-${finding.id}`,
            title: as === "addressed" ? "Marked as addressed" : "Dismissed",
            description: `${finding.title} (${finding.code})`,
            duration: 8_000,
            action: { label: "Open again", onAction: () => actions.change.mutate({ id: finding.id, state: "open" }) },
          });
        },
      },
    );
  };
  return (
    <div className="space-y-2">
      <textarea
        value={note}
        autoFocus
        onChange={(e) => setNote(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            send();
          } else if (e.key === "Escape") {
            onClose();
          }
        }}
        rows={2}
        maxLength={1000}
        placeholder={as === "addressed" ? "What was done about it (optional)" : "Why there is nothing to do (optional)"}
        aria-label={as === "addressed" ? `What was done about ${finding.title}` : `Why ${finding.title} needs nothing`}
        data-testid="finding-note"
        className={cx(FIELD, "resize-y")}
      />
      {actions.change.isError && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="finding-close-confirm" className={SMALL} disabled={actions.change.isPending} onClick={send}>
          {as === "addressed" ? "Mark as addressed" : "Dismiss"}
        </Button>
        <Button small kind="ghost" className={SMALL} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

/** A finding opened: all an agent wrote of it, the exchange, and what the human can do with it. */
function Opened({ finding, actions }: { finding: Finding; actions: Actions }) {
  const [doing, setDoing] = useState<"" | "ask" | "addressed" | "dismissed">("");
  const gone = !finding.project_id;
  const copy = async () => {
    const ok = await copyToClipboard(reportText(finding));
    if (ok) toast.success("Report copied", { description: "The finding as text, without its project and what you asked." });
    else toast.error("Could not copy", { description: "The browser refused the clipboard. Select the details and copy them by hand." });
  };
  return (
    <div className="max-w-3xl space-y-3 pt-2">
      {/* An agent's words, perhaps steered by who they are about: shown sanitized, and nothing in them is fetched or followed. */}
      <div data-testid="finding-details">
        <Markdown inert className="max-w-[75ch] text-sm">
          {finding.details}
        </Markdown>
      </div>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
        <dt className="text-muted">Seen with</dt>
        <dd data-testid="finding-stack" className="flex flex-wrap gap-x-3 gap-y-0.5">
          {finding.stack.map((p, i) => (
            <span key={i} className="break-all">
              {p.name} <span className="font-mono text-[0.92em]">{p.version}</span>
            </span>
          ))}
        </dd>
        {finding.reference && (
          <>
            <dt className="text-muted">Reference</dt>
            {/* Shown as text: an address an agent wrote is not a link to follow at a tap. */}
            <dd data-testid="finding-reference" className="font-mono text-[0.92em] break-all">
              {finding.reference}
            </dd>
          </>
        )}
        <dt className="text-muted">Reported</dt>
        <dd>
          <Ago iso={finding.created_at} /> by {sessionIdLabel(finding.reported_by) || "an agent"}
          {finding.times > 1 && finding.again_at && (
            <span data-testid="finding-times">
              , and {finding.times - 1} more {finding.times === 2 ? "time" : "times"}, last <Ago iso={finding.again_at} />
            </span>
          )}
        </dd>
      </dl>
      {finding.state !== "open" && (
        <p data-testid="finding-closed" className="text-sm text-muted">
          You {finding.state === "addressed" ? "addressed" : "dismissed"} it
          {finding.closed_at && (
            <>
              {" "}
              <Ago iso={finding.closed_at} />
            </>
          )}
          {finding.closed_note && (
            <>
              : <span className="text-fg">{finding.closed_note}</span>
            </>
          )}
        </p>
      )}
      {finding.words.length > 0 && (
        <div className="max-w-2xl">
          <Exchange replies={finding.words.map((w) => ({ ...w, kind: "reply" as const }))} />
        </div>
      )}
      {gone && <p className="text-sm text-muted">Its project is gone, so there is nobody to ask.</p>}
      {/* Something arrived while it stood open. Whether the human read it, only they can say. */}
      {finding.waits_on === "human" && !actions.change.isPending && (
        <Button small data-testid="finding-seen" className={SMALL} onClick={() => actions.change.mutate({ id: finding.id, seen: true })}>
          Mark as read
        </Button>
      )}
      {doing === "ask" && <AskBox finding={finding} actions={actions} onClose={() => setDoing("")} />}
      {(doing === "addressed" || doing === "dismissed") && <CloseBox finding={finding} as={doing} actions={actions} onClose={() => setDoing("")} />}
      {doing === "" && (
        <div className="-ml-3 flex flex-wrap">
          {!gone && (
            <Button small kind="ghost" data-testid="finding-ask" className={SMALL} onClick={() => setDoing("ask")}>
              Ask about it
            </Button>
          )}
          <Button small kind="ghost" data-testid="finding-copy" className={SMALL} title="Copy the finding as text, to hand to whoever fixes it" onClick={() => void copy()}>
            Copy report
          </Button>
          {finding.state === "open" ? (
            <>
              <Button small kind="ghost" data-testid="finding-address" className={SMALL} onClick={() => setDoing("addressed")}>
                Addressed
              </Button>
              <Button small kind="ghost" data-testid="finding-dismiss" className={SMALL} onClick={() => setDoing("dismissed")}>
                Dismiss
              </Button>
            </>
          ) : (
            <Button small kind="ghost" data-testid="finding-reopen" className={SMALL} disabled={actions.change.isPending} onClick={() => actions.change.mutate({ id: finding.id, state: "open" })}>
              Open again
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

function FindingRow({ finding, actions, open, toggle, named }: { finding: Finding; actions: Actions; open: boolean; toggle: () => void; /** The address names it. */ named: boolean }) {
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (named) row.current?.scrollIntoView?.({ block: "center" });
  }, [named]);
  const closed = finding.state !== "open";
  return (
    <li ref={row} data-testid={`finding-${finding.code}`} data-state={finding.state} data-waits={finding.waits_on ?? ""} className="py-3">
      <div className="flex items-start gap-1">
        <button
          type="button"
          aria-expanded={open}
          aria-label={`${open ? "Close" : "Open"} ${finding.title}`}
          data-testid="finding-open"
          onClick={toggle}
          className="-mt-1.5 -ml-2 grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-neutral-fill hover:text-fg max-md:-mt-2.5 max-md:size-11"
        >
          <Chevron className={cx("transition-transform", open && "rotate-90")} />
        </button>
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Severity severity={finding.severity} />
            {/* After the title where there is room for one line, before it on a phone. */}
            <span className="contents md:order-last md:inline-flex">
              <Waits finding={finding} />
            </span>
            <span className="flex min-w-0 items-start gap-1 max-md:order-last max-md:basis-full md:items-center">
              <span className={cx("min-w-0 text-sm font-medium max-md:flex-1", closed && "text-muted")}>
                <Titled title={finding.title} code={finding.code} />
              </span>
              <span className="max-md:-my-2.5">
                <CopyRef text={referenceText(finding)} name={`${finding.title} (${finding.code})`} />
              </span>
            </span>
          </div>
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-xs text-muted">
            <span data-testid="finding-about" className="min-w-0 break-all">
              {kindWord(finding.kind)} <span className="font-mono text-[0.92em] text-fg">{finding.name}</span> <span className="font-mono text-[0.92em]">{finding.version}</span>
            </span>
            {finding.project_id ? (
              <Link to={`/p/${finding.project_handle}`} className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center">
                {finding.project_name} <Ref>{finding.project_handle}</Ref>
              </Link>
            ) : (
              <span>
                {finding.project_name} <Ref>{finding.project_handle}</Ref> (gone)
              </span>
            )}
            <Ago iso={finding.created_at} />
            {finding.times > 1 && <span>reported {finding.times} times</span>}
          </div>
          {open && <Opened finding={finding} actions={actions} />}
        </div>
      </div>
    </li>
  );
}

function Filters({ f, change, projects }: { f: SecurityFilter; change: (next: Partial<SecurityFilter>) => void; projects: { handle: string; name: string }[] }) {
  const pick =
    <K extends "severity" | "kind" | "project" | "show" | "group" | "order">(key: K) =>
    (value: string) =>
      change({ [key]: value === ANY ? "" : value } as Partial<SecurityFilter>);
  const options = (some: { value: string; label: string }[]) => some.map((o) => ({ value: o.value || ANY, label: o.label }));
  return (
    <div className="flex flex-col gap-2 xl:flex-row xl:items-center" role="search" aria-label="Narrow the findings down" data-testid="security-filters">
      <label className="relative block min-w-0 flex-1">
        <svg viewBox="0 0 16 16" className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden>
          <circle cx="7" cy="7" r="4.5" />
          <path d="M10.5 10.5 14 14" />
        </svg>
        <input
          type="search"
          value={f.q}
          onChange={(e) => change({ q: e.target.value })}
          placeholder="Find by words, name, version or code…"
          aria-label="Find findings by words in their title, name, version, details, stack or exchange"
          data-testid="security-search"
          className="w-full rounded-xl border border-ink bg-panel py-1.5 pr-2.5 pl-8 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem]"
        />
      </label>
      <div className="flex flex-wrap items-center gap-2">
        <Picker label="Which to show" testId="security-filter-show" value={f.show || ANY} onChange={pick("show")} options={options(SHOWS)} />
        <Picker label="How severe" testId="security-filter-severity" value={f.severity || ANY} onChange={pick("severity")} options={options(SEVERITY_OPTIONS)} />
        <Picker label="What kind of thing" testId="security-filter-kind" value={f.kind || ANY} onChange={pick("kind")} options={[{ value: ANY, label: "Any kind" }, ...KINDS.map((k) => ({ value: k.value, label: k.many }))]} />
        {projects.length > 1 && (
          <Picker
            label="Which project reported it"
            testId="security-filter-project"
            value={f.project || ANY}
            onChange={pick("project")}
            options={[{ value: ANY, label: "Any project" }, ...projects.map((p) => ({ value: p.handle, label: p.name }))]}
          />
        )}
        <Picker label="In which groups" testId="security-filter-group" value={f.group || ANY} onChange={pick("group")} options={options(GROUPS)} />
        <Picker label="In which order" testId="security-filter-order" value={f.order || ANY} onChange={pick("order")} options={options(ORDERS)} />
      </div>
    </div>
  );
}

function Group({ label, findings, actions, opened, toggle, named }: { label: string; findings: Finding[]; actions: Actions; opened: Set<string>; toggle: (code: string) => void; named: string }) {
  const [all, setAll] = useState(false);
  // What is open is shown wherever it stands in the list: the address may name the last one, and
  // what is not on the page cannot have been looked at.
  const shown = all ? findings : findings.filter((x, i) => i < ROWS_AT_FIRST || opened.has(x.code));
  return (
    <section data-testid={label ? "security-group" : "security-list"} aria-label={label || "Findings"}>
      {label && (
        <h2 className="mb-1.5 flex items-baseline gap-2 text-lg leading-none font-semibold">
          <span className="min-w-0 break-words">{label}</span>
          <span className="text-xs font-normal text-muted tabular-nums">{findings.length}</span>
        </h2>
      )}
      <Rows>
        <ul className="divide-y divide-line">
          {shown.map((x) => (
            <FindingRow key={x.id} finding={x} actions={actions} open={opened.has(x.code)} toggle={() => toggle(x.code)} named={x.code === named} />
          ))}
        </ul>
      </Rows>
      {shown.length < findings.length && (
        <Button small kind="ghost" data-testid="security-more" className={cx(SMALL, "mt-1")} onClick={() => setAll(true)}>
          Show {findings.length - shown.length} more
        </Button>
      )}
    </section>
  );
}

/**
 * The Security list: what agents found in things of third parties while they worked, such as a
 * package, a service or a docker image. Agents report here and cannot read it back; the human
 * narrows it down, asks back, copies a finding for whoever fixes it and says when it is dealt with.
 */
export function Security() {
  const { data, isPending, isError, error } = useSecurity();
  const actions = useSecurityActions();
  const [params, setParams] = useSearchParams();
  const f = useMemo(() => filterOf(params), [params]);
  // The finding that the address names is opened once, where it stands.
  const [openCode] = useState(() => (params.get("open") ?? "").toUpperCase());
  // Which findings are open. Kept here, so that another order or group does not close them.
  const [opened, setOpened] = useState(() => new Set(openCode ? [openCode] : []));
  // What was opened stays in the list until the list is narrowed down anew. Opening a finding counts
  // as looking at it, and among those that wait for the human it would be gone at that moment. It
  // stays as it stood when it was opened: dealt with, it leaves like any other. The one that the
  // address names stays whatever becomes of it.
  const [kept, setKept] = useState(() => new Map<string, string>(openCode ? [[openCode, ANY]] : []));
  const change = (next: Partial<SecurityFilter>) => {
    if (Object.keys(next).some((key) => key !== "group" && key !== "order")) setKept(new Map());
    setParams(filterParams({ ...f, ...next }, params), { replace: true });
  };
  const { mutate } = actions.change;
  const list = useMemo(() => data ?? [], [data]);
  // Whoever opens a finding has looked at it: it waits for them no longer. Only that act says so,
  // not that it stood open in a tab when an agent wrote.
  const look = (code: string) => {
    const finding = list.find((x) => x.code === code);
    if (finding?.waits_on === "human") mutate({ id: finding.id, seen: true });
  };
  const toggle = (code: string) => {
    if (!opened.has(code)) {
      look(code);
      const state = list.find((x) => x.code === code)?.state;
      if (state && !kept.has(code)) setKept((before) => new Map(before).set(code, state));
    }
    setOpened((before) => {
      const next = new Set(before);
      if (!next.delete(code)) next.add(code);
      return next;
    });
  };
  // The one that the address opened was opened by who followed the address.
  const named = list.find((x) => x.code === openCode);
  const lookedAtNamed = useRef(false);
  useEffect(() => {
    if (!named || lookedAtNamed.current) return;
    lookedAtNamed.current = true;
    if (named.waits_on === "human") mutate({ id: named.id, seen: true });
  }, [named, mutate]);

  const projects = useMemo(() => {
    const seen = new Map<string, string>();
    for (const x of list) seen.set(x.project_handle, x.project_name);
    return [...seen].map(([handle, name]) => ({ handle, name })).sort((a, b) => a.name.localeCompare(b.name));
  }, [list]);
  const groups = useMemo(() => {
    const shown = sortFindings(
      list.filter((x) => matchesFilter(x, f) || kept.get(x.code) === ANY || kept.get(x.code) === x.state),
      f.order,
    );
    return { count: shown.length, groups: groupFindings(shown, f.group).filter((g) => g.findings.length > 0) };
  }, [list, f, kept]);

  if (isPending) return <Loading />;
  if (isError) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  const waiting = waitingCount(list);
  return (
    <div className="space-y-5" data-testid="security-page">
      <header className="space-y-1.5">
        <h1 className="text-2xl font-bold">Security</h1>
        <p className="max-w-prose text-sm text-muted">
          What agents found in things of third parties while they worked: packages, services, images, tools. They report here and cannot read it back. This list is yours.
        </p>
      </header>
      {list.length === 0 ? (
        <div data-testid="security-empty">
          <Empty title="Nothing was reported yet">
            When an agent meets a security problem in something that is not the project's own, it reports it here with how severe it is and which versions it saw.
          </Empty>
        </div>
      ) : (
        <>
          <Filters f={f} change={change} projects={projects} />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
            <span data-testid="security-count" aria-live="polite" className="tabular-nums">
              Showing {groups.count} of {list.length}
            </span>
            {waiting > 0 && f.show !== "needs" && (
              <Button small kind="ghost" data-testid="security-show-waiting" className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order, show: "needs" })}>
                {waiting} {waiting === 1 ? "waits" : "wait"} for you
              </Button>
            )}
            {isFiltering(f) && (
              <Button small kind="ghost" data-testid="security-clear" className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order })}>
                Clear
              </Button>
            )}
          </div>
          {groups.count === 0 ? (
            <div data-testid="security-none" className="space-y-2 rounded-2xl border border-dashed border-line px-4 py-6 text-center text-sm text-muted">
              {/* Nothing chosen and nothing shown: all of it is dealt with, and the way on is to what is closed. */}
              <p>{isFiltering(f) ? "Nothing matches." : "Every finding is dealt with."}</p>
              <Button small className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order, ...(isFiltering(f) ? {} : { show: "all" as const }) })}>
                {isFiltering(f) ? "Show the whole list" : "Show what is dealt with"}
              </Button>
            </div>
          ) : (
            <div className="space-y-6">
              {groups.groups.map((g) => (
                <Group key={g.key} label={g.label} findings={g.findings} actions={actions} opened={opened} toggle={toggle} named={openCode} />
              ))}
            </div>
          )}
        </>
      )}
    </div>
  );
}
