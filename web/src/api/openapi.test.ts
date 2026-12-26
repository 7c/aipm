import { expect, it } from "vitest";
import spec from "./openapi.json";

/** In YAML a comma ends a description that is not quoted: the rest becomes a key without a value. */
function cut(node: unknown, at: string): string[] {
  if (Array.isArray(node)) return node.flatMap((n, i) => cut(n, `${at}[${i}]`));
  if (node === null || typeof node !== "object") return [];
  return Object.entries(node).flatMap(([key, value]) => [...(value === null && key.includes(" ") ? [`${at}: ${key}`] : []), ...cut(value, `${at}.${key}`)]);
}

it("has whole descriptions in the contract", () => {
  expect(cut(spec, "")).toEqual([]);
});
