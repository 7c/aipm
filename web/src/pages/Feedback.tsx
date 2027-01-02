import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useTyped } from "../lib/typed";
import { errorMessage } from "../api/client";
import { useFeedback, useFeedbackActions } from "../api/queries";
import { CopyRef } from "../components/CopyRef";
import { askConfirm, Chevron, Picker, toast } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { PictureTray } from "../components/Pictures";
import { ExchangeItem } from "../components/TodoAnswer";
import { Button, Empty, ErrorNote, Loading, Pill, Ref, Rows, Titled } from "../components/ui";
import { copyToClipboard } from "../lib/clipboard";
import { cx } from "../lib/cx";
import {
  ABOUTS,
  aboutWord,
  feedbackMarkdown,
  filterOf,
  filterParams,
  groupFeedback,
  GROUPS,
  IMPACTS,
  impactLabel,
  isFiltering,
  kindLabel,
  KINDS,
  labelsIn,
  matchesFilter,
  newCount,
  NO_FILTER,
  ORDERS,
  referenceText,
  SHOWS,
  sortFeedback,
  stateLabel,
  stateWords,
  type Feedback as Entry,
  type FeedbackFilter,
  type State,
} from "../lib/feedback";
import { useKeepVisit, useOpenKey } from "../lib/named";
import { usePictures, wordsFor } from "../lib/pictures";
import type { Tone } from "../lib/status";
import { sessionIdLabel } from "../lib/status";
import { Ago } from "../lib/time";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "w-full rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]";
const SMALL = "max-md:min-h-11 max-md:px-3.5";
const ANY = "@any";
/** How many rows a group shows before it is asked for more. */
const ROWS_AT_FIRST = 50;

type Actions = ReturnType<typeof useFeedbackActions>;
type Word = Entry["words"][number];

const capital = (words: string) => words.charAt(0).toUpperCase() + words.slice(1);

/**
 * How a feedback stands, or what is new on it. Feedback asks nothing of the human, so nothing
 * here is amber: what is new to them has the colour of news, like an unread letter.
 */
function Stands({ entry }: { entry: Entry }) {
  const last = entry.words.filter((w) => !w.human).at(-1);
  const [tone, words]: [Tone, string] =
    entry.state === "withdrawn"
      ? ["faint", "Withdrawn"]
      : entry.waits_on === "human"
        ? ["info", !entry.seen_at ? "New" : last?.kind === "change" ? "Changed by its agent" : "An agent wrote"]
        : entry.waits_on === "agent"
          ? ["neutral", "Waiting for an agent"]
          : entry.state === "accepted"
            ? ["ok", "Accepted"]
            : entry.state === "open"
              ? ["faint", ""]
              : ["faint", stateLabel(entry.state)];
  if (!words) return null;
  return (
    <Pill tone={tone} data-testid="feedback-state">
      {words}
    </Pill>
  );
}

/**
 * The human's words on a feedback. Written on it, they stand there for whoever reads it, its
 * agents included when they look. Asked, they go to the agents of its project as a message.
 */
function WordsBox({ entry, ask, actions, onClose }: { entry: Entry; ask: boolean; actions: Actions; onClose: () => void }) {
  const [words, setWords] = useState("");
  const pictures = usePictures(entry.project_handle);
  const trimmed = words.trim() || (ask && pictures.ids.length > 0 ? wordsFor(pictures.ids.length) : "");
  const busy = actions.say.isPending || pictures.busy;
  const send = () => {
    if (busy || !trimmed) return;
    actions.say.mutate(
      { id: entry.id, text: trimmed, ...(ask ? { ask: true } : {}), ...(ask && pictures.ids.length > 0 ? { pictures: pictures.ids } : {}) },
      {
        onSuccess: () => {
          pictures.clear();
          onClose();
        },
      },
    );
  };
  return (
    <div className="max-w-2xl space-y-2" {...(ask ? { onPaste: pictures.onPaste, onDrop: pictures.onDrop } : {})}>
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
        rows={3}
        maxLength={4000}
        placeholder={ask ? "Ask the agents of its project…" : "What you found out, whom you told, what is next…"}
        aria-label={ask ? `Ask about ${entry.title}` : `Write on ${entry.title}`}
        data-testid="feedback-words"
        className={cx(FIELD, "resize-y")}
      />
      {ask && <PictureTray pictures={pictures} hint />}
      <p className="text-xs text-muted">
        {ask ? `It goes to the agents of ${entry.project_name}, with the feedback it is about.` : "It stands on the feedback. Its agents read it when they look at the feedback; nobody is sent anything."}
      </p>
      {/* One sender serves the whole page: what failed is said on the feedback it was for. */}
      {actions.say.isError && actions.say.variables?.id === entry.id && <ErrorNote>{errorMessage(actions.say.error)}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="feedback-words-send" className={SMALL} disabled={busy || !trimmed} onClick={send}>
          {ask ? "Ask" : "Write"}
        </Button>
        <Button small kind="ghost" className={SMALL} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

const VERDICTS: Record<Exclude<State, "open" | "withdrawn">, { button: string; placeholder: string; label: (title: string) => string; toast: string }> = {
  accepted: { button: "Accept", placeholder: "What you will do with it (optional)", label: (t) => `What you will do with ${t}`, toast: "Accepted" },
  done: { button: "Mark as done", placeholder: "What was done about it (optional)", label: (t) => `What was done about ${t}`, toast: "Marked as done" },
  declined: { button: "Decline", placeholder: "Why not (optional)", label: (t) => `Why ${t} is declined`, toast: "Declined" },
};

/** How a feedback stands from now on, with a line on it that its agents read too. */
function VerdictBox({ entry, as, actions, onClose }: { entry: Entry; as: keyof typeof VERDICTS; actions: Actions; onClose: () => void }) {
  const [note, setNote] = useState("");
  const verdict = VERDICTS[as];
  const send = () => {
    if (actions.change.isPending) return;
    actions.change.mutate(
      { id: entry.id, state: as, ...(note.trim() ? { note: note.trim() } : {}) },
      {
        onSuccess: () => {
          onClose();
          if (as === "accepted") return;
          // It leaves the list of what is open: a press by mistake would be gone unseen.
          toast({
            id: `feedback-${entry.id}`,
            title: verdict.toast,
            description: `${entry.title} (${entry.code})`,
            duration: 8_000,
            action: { label: "Open again", onAction: () => actions.change.mutate({ id: entry.id, state: "open" }) },
          });
        },
      },
    );
  };
  return (
    <div className="max-w-2xl space-y-2">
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
        placeholder={verdict.placeholder}
        aria-label={verdict.label(entry.title)}
        data-testid="feedback-note"
        className={cx(FIELD, "resize-y")}
      />
      <p className="text-xs text-muted">The agents of its project read how it stands, and this line with it.</p>
      {/* One sender serves the whole page: what failed is said on the feedback it was for, and here only if it was about how it stands. */}
      {actions.change.isError && actions.change.variables?.id === entry.id && actions.change.variables.state !== undefined && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" data-testid="feedback-state-confirm" className={SMALL} disabled={actions.change.isPending} onClick={send}>
          {verdict.button}
        </Button>
        <Button small kind="ghost" className={SMALL} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

/**
 * An address that an agent gave with a feedback. It is shown whole, with where it leads in
 * front, so that it is read before it is followed. It opens beside the board, and where it leads
 * is told nothing of where it was followed from. What is no address of the web stays text.
 */
function Address({ address }: { address: string }) {
  let host = "";
  try {
    const url = new URL(address);
    if (url.protocol === "http:" || url.protocol === "https:") host = url.host;
  } catch {
    // No address: shown as it is.
  }
  if (!host) return <span className="break-words">{address}</span>;
  return (
    <a
      href={address}
      target="_blank"
      rel="noopener noreferrer nofollow"
      referrerPolicy="no-referrer"
      data-testid="feedback-link"
      className="group inline-flex flex-wrap items-baseline gap-x-1.5 max-md:min-h-11 max-md:items-center"
    >
      <span className="font-medium text-fg group-hover:underline">{host}</span>
      <span className="font-mono text-[0.92em] break-all text-muted">{address}</span>
    </a>
  );
}

/**
 * The labels of a feedback: a word or two each, to find it by. Its agent gave the first ones;
 * the human adds and takes off here. None of it is amber: a label asks nothing of anybody.
 */
function Labels({ entry, actions }: { entry: Entry; actions: Actions }) {
  const [typed, setTyped] = useState("");
  const label = typed.trim();
  const set = (labels: string[], then?: () => void) =>
    actions.change.mutate({ id: entry.id, labels }, { onSuccess: then, onError: (err) => toast.error("The labels were not changed", { description: errorMessage(err) }) });
  const add = () => {
    if (!label || actions.change.isPending) return;
    set([...entry.labels, label], () => setTyped(""));
  };
  return (
    <div className="space-y-1.5" data-testid="feedback-labels-edit">
      {entry.labels.length > 0 && (
        <ul className="flex flex-wrap gap-1.5" aria-label="Labels">
          {entry.labels.map((l) => (
            <li key={l} data-testid="feedback-label-set" className="inline-flex items-center rounded-pill bg-neutral-fill text-xs text-fg">
              <span className="py-0.5 pl-2.5">{l}</span>
              <button
                type="button"
                data-testid="feedback-label-remove"
                aria-label={`Take the label ${l} off`}
                disabled={actions.change.isPending}
                onClick={() => set(entry.labels.filter((x) => x !== l))}
                className="grid size-6 place-items-center rounded-pill text-muted hover:text-fg max-md:size-11"
              >
                <span aria-hidden>×</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <form
        className="flex max-w-sm gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add();
        }}
      >
        <input
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          maxLength={30}
          placeholder="Add a label: upstream, next release…"
          aria-label={`A label for ${entry.title}`}
          spellCheck={false}
          autoCapitalize="none"
          data-testid="feedback-label-new"
          className={cx(FIELD, "max-md:min-h-11")}
        />
        <Button small type="submit" data-testid="feedback-label-add" className={cx(SMALL, "shrink-0")} disabled={!label || actions.change.isPending}>
          Label
        </Button>
      </form>
    </div>
  );
}

/**
 * The thread of a feedback, oldest first. What the human and the agents wrote to each other are
 * bubbles on two sides. How it stands and what an agent changed are lines of the record between them.
 */
function Thread({ words }: { words: Word[] }) {
  return (
    <ol className="max-w-2xl space-y-2 pt-0.5" aria-label="Thread" data-testid="feedback-thread">
      {words.map((w) =>
        w.kind === "said" || w.kind === "asked" ? (
          <ExchangeItem key={w.id} reply={{ ...w, kind: "reply" as const }} />
        ) : (
          <li key={w.id} data-testid="feedback-record" data-kind={w.kind} data-human={w.human ? "true" : "false"} className="text-xs text-muted">
            <span className="font-semibold text-fg">{w.human ? "You" : capital(sessionIdLabel(w.by) || "an agent")}</span> <Ago iso={w.created_at} />:{" "}
            <span className="break-words">{w.kind === "change" ? w.text.charAt(0).toLowerCase() + w.text.slice(1) : w.text}</span>
            {w.before && (
              <details data-testid="feedback-before">
                <summary className="cursor-pointer py-1 max-md:min-h-11 max-md:content-center">What its body said before</summary>
                <p className="break-words whitespace-pre-wrap">{w.before}</p>
              </details>
            )}
          </li>
        ),
      )}
    </ol>
  );
}

/** A feedback opened: what it gives, its body as a page, the rest an agent said of it, its thread, and what the human can do with it. */
function Opened({ entry, actions }: { entry: Entry; actions: Actions }) {
  const [doing, setDoing] = useState<"" | "write" | "ask" | keyof typeof VERDICTS>("");
  const gone = !entry.project_id;
  const copy = async (what: "file" | "body") => {
    const ok = await copyToClipboard(what === "file" ? feedbackMarkdown(entry) : entry.body);
    if (!ok) toast.error("Could not copy", { description: "The browser refused the clipboard. Select the text and copy it by hand." });
    else if (what === "file") toast.success("Copied as Markdown", { description: "The feedback as a file, without its project, its labels and what you wrote." });
    else toast.success("Body copied", { description: "As its agent wrote it, in Markdown." });
  };
  const remove = async () => {
    if (!(await askConfirm({ title: "Remove this feedback for good?", description: `${entry.title} (${entry.code}). It is gone from this page and from the list of its project, with its thread.`, confirmLabel: "Remove" }))) return;
    actions.remove.mutate(entry.id, {
      onSuccess: () => toast.success("Removed", { description: `${entry.title} (${entry.code})` }),
      onError: (err) => toast.error("It was not removed", { description: errorMessage(err) }),
    });
  };
  return (
    <div className="max-w-3xl space-y-3 pt-2">
      <p data-testid="feedback-benefit" className="max-w-[75ch] text-sm">
        <span className="text-muted">What it gives: </span>
        {entry.benefit}
      </p>
      {/* An agent's words, shown sanitized as the page they describe. Its links are followed beside the board; no picture is fetched. */}
      <div data-testid="feedback-body" className="border-t border-line pt-3">
        <Markdown noPictures className="max-w-[75ch] text-sm">
          {entry.body}
        </Markdown>
      </div>
      <div className="-ml-3 flex flex-wrap border-b border-line pb-1">
        <Button small kind="ghost" data-testid="feedback-copy" className={SMALL} title="Copy the feedback as a Markdown file, to hand to whoever can change the thing" onClick={() => void copy("file")}>
          Copy as Markdown
        </Button>
        <Button small kind="ghost" data-testid="feedback-copy-body" className={SMALL} title="Copy the body alone, as its agent wrote it" onClick={() => void copy("body")}>
          Copy the body
        </Button>
      </div>
      <dl data-testid="feedback-meta" className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
        {entry.component && (
          <>
            <dt className="text-muted">Part of it</dt>
            <dd className="break-words">{entry.component}</dd>
          </>
        )}
        {entry.where && (
          <>
            <dt className="text-muted">Where</dt>
            <dd>
              <Address address={entry.where} />
            </dd>
          </>
        )}
        {entry.frequency && (
          <>
            <dt className="text-muted">Shows</dt>
            <dd>{entry.frequency}</dd>
          </>
        )}
        {entry.workaround && (
          <>
            <dt className="text-muted">Done instead</dt>
            <dd className="break-words whitespace-pre-wrap">{entry.workaround}</dd>
          </>
        )}
        {entry.stack.length > 0 && (
          <>
            <dt className="text-muted">Used with</dt>
            <dd className="flex flex-wrap gap-x-3 gap-y-0.5">
              {entry.stack.map((p, i) => (
                <span key={i} className="break-all">
                  {p.name} <span className="font-mono text-[0.92em]">{p.version}</span>
                </span>
              ))}
            </dd>
          </>
        )}
        {entry.links.length > 0 && (
          <>
            <dt className="text-muted">Links</dt>
            <dd>
              <ul className="space-y-0.5">
                {entry.links.map((a) => (
                  <li key={a}>
                    <Address address={a} />
                  </li>
                ))}
              </ul>
            </dd>
          </>
        )}
        <dt className="text-muted max-md:pt-2.5">Labels</dt>
        <dd>
          <Labels entry={entry} actions={actions} />
        </dd>
        <dt className="text-muted">Handed in</dt>
        <dd>
          <Ago iso={entry.created_at} /> by {sessionIdLabel(entry.reported_by) || "an agent"}
        </dd>
      </dl>
      {entry.state !== "open" && (
        <p data-testid="feedback-stands" className="text-sm text-muted">
          {stateWords(entry)}
          {entry.state_at && (
            <>
              {" "}
              <Ago iso={entry.state_at} />
            </>
          )}
          {entry.state_note && (
            <>
              : <span className="text-fg">{entry.state_note}</span>
            </>
          )}
        </p>
      )}
      {entry.words.length > 0 && <Thread words={entry.words} />}
      {gone && <p className="text-sm text-muted">Its project is gone, so there is nobody to ask.</p>}
      {/* Something arrived while it stood open. Whether the human read it, only they can say. */}
      {entry.waits_on === "human" && !actions.change.isPending && (
        <Button small data-testid="feedback-seen" className={SMALL} onClick={() => actions.change.mutate({ id: entry.id, seen: true })}>
          Mark as read
        </Button>
      )}
      {/* Opening it again or putting it back has no box of its own to say that it failed. */}
      {doing === "" && actions.change.isError && actions.change.variables?.id === entry.id && actions.change.variables.state === "open" && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      {(doing === "write" || doing === "ask") && <WordsBox entry={entry} ask={doing === "ask"} actions={actions} onClose={() => setDoing("")} />}
      {(doing === "accepted" || doing === "done" || doing === "declined") && <VerdictBox entry={entry} as={doing} actions={actions} onClose={() => setDoing("")} />}
      {doing === "" && (
        <div className="-ml-3 flex flex-wrap">
          <Button small kind="ghost" data-testid="feedback-write" className={SMALL} title="Your words on this feedback, for whoever reads it" onClick={() => setDoing("write")}>
            Write on it
          </Button>
          {/* What was withdrawn is off its project's list: its agents do not see it, so there is nobody to ask until it is put back. */}
          {!gone && entry.state !== "withdrawn" && (
            <Button small kind="ghost" data-testid="feedback-ask" className={SMALL} title="A question for the agents of its project" onClick={() => setDoing("ask")}>
              Ask its agents
            </Button>
          )}
          {entry.state === "open" && (
            <Button small kind="ghost" data-testid="feedback-accept" className={SMALL} title="It is right, and something will be done about it" onClick={() => setDoing("accepted")}>
              Accept
            </Button>
          )}
          {(entry.state === "open" || entry.state === "accepted") && (
            <>
              <Button small kind="ghost" data-testid="feedback-done" className={SMALL} title="The thing was improved" onClick={() => setDoing("done")}>
                Done
              </Button>
              <Button small kind="ghost" data-testid="feedback-decline" className={SMALL} title="Nothing will be done about it" onClick={() => setDoing("declined")}>
                Decline
              </Button>
            </>
          )}
          {entry.state !== "open" && (
            <Button small kind="ghost" data-testid="feedback-reopen" className={SMALL} disabled={actions.change.isPending} onClick={() => actions.change.mutate({ id: entry.id, state: "open" })}>
              {entry.state === "withdrawn" ? "Put it back" : "Open again"}
            </Button>
          )}
          <Button small kind="ghost" data-testid="feedback-delete" className={SMALL} title="Remove it for good, from this page and from the list of its project" disabled={actions.remove.isPending} onClick={() => void remove()}>
            Remove
          </Button>
        </div>
      )}
    </div>
  );
}

function FeedbackRow({ entry, actions, open, toggle, named }: { entry: Entry; actions: Actions; open: boolean; toggle: () => void; /** The address names it. */ named: boolean }) {
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (named) row.current?.scrollIntoView?.({ block: "center" });
  }, [named]);
  const closed = entry.state !== "open" && entry.state !== "accepted";
  return (
    <li ref={row} data-testid={`feedback-${entry.code}`} data-state={entry.state} data-waits={entry.waits_on ?? ""} className="py-3">
      <div className="flex items-start gap-1">
        <button
          type="button"
          aria-expanded={open}
          aria-label={`${open ? "Close" : "Open"} ${entry.title}`}
          data-testid="feedback-open"
          onClick={toggle}
          className="-mt-1.5 -ml-2 grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-neutral-fill hover:text-fg max-md:-mt-2.5 max-md:size-11"
        >
          <Chevron className={cx("transition-transform", open && "rotate-90")} />
        </button>
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Pill tone="neutral" data-testid="feedback-kind" data-kind={entry.kind}>
              {kindLabel(entry.kind)}
            </Pill>
            {/* What stopped the work is the one thing that stands out here. */}
            {entry.impact === "blocking" && (
              <Pill tone="bad" data-testid="feedback-impact">
                {impactLabel(entry.impact)}
              </Pill>
            )}
            {/* After the title where there is room for one line, before it on a phone. */}
            <span className="contents md:order-last md:inline-flex">
              <Stands entry={entry} />
            </span>
            <span className="flex min-w-0 items-start gap-1 max-md:order-last max-md:basis-full md:items-center">
              <span className={cx("min-w-0 text-sm max-md:flex-1", closed ? "text-muted" : entry.waits_on === "human" ? "font-semibold" : "font-medium")}>
                <Titled title={entry.title} code={entry.code} />
              </span>
              <span className="max-md:-my-2.5">
                <CopyRef text={referenceText(entry)} name={`${entry.title} (${entry.code})`} />
              </span>
            </span>
          </div>
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-xs text-muted">
            <span data-testid="feedback-about" className="min-w-0 break-all">
              {aboutWord(entry.about)} <span className="font-mono text-[0.92em] text-fg">{entry.name}</span>
              {entry.version && (
                <>
                  {" "}
                  <span className="font-mono text-[0.92em]">{entry.version}</span>
                </>
              )}
            </span>
            {entry.impact !== "blocking" && <span>{impactLabel(entry.impact).toLowerCase()}</span>}
            {entry.project_id ? (
              <Link to={`/p/${entry.project_handle}`} className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center">
                {entry.project_name} <Ref>{entry.project_handle}</Ref>
              </Link>
            ) : (
              <span>
                {entry.project_name} <Ref>{entry.project_handle}</Ref> (gone)
              </span>
            )}
            <Ago iso={entry.created_at} />
            {entry.labels.length > 0 && (
              <span data-testid="feedback-labels" className="inline-flex flex-wrap gap-1">
                {entry.labels.map((l) => (
                  <span key={l} className="rounded-pill bg-neutral-fill px-2 py-px text-fg">
                    {l}
                  </span>
                ))}
              </span>
            )}
          </div>
          {open && <Opened entry={entry} actions={actions} />}
        </div>
      </div>
    </li>
  );
}

function Filters({ f, change, projects, labels }: { f: FeedbackFilter; change: (next: Partial<FeedbackFilter>) => void; projects: { handle: string; name: string }[]; labels: { label: string; count: number }[] }) {
  const pick =
    <K extends "kind" | "about" | "impact" | "project" | "label" | "show" | "group" | "order">(key: K) =>
    (value: string) =>
      change({ [key]: value === ANY ? "" : value } as Partial<FeedbackFilter>);
  const options = (some: { value: string; label: string }[]) => some.map((o) => ({ value: o.value || ANY, label: o.label }));
  // What is typed shows at once: the address, where it is kept, follows a moment later.
  const [typed, type] = useTyped(f.q, (q) => change({ q }));
  return (
    // The field for words has a line of its own: eight choices beside it would leave it no room.
    <div className="flex flex-col gap-2" role="search" aria-label="Narrow the feedback down" data-testid="feedback-filters">
      <label className="relative block max-w-2xl min-w-0">
        <svg viewBox="0 0 16 16" className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden>
          <circle cx="7" cy="7" r="4.5" />
          <path d="M10.5 10.5 14 14" />
        </svg>
        <input
          type="search"
          value={typed}
          onChange={(e) => type(e.target.value)}
          placeholder="Find by words, name, label or code…"
          aria-label="Find feedback by words in its title, name, body, labels or thread"
          data-testid="feedback-search"
          className="w-full rounded-xl border border-ink bg-panel py-1.5 pr-2.5 pl-8 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem]"
        />
      </label>
      <div className="flex flex-wrap items-center gap-2">
        <Picker label="Which to show" testId="feedback-filter-show" value={f.show || ANY} onChange={pick("show")} options={options(SHOWS)} />
        <Picker label="What it is" testId="feedback-filter-kind" value={f.kind || ANY} onChange={pick("kind")} options={[{ value: ANY, label: "Any feedback" }, ...KINDS.map((k) => ({ value: k.value, label: k.many }))]} />
        <Picker label="What kind of thing it is about" testId="feedback-filter-about" value={f.about || ANY} onChange={pick("about")} options={[{ value: ANY, label: "About anything" }, ...ABOUTS.map((a) => ({ value: a.value, label: a.many }))]} />
        <Picker label="What it cost the work" testId="feedback-filter-impact" value={f.impact || ANY} onChange={pick("impact")} options={[{ value: ANY, label: "Any impact" }, ...IMPACTS]} />
        {projects.length > 1 && (
          <Picker
            label="Which project handed it in"
            testId="feedback-filter-project"
            value={f.project || ANY}
            onChange={pick("project")}
            options={[{ value: ANY, label: "Any project" }, ...projects.map((p) => ({ value: p.handle, label: p.name }))]}
          />
        )}
        {(labels.length > 0 || f.label) && (
          <Picker
            label="With which label"
            testId="feedback-filter-label"
            value={f.label || ANY}
            onChange={pick("label")}
            options={[
              { value: ANY, label: "Any label" },
              ...labels.map((l) => ({ value: l.label, label: l.label, hint: String(l.count) })),
              // One that the address names and no feedback has any more is still there to leave.
              ...(f.label && !labels.some((l) => l.label === f.label) ? [{ value: f.label, label: f.label, hint: "0" }] : []),
            ]}
          />
        )}
        <Picker label="In which groups" testId="feedback-filter-group" value={f.group || ANY} onChange={pick("group")} options={options(GROUPS)} />
        <Picker label="In which order" testId="feedback-filter-order" value={f.order || ANY} onChange={pick("order")} options={options(ORDERS)} />
      </div>
    </div>
  );
}

function Group({ label, feedback, actions, opened, toggle, named }: { label: string; feedback: Entry[]; actions: Actions; opened: Set<string>; toggle: (code: string) => void; named: string }) {
  const [all, setAll] = useState(false);
  // What is open is shown wherever it stands in the list: the address may name the last one.
  const shown = all ? feedback : feedback.filter((x, i) => i < ROWS_AT_FIRST || opened.has(x.code));
  return (
    <section data-testid={label ? "feedback-group" : "feedback-list"} aria-label={label || "Feedback"}>
      {label && (
        <h2 className="mb-1.5 flex items-baseline gap-2 text-lg leading-none font-semibold">
          <span className="min-w-0 break-words">{label}</span>
          <span className="text-xs font-normal text-muted tabular-nums">{feedback.length}</span>
        </h2>
      )}
      <Rows>
        <ul className="divide-y divide-line">
          {shown.map((x) => (
            <FeedbackRow key={x.id} entry={x} actions={actions} open={opened.has(x.code)} toggle={() => toggle(x.code)} named={x.code === named} />
          ))}
        </ul>
      </Rows>
      {shown.length < feedback.length && (
        <Button small kind="ghost" data-testid="feedback-more" className={cx(SMALL, "mt-1")} onClick={() => setAll(true)}>
          Show {feedback.length - shown.length} more
        </Button>
      )}
    </section>
  );
}

/**
 * Feedback: what agents would improve in the things their projects use, such as a skill, a tool,
 * a service or a server. They hand it in on their own, and each reads and changes only what its
 * own project handed in. The human reads all of it, says what becomes of each, asks back, and
 * copies one for whoever can change the thing.
 */
export function Feedback() {
  // A hit of the search that is chosen while this page is shown names one to open: the page
  // begins anew with that one, as it does when it is reached from elsewhere.
  return <FeedbackList key={useOpenKey()} />;
}

function FeedbackList() {
  const { data, isPending, isError, error } = useFeedback();
  const actions = useFeedbackActions();
  const [params, setParams] = useSearchParams();
  const sameVisit = useKeepVisit();
  const f = useMemo(() => filterOf(params), [params]);
  // The feedback that the address names is opened once, where it stands.
  const [openCode] = useState(() => (params.get("open") ?? "").toUpperCase());
  // Which are open. Kept here, so that another order or group does not close them.
  const [opened, setOpened] = useState(() => new Set(openCode ? [openCode] : []));
  // What was opened stays in the list until the list is narrowed down anew. Opening a feedback
  // counts as looking at it, and among what is new it would be gone at that moment. It stays as
  // it stood when it was opened: closed, it leaves like any other. The one that the address names
  // stays whatever becomes of it.
  const [kept, setKept] = useState(() => new Map<string, string>(openCode ? [[openCode, ANY]] : []));
  const change = (next: Partial<FeedbackFilter>) => {
    if (Object.keys(next).some((key) => key !== "group" && key !== "order")) setKept(new Map());
    setParams(filterParams({ ...f, ...next }, params), sameVisit);
  };
  const { mutate } = actions.change;
  const list = useMemo(() => data ?? [], [data]);
  // Whoever opens a feedback has looked at it. Only that act says so, not that it stood open in
  // a tab when an agent wrote.
  const toggle = (code: string) => {
    if (!opened.has(code)) {
      const entry = list.find((x) => x.code === code);
      if (entry?.waits_on === "human") mutate({ id: entry.id, seen: true });
      if (entry && !kept.has(code)) setKept((before) => new Map(before).set(code, entry.state));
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
  const labels = useMemo(() => labelsIn(list), [list]);
  const groups = useMemo(() => {
    const shown = sortFeedback(
      list.filter((x) => matchesFilter(x, f) || kept.get(x.code) === ANY || kept.get(x.code) === x.state),
      f.order,
    );
    return { count: shown.length, groups: groupFeedback(shown, f.group).filter((g) => g.feedback.length > 0) };
  }, [list, f, kept]);

  if (isPending) return <Loading />;
  if (isError) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  const fresh = newCount(list);
  return (
    <div className="space-y-5" data-testid="feedback-page">
      <header className="space-y-1.5">
        <h1 className="text-2xl font-bold">Feedback</h1>
        <p className="max-w-prose text-sm text-muted">
          What agents would improve in the things their projects use: skills, tools, packages, services, servers and their documents. They hand it in on their own, for later work and for
          other agents, and each reads and changes only what its own project handed in. You read all of it and say what becomes of each. None of it waits for you.
        </p>
      </header>
      {list.length === 0 ? (
        <div data-testid="feedback-empty">
          <Empty title="No feedback yet">
            When an agent meets a bug in a tool, a skill that left a step out or a server that is set up awkwardly, it hands that in here, with what it cost the work and what it would give the
            next one.
          </Empty>
        </div>
      ) : (
        <>
          {openCode && !named && (
            <p data-testid="feedback-not-there" role="status" className="max-w-prose rounded-2xl border border-dashed border-line px-4 py-3 text-sm text-muted">
              <Ref>{openCode}</Ref> is not on this list: it was removed, or there never was a feedback of that code.
            </p>
          )}
          <Filters f={f} change={change} projects={projects} labels={labels} />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
            <span data-testid="feedback-count" aria-live="polite" className="tabular-nums">
              Showing {groups.count} of {list.length}
            </span>
            {fresh > 0 && f.show !== "new" && (
              <Button small kind="ghost" data-testid="feedback-show-new" className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order, show: "new" })}>
                {fresh} new to you
              </Button>
            )}
            {isFiltering(f) && (
              <Button small kind="ghost" data-testid="feedback-clear" className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order })}>
                Clear
              </Button>
            )}
          </div>
          {groups.count === 0 ? (
            <div data-testid="feedback-none" className="space-y-2 rounded-2xl border border-dashed border-line px-4 py-6 text-center text-sm text-muted">
              {/* Nothing chosen and nothing shown: all of it is closed, and the way on is to what is closed. */}
              <p>{isFiltering(f) ? "Nothing matches." : "Nothing is open."}</p>
              <Button small className={SMALL} onClick={() => change({ ...NO_FILTER, group: f.group, order: f.order, ...(isFiltering(f) ? {} : { show: "all" as const }) })}>
                {isFiltering(f) ? "Show what is open" : "Show everything"}
              </Button>
            </div>
          ) : (
            <div className="space-y-6">
              {groups.groups.map((g) => (
                <Group key={g.key} label={g.label} feedback={g.feedback} actions={actions} opened={opened} toggle={toggle} named={openCode} />
              ))}
            </div>
          )}
        </>
      )}
    </div>
  );
}
