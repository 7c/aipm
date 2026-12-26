import { describe, expect, it, vi } from "vitest";
import { makeTodo } from "../test/fixtures";
import { dayWords, dueChange, dueWords, groupTodos, localDay, metadataText, ownerLabel, parseMetadata, recurrenceWords, repeatValue, waitingWords } from "./todos";

const NOW = Date.parse("2026-11-19T12:00:00Z");

describe("grouping todos", () => {
  it("puts the human's todos first, then agents, the system, and others by name", () => {
    const groups = groupTodos([
      makeTodo({ id: "a", owner: "qa" }),
      makeTodo({ id: "b", owner: "system" }),
      makeTodo({ id: "c", owner: "ai" }),
      makeTodo({ id: "d", owner: "human" }),
      makeTodo({ id: "e", owner: "design" }),
      makeTodo({ id: "f", owner: "ai" }),
    ]);
    expect(groups.sections.map((s) => s.owner)).toEqual(["human", "ai", "system", "design", "qa"]);
    expect(groups.sections[1]!.todos.map((t) => t.id)).toEqual(["c", "f"]);
    expect(groups.sections[0]!.label).toBe("For you");
  });

  it("keeps resting and finished todos apart from what is to be done", () => {
    const groups = groupTodos([makeTodo({ id: "a" }), makeTodo({ id: "b", state: "resting" }), makeTodo({ id: "c", state: "done" })]);
    expect(groups.sections).toHaveLength(1);
    expect(groups.resting.map((t) => t.id)).toEqual(["b"]);
    expect(groups.done.map((t) => t.id)).toEqual(["c"]);
  });

  it("names any owner", () => {
    expect(ownerLabel("ai")).toBe("For the agents");
    expect(ownerLabel("system")).toBe("For the system");
    expect(ownerLabel("qa team")).toBe("For qa team");
  });
});

describe("words for rhythm and due time", () => {
  it("says a rhythm in plain words", () => {
    expect(recurrenceWords({ every: 1, unit: "week" })).toBe("every week");
    expect(recurrenceWords({ every: 3, unit: "day" })).toBe("every 3 days");
    expect(recurrenceWords(null)).toBe("");
    expect(repeatValue({ every: 2, unit: "week" })).toBe("2week");
    expect(repeatValue(undefined)).toBe("once");
  });

  it("says when a todo is due or overdue", () => {
    expect(dueWords(makeTodo({ due_at: "2026-11-23T12:00:00Z" }), NOW)).toEqual({ text: "due Nov 23, in 4d", late: false });
    expect(dueWords(makeTodo({ due_at: "2026-11-15T12:00:00Z" }), NOW)).toEqual({ text: "due Nov 15, 4d overdue", late: true });
    expect(dueWords(makeTodo({ due_at: "2026-11-19T09:00:00Z" }), NOW)).toEqual({ text: "due today, 3h overdue", late: true });
    expect(dueWords(makeTodo({ due_at: "2026-11-19T12:00:20Z" }), NOW)).toEqual({ text: "due now", late: false });
    expect(dueWords(makeTodo(), NOW)).toBeNull();
  });

  it("says when a resting todo comes back, and nothing for a recurring one that is simply due", () => {
    const weekly = { every: 1, unit: "week" } as const;
    expect(dueWords(makeTodo({ state: "resting", recurrence: weekly, done_at: "2026-11-19T11:00:00Z", due_at: "2026-11-25T12:00:00Z" }), NOW)).toEqual({
      text: "back Nov 25, in 6d",
      late: false,
    });
    expect(dueWords(makeTodo({ recurrence: weekly, due_at: "2026-11-19T09:00:00Z" }), NOW)).toBeNull();
    expect(dueWords(makeTodo({ recurrence: weekly, done_at: "2026-11-10T09:00:00Z", due_at: "2026-11-17T12:00:00Z" }), NOW)?.late).toBe(true);
  });
});

function inZone(zone: string, check: () => void) {
  vi.stubEnv("TZ", zone); // Node follows a change of TZ at once
  try {
    check();
  } finally {
    vi.unstubAllEnvs();
  }
}

describe("the dates of a todo", () => {
  it("names the day, the near ones in words, and the year when it is another one", () => {
    inZone("UTC", () => {
      expect(dayWords("2026-11-19T00:10:00Z", NOW)).toBe("today");
      expect(dayWords("2026-11-18T23:50:00Z", NOW)).toBe("yesterday");
      expect(dayWords("2026-11-20T00:10:00Z", NOW)).toBe("tomorrow");
      expect(dayWords("2026-11-12T09:00:00Z", NOW)).toBe("Nov 12");
      expect(dayWords("2025-12-22T09:00:00Z", NOW)).toBe("Dec 22, 2025");
      expect(dayWords("2027-01-05T09:00:00Z", NOW)).toBe("Jan 5, 2027");
      expect(dayWords("nonsense", NOW)).toBe("");
    });
  });

  it("takes the day from the browser's clock", () => {
    inZone("Australia/Sydney", () => expect(dayWords("2026-11-18T14:00:00Z", NOW)).toBe("today"));
    inZone("UTC", () => expect(dayWords("2026-11-18T14:00:00Z", NOW)).toBe("yesterday"));
    inZone("UTC", () => expect(dayWords("2026-11-16T14:00:00Z", NOW)).toBe("Nov 16"));
    inZone("Australia/Sydney", () => expect(dayWords("2026-11-16T14:00:00Z", NOW)).toBe("Nov 17"));
  });

  it("says how long an open todo has been waiting since it was added", () => {
    expect(waitingWords(makeTodo({ created_at: "2026-11-15T10:00:00Z" }), NOW)).toBe("waiting 4d 2h");
    expect(waitingWords(makeTodo({ created_at: "2026-11-19T11:20:00Z" }), NOW)).toBe("waiting 40m");
    // Seconds would only make the list flicker.
    expect(waitingWords(makeTodo({ created_at: "2026-11-19T11:59:30Z" }), NOW)).toBe("");
  });

  it("says nothing about waiting for what is done, rests, or came back with its own due date", () => {
    const weekly = { every: 1, unit: "week" } as const;
    const created_at = "2026-10-01T10:00:00Z";
    expect(waitingWords(makeTodo({ created_at, state: "done", done_at: "2026-11-18T00:00:00Z" }), NOW)).toBe("");
    expect(waitingWords(makeTodo({ created_at, state: "resting", recurrence: weekly, done_at: "2026-11-18T00:00:00Z", due_at: "2026-11-25T00:00:00Z" }), NOW)).toBe("");
    expect(waitingWords(makeTodo({ created_at, recurrence: weekly, done_at: "2026-11-10T00:00:00Z", due_at: "2026-11-17T00:00:00Z" }), NOW)).toBe("");
    expect(waitingWords(makeTodo({ created_at, recurrence: weekly, due_at: created_at }), NOW)).toBe("waiting 49d 2h");
  });
});

describe("the due day in the edit form", () => {
  it("shows the day of the browser's clock, not the day in UTC", () => {
    inZone("Australia/Sydney", () => expect(localDay("2026-11-20T22:00:00Z")).toBe("2026-11-21"));
    inZone("America/New_York", () => expect(localDay("2026-11-21T02:00:00Z")).toBe("2026-11-20"));
    inZone("Europe/Berlin", () => expect(localDay("2026-11-21T23:30:00Z")).toBe("2026-11-22"));
  });

  it("sends nothing when the day was not changed, so saving does not move it", () => {
    for (const zone of ["Australia/Sydney", "Europe/Berlin", "America/New_York", "UTC"]) {
      inZone(zone, () => {
        for (const due of ["2026-11-20T22:00:00Z", "2026-11-21T02:00:00Z", "2026-11-21T17:30:00Z"]) {
          expect(dueChange(due, localDay(due)), `${zone} ${due}`).toEqual({});
        }
      });
    }
  });

  it("sends a new day at nine in the morning, or clears it", () => {
    inZone("Europe/Berlin", () => expect(dueChange("2026-11-21T08:00:00Z", "2026-11-25")).toEqual({ due_at: "2026-11-25T08:00:00.000Z" }));
    inZone("America/New_York", () => expect(dueChange(null, "2026-11-25")).toEqual({ due_at: "2026-11-25T14:00:00.000Z" }));
    expect(dueChange("2026-11-21T08:00:00Z", "")).toEqual({ clear_due: true });
    expect(dueChange(undefined, "")).toEqual({});
  });
});

describe("metadata as text", () => {
  it("keeps values with line breaks, backslashes and spaces whole when their line is not touched", () => {
    const meta = { steps: "open the console\nrun the check", path: "C:\\new\\data", pad: " spaced " };
    const text = metadataText(meta);
    expect(text.split("\n")).toEqual(["pad= spaced ", "path=C:\\new\\data", "steps=open the console\\nrun the check"]);
    expect(parseMetadata(text, meta)).toEqual(meta);
    expect(parseMetadata(`${text}\npriority=high`, meta)).toEqual({ ...meta, priority: "high" });
    // A line that was changed is read as typed, with \n as a line break.
    expect(parseMetadata("steps=open the console\\nrun the check twice", meta)).toEqual({ steps: "open the console\nrun the check twice" });
  });

  it("writes one key=value per line, sorted, and reads it back", () => {
    expect(metadataText({ priority: "high", file: "db/migrate.go" })).toBe("file=db/migrate.go\npriority=high");
    expect(parseMetadata("file = db/migrate.go\n\npriority=high\nnonsense\n=novalue\nlink=https://x.test/a=b")).toEqual({
      file: "db/migrate.go",
      priority: "high",
      link: "https://x.test/a=b",
    });
    expect(parseMetadata("")).toEqual({});
  });
});
