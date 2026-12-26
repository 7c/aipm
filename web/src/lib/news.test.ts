import { describe, expect, it } from "vitest";
import { makeNews } from "../test/fixtures";
import { newsKey, newsWords, nextNews } from "./news";

describe("newsWords", () => {
  it("says what became of a module or phase in the words the page uses", () => {
    expect(newsWords(makeNews({ added: true, status: "todo" }))).toBe("new in the plan");
    expect(newsWords(makeNews({ added: true, status: "in_progress" }))).toBe("new in the plan, working");
    expect(newsWords(makeNews({ from: "todo", status: "done" }))).toBe("not started → done");
    expect(newsWords(makeNews({ from: "in_progress", status: "waiting_decision", note: "Which account?", questions: ["D3", "D4"] }))).toBe("working → waiting on you, a new note, asked D3 and D4");
    expect(newsWords(makeNews({ note: "Half way" }))).toBe("a new note");
  });
});

describe("nextNews", () => {
  const items = [makeNews({ path: "M1", seq: 11 }), makeNews({ path: "M1/P1", seq: 12 }), makeNews({ plan_code: "PL1", path: "M1", seq: 13 })];
  const seen = (...paths: number[]) => new Map(paths.map((i) => [newsKey(items[i]!), items[i]!.seq]));

  it("goes from one to the next and ends when all were looked at", () => {
    expect(nextNews(items, new Map(), null)).toBe(items[0]);
    expect(nextNews(items, seen(0), newsKey(items[0]!))).toBe(items[1]);
    expect(nextNews(items, seen(0, 1), newsKey(items[1]!))).toBe(items[2]);
    expect(nextNews(items, seen(0, 1, 2), newsKey(items[2]!))).toBeNull();
  });

  it("comes back to those that were passed over, and to one that changed again", () => {
    expect(nextNews(items, seen(1, 2), newsKey(items[2]!))).toBe(items[0]);
    const again = [items[0]!, { ...items[1]!, seq: 20 }, items[2]!];
    expect(nextNews(again, seen(0, 1, 2), newsKey(items[2]!))).toBe(again[1]);
  });
});
