import { useMemo, useState, type ReactNode } from "react";
import { NavLink, Outlet } from "react-router-dom";
import spec from "../api/openapi.json";
import { useServerVersion } from "../api/queries";
import { Chevron } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { Button, Code, Panel, Pill, SectionTitle } from "../components/ui";
import { cx } from "../lib/cx";
import { useLook, useWide } from "../lib/look";
import { buildApiDoc, filterApiDoc, shapesOf, type ApiDoc, type DocField, type DocOperation } from "../lib/apidoc";
import concepts from "../docs/concepts.md?raw";

const TAB = cx(
  "pressable inline-flex shrink-0 items-center rounded-xl edge border-ink bg-panel px-3 py-1 font-display text-sm font-semibold whitespace-nowrap text-fg max-md:min-h-11",
  "classic:aria-[current=page]:bg-warn-fill classic:aria-[current=page]:text-onfill classic:aria-[current=page]:lift-tab",
  // The clear look: words on a line, the chosen one underlined, as on the page of a project.
  "clear:rounded-none clear:border-0 clear:bg-transparent clear:px-0 clear:py-2 clear:font-normal clear:text-muted clear:shadow-none clear:hover:text-fg clear:focus-visible:-outline-offset-3 max-md:min-w-11",
  "clear:aria-[current=page]:font-semibold clear:aria-[current=page]:text-fg clear:aria-[current=page]:shadow-[inset_0_-2px_0_var(--accent)]",
);

/** The Docs section: how AIPM works (Concepts) and how to talk to it (API). */
export function DocsLayout() {
  const version = useServerVersion().data;
  return (
    <div data-testid="docs">
      <header className="mb-4">
        <h1 className="text-2xl leading-tight font-bold tracking-tight">Docs</h1>
        <p className="mt-0.5 text-sm text-muted">
          How AIPM works, and how agents and tools talk to it.{" "}
          {version && (
            <span data-testid="server-version" className="wrap-anywhere">
              This server runs AIPM {version}.
            </span>
          )}
        </p>
      </header>
      <nav
        aria-label="Docs sections"
        className="-mx-3 mb-4 flex gap-2 overflow-x-auto px-3 pt-1 pb-2 sm:mx-0 sm:px-0 clear:mb-6 clear:gap-x-5 clear:border-b clear:border-line clear:py-0"
      >
        <NavLink to="/docs" end className={TAB} data-testid="docs-tab-concepts">
          Concepts
        </NavLink>
        <NavLink to="/docs/api" className={TAB} data-testid="docs-tab-api">
          API
        </NavLink>
      </nav>
      <Outlet />
    </div>
  );
}

/** In the clear look text to read stands on the page itself. */
const BARE = "clear:rounded-none clear:border-0 clear:bg-transparent clear:p-0";

/* ---- Concepts ---- */

function slug(text: string): string {
  return text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");
}

/** The concepts text is split at its second-level headings, so each part gets an anchor. */
function sectionsOf(markdown: string): { title: string; id: string; body: string }[] {
  return markdown
    .split(/^## /m)
    .slice(1)
    .map((part) => {
      const end = part.indexOf("\n");
      const title = (end < 0 ? part : part.slice(0, end)).trim();
      return { title, id: slug(title), body: end < 0 ? "" : part.slice(end + 1).trim() };
    });
}

type Section = ReturnType<typeof sectionsOf>[number];

/** The table of contents in the clear look: beside the text, or folded above it where it would push the text away. */
function Contents({ sections }: { sections: Section[] }) {
  const wide = useWide();
  const list = (
    <ul className="gap-x-6 text-sm max-lg:pb-2 sm:max-lg:columns-2 lg:space-y-1.5">
      {sections.map((s) => (
        <li key={s.id}>
          <a href={`#${s.id}`} className="flex text-muted hover:text-fg max-lg:min-h-11 max-lg:items-center">
            {s.title}
          </a>
        </li>
      ))}
    </ul>
  );
  return (
    <nav aria-label="On this page" data-testid="docs-toc" className="lg:sticky lg:top-6 lg:max-h-[calc(100dvh-3rem)] lg:self-start lg:overflow-y-auto">
      {wide ? (
        <>
          <p className="mb-2 text-sm font-semibold">On this page</p>
          {list}
        </>
      ) : (
        <details className="group -mt-3 border-b border-line">
          <summary className="flex min-h-11 list-none items-center gap-2 text-sm font-semibold [&::-webkit-details-marker]:hidden">
            On this page
            <Chevron className="text-muted transition-transform group-open:rotate-90" />
          </summary>
          {list}
        </details>
      )}
    </nav>
  );
}

export function DocsConcepts() {
  const sections = useMemo(() => sectionsOf(concepts), []);
  const look = useLook();
  return (
    <div className="grid gap-5 lg:grid-cols-[14rem_minmax(0,1fr)] clear:lg:gap-x-10 clear:lg:grid-cols-[13rem_minmax(0,1fr)]" data-testid="docs-concepts">
      {look === "clear" ? (
        <Contents sections={sections} />
      ) : (
        <nav aria-label="On this page" data-testid="docs-toc" className="lg:sticky lg:top-16 lg:self-start">
          <Panel className="p-3">
            <p className="mb-1.5 font-display text-xs font-semibold text-muted">On this page</p>
            <ul className="flex flex-wrap gap-x-3 gap-y-0.5 text-sm lg:block lg:space-y-0.5">
              {sections.map((s) => (
                <li key={s.id}>
                  <a href={`#${s.id}`} className="inline-flex text-fg hover:underline max-md:min-h-11 max-md:items-center">
                    {s.title}
                  </a>
                </li>
              ))}
            </ul>
          </Panel>
        </nav>
      )}
      <div className="min-w-0 space-y-5 clear:space-y-10">
        {sections.map((s) => (
          <section key={s.id} aria-labelledby={s.id} className="scroll-mt-20">
            <Panel className={cx("px-4 py-3.5", BARE)}>
              <h2 id={s.id} className="mb-2 scroll-mt-20 text-lg leading-tight font-semibold clear:scroll-mt-4 clear:text-xl">
                {s.title}
              </h2>
              <Markdown className="reading text-sm">{s.body}</Markdown>
            </Panel>
          </section>
        ))}
      </div>
    </div>
  );
}

/* ---- API ---- */

/* In the clear look a method is a word: reading is quiet, writing is not, and what removes something is red. */
const METHOD_TONE: Record<string, string> = {
  GET: "bg-info-fill text-onfill clear:text-muted",
  POST: "bg-ok-fill text-onfill clear:text-fg",
  PUT: "bg-rev-fill text-onfill clear:text-fg",
  PATCH: "bg-warn-fill text-onfill clear:text-fg",
  DELETE: "bg-bad-fill text-onfill clear:text-bad",
};

function Fields({ name, fields }: { name: string; fields: DocField[] }) {
  if (fields.length === 0) return null;
  return (
    <div className="overflow-x-auto" data-testid={`fields-${name}`}>
      {/* The clear look has no room for four columns on a phone: what a field is for goes under its name. */}
      <table className="w-full min-w-[28rem] border-collapse text-left text-xs clear:max-md:block clear:max-md:min-w-0">
        <tbody className="clear:max-md:block">
          {fields.map((f) => (
            <tr
              key={f.name}
              className="rule-t border-line align-top first:border-t-0 clear:max-md:flex clear:max-md:flex-wrap clear:max-md:items-baseline clear:max-md:gap-x-3 clear:max-md:py-2"
            >
              <td className="py-1 pr-3 font-mono font-medium whitespace-nowrap clear:py-1.5 clear:max-md:p-0 clear:max-md:whitespace-normal clear:md:w-52">{f.name}</td>
              <td className="py-1 pr-3 font-mono text-muted clear:py-1.5 clear:max-md:p-0 clear:md:w-52">
                <TypeWords words={f.type} />
              </td>
              <td className="py-1 pr-3 whitespace-nowrap clear:py-1.5 clear:max-md:p-0 clear:md:w-20">
                {f.required ? <span className="font-display font-semibold text-warn clear:text-fg">required</span> : <span className="text-faint">optional</span>}
              </td>
              <td className="py-1 text-muted clear:py-1.5 clear:max-md:w-full clear:max-md:p-0 clear:max-md:pt-0.5 clear:max-md:empty:hidden">
                <Inline>{f.description}</Inline>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Type words with a link to the data shape when they name one. */
function TypeWords({ words }: { words: string }) {
  const name = /^[A-Z][A-Za-z0-9]*/.exec(words)?.[0];
  if (!name) return <>{words}</>;
  return (
    <>
      <a
        href={`#schema-${name}`}
        className="text-fg underline decoration-dotted clear:text-accent clear:decoration-solid clear:max-md:-my-3 clear:max-md:inline-flex clear:max-md:min-h-11 clear:max-md:items-center"
      >
        {name}
      </a>
      {words.slice(name.length)}
    </>
  );
}

/** Text from the contract, with `code` between backticks set as code. */
function Inline({ children }: { children?: string }) {
  if (!children) return null;
  return (
    <>
      {children.split("`").map((part, i) =>
        i % 2 === 1 ? (
          <code key={i} className="rounded border border-line bg-panel2 px-1 font-mono text-[0.92em] text-fg clear:border-0 clear:bg-neutral-fill clear:box-decoration-clone">
            {part}
          </code>
        ) : (
          part
        ),
      )}
    </>
  );
}

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h4 className="mb-1 font-display text-xs font-semibold text-muted clear:text-fg">{title}</h4>
      {children}
    </div>
  );
}

function Operation({ op, doc }: { op: DocOperation; doc: ApiDoc }) {
  const bodyName = op.body?.schema.replace(/\[\]$/, "") ?? "";
  const bodyFields = doc.schemas.find((s) => s.name === bodyName)?.fields ?? [];
  return (
    <details data-testid={`op-${op.id}`} className="group rule-t border-line first:border-t-0">
      <summary
        data-testid="op-summary"
        className={cx(
          "flex cursor-pointer list-none flex-wrap items-center gap-x-2.5 gap-y-1 px-3.5 py-2 max-md:min-h-11 [&::-webkit-details-marker]:hidden",
          // The clear look has columns, so that the paths and what they do can each be read down the list.
          "clear:grid clear:scroll-mt-16 clear:grid-cols-[3.5rem_minmax(0,1fr)_auto] clear:items-baseline clear:gap-x-3 clear:gap-y-0.5 clear:py-2.5 clear:hover:bg-panel2",
          "clear:md:grid-cols-[3.5rem_minmax(0,17rem)_minmax(0,1fr)_3.5rem_auto] clear:xl:grid-cols-[3.5rem_minmax(0,20rem)_minmax(0,1fr)_3.5rem_auto]",
        )}
      >
        <span
          className={cx(
            "w-16 shrink-0 rounded-md edge border-ink px-1 text-center font-mono text-2xs font-bold clear:w-auto clear:border-0 clear:bg-transparent clear:px-0 clear:text-left clear:text-xs clear:font-semibold",
            METHOD_TONE[op.method],
          )}
        >
          {op.method}
        </span>
        <span className="min-w-0 font-mono text-xs font-medium break-all clear:[word-break:normal]">{op.path}</span>
        {op.humanOnly && (
          <Pill tone="warn" className="clear:col-start-2 clear:row-start-3 clear:bg-transparent clear:px-0 clear:font-normal clear:text-muted clear:md:col-start-4 clear:md:row-start-1">
            only you
          </Pill>
        )}
        <span className="min-w-0 basis-full text-sm text-muted sm:basis-auto sm:flex-1 clear:col-span-2 clear:col-start-2 clear:row-start-2 clear:md:col-span-1 clear:md:col-start-3 clear:md:row-start-1">
          <Inline>{op.summary}</Inline>
        </span>
        <span aria-hidden className="ml-auto text-muted transition-transform group-open:rotate-90 clear:col-start-3 clear:row-start-1 clear:md:col-start-5">
          ›
        </span>
      </summary>
      <div data-testid="op-detail" className="space-y-3 px-3.5 pb-3 clear:space-y-5 clear:pt-1 clear:pb-6 clear:md:pl-[5.125rem]">
        {op.description && (
          <p className="text-sm clear:max-w-2xl">
            <Inline>{op.description}</Inline>
          </p>
        )}
        {op.humanOnly && (
          <p className="text-xs text-muted">
            Only the human may call this: from the web UI, or with the admin token as <Code>Authorization: Bearer …</Code>.
          </p>
        )}
        {op.params.length > 0 && (
          <Part title="Parameters">
            <Fields
              name={`${op.id}-params`}
              fields={op.params.map((p) => ({ name: p.name, type: `${p.where} · ${p.type}`, required: p.required, description: p.description }))}
            />
          </Part>
        )}
        {op.body && (
          <Part title={`Body (JSON${op.body.required ? "" : ", optional"})`}>
            <p className="mb-1 font-mono text-xs">
              <TypeWords words={op.body.schema} />
            </p>
            <Fields name={bodyName} fields={bodyFields} />
          </Part>
        )}
        <Part title="Answers">
          <ul className="space-y-0.5 text-xs clear:space-y-1.5">
            {op.responses.map((r) => (
              <li key={r.status} className="flex flex-wrap gap-x-2">
                <span className={cx("font-mono font-bold", r.status.startsWith("2") ? "text-ok" : "text-warn clear:text-fg")}>{r.status}</span>
                <span className="text-muted">{r.description}</span>
                {r.schema && (
                  <span className="font-mono">
                    <TypeWords words={r.schema} />
                  </span>
                )}
              </li>
            ))}
          </ul>
        </Part>
      </div>
    </details>
  );
}

export function DocsApi() {
  const doc = useMemo(() => buildApiDoc(spec), []);
  const [query, setQuery] = useState("");
  const groups = useMemo(() => filterApiDoc(doc, query), [doc, query]);
  // While narrowed, the shapes the shown endpoints mention stay, so every type link has a target.
  const shapes = useMemo(() => (query.trim() === "" ? doc.schemas : shapesOf(doc, groups)), [doc, groups, query]);
  const origin = typeof window !== "undefined" ? window.location.origin : "";

  return (
    <div className="space-y-6" data-testid="docs-api">
      <Panel className={cx("space-y-2 px-4 py-3.5", BARE)}>
        <h2 className="text-lg leading-tight font-semibold clear:text-xl">
          {doc.title} <span className="text-sm font-normal text-muted">version {doc.version}</span>
        </h2>
        <Markdown className="text-sm clear:max-w-xl">{doc.intro}</Markdown>
        <p className="text-sm clear:max-w-xl">
          This server answers at <Code>{origin}</Code>. The contract itself is an OpenAPI 3 document at{" "}
          <a href="/api/openapi.yaml" className="font-medium underline">
            /api/openapi.yaml
          </a>
          ; import it into any OpenAPI tool.
        </p>
      </Panel>

      {/* The list is long: in the clear look the way to find something in it stays in view. */}
      <div className="flex gap-2 clear:sticky clear:top-[calc(var(--bar-top)+var(--pairing-card,0px))] clear:z-10 clear:-mx-1 clear:bg-bg clear:px-1 clear:py-2">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Find an endpoint: todos, answer, POST decisions…"
          aria-label="Find an endpoint"
          data-testid="docs-filter"
          className="min-w-0 flex-1 rounded-xl edge border-ink bg-panel px-3 py-2 text-sm text-fg placeholder:text-faint max-md:min-h-11 clear:max-md:text-[1rem] clear:max-w-xl"
        />
        {query !== "" && (
          <Button data-testid="docs-filter-clear" className="max-md:min-h-11" onClick={() => setQuery("")}>
            Show all
          </Button>
        )}
      </div>

      {groups.length === 0 && (
        <p data-testid="docs-api-none" className="text-sm text-muted">
          Nothing matches “{query.trim()}”.
        </p>
      )}
      {groups.map((g) => (
        <section key={g.tag} data-testid="api-group" data-tag={g.tag} aria-label={g.title}>
          <SectionTitle count={g.operations.length}>{g.title}</SectionTitle>
          <Panel>
            {g.operations.map((op) => (
              <Operation key={op.id} op={op} doc={doc} />
            ))}
          </Panel>
        </section>
      ))}

      {shapes.length > 0 && (
        <section aria-label="Data shapes" data-testid="api-schemas">
          <SectionTitle count={shapes.length}>Data shapes</SectionTitle>
          <div className="space-y-3 clear:space-y-0">
            {shapes.map((s) => (
              <Panel
                key={s.name}
                id={`schema-${s.name}`}
                data-testid={`schema-${s.name}`}
                className={cx(
                  "scroll-mt-20 px-3.5 py-2.5",
                  // The clear look: no box for each of a hundred, but a line, the name at the side and its fields beside it.
                  "clear:scroll-mt-16 clear:rounded-none clear:border-0 clear:border-t clear:bg-transparent clear:px-0 clear:py-5",
                  "clear:lg:grid clear:lg:grid-cols-[15rem_minmax(0,1fr)] clear:lg:grid-rows-[auto_1fr] clear:lg:gap-x-8",
                )}
              >
                <h3 className="font-mono text-sm font-bold">{s.name}</h3>
                {s.description && (
                  <p className="mt-0.5 text-xs text-muted clear:lg:col-start-1">
                    <Inline>{s.description}</Inline>
                  </p>
                )}
                {s.values && <p className="mt-1 font-mono text-xs clear:lg:col-start-2 clear:lg:row-start-1">{s.values.map((v) => `"${v}"`).join(" | ")}</p>}
                <div className="mt-1.5 clear:lg:col-start-2 clear:lg:row-span-2 clear:lg:row-start-1 clear:lg:-mt-1.5 clear:empty:hidden">
                  <Fields name={`shape-${s.name}`} fields={s.fields} />
                </div>
              </Panel>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
