import { describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import { behindCount, dayWords, levelWords, machineName, olderIsEnough, ranWords, toRun } from "./versions";

type Machine = Schemas["VersionMachine"];

export const aMachine = (over: Partial<Machine> = {}): Machine => ({
  host: "mac",
  user: "ada",
  agent: "claude",
  tools: "0.12.0",
  plugin: "0.12.0",
  level: 1,
  last_at: "2026-12-30T10:00:00Z",
  projects: [],
  days: [],
  ...over,
});

describe("the words of the version map", () => {
  it("names a machine by its agent and its host, and by its user where a host has several", () => {
    const all = [aMachine(), aMachine({ agent: "codex" }), aMachine({ host: "build", user: "root" }), aMachine({ host: "build", user: "ci" })];
    expect(machineName(all[0]!, all)).toBe("Claude on mac");
    expect(machineName(all[1]!, all)).toBe("Codex on mac");
    expect(machineName(all[2]!, all)).toBe("Claude on build (root)");
    expect(machineName(all[3]!, all)).toBe("Claude on build (ci)");
  });

  it("says what a machine ran", () => {
    expect(ranWords("0.12.0", "0.12.0")).toBe("aipm 0.12.0");
    expect(ranWords("0.12.0", "")).toBe("aipm 0.12.0");
    expect(ranWords("0.12.0", "0.10.0")).toBe("aipm 0.12.0 with files of 0.10.0");
    expect(ranWords("", "")).toBe("an aipm that says no version");
  });

  it("says what it ran on a day, also on the day it was updated", () => {
    expect(dayWords({ level: 0 })).toBe("no sign");
    expect(dayWords({ level: 1, tools: "0.12.0", plugin: "0.12.0" })).toBe("aipm 0.12.0");
    expect(dayWords({ level: 2, tools: "0.12.0", plugin: "0.10.0" })).toBe("aipm 0.12.0 with files of 0.10.0");
    expect(dayWords({ level: 1, tools: "0.12.0", plugin: "0.12.0", before: ["", "0.11.0"] })).toBe("an aipm that says no version, then aipm 0.11.0, then aipm 0.12.0");
    expect(dayWords({ level: 4, tools: "", plugin: "" })).toBe("an aipm that says no version");
  });

  it("says what each colour stands for, with the version that is the newest", () => {
    expect(levelWords("0.12.0")).toEqual(["no sign", "up to date", "files older than the command", "older than 0.12.0", "says no version"]);
    expect(levelWords(null)[3]).toBe("older than the newest version");
    // A version that changed only the board: machines are compared with the one that is enough.
    expect(levelWords("0.15.0", "0.14.0")[3]).toBe("older than 0.14.0");
    expect(levelWords("0.15.0", null)[3]).toBe("older than 0.15.0");
    expect(olderIsEnough("0.15.0", "0.14.0")).toBe(true);
    expect(olderIsEnough("0.15.0", "0.15.0")).toBe(false);
    expect(olderIsEnough("0.15.0", null)).toBe(false);
    expect(olderIsEnough(null, "0.14.0")).toBe(false);
  });

  it("says what to run on a machine that is behind, in the order to run it", () => {
    expect(toRun(aMachine({ level: 1 }), "0.12.0")).toEqual([]);
    expect(toRun(aMachine({ level: 2 }), "0.12.0")).toEqual(["aipm install available"]);
    expect(toRun(aMachine({ level: 3 }), "0.12.0")).toEqual(["go install github.com/7c/aipm/cmd/aipm@v0.12.0", "aipm install available"]);
    expect(toRun(aMachine({ level: 4 }), "0.12.0")).toEqual(["go install github.com/7c/aipm/cmd/aipm@v0.12.0", "aipm install available"]);
    // Nothing that nobody could install.
    expect(toRun(aMachine({ level: 3 }), null)).toEqual([]);
  });

  it("counts who is behind", () => {
    expect(behindCount([aMachine(), aMachine({ level: 2 }), aMachine({ level: 3 }), aMachine({ level: 4 })])).toBe(3);
    expect(behindCount([])).toBe(0);
  });
});
