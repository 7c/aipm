import { useMemo, useState, type ReactNode } from "react";
import { NavLink, Outlet } from "react-router-dom";
import spec from "../api/openapi.json";
import { useServerVersion } from "../api/queries";
import { Markdown } from "../components/Markdown";
import { Button, Code, Panel, Pill, SectionTitle } from "../components/ui";
import { cx } from "../lib/cx";
import { buildApiDoc, filterApiDoc, shapesOf, type ApiDoc, type DocField, type DocOperation } from "../lib/apidoc";
import concepts from "../docs/concepts.md?raw";

const TAB =
  "pressable inline-flex shrink-0 items-center rounded-xl border-2 border-ink bg-panel px-3 py-1 font-display text-sm font-semibold whitespace-nowrap text-fg aria-[current=page]:bg-warn-fill aria-[current=page]:text-onfill aria-[current=page]:shadow-[3px_3px_0_0_var(--shadow)] max-md:min-h-11";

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
      <nav aria-label="Docs sections" className="-mx-3 mb-4 flex gap-2 overflow-x-auto px-3 pt-1 pb-2 sm:mx-0 sm:px-0">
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

export function DocsConcepts() {
  const sections = useMemo(() => sectionsOf(concepts), []);
  return (
    <div className="grid gap-5 lg:grid-cols-[14rem_minmax(0,1fr)]" data-testid="docs-concepts">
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
      <div className="min-w-0 space-y-5">
        {sections.map((s) => (
          <section key={s.id} aria-labelledby={s.id} className="scroll-mt-20">
            <Panel className="px-4 py-3.5">
              <h2 id={s.id} className="mb-2 scroll-mt-20 text-lg leading-tight font-semibold">
                {s.title}
              </h2>
              <Markdown className="text-sm">{s.body}</Markdown>
            </Panel>
          </section>
        ))}
      </div>
    </div>
  );
}

/* ---- API ---- */

const METHOD_TONE: Record<string, string> = {
  GET: "bg-info-fill text-onfill",
  POST: "bg-ok-fill text-onfill",
  PUT: "bg-rev-fill text-onfill",
  PATCH: "bg-warn-fill text-onfill",
  DELETE: "bg-bad-fill text-onfill",
};

function Fields({ name, fields }: { name: string; fields: DocField[] }) {
  if (fields.length === 0) return null;
  return (
    <div className="overflow-x-auto" data-testid={`fields-${name}`}>
      <table className="w-full min-w-[28rem] border-collapse text-left text-xs">
        <tbody>
          {fields.map((f) => (
            <tr key={f.name} className="border-t-2 border-dashed border-line align-top first:border-t-0">
              <td className="py-1 pr-3 font-mono font-medium whitespace-nowrap">{f.name}</td>
              <td className="py-1 pr-3 font-mono text-muted">
                <TypeWords words={f.type} />
              </td>
              <td className="py-1 pr-3 whitespace-nowrap">{f.required ? <span className="font-display font-semibold text-warn">required</span> : <span className="text-faint">optional</span>}</td>
              <td className="py-1 text-muted">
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
      <a href={`#schema-${name}`} className="text-fg underline decoration-dotted">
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
          <code key={i} className="rounded border border-line bg-panel2 px-1 font-mono text-[0.92em] text-fg">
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
      <h4 className="mb-1 font-display text-xs font-semibold text-muted">{title}</h4>
      {children}
    </div>
  );
}

function Operation({ op, doc }: { op: DocOperation; doc: ApiDoc }) {
  const bodyName = op.body?.schema.replace(/\[\]$/, "") ?? "";
  const bodyFields = doc.schemas.find((s) => s.name === bodyName)?.fields ?? [];
  return (
    <details data-testid={`op-${op.id}`} className="group border-t-2 border-dashed border-line first:border-t-0">
      <summary
        data-testid="op-summary"
        className="flex cursor-pointer list-none flex-wrap items-center gap-x-2.5 gap-y-1 px-3.5 py-2 max-md:min-h-11 [&::-webkit-details-marker]:hidden"
      >
        <span className={cx("w-16 shrink-0 rounded-md border-2 border-ink px-1 text-center font-mono text-[11px] font-bold", METHOD_TONE[op.method])}>
          {op.method}
        </span>
        <span className="min-w-0 font-mono text-xs font-medium break-all">{op.path}</span>
        {op.humanOnly && <Pill tone="warn">only you</Pill>}
        <span className="min-w-0 basis-full text-sm text-muted sm:basis-auto sm:flex-1">
          <Inline>{op.summary}</Inline>
        </span>
        <span aria-hidden className="ml-auto text-muted transition-transform group-open:rotate-90">
          ›
        </span>
      </summary>
      <div data-testid="op-detail" className="space-y-3 px-3.5 pb-3">
        {op.description && (
          <p className="text-sm">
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
          <ul className="space-y-0.5 text-xs">
            {op.responses.map((r) => (
              <li key={r.status} className="flex flex-wrap gap-x-2">
                <span className={cx("font-mono font-bold", r.status.startsWith("2") ? "text-ok" : "text-warn")}>{r.status}</span>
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
      <Panel className="space-y-2 px-4 py-3.5">
        <h2 className="text-lg leading-tight font-semibold">
          {doc.title} <span className="text-sm font-normal text-muted">version {doc.version}</span>
        </h2>
        <Markdown className="text-sm">{doc.intro}</Markdown>
        <p className="text-sm">
          This server answers at <Code>{origin}</Code>. The contract itself is an OpenAPI 3 document at{" "}
          <a href="/api/openapi.yaml" className="font-medium underline">
            /api/openapi.yaml
          </a>
          ; import it into any OpenAPI tool.
        </p>
      </Panel>

      <div className="flex gap-2">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Find an endpoint: todos, answer, POST decisions…"
          aria-label="Find an endpoint"
          data-testid="docs-filter"
          className="min-w-0 flex-1 rounded-xl border-2 border-ink bg-panel px-3 py-2 text-sm text-fg placeholder:text-faint max-md:min-h-11"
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
          <div className="space-y-3">
            {shapes.map((s) => (
              <Panel key={s.name} id={`schema-${s.name}`} data-testid={`schema-${s.name}`} className="scroll-mt-20 px-3.5 py-2.5">
                <h3 className="font-mono text-sm font-bold">{s.name}</h3>
                {s.description && (
                  <p className="mt-0.5 text-xs text-muted">
                    <Inline>{s.description}</Inline>
                  </p>
                )}
                {s.values && <p className="mt-1 font-mono text-xs">{s.values.map((v) => `"${v}"`).join(" | ")}</p>}
                <div className="mt-1.5">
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
