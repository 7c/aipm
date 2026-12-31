import { describe, expect, it } from "vitest";
import spec from "../api/openapi.json";
import { asksForWords, LANGUAGE, SEARCH_KEYS, wordsOf } from "./searchlang";

describe("the search language in the palette", () => {
  it("knows when the words are asked for and not a name", () => {
    for (const typed of ["?nginx", " ? nginx", "nginx in:shop", "kind:todo", "-kind:activity nginx", "BY:me", "after:7d reload", "is:open"]) expect(asksForWords(typed), typed).toBe(true);
    // A name, shorthand of an agent, an address, an action, and a qualifier without a value.
    for (const typed of ["nginx", "M20 P8", "D4", "localhost:7717", "http://shop.example.com", ">theme", "in:", "built-in: yes", "0x955/PL1/M2", ""]) expect(asksForWords(typed), typed).toBe(false);
  });

  it("gives the server the search without the question mark", () => {
    expect(wordsOf("?nginx reload ")).toBe("nginx reload");
    expect(wordsOf(" ? in:shop nginx")).toBe("in:shop nginx");
    expect(wordsOf("nginx in:shop")).toBe("nginx in:shop");
    expect(wordsOf("what? now")).toBe("what? now");
  });

  it("explains every qualifier that the contract names, and no other", () => {
    const told = (spec as unknown as { paths: Record<string, { get: { description: string } }> }).paths["/api/v1/search"].get.description;
    for (const key of SEARCH_KEYS) {
      expect(told, `the contract on ${key}:`).toContain(`\`${key}:`);
      expect(LANGUAGE.some((row) => `${row.write} ${row.means}`.includes(`${key}:`)), `the page on ${key}:`).toBe(true);
    }
    const written = [...told.matchAll(/`-?([a-z]+):/g)].map((m) => m[1]).filter((key) => key !== "localhost");
    expect([...new Set(written)].sort()).toEqual([...SEARCH_KEYS].sort());
  });
});
