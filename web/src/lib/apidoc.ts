/**
 * Turns the API contract (OpenAPI 3) into what the Docs page shows: operations grouped by
 * area, parameters, bodies and responses in plain type words, and the data shapes.
 */

type Node = Record<string, unknown>;

export interface DocField {
  name: string;
  type: string;
  required: boolean;
  description?: string;
}

export interface DocParam {
  name: string;
  where: string;
  required: boolean;
  type: string;
  description?: string;
}

export interface DocResponse {
  status: string;
  description: string;
  schema?: string;
}

export interface DocOperation {
  id: string;
  method: string;
  path: string;
  summary: string;
  description?: string;
  /** Only the human may call it (the web UI, or the admin token). */
  humanOnly: boolean;
  params: DocParam[];
  body?: { schema: string; required: boolean };
  responses: DocResponse[];
}

export interface DocGroup {
  tag: string;
  title: string;
  operations: DocOperation[];
}

export interface DocSchema {
  name: string;
  description?: string;
  fields: DocField[];
  /** For an enumeration: the values it can take. */
  values?: string[];
}

export interface ApiDoc {
  title: string;
  version: string;
  intro: string;
  groups: DocGroup[];
  schemas: DocSchema[];
}

const GROUP_TITLES: Record<string, string> = {
  system: "Server, identity and sign-in",
  projects: "Projects",
  plans: "Plans, modules and phases",
  decisions: "Decisions",
  inbox: "Messages to agents",
  sessions: "Agent sessions and hooks",
  events: "Events and the live stream",
  rounds: "Catch-up and rounds",
  queue: "Up next",
  sendoff: "Send-off",
  todos: "Todos",
};

const METHODS = ["get", "post", "put", "patch", "delete"] as const;

const isNode = (v: unknown): v is Node => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): string | undefined => (typeof v === "string" && v.trim() !== "" ? v.trim() : undefined);
const refName = (ref: unknown): string => (typeof ref === "string" ? ref.slice(ref.lastIndexOf("/") + 1) : "");

/** A schema node as type words: `Project`, `string[]`, `"a" | "b"`, `date-time or null`. */
export function typeWords(schema: unknown): string {
  if (!isNode(schema)) return "";
  let words: string;
  if (schema.$ref) words = refName(schema.$ref);
  else if (Array.isArray(schema.enum)) words = schema.enum.map((v) => JSON.stringify(v)).join(" | ");
  else if (schema.type === "array") words = `${typeWords(schema.items) || "any"}[]`;
  else if (schema.type === "object" && isNode(schema.additionalProperties)) words = `map of ${typeWords(schema.additionalProperties) || "any"}`;
  else if (schema.type === "string" && typeof schema.format === "string") words = schema.format;
  else words = typeof schema.type === "string" ? schema.type : "";
  return schema.nullable && words ? `${words} or null` : words;
}

function withDescription<T extends object>(base: T, description: unknown): T & { description?: string } {
  const d = text(description);
  return d ? { ...base, description: d } : base;
}

/** The fields of an object schema. Objects written inside it follow as `a.b`, arrays of them as `a[].b`. */
function fieldsOf(schema: Node, prefix = ""): DocField[] {
  const required = Array.isArray(schema.required) ? schema.required : [];
  const props = isNode(schema.properties) ? schema.properties : {};
  return Object.entries(props).flatMap(([field, raw]) => {
    const name = prefix + field;
    const own = withDescription({ name, type: typeWords(raw), required: required.includes(field) }, isNode(raw) ? raw.description : undefined);
    if (!isNode(raw)) return [own];
    const inner = raw.type === "array" && isNode(raw.items) ? raw.items : raw;
    const nested = !inner.$ref && isNode(inner.properties) ? fieldsOf(inner, `${name}${inner === raw ? "" : "[]"}.`) : [];
    return [own, ...nested];
  });
}

export function buildApiDoc(input: unknown): ApiDoc {
  const spec = isNode(input) ? input : {};
  const info = isNode(spec.info) ? spec.info : {};
  const components = isNode(spec.components) ? spec.components : {};
  const sections = (name: string): Node => (isNode(components[name]) ? (components[name] as Node) : {});
  const deref = (node: unknown, section: string): Node => {
    if (!isNode(node)) return {};
    if (typeof node.$ref === "string") {
      const target = sections(section)[refName(node.$ref)];
      return isNode(target) ? target : {};
    }
    return node;
  };
  const jsonSchema = (holder: Node): unknown => {
    const content = isNode(holder.content) ? holder.content : {};
    const json = isNode(content["application/json"]) ? (content["application/json"] as Node) : {};
    return json.schema;
  };

  const byTag = new Map<string, DocOperation[]>();
  const paths = isNode(spec.paths) ? spec.paths : {};
  for (const [path, rawItem] of Object.entries(paths)) {
    if (!isNode(rawItem)) continue;
    const shared = Array.isArray(rawItem.parameters) ? rawItem.parameters : [];
    for (const method of METHODS) {
      const op = rawItem[method];
      if (!isNode(op)) continue;
      const tags = (Array.isArray(op.tags) ? op.tags : []).filter((t): t is string => typeof t === "string");
      const own = Array.isArray(op.parameters) ? op.parameters : [];
      const params: DocParam[] = [...shared, ...own].map((raw) => {
        const p = deref(raw, "parameters");
        return withDescription(
          { name: String(p.name ?? ""), where: String(p.in ?? ""), required: p.required === true, type: typeWords(p.schema) },
          p.description,
        );
      });
      const body = deref(op.requestBody, "requestBodies");
      const bodySchema = typeWords(jsonSchema(body));
      const responses: DocResponse[] = Object.entries(isNode(op.responses) ? op.responses : {}).map(([status, raw]) => {
        const r = deref(raw, "responses");
        const schema = typeWords(jsonSchema(r));
        return { status, description: text(r.description) ?? "", ...(schema ? { schema } : {}) };
      });
      const doc: DocOperation = withDescription(
        {
          id: String(op.operationId ?? ""),
          method: method.toUpperCase(),
          path,
          summary: text(op.summary) ?? "",
          humanOnly: tags.includes("human"),
          params,
          ...(bodySchema ? { body: { schema: bodySchema, required: body.required === true } } : {}),
          responses,
        },
        op.description,
      );
      const tag = tags.find((t) => t !== "human") ?? "other";
      byTag.set(tag, [...(byTag.get(tag) ?? []), doc]);
    }
  }

  const declared = (Array.isArray(spec.tags) ? spec.tags : []).flatMap((t) => (isNode(t) && typeof t.name === "string" ? [t.name] : []));
  const order = [...declared, ...[...byTag.keys()].filter((t) => !declared.includes(t))];
  const groups: DocGroup[] = order.flatMap((tag) => {
    const operations = byTag.get(tag);
    return operations ? [{ tag, title: GROUP_TITLES[tag] ?? tag[0]!.toUpperCase() + tag.slice(1), operations }] : [];
  });

  const schemas: DocSchema[] = Object.entries(sections("schemas")).flatMap(([name, raw]) => {
    if (!isNode(raw)) return [];
    const values = Array.isArray(raw.enum) ? raw.enum.map(String) : undefined;
    return [withDescription({ name, fields: fieldsOf(raw), ...(values ? { values } : {}) }, raw.description)];
  });

  return { title: text(info.title) ?? "API", version: text(info.version) ?? "", intro: text(info.description) ?? "", groups, schemas };
}

/** Narrow the operations to what was typed; every word must appear somewhere. */
export function filterApiDoc(doc: ApiDoc, query: string): DocGroup[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return doc.groups;
  return doc.groups.flatMap((g) => {
    const operations = g.operations.filter((o) => {
      const hay = `${o.method} ${o.path} ${o.summary} ${o.id} ${g.title} ${o.humanOnly ? "human only" : ""}`.toLowerCase();
      return words.every((w) => hay.includes(w));
    });
    return operations.length > 0 ? [{ ...g, operations }] : [];
  });
}

/** The data shapes the operations mention, and the shapes those mention, in the contract's order. */
export function shapesOf(doc: ApiDoc, groups: DocGroup[]): DocSchema[] {
  const byName = new Map(doc.schemas.map((s) => [s.name, s]));
  const seen = new Set<string>();
  const visit = (words: string | undefined): void => {
    for (const name of words?.match(/\b[A-Z][A-Za-z0-9]*\b/g) ?? []) {
      const shape = byName.get(name);
      if (!shape || seen.has(name)) continue;
      seen.add(name);
      shape.fields.forEach((f) => visit(f.type));
    }
  };
  for (const op of groups.flatMap((g) => g.operations)) {
    [op.body?.schema, ...op.responses.map((r) => r.schema), ...op.params.map((p) => p.type)].forEach(visit);
  }
  return doc.schemas.filter((s) => seen.has(s.name));
}
