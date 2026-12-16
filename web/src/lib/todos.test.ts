import { describe, expect, it, vi } from "vitest";
import type { Todo } from "../api/client";
import { dueChange, dueWords, groupTodos, localDay, metadataText, ownerLabel, parseMetadata, recurrenceWords, repeatValue } from "./todos";

export function makeTodo(over: Partial<Todo> = {}): Todo {
  return {
    id: "t1",
    project_id: "p1",
    project_handle: "0x995",
    code: "T1",
    title: "Write the tests",
    notes: "",
    owner: "ai",
    state: "open",
    metadata: {},
    done_count: 0,
    listed: false,
    created_by: "claude:3f9a1c2e-0000",
    created_at: "2026-11-19T09:00:00Z",
    updated_at: "2026-11-19T09:00:00Z",
    ...over,
  };
}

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
    expect(dueWords(makeTodo({ due_at: "2026-11-21T12:00:00Z" }), NOW)).toEqual({ text: "due in 2d", late: false });
    expect(dueWords(makeTodo({ due_at: "2026-11-19T09:00:00Z" }), NOW)).toEqual({ text: "3h overdue", late: true });
    expect(dueWords(makeTodo(), NOW)).toBeNull();
  });

  it("says when a resting todo comes back, and nothing for a recurring one that is simply due", () => {
    const weekly = { every: 1, unit: "week" } as const;
    expect(dueWords(makeTodo({ state: "resting", recurrence: weekly, done_at: "2026-11-19T11:00:00Z", due_at: "2026-11-25T12:00:00Z" }), NOW)).toEqual({
      text: "back in 6d",
      late: false,
    });
    expect(dueWords(makeTodo({ recurrence: weekly, due_at: "2026-11-19T09:00:00Z" }), NOW)).toBeNull();
    expect(dueWords(makeTodo({ recurrence: weekly, done_at: "2026-11-10T09:00:00Z", due_at: "2026-11-17T12:00:00Z" }), NOW)?.late).toBe(true);
  });
});

describe("the due day in the edit form", () => {
  function inZone(zone: string, check: () => void) {
    vi.stubEnv("TZ", zone); // Node follows a change of TZ at once
    try {
      check();
    } finally {
      vi.unstubAllEnvs();
    }
  }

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
