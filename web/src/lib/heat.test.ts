import { describe, expect, it } from "vitest";
import { heatLevel, heatRange, hoursWords, limitWords, RANGES, stepWords, ticks, untilFor, workedWords } from "./heat";

const at = (text: string) => new Date(text); // local time, as a browser has it
const [day, week, month] = RANGES;

describe("the ranges of the heatmap", () => {
  it("end with the hour, the quarter of the day or the day that is going on", () => {
    const now = at("2026-12-26T21:40:12").getTime();
    expect(untilFor(day!, now)).toEqual(at("2026-12-26T22:00:00"));
    expect(untilFor(week!, now)).toEqual(at("2026-12-27T00:00:00"));
    expect(untilFor(week!, at("2026-12-26T05:59:00").getTime())).toEqual(at("2026-12-26T06:00:00"));
    expect(untilFor(month!, now)).toEqual(at("2026-12-27T00:00:00"));
    // On the hour a new step begins.
    expect(untilFor(day!, at("2026-12-26T22:00:00").getTime())).toEqual(at("2026-12-26T23:00:00"));
  });
  it("are found by the word in the address, a day by default", () => {
    expect(heatRange("week")).toBe(week);
    expect(heatRange(null)).toBe(day);
    expect(heatRange("century")).toBe(day);
  });
});

describe("the colour of a step", () => {
  it("says how much of it an agent was at work, the same on every day", () => {
    expect([0, 1, 15, 16, 30, 31, 45, 46, 60].map((m) => heatLevel(day!, m))).toEqual([0, 1, 1, 2, 2, 3, 3, 4, 4]);
    expect([0, 30, 31, 90, 180, 181, 360].map((m) => heatLevel(week!, m))).toEqual([0, 1, 2, 2, 3, 4, 4]);
  });
  it("measures the step that is going on by the part of it that is over", () => {
    expect(heatLevel(day!, 10, 0.2)).toBe(4); // 10 of 12 minutes
    expect(heatLevel(day!, 1, 0.2)).toBe(1);
    expect(heatLevel(day!, 0, 0)).toBe(0);
  });
  it("is explained in words", () => {
    expect(limitWords(day!)).toEqual(["none", "up to 15m", "up to 30m", "up to 45m", "more"]);
    expect(limitWords(week!)).toEqual(["none", "up to 30m", "up to 1h 30m", "up to 3h", "more"]);
  });
});

describe("the words for a step", () => {
  const now = at("2026-12-26T21:40:00").getTime();
  it("name the day and the time", () => {
    expect(stepWords(day!, at("2026-12-26T14:00:00"), now)).toMatch(/^Today, 0?2:00.*(to).*0?3:00|^Today, 14:00 to 15:00/);
    expect(stepWords(day!, at("2026-12-25T23:00:00"), now)).toMatch(/^Yesterday, /);
    expect(stepWords(day!, at("2026-12-26T21:00:00"), now)).toMatch(/^Today, since /);
    expect(stepWords(month!, at("2026-12-26T00:00:00"), now)).toBe("Today so far");
    expect(stepWords(month!, at("2026-12-22T00:00:00"), now)).toMatch(/22/);
  });
  it("say how long somebody worked and how many at once", () => {
    expect(workedWords(0, 0)).toBe("no agent at work");
    expect(workedWords(42, 1)).toBe("42m at work");
    expect(workedWords(95, 3)).toBe("1h 35m at work, up to 3 agents at once");
  });
  it("count work in hours, as a day of work is not 24 of them", () => {
    expect([0, 45, 60, 569, 4100, 9999].map(hoursWords)).toEqual(["0m", "45m", "1h", "9h 29m", "68h 20m", "167h"]);
  });
});

describe("the marks of time above the steps", () => {
  it("keep to their day when the clocks were changed in between", () => {
    // Steps of 24 hours counted back over the change begin an hour early or late.
    expect(stepWords(month!, at("2026-12-21T23:00:00"), at("2026-12-26T12:00:00").getTime())).toMatch(/22/);
    expect(ticks(month!, at("2026-11-29T23:00:00")).map((m) => m.step)).toEqual([0, 7, 14, 21]);
    expect(ticks(week!, at("2026-12-19T23:00:00")).map((m) => m.step)).toEqual([0, 4, 8, 12, 16, 20, 24]);
  });
  it("are every six hours of a day", () => {
    const marks = ticks(day!, at("2026-12-25T22:00:00"));
    expect(marks.map((m) => m.step)).toEqual([2, 8, 14, 20]);
  });
  it("are the days of a week and the Mondays of a month", () => {
    const days = ticks(week!, at("2026-12-20T00:00:00"));
    expect(days.map((m) => m.step)).toEqual([0, 4, 8, 12, 16, 20, 24]);
    const mondays = ticks(month!, at("2026-11-29T00:00:00")); // a Sunday
    expect(mondays.map((m) => m.step)).toEqual([1, 8, 15, 22]);
  });
});
