import { describe, expect, it } from "vitest";
import { dayAt, hasCourse, plot, weekWords } from "./scope";

const day = (at: string, planned: number, done: number) => ({ at: `2026-11-${at}T10:00:00Z`, planned, done });

describe("what a week brought", () => {
  it("is said in modules, what came in first", () => {
    expect(weekWords({ added: 12, done: 9 })).toBe("12 modules added, 9 done");
    expect(weekWords({ added: 1, done: 0 })).toBe("1 module added, none done");
    expect(weekWords({ added: 0, done: 1 })).toBe("1 module done, none added");
  });
  it("is nothing when nothing happened", () => {
    expect(weekWords({ added: 0, done: 0 })).toBeNull();
    expect(weekWords(undefined)).toBeNull();
  });
});

describe("the course of planned and done", () => {
  it("is drawn when there are days to compare and something changed", () => {
    expect(hasCourse(undefined)).toBe(false);
    expect(hasCourse([day("01", 3, 0), day("02", 4, 0)])).toBe(false);
    expect(hasCourse([day("01", 3, 0), day("02", 3, 0), day("03", 3, 0)])).toBe(false);
    expect(hasCourse([day("01", 3, 0), day("02", 4, 0), day("03", 4, 1)])).toBe(true);
  });

  it("goes in steps, on one scale from zero", () => {
    const p = plot([day("01", 2, 0), day("02", 2, 1), day("03", 4, 1)], 112, 107, 6);
    expect(p.x).toEqual([6, 56, 106]);
    expect([p.y(0), p.y(4), p.y(2)]).toEqual([106, 6, 56]);
    expect(p.planned).toBe("M6 56H56V56H106V6");
    expect(p.done).toBe("M6 106H56V81H106V81");
    expect(p.area).toBe("M6 106H56V81H106V81V106H6Z");
  });

  it("finds the day under the pointer", () => {
    const days = [day("01", 2, 0), day("02", 2, 1), day("03", 4, 1)];
    expect([dayAt(days, -1), dayAt(days, 0.2), dayAt(days, 0.3), dayAt(days, 2)]).toEqual([0, 0, 1, 2]);
  });
});
