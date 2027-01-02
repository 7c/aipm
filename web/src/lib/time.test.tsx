import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Ago, byTime, fmtAgo, fmtCountdown, fmtDuration, LiveDuration, secondsSince, Since } from "./time";

describe("byTime", () => {
  // The API cuts the zeros at the end of a fraction, so the text of two times does not sort as they do.
  it("puts times in their order where their text would not", () => {
    const times = ["2027-01-02T10:00:00.049Z", "2027-01-02T10:00:00.04Z", "2027-01-02T10:00:00.5Z", "2027-01-02T10:00:00Z", "2027-01-02T09:59:59.999999999Z"];
    expect([...times].sort(byTime)).toEqual([
      "2027-01-02T09:59:59.999999999Z",
      "2027-01-02T10:00:00Z",
      "2027-01-02T10:00:00.04Z",
      "2027-01-02T10:00:00.049Z",
      "2027-01-02T10:00:00.5Z",
    ]);
    expect([...times].sort()).not.toEqual([...times].sort(byTime));
  });
  it("tells two times of the same thousandth of a second apart", () => {
    expect(byTime("2027-01-02T10:00:00.0490001Z", "2027-01-02T10:00:00.049Z")).toBeGreaterThan(0);
    expect(byTime("2027-01-02T10:00:00.049Z", "2027-01-02T10:00:00.049000000Z")).toBe(0);
    expect(byTime("2027-01-02T11:00:00+01:00", "2027-01-02T10:00:00Z")).toBe(0);
  });
  it("puts what has no time before what has one, so that newest first ends with it", () => {
    expect(byTime(null, "2027-01-02T10:00:00Z")).toBeLessThan(0);
    expect(byTime("2027-01-02T10:00:00Z", undefined)).toBeGreaterThan(0);
    expect(byTime("", null)).toBe(0);
    const list = [null, "2027-01-02T10:00:00.04Z", "2027-01-02T10:00:00.049Z"];
    expect([...list].sort((a, b) => byTime(b, a))).toEqual(["2027-01-02T10:00:00.049Z", "2027-01-02T10:00:00.04Z", null]);
  });
});

describe("fmtDuration", () => {
  it.each([
    [0, "0s"],
    [42, "42s"],
    [59, "59s"],
    [60, "1m"],
    [35 * 60 + 59, "35m"],
    [3600, "1h"],
    [3 * 3600 + 12 * 60, "3h 12m"],
    [24 * 3600, "1d"],
    [2 * 86400 + 4 * 3600 + 59, "2d 4h"],
  ])("formats %d seconds as %s", (seconds, text) => {
    expect(fmtDuration(seconds)).toBe(text);
  });

  it("never shows a negative or fractional duration", () => {
    expect(fmtDuration(-5)).toBe("0s");
    expect(fmtDuration(61.9)).toBe("1m");
  });
});

describe("fmtCountdown", () => {
  it.each([
    [600, "10:00"],
    [581, "9:41"],
    [65.2, "1:06"],
    [9, "0:09"],
    [0, "0:00"],
    [-3, "0:00"],
  ])("writes %d seconds left as %s", (seconds, text) => {
    expect(fmtCountdown(seconds)).toBe(text);
  });
});

describe("secondsSince and fmtAgo", () => {
  const at = Date.parse("2026-11-19T10:10:00Z");

  it("counts whole seconds since a moment", () => {
    expect(secondsSince("2026-11-19T10:00:00Z", at)).toBe(600);
  });

  it("is zero for a missing, invalid or future moment", () => {
    expect(secondsSince(null, at)).toBe(0);
    expect(secondsSince("not a date", at)).toBe(0);
    expect(secondsSince("2026-11-19T11:00:00Z", at)).toBe(0);
  });

  it("says just now, then how long ago", () => {
    expect(fmtAgo("2026-11-19T10:09:55Z", at)).toBe("just now");
    expect(fmtAgo("2026-11-19T10:08:00Z", at)).toBe("2m ago");
    expect(fmtAgo(null, at)).toBe("never");
  });
});

describe("ticking components", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-11-19T10:10:00Z"));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("adds the running stretch to the accumulated time and keeps counting", () => {
    render(<LiveDuration base={120} since="2026-11-19T10:00:00Z" running />);
    // 120s banked + 600s in the current stretch
    expect(screen.getByText("12m")).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText("13m")).toBeTruthy();
  });

  it("shows only the accumulated time when the clock is not running", () => {
    render(<LiveDuration base={3 * 3600} since="2026-11-19T10:00:00Z" running={false} />);
    expect(screen.getByText("3h")).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(120_000);
    });
    expect(screen.getByText("3h")).toBeTruthy();
  });

  it("shows a dash when no time was spent", () => {
    render(<LiveDuration base={0} since="2026-11-19T10:00:00Z" running={false} />);
    expect(screen.getByText("–")).toBeTruthy();
  });

  it("ticks relative times", () => {
    render(
      <>
        <Ago iso="2026-11-19T10:09:00Z" />
        <Since iso="2026-11-19T09:29:00Z" />
      </>,
    );
    expect(screen.getByText("1m ago")).toBeTruthy();
    expect(screen.getByText("41m")).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText("2m ago")).toBeTruthy();
    expect(screen.getByText("42m")).toBeTruthy();
  });
});
