import { describe, expect, it } from "vitest";
import { sharedWords } from "./servers";

const on = (server: string, called: string | null, ...names: string[]) => ({
  server,
  called,
  with: names.map((name, i) => ({ project: `0x${i}`, name, last_used: "2026-11-19T10:00:00Z", working: false })),
});

describe("servers that projects share", () => {
  it("says it in one short line, each project once", () => {
    expect(sharedWords([on("db1.example.com", "db1", "Web shop")])).toBe("shares db1 with Web shop");
    expect(sharedWords([on("db1.example.com", null, "Web shop", "Mobile app"), on("web9.example.com", "web9", "Web shop")])).toBe(
      "shares db1.example.com and web9 with Web shop and Mobile app",
    );
    expect(sharedWords([on("a", null, "One", "Two", "Three", "Four"), on("b", null), on("c", null)])).toBe("shares a, b and 1 more with One, Two and 2 more");
  });
});
