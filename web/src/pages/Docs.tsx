import { useMemo, useState, type ReactNode } from "react";
import { NavLink, Outlet } from "react-router-dom";
import spec from "../api/openapi.json";
import { useServerVersion } from "../api/queries";
import { Chevron } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { Button, Code, Panel, SectionTitle } from "../components/ui";
import { cx } from "../lib/cx";
import { useWide } from "../lib/viewport";
import { buildApiDoc, filterApiDoc, shapesOf, type ApiDoc, type DocField, type DocOperation } from "../lib/apidoc";
import concepts from "../docs/concepts.md?raw";

/** Words on a line, the chosen one underlined, as on the page of a project. */
const TAB =
  "inline-flex shrink-0 items-center py-2 text-sm whitespace-nowrap text-muted hover:text-fg focus-visible:-outline-offset-3 max-md:min-h-11 max-md:min-w-11 " +
  "aria-[current=page]:font-semibold aria-[current=page]:text-fg aria-[current=page]:shadow-[inset_0_-2px_0_var(--accent)]";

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
        className="-mx-3 mb-6 flex gap-5 overflow-x-auto border-b border-line px-3 sm:mx-0 sm:px-0"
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

/** The table of contents: beside the text, or folded above it where it would push the text away. */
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
  return (
    <div className="grid gap-5 lg:grid-cols-[13rem_minmax(0,1fr)] lg:gap-x-10" data-testid="docs-concepts">
      <Contents sections={sections} />
      <div className="min-w-0 space-y-10">
        {sections.map((s) => (
          <section key={s.id} aria-labelledby={s.id} className="scroll-mt-20">
            <h2 id={s.id} className="mb-2 scroll-mt-4 text-xl leading-tight font-semibold">
              {s.title}
            </h2>
            <Markdown className="reading text-sm">{s.body}</Markdown>
          </section>
        ))}
      </div>
    </div>
  );
}

/* ---- API ---- */

/* A method is a word: reading is quiet, writing is not, and what removes something is red. */
const METHOD_TONE: Record<string, string> = {
  GET: "text-muted",
  POST: "text-fg",
  PUT: "text-fg",
  PATCH: "text-fg",
  DELETE: "text-bad",
};

function Fields({ name, fields }: { name: string; fields: DocField[] }) {
  if (fields.length === 0) return null;
  return (
    <div className="overflow-x-auto" data-testid={`fields-${name}`}>
      {/* There is no room for four columns on a phone: what a field is for goes under its name. */}
      <table className="w-full min-w-[28rem] border-collapse text-left text-xs max-md:block max-md:min-w-0">
        <tbody className="max-md:block">
          {fields.map((f) => (
            <tr
              key={f.name}
              className="border-t border-line align-top first:border-t-0 max-md:flex max-md:flex-wrap max-md:items-baseline max-md:gap-x-3 max-md:py-2"
            >
              <td className="pr-3 font-mono font-medium whitespace-nowrap py-1.5 max-md:p-0 max-md:whitespace-normal md:w-52">{f.name}</td>
              <td className="pr-3 font-mono text-muted py-1.5 max-md:p-0 md:w-52">
                <TypeWords words={f.type} />
              </td>
              <td className="pr-3 whitespace-nowrap py-1.5 max-md:p-0 md:w-20">
                {f.required ? <span className="font-semibold text-fg">required</span> : <span className="text-faint">optional</span>}
              </td>
              <td className="text-muted py-1.5 max-md:w-full max-md:p-0 max-md:pt-0.5 max-md:empty:hidden">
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
        className="underline text-accent decoration-solid max-md:-my-3 max-md:inline-flex max-md:min-h-11 max-md:items-center"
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
          <code key={i} className="rounded bg-neutral-fill box-decoration-clone px-1 font-mono text-[0.92em] text-fg">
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
      <h4 className="mb-1 text-xs font-semibold text-fg">{title}</h4>
      {children}
    </div>
  );
}

function Operation({ op, doc }: { op: DocOperation; doc: ApiDoc }) {
  const bodyName = op.body?.schema.replace(/\[\]$/, "") ?? "";
  const bodyFields = doc.schemas.find((s) => s.name === bodyName)?.fields ?? [];
  return (
    <details data-testid={`op-${op.id}`} className="group border-t border-line first:border-t-0">
      <summary
        data-testid="op-summary"
        className={cx(
          "grid cursor-pointer list-none scroll-mt-16 items-baseline gap-x-3 gap-y-0.5 px-3.5 py-2.5 hover:bg-panel2 max-md:min-h-11 [&::-webkit-details-marker]:hidden",
          // Columns, so that the paths and what they do can each be read down the list.
          "grid-cols-[3.5rem_minmax(0,1fr)_auto]",
          "md:grid-cols-[3.5rem_minmax(0,17rem)_minmax(0,1fr)_3.5rem_auto] xl:grid-cols-[3.5rem_minmax(0,20rem)_minmax(0,1fr)_3.5rem_auto]",
        )}
      >
        <span className={cx("font-mono text-xs font-semibold", METHOD_TONE[op.method])}>{op.method}</span>
        <span className="min-w-0 font-mono text-xs font-medium">{op.path}</span>
        {op.humanOnly && (
          <span className="col-start-2 row-start-3 text-xs whitespace-nowrap text-muted md:col-start-4 md:row-start-1">only you</span>
        )}
        <span className="col-span-2 col-start-2 row-start-2 min-w-0 text-sm text-muted md:col-span-1 md:col-start-3 md:row-start-1">
          <Inline>{op.summary}</Inline>
        </span>
        <span aria-hidden className="col-start-3 row-start-1 ml-auto text-muted transition-transform group-open:rotate-90 md:col-start-5">
          ›
        </span>
      </summary>
      <div data-testid="op-detail" className="px-3.5 space-y-5 pt-1 pb-6 md:pl-[5.125rem]">
        {op.description && (
          <p className="text-sm max-w-2xl">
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
          <ul className="text-xs space-y-1.5">
            {op.responses.map((r) => (
              <li key={r.status} className="flex flex-wrap gap-x-2">
                <span className={cx("font-mono font-bold", r.status.startsWith("2") ? "text-ok" : "text-fg")}>{r.status}</span>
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
      <div className="space-y-2">
        <h2 className="text-xl leading-tight font-semibold">
          {doc.title} <span className="text-sm font-normal text-muted">version {doc.version}</span>
        </h2>
        <Markdown className="text-sm max-w-xl">{doc.intro}</Markdown>
        <p className="text-sm max-w-xl">
          This server answers at <Code>{origin}</Code>. The contract itself is an OpenAPI 3 document at{" "}
          <a href="/api/openapi.yaml" className="font-medium underline">
            /api/openapi.yaml
          </a>
          ; import it into any OpenAPI tool.
        </p>
      </div>

      {/* The list is long: the way to find something in it stays in view. */}
      <div className="flex gap-2 sticky top-[calc(var(--bar-top)+var(--pairing-card,0px))] z-10 -mx-1 bg-bg px-1 py-2">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Find an endpoint: todos, answer, POST decisions…"
          aria-label="Find an endpoint"
          data-testid="docs-filter"
          className="min-w-0 flex-1 rounded-xl border border-ink bg-panel px-3 py-2 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem] max-w-xl"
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
          <div>
            {shapes.map((s) => (
              // No box for each of a hundred, but a line, the name at the side and its fields beside it.
              <div
                key={s.name}
                id={`schema-${s.name}`}
                data-testid={`schema-${s.name}`}
                className="scroll-mt-16 border-t border-line py-5 lg:grid lg:grid-cols-[15rem_minmax(0,1fr)] lg:grid-rows-[auto_1fr] lg:gap-x-8"
              >
                <h3 className="font-mono text-sm font-bold">{s.name}</h3>
                {s.description && (
                  <p className="mt-0.5 text-xs text-muted lg:col-start-1">
                    <Inline>{s.description}</Inline>
                  </p>
                )}
                {s.values && <p className="mt-1 font-mono text-xs lg:col-start-2 lg:row-start-1">{s.values.map((v) => `"${v}"`).join(" | ")}</p>}
                <div className="mt-1.5 lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:-mt-1.5 empty:hidden">
                  <Fields name={`shape-${s.name}`} fields={s.fields} />
                </div>
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
