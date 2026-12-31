import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import type { Schemas } from "../api/client";
import { errorMessage } from "../api/client";
import { useSearch } from "../api/queries";
import { Button, ErrorNote, Loading, Ref, Titled } from "../components/ui";
import { cx } from "../lib/cx";
import { sessionIdLabel } from "../lib/status";
import { Ago } from "../lib/time";

type Hit = Schemas["SearchHit"];
type Kind = Schemas["SearchKind"];

/**
 * The search for the human: every word on the board, across all projects. The quick find
 * (Cmd+K) reads titles, to jump to what one knows the name of. This reads the rest: the
 * background of a question and what was answered, the details of a todo, a plan's document, a
 * note, the human's own words. Who ordered something is found that way.
 *
 * Nothing here waits on the human: no amber.
 */
const KINDS: { kind: Kind; one: string; many: string }[] = [
  { kind: "decision", one: "Question", many: "Questions" },
  { kind: "todo", one: "Todo", many: "Todos" },
  { kind: "plan", one: "Plan", many: "Plans" },
  { kind: "item", one: "Module or phase", many: "Modules and phases" },
  { kind: "message", one: "Your words", many: "Your words" },
  { kind: "event", one: "Activity", many: "Activity" },
  { kind: "finding", one: "Security finding", many: "Security" },
  { kind: "project", one: "Project", many: "Projects" },
  { kind: "rule", one: "House rule", many: "House rules" },
  { kind: "audit", one: "Audit log", many: "Audit log" },
];
const nameOf = (kind: Kind) => KINDS.find((k) => k.kind === kind)?.one ?? kind;

/** Where in a thing the words stand, as a reader says it. */
const WHERE: Record<string, string> = {
  title: "in its title",
  question: "in the question",
  background: "in its background",
  options: "in its options",
  answer: "in the answer",
  revision: "in what you asked to revise",
  "what changed": "in what changed",
  "earlier version": "in an earlier version",
  details: "in its details",
  metadata: "in its metadata",
  exchange: "in the exchange about it",
  goal: "in its goal",
  document: "in its document",
  summary: "in its summary",
  note: "in its note",
  "what it is about": "in what it is about",
  request: "in the request",
};

/** The shortest thing that is worth looking for. */
const SHORTEST = 2;

/** The words of a snippet with the words that were looked for marked. An agent's words: text only. */
function Marked({ text, words }: { text: string; words: string[] }): ReactNode {
  const parts = useMemo(() => {
    const found = words.filter(Boolean).sort((a, b) => b.length - a.length);
    if (found.length === 0) return [text];
    const any = new RegExp(`(${found.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`, "gi");
    return text.split(any);
  }, [text, words]);
  return (
    <>
      {parts.map((p, i) =>
        i % 2 === 1 ? (
          <mark key={i} className="rounded-[3px] bg-info-soft px-0.5 font-medium text-fg">
            {p}
          </mark>
        ) : (
          p
        ),
      )}
    </>
  );
}

function who(h: Hit): string {
  if (!h.by) return "";
  const asked = h.kind === "decision" && ["question", "background", "options", "earlier version", "what changed"].includes(h.where);
  const verb = asked ? "asked by" : h.kind === "event" || h.kind === "audit" ? "by" : h.kind === "todo" && h.where !== "exchange" ? "added by" : "written by";
  const name = h.by === "human" ? "you" : h.by.includes(":") ? sessionIdLabel(h.by) : h.by;
  return `${verb} ${name}`;
}

function HitRow({ hit, words }: { hit: Hit; words: string[] }) {
  const where = WHERE[hit.where] ?? "";
  const by = who(hit);
  return (
    <li data-testid="search-hit" data-kind={hit.kind} className="space-y-1 py-3">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
        <span data-testid="search-kind" className="rounded-pill bg-neutral-fill px-2 py-px text-xs font-medium text-muted">
          {nameOf(hit.kind)}
        </span>
        {hit.url ? (
          <Link data-testid="search-open" to={hit.url} className="min-w-0 text-sm font-medium hover:underline max-md:inline-flex max-md:min-h-11 max-md:items-center">
            {hit.code ? <Titled title={hit.title} code={hit.code} /> : <span className="break-words">{hit.title}</span>}
          </Link>
        ) : (
          <span className="min-w-0 text-sm font-medium break-words">{hit.title}</span>
        )}
        {hit.project_handle && (
          <Link data-testid="search-project" to={`/p/${hit.project_handle}`} className="text-sm text-muted hover:text-fg hover:underline max-md:inline-flex max-md:min-h-11 max-md:items-center max-md:gap-1">
            {hit.project_name} <Ref>{hit.project_handle}</Ref>
          </Link>
        )}
      </div>
      <p className="max-w-[80ch] text-sm break-words">
        {where && (
          <span data-testid="search-where" className="text-muted">
            {where}
          </span>
        )}
        {where && " "}
        <span data-testid="search-snippet">
          <Marked text={hit.snippet} words={words} />
        </span>
      </p>
      <p className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-muted">
        {hit.fact && (
          <span data-testid="search-fact" className="font-medium text-fg">
            {hit.fact}
          </span>
        )}
        {by && <span data-testid="search-by">{by}</span>}
        {hit.at && (
          <span title={new Date(hit.at).toLocaleString()}>
            <Ago iso={hit.at} />
          </span>
        )}
      </p>
    </li>
  );
}

export function SearchPage() {
  const [params, setParams] = useSearchParams();
  const q = (params.get("q") ?? "").trim();
  const kinds = params.get("kinds") ?? "";
  const audit = params.get("audit") === "1";
  const [typed, setTyped] = useState(q);
  const [short, setShort] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  // Another search from somewhere else, such as Cmd+K, is what the field says too.
  useEffect(() => setTyped(q), [q]);
  useEffect(() => field.current?.focus(), []);

  const found = useSearch(q, kinds, audit);
  const data = q.length >= SHORTEST ? found.data : undefined;

  // How many each kind has, from the last search of every kind: narrowed down to one, the
  // server counts that one only, and the others are still to choose from.
  const [every, setEvery] = useState<{ key: string; counts: Record<string, number> }>({ key: "", counts: {} });
  const key = `${q}\n${audit}`;
  useEffect(() => {
    if (found.data && !kinds && found.data.query === q) setEvery({ key, counts: found.data.counts });
  }, [found.data, kinds, key, q]);
  const counts = every.key === key ? every.counts : (data?.counts ?? {});
  const total = Object.values(counts).reduce((n, c) => n + c, 0);

  const change = (next: { q?: string; kinds?: string; audit?: boolean }) => {
    const to = new URLSearchParams();
    const words = next.q ?? q;
    if (words) to.set("q", words);
    // New words start with every kind. So does adding the audit log: its lines are a kind of
    // their own, and would not show among the todos or the questions.
    // And taking the log away while only its lines are shown.
    const kind = next.kinds ?? (next.q === undefined && !next.audit && !(next.audit === false && kinds === "audit") ? kinds : "");
    if (kind) to.set("kinds", kind);
    if (next.audit ?? audit) to.set("audit", "1");
    setParams(to, { replace: true });
  };
  const look = () => {
    const words = typed.trim();
    if (words.length < SHORTEST) {
      setShort(words.length > 0);
      return;
    }
    setShort(false);
    change({ q: words });
  };

  const auditToggle = (
    <Button small kind={audit ? "primary" : "ghost"} aria-pressed={audit} data-testid="search-audit" className="max-md:min-h-11 max-md:px-3.5" onClick={() => change({ audit: !audit })}>
      Also read the audit log: every request and hook call of the last 7 days
    </Button>
  );
  const auditNote = audit && data?.audit_days != null && (
    <p data-testid="search-audit-note" className="text-xs text-muted">
      The audit log of the last {data.audit_days} {data.audit_days === 1 ? "day" : "days"} was read{data.audit_cut ? ", and not to its end: add a word to narrow it down." : "."}
    </p>
  );
  const shown = data?.hits.length ?? 0;
  const inKind = data ? Object.values(data.counts).reduce((n, c) => n + c, 0) : 0;

  return (
    <div className="mx-auto max-w-4xl space-y-4" data-testid="search-page">
      <h1 className="text-xl font-semibold">Search</h1>
      <form
        role="search"
        aria-label="Search every project"
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          look();
        }}
      >
        <input
          ref={field}
          type="search"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          maxLength={200}
          // Names of settings and the like: not words for a dictionary to mark or to change.
          spellCheck={false}
          autoCapitalize="none"
          autoCorrect="off"
          placeholder="A word, or a few: worker_rlimit_nofile"
          aria-label="Words to find in every project"
          data-testid="search-field"
          className="w-full min-w-0 rounded-xl border border-ink bg-panel px-3 py-2 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem]"
        />
        <Button kind="primary" type="submit" data-testid="search-go" className="shrink-0 whitespace-nowrap max-md:min-h-11">
          Search
        </Button>
      </form>
      {short && (
        <p data-testid="search-short" role="status" className="text-sm text-muted">
          One letter is too little to look for: a word has at least two.
        </p>
      )}

      {q.length < SHORTEST ? (
        <div data-testid="search-start" className="max-w-[75ch] space-y-2 text-sm text-muted">
          <p>
            It looks through every project: the background of a question and what you answered, the details of a todo and what was said about it, every plan with its document, its modules
            and their notes, your own words to agents, the activity, security findings and the house rules.
          </p>
          <p>
            Type a word, or a few: all of them have to be there, in any case, also inside a longer word. What belongs together goes in "double quotes". Each hit says who wrote it and when, and
            for a question what was answered, which is how you find out who ordered something.
          </p>
          <p>Cmd+K finds things by their name; this finds them by what stands in them. Only you have it: an agent stays in its own project.</p>
        </div>
      ) : (
        <>
          {(total > 0 || kinds) && (
            <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Which kind of thing">
              <Chip testId="search-kind-all" on={!kinds} onClick={() => change({ kinds: "" })} label="All" count={every.key === key ? total : undefined} />
              {KINDS.filter((k) => (counts[k.kind] ?? 0) > 0 || kinds === k.kind).map((k) => (
                <Chip key={k.kind} testId={`search-kind-${k.kind}`} on={kinds === k.kind} onClick={() => change({ kinds: kinds === k.kind ? "" : k.kind })} label={k.many} count={counts[k.kind]} />
              ))}
            </div>
          )}
          {found.isError && <ErrorNote>{errorMessage(found.error)}</ErrorNote>}
          {found.isPending && !data && <Loading label="Searching…" />}
          {data && shown === 0 && (
            <div data-testid="search-none" className="space-y-2 text-sm">
              <p className="font-medium">
                Nothing on the board{audit && !kinds ? " or in the audit log" : ""} has “{data.query}”{kinds ? " in this kind of thing" : ""}.
              </p>
              <p className="text-muted">It looks for every one of the words: fewer or shorter ones find more.</p>
              {auditNote}
              {auditToggle}
            </div>
          )}
          {data && shown > 0 && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
                <p data-testid="search-count" aria-live="polite" className="text-sm text-muted tabular-nums">
                  {data.more ? `The newest ${shown} of ${inKind} hits` : `${shown} ${shown === 1 ? "hit" : "hits"}, newest first`}
                </p>
                {auditToggle}
              </div>
              {auditNote}
              <ol className={cx("divide-y divide-line border-t border-line", found.isFetching && "opacity-60")} aria-label="What was found">
                {data.hits.map((h, i) => (
                  <HitRow key={`${h.kind}:${h.url}:${h.where}:${h.at ?? ""}:${i}`} hit={h} words={data.words} />
                ))}
              </ol>
              {data.more && (
                <p data-testid="search-more" className="text-sm text-muted">
                  There is more than is shown. Add a word, or choose a kind, to narrow it down.
                </p>
              )}
            </>
          )}
        </>
      )}
    </div>
  );
}

function Chip({ testId, on, onClick, label, count }: { testId: string; on: boolean; onClick: () => void; label: string; count?: number }) {
  return (
    <button
      type="button"
      data-testid={testId}
      aria-pressed={on}
      onClick={onClick}
      className={cx(
        "inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-sm max-md:min-h-11",
        on ? "bg-accent-soft font-semibold text-accent" : "text-muted hover:bg-neutral-fill hover:text-fg",
      )}
    >
      {label}
      {count !== undefined && (
        <>
          {" "}
          <span className="text-xs tabular-nums">{count}</span>
        </>
      )}
    </button>
  );
}
