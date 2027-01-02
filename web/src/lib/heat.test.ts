import { describe, expect, it, vi } from "vitest";
import { edgesFor, heatLevel, heatRange, hoursWords, limitWords, RANGES, stepWords, ticks, untilFor, workedWords, type HeatRange } from "./heat";

const at = (text: string) => new Date(text); // local time, as a browser has it
const [day, week, month] = RANGES;
const HOUR = 3_600_000;

/** The end of a step that is exactly as long as its range says. */
const after = (range: HeatRange, start: Date) => new Date(start.getTime() + range.stepMinutes * 60_000);
/** Equal steps from there on, as a server counts them that was given only an end. */
const equal = (range: HeatRange, from: Date) => Array.from({ length: range.steps + 1 }, (_, i) => new Date(from.getTime() + i * range.stepMinutes * 60_000));
const hoursOf = (edges: Date[]) => edges.slice(1).map((e, i) => (e.getTime() - edges[i]!.getTime()) / HOUR);

function inZone(zone: string, check: () => void) {
  vi.stubEnv("TZ", zone); // Node follows a change of TZ at once
  try {
    check();
  } finally {
    vi.unstubAllEnvs();
  }
}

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
    expect(stepWords(day!, at("2026-12-26T14:00:00"), after(day!, at("2026-12-26T14:00:00")), now)).toMatch(/^Today, 0?2:00.*(to).*0?3:00|^Today, 14:00 to 15:00/);
    expect(stepWords(day!, at("2026-12-25T23:00:00"), after(day!, at("2026-12-25T23:00:00")), now)).toMatch(/^Yesterday, /);
    expect(stepWords(day!, at("2026-12-26T21:00:00"), after(day!, at("2026-12-26T21:00:00")), now)).toMatch(/^Today, since /);
    expect(stepWords(month!, at("2026-12-26T00:00:00"), after(month!, at("2026-12-26T00:00:00")), now)).toBe("Today so far");
    expect(stepWords(month!, at("2026-12-22T00:00:00"), after(month!, at("2026-12-22T00:00:00")), now)).toMatch(/22/);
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
    expect(stepWords(month!, at("2026-12-21T23:00:00"), after(month!, at("2026-12-21T23:00:00")), at("2026-12-26T12:00:00").getTime())).toMatch(/22/);
    expect(ticks(month!, equal(month!, at("2026-11-29T23:00:00"))).map((m) => m.step)).toEqual([0, 7, 14, 21]);
    expect(ticks(week!, equal(week!, at("2026-12-19T23:00:00"))).map((m) => m.step)).toEqual([0, 4, 8, 12, 16, 20, 24]);
  });
  it("are every six hours of a day", () => {
    const marks = ticks(day!, equal(day!, at("2026-12-25T22:00:00")));
    expect(marks.map((m) => m.step)).toEqual([2, 8, 14, 20]);
  });
  it("are the days of a week and the Mondays of a month", () => {
    const days = ticks(week!, equal(week!, at("2026-12-20T00:00:00")));
    expect(days.map((m) => m.step)).toEqual([0, 4, 8, 12, 16, 20, 24]);
    const mondays = ticks(month!, equal(month!, at("2026-11-29T00:00:00"))); // a Sunday
    expect(mondays.map((m) => m.step)).toEqual([1, 8, 15, 22]);
  });
});

// The steps are those of this browser's calendar: the page says where each begins and ends, as
// only the browser knows that a day had 23 or 25 hours.
describe("the edges of the steps", () => {
  it("are one more than there are steps, and end with the step that is going on", () => {
    inZone("UTC", () => {
      const now = at("2026-12-26T21:40:12").getTime();
      for (const range of RANGES) {
        const edges = edgesFor(range, now);
        expect(edges).toHaveLength(range.steps + 1);
        expect(edges.at(-1)).toEqual(untilFor(range, now));
        expect(new Set(hoursOf(edges))).toEqual(new Set([range.stepMinutes / 60]));
      }
    });
  });
  it("are the midnights of the viewer, so that the Sunday on which the clock goes forward has 23 hours", () => {
    inZone("Europe/Berlin", () => {
      const edges = edgesFor(month!, at("2027-04-02T10:00:00").getTime());
      expect(edges).toHaveLength(29);
      expect(edges.every((e) => e.getHours() === 0 && e.getMinutes() === 0)).toBe(true);
      expect(edges.at(-1)).toEqual(at("2027-04-03T00:00:00"));
      const sunday = edges.findIndex((e) => e.getTime() === at("2027-03-28T00:00:00").getTime());
      expect(sunday).toBe(22);
      expect(edges[sunday]!.toISOString()).toBe("2027-03-27T23:00:00.000Z");
      expect(edges[sunday + 1]!.toISOString()).toBe("2027-03-28T22:00:00.000Z");
      expect(hoursOf(edges).filter((h) => h !== 24)).toEqual([23]);
      // Equal steps back from the same end begin the days before the change an hour early.
      expect(new Date(edges.at(-1)!.getTime() - 7 * 24 * HOUR).getHours()).toBe(23);
    });
  });
  it("give the day on which the clock goes back its 25 hours", () => {
    inZone("America/New_York", () => {
      const edges = edgesFor(month!, at("2026-11-05T09:00:00").getTime());
      expect(edges.every((e) => e.getHours() === 0)).toBe(true);
      expect(hoursOf(edges).filter((h) => h !== 24)).toEqual([25]);
      expect(hoursOf(edges).indexOf(25)).toBe(edges.findIndex((e) => e.getTime() === at("2026-11-01T00:00:00").getTime()));
    });
  });
  it("are the quarters of the viewer's days: the one with the change has five hours", () => {
    inZone("Europe/Berlin", () => {
      const edges = edgesFor(week!, at("2027-03-29T10:00:00").getTime());
      expect(edges).toHaveLength(29);
      expect(edges.at(-1)).toEqual(at("2027-03-29T12:00:00"));
      expect(edges.every((e) => e.getHours() % 6 === 0 && e.getMinutes() === 0)).toBe(true);
      expect(hoursOf(edges).filter((h) => h !== 6)).toEqual([5]);
      expect(edges[hoursOf(edges).indexOf(5)]).toEqual(at("2027-03-28T00:00:00"));
    });
  });
  it("stay at midnight on the eve of a day that has no midnight", () => {
    // In Havana the clock goes from 0:00 to 1:00: the Sunday begins at one. The days before it still begin at midnight.
    inZone("America/Havana", () => {
      const eve = at("2027-03-13T15:00:00").getTime();
      const days = edgesFor(month!, eve);
      expect(days.at(-1)).toEqual(at("2027-03-14T01:00:00"));
      expect(days.slice(0, -1).map((e) => e.getHours())).toEqual(Array(28).fill(0));
      expect(new Set(hoursOf(days))).toEqual(new Set([24]));
      const quarters = edgesFor(week!, at("2027-03-13T19:00:00").getTime());
      expect(quarters.at(-1)).toEqual(at("2027-03-14T01:00:00"));
      expect(quarters.slice(0, -1).every((e) => e.getHours() % 6 === 0)).toBe(true);
      expect(new Set(hoursOf(quarters))).toEqual(new Set([6]));
      // The days after: the Sunday begins at one and has 23 hours, its first quarter five.
      const later = edgesFor(month!, at("2027-03-20T15:00:00").getTime());
      expect(later.map((e) => e.getHours()).filter((h) => h !== 0)).toEqual([1]);
      expect(hoursOf(later).filter((h) => h !== 24)).toEqual([23]);
      const week2 = edgesFor(week!, at("2027-03-16T10:00:00").getTime());
      expect(week2.filter((e) => e.getHours() % 6 !== 0).map((e) => e.getHours())).toEqual([1]);
      expect(hoursOf(week2).filter((h) => h !== 6)).toEqual([5]);
    });
  });
  it("end the hour that the clock goes through twice after each of its passes", () => {
    inZone("Europe/Berlin", () => {
      // 25 October 2026: 2:00 to 3:00 is there twice, from 0:00 and from 1:00 UTC.
      expect(untilFor(day!, Date.UTC(2026, 9, 25, 0, 30)).toISOString()).toBe("2026-10-25T01:00:00.000Z");
      expect(untilFor(day!, Date.UTC(2026, 9, 25, 1, 30)).toISOString()).toBe("2026-10-25T02:00:00.000Z");
      const edges = edgesFor(day!, Date.UTC(2026, 9, 25, 0, 30));
      expect(new Set(hoursOf(edges))).toEqual(new Set([1]));
      expect(edges.at(-2)!.toISOString()).toBe("2026-10-25T00:00:00.000Z");
    });
    // A clock that is not on the hour of the world: the hour is the one on the wall.
    inZone("Asia/Kathmandu", () => {
      expect(untilFor(day!, Date.UTC(2027, 0, 2, 6, 20)).toISOString()).toBe("2027-01-02T07:15:00.000Z");
    });
  });
  it("are an hour apart for hours, also over the change", () => {
    inZone("Europe/Berlin", () => {
      const edges = edgesFor(day!, at("2027-03-28T10:20:00").getTime());
      expect(edges).toHaveLength(25);
      expect(new Set(hoursOf(edges))).toEqual(new Set([1]));
      expect(edges.at(-1)).toEqual(at("2027-03-28T11:00:00"));
    });
  });
  it("name each day and mark each Monday by what was counted", () => {
    inZone("Europe/Berlin", () => {
      const now = at("2027-04-02T10:00:00").getTime();
      const edges = edgesFor(month!, now);
      expect(stepWords(month!, edges[22]!, edges[23]!, now)).toMatch(/28/);
      expect(stepWords(month!, edges[21]!, edges[22]!, now)).toMatch(/27/);
      expect(stepWords(month!, edges[27]!, edges[28]!, now)).toBe("Today so far");
      // Mondays: 8, 15, 22 and 29 March.
      expect(ticks(month!, edges).map((m) => m.step)).toEqual([2, 9, 16, 23]);
      const quarters = edgesFor(week!, at("2027-03-29T10:00:00").getTime());
      const five = hoursOf(quarters).indexOf(5);
      expect(stepWords(week!, quarters[five]!, quarters[five + 1]!, now)).toMatch(/0?0:00.*0?6:00|12:00.*6:00/);
      expect(ticks(week!, quarters).map((m) => m.step)).toEqual([2, 6, 10, 14, 18, 22, 26]);
    });
  });
});
