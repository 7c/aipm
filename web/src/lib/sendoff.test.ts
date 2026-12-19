import { describe, expect, it } from "vitest";
import type { SendoffHandover, SendoffProject } from "../api/client";
import { buttonLabel, handoverWords, OUTLOOK, previewWords, saidBeforeWords, stopsWithoutYou, wouldStop } from "./sendoff";

function row(over: Partial<SendoffProject>): SendoffProject {
  return {
    handle: "0x995",
    name: "payments-api",
    outlook: "idle",
    line: "It is idle and nothing is lined up.",
    up_next: 0,
    next: { delivery: "now", ahead: 0 },
    ...over,
  };
}

describe("send-off words", () => {
  it("names every outlook and says which ones stop an agent while you are away", () => {
    expect(Object.keys(OUTLOOK).sort()).toEqual(["finished", "idle", "keeps", "nobody", "paused", "stops", "stuck", "terminal"]);
    expect(stopsWithoutYou("stuck")).toBe(true);
    expect(stopsWithoutYou("idle")).toBe(true);
    expect(stopsWithoutYou("keeps")).toBe(false);
    expect(stopsWithoutYou("finished")).toBe(false);
    expect(OUTLOOK.stops.fix).toBe("tick");
    expect(OUTLOOK.idle.fix).toBe("tick");
    expect(OUTLOOK.stuck.fix).toBe("answer");
    expect(OUTLOOK.paused.fix).toBe("resume");
    expect(OUTLOOK.nobody.fix).toBe("wake");
    expect(OUTLOOK.terminal.fix).toBe("terminal");
  });

  it("finds the rows that only need something to do", () => {
    const rows = [row({ handle: "a", outlook: "stops" }), row({ handle: "b", outlook: "keeps" }), row({ handle: "c", outlook: "idle" })];
    expect(wouldStop(rows)).toEqual(["a", "c"]);
  });

  it("says on the button how many get it and how many get it now", () => {
    const rows = [
      row({ handle: "a", next: { delivery: "now", ahead: 0 } }),
      row({ handle: "b", next: { delivery: "turn_end", ahead: 0 } }),
      row({ handle: "c", next: { delivery: "held", ahead: 0, holding: "Paused." } }),
    ];
    expect(buttonLabel(rows, new Set(["a", "b", "c"]))).toBe("Line it up in 3 projects (1 gets it now)");
    expect(buttonLabel(rows, new Set(["b", "c"]))).toBe("Line it up in 2 projects");
    expect(buttonLabel(rows, new Set(["a"]))).toBe("Line it up in 1 project (it gets it now)");
    const idle = [row({ handle: "a" }), row({ handle: "b" })];
    expect(buttonLabel(idle, new Set(["a", "b"]))).toBe("Line it up in 2 projects (both get it now)");
    expect(buttonLabel([...idle, row({ handle: "c" })], new Set(["a", "b", "c"]))).toBe("Line it up in 3 projects (3 get it now)");
    expect(buttonLabel(rows, new Set())).toBe("Line it up");
  });

  it("says what happened to the instruction in each project", () => {
    const words = (h: SendoffHandover) => handoverWords(h);
    expect(words({ delivery: "now", ahead: 0 })).toBe("Handed over now");
    expect(words({ delivery: "turn_end", ahead: 0 })).toBe("Lined up for when this turn ends");
    expect(words({ delivery: "behind", ahead: 1 })).toBe("Lined up behind 1 other");
    expect(words({ delivery: "behind", ahead: 3, holding: "Paused. Nothing is handed over until you resume." })).toBe(
      "Lined up behind 3 others. Held: Paused. Nothing is handed over until you resume.",
    );
    expect(words({ delivery: "held", ahead: 0, holding: "No agent session is open." })).toBe("Held: No agent session is open.");
  });

  it("says on a ticked row what the instruction would do there", () => {
    expect(previewWords({ delivery: "now", ahead: 0 })).toBe("Gets it now");
    expect(previewWords({ delivery: "turn_end", ahead: 0 })).toBe("Gets it when this turn ends");
    expect(previewWords({ delivery: "behind", ahead: 2 })).toBe("Gets it after the 2 lined up before it");
    expect(previewWords({ delivery: "behind", ahead: 1, holding: "Paused." })).toBe("Gets it after the 1 lined up before it. Held: Paused.");
    expect(previewWords({ delivery: "held", ahead: 0, holding: "No agent session is open." })).toBe("Held: No agent session is open.");
  });

  it("says how often an earlier instruction was used", () => {
    expect(saidBeforeWords({ body: "x", times: 1, projects: 1, last_at: "2026-11-19T10:00:00Z" })).toBe("once");
    expect(saidBeforeWords({ body: "x", times: 2, projects: 1, last_at: "2026-11-19T10:00:00Z" })).toBe("2 times");
    expect(saidBeforeWords({ body: "x", times: 5, projects: 3, last_at: "2026-11-19T10:00:00Z" })).toBe("5 times in 3 projects");
  });

  it("says how often it was said in the project asked about", () => {
    const at = "2026-11-19T10:00:00Z";
    expect(saidBeforeWords({ body: "x", times: 1, projects: 1, here: 1, last_at: at })).toBe("once here");
    expect(saidBeforeWords({ body: "x", times: 3, projects: 1, here: 3, last_at: at })).toBe("3 times here");
    expect(saidBeforeWords({ body: "x", times: 4, projects: 2, here: 1, last_at: at })).toBe("4 times, 1 here");
    expect(saidBeforeWords({ body: "x", times: 3, projects: 2, here: 0, last_at: at })).toBe("3 times in 2 projects");
  });
});
