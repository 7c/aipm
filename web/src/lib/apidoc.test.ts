import { describe, expect, it } from "vitest";
import spec from "../api/openapi.json";
import { buildApiDoc, filterApiDoc, shapesOf, typeWords } from "./apidoc";

const small = {
  openapi: "3.0.3",
  info: { title: "Shop API", version: "1.2.0", description: "Hello **there**." },
  tags: [{ name: "things" }, { name: "human" }, { name: "empty" }],
  paths: {
    "/api/v1/things/{thing}": {
      parameters: [{ name: "thing", in: "path", required: true, schema: { type: "string" }, description: "Thing id" }],
      get: {
        tags: ["things"],
        operationId: "getThing",
        summary: "One thing",
        parameters: [{ $ref: "#/components/parameters/Verbose" }],
        responses: {
          "200": { description: "OK", content: { "application/json": { schema: { $ref: "#/components/schemas/Thing" } } } },
          "404": { $ref: "#/components/responses/Error" },
        },
      },
      patch: {
        tags: ["things", "human"],
        operationId: "patchThing",
        summary: "Change a thing",
        description: "Only the human may.",
        requestBody: { required: true, content: { "application/json": { schema: { $ref: "#/components/schemas/ThingPatch" } } } },
        responses: { "200": { description: "OK", content: { "application/json": { schema: { type: "array", items: { $ref: "#/components/schemas/Thing" } } } } } },
      },
    },
  },
  components: {
    parameters: { Verbose: { name: "verbose", in: "query", schema: { type: "boolean" }, description: "More detail" } },
    responses: { Error: { description: "Error", content: { "application/json": { schema: { $ref: "#/components/schemas/Error" } } } } },
    schemas: {
      Thing: {
        type: "object",
        description: "A thing in the shop",
        required: ["id", "kind"],
        properties: {
          id: { type: "string" },
          kind: { $ref: "#/components/schemas/Kind" },
          tags: { type: "array", items: { type: "string" } },
          made_at: { type: "string", format: "date-time", nullable: true, description: "When it was made" },
          extra: { type: "object", additionalProperties: { type: "string" } },
        },
      },
      ThingPatch: { type: "object", properties: { kind: { $ref: "#/components/schemas/Kind" } } },
      Kind: { type: "string", enum: ["big", "small"], description: "How big" },
      Error: { type: "object", properties: { error: { type: "object", properties: { code: { type: "string" } } } } },
    },
  },
};

describe("reading a contract", () => {
  const doc = buildApiDoc(small);

  it("keeps title, version and introduction", () => {
    expect(doc.title).toBe("Shop API");
    expect(doc.version).toBe("1.2.0");
    expect(doc.intro).toContain("Hello");
  });

  it("groups operations by their area, leaving out areas without any", () => {
    expect(doc.groups.map((g) => g.tag)).toEqual(["things"]);
    expect(doc.groups[0]!.operations.map((o) => `${o.method} ${o.path}`)).toEqual([
      "GET /api/v1/things/{thing}",
      "PATCH /api/v1/things/{thing}",
    ]);
  });

  it("marks what only the human may call", () => {
    const [get, patch] = doc.groups[0]!.operations;
    expect(get!.humanOnly).toBe(false);
    expect(patch!.humanOnly).toBe(true);
    expect(patch!.description).toBe("Only the human may.");
  });

  it("collects parameters of the path and of the operation, following references", () => {
    const get = doc.groups[0]!.operations[0]!;
    expect(get.params).toEqual([
      { name: "thing", where: "path", required: true, type: "string", description: "Thing id" },
      { name: "verbose", where: "query", required: false, type: "boolean", description: "More detail" },
    ]);
  });

  it("describes the body and what comes back", () => {
    const [get, patch] = doc.groups[0]!.operations;
    expect(patch!.body).toEqual({ schema: "ThingPatch", required: true });
    expect(get!.responses).toEqual([
      { status: "200", description: "OK", schema: "Thing" },
      { status: "404", description: "Error", schema: "Error" },
    ]);
    expect(patch!.responses[0]!.schema).toBe("Thing[]");
  });

  it("lists the data shapes with their fields in plain type words", () => {
    const thing = doc.schemas.find((s) => s.name === "Thing")!;
    expect(thing.description).toBe("A thing in the shop");
    expect(thing.fields).toEqual([
      { name: "id", type: "string", required: true },
      { name: "kind", type: "Kind", required: true },
      { name: "tags", type: "string[]", required: false },
      { name: "made_at", type: "date-time or null", required: false, description: "When it was made" },
      { name: "extra", type: "map of string", required: false },
    ]);
    expect(doc.schemas.find((s) => s.name === "Kind")!.values).toEqual(["big", "small"]);
  });

  it("spells out the fields of objects written inside a shape", () => {
    expect(doc.schemas.find((s) => s.name === "Error")!.fields).toEqual([
      { name: "error", type: "object", required: false },
      { name: "error.code", type: "string", required: false },
    ]);
  });

  it("says a type in words", () => {
    expect(typeWords({ type: "integer", format: "int64" })).toBe("integer");
    expect(typeWords({ type: "string", enum: ["a", "b"] })).toBe('"a" | "b"');
    expect(typeWords({ type: "array", items: { $ref: "#/components/schemas/Thing" } })).toBe("Thing[]");
    expect(typeWords({ type: "object" })).toBe("object");
    expect(typeWords(undefined)).toBe("");
  });
});

describe("searching the contract", () => {
  const doc = buildApiDoc(small);

  it("matches path, summary, method and operation name, every word", () => {
    expect(filterApiDoc(doc, "change")[0]!.operations.map((o) => o.id)).toEqual(["patchThing"]);
    expect(filterApiDoc(doc, "get things")[0]!.operations.map((o) => o.id)).toEqual(["getThing"]);
    expect(filterApiDoc(doc, "  ")).toEqual(doc.groups);
    expect(filterApiDoc(doc, "nothing like this")).toEqual([]);
  });

  it("keeps the data shapes the matching endpoints mention, and the shapes those mention", () => {
    expect(shapesOf(doc, filterApiDoc(doc, "change")).map((s) => s.name)).toEqual(["Thing", "ThingPatch", "Kind"]);
    expect(shapesOf(doc, filterApiDoc(doc, "one thing")).map((s) => s.name)).toEqual(["Thing", "Kind", "Error"]);
    expect(shapesOf(doc, [])).toEqual([]);
  });
});

describe("the real contract", () => {
  const doc = buildApiDoc(spec);

  it("has every area with a readable title and every operation with a summary", () => {
    expect(doc.groups.length).toBeGreaterThanOrEqual(8);
    for (const g of doc.groups) {
      expect(g.title, g.tag).not.toBe("");
      for (const o of g.operations) {
        expect(o.summary, `${o.method} ${o.path}`).not.toBe("");
        expect(o.id, `${o.method} ${o.path}`).not.toBe("");
      }
    }
  });

  it("resolves every type it mentions", () => {
    const known = new Set(doc.schemas.map((s) => s.name));
    const words = doc.groups.flatMap((g) => g.operations.flatMap((o) => [o.body?.schema, ...o.responses.map((r) => r.schema)]));
    for (const w of words) {
      if (!w) continue;
      const name = w.replace(/\[\]$/, "");
      if (/^[A-Z]/.test(name)) expect(known.has(name), name).toBe(true);
    }
  });

  it("spells out the error body and the versions of a plan document", () => {
    const fields = (name: string) => doc.schemas.find((s) => s.name === name)!.fields.map((f) => `${f.name}${f.required ? "!" : ""}`);
    expect(fields("Error")).toEqual(["error!", "error.code!", "error.message!"]);
    expect(fields("PlanDocument")).toEqual(expect.arrayContaining(["versions!", "versions[].version!", "versions[].created_at!"]));
  });

  it("knows the todo endpoints and marks answering as the human's", () => {
    const all = doc.groups.flatMap((g) => g.operations);
    expect(all.find((o) => o.id === "createTodo")!.path).toBe("/api/v1/projects/{project}/todos");
    expect(all.find((o) => o.id === "answerDecision")!.humanOnly).toBe(true);
    expect(all.find((o) => o.id === "listProjects")!.humanOnly).toBe(false);
  });
});
