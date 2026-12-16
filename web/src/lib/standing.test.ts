import { describe, expect, it } from "vitest";
import { makeDecision } from "../test/fixtures";
import { autoAnswerLine, standingLabel, STANDING_CHOICES } from "./standing";

describe("standing answer wording", () => {
  it("says the wait in plain words", () => {
    expect(standingLabel(0)).toBe("at once");
    expect(standingLabel(1)).toBe("after 1 minute");
    expect(standingLabel(10)).toBe("after 10 minutes");
    expect(standingLabel(60)).toBe("after 1 hour");
    expect(standingLabel(240)).toBe("after 4 hours");
  });

  it("offers off, at once and a few waits", () => {
    expect(STANDING_CHOICES.map((c) => c.minutes)).toEqual([null, 0, 10, 30, 60, 240]);
  });

  it("tells the human which option an open question will get, and when", () => {
    const d = makeDecision({
      status: "open",
      auto_answer_at: "2026-11-21T14:20:00Z",
      options: [
        { key: "keep", label: "Keep v1" },
        { key: "drop", label: "Drop v1", recommended: true },
      ],
    });
    const line = autoAnswerLine(d);
    expect(line).toContain("“Drop v1”");
    expect(line).toContain("unless you answer first");
  });

  it("says nothing for a question no rule will answer", () => {
    expect(autoAnswerLine(makeDecision({ status: "open", auto_answer_at: null }))).toBeNull();
  });
});
