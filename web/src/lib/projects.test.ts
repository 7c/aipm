import { describe, expect, it } from "vitest";
import { makeProject } from "../test/fixtures";
import { nudgePrompt, sortProjects } from "./projects";

describe("sortProjects", () => {
  it("puts what needs the human first, then working, idle, offline, no plan, done", () => {
    const projects = [
      makeProject({ id: "a", name: "a-done", attention: "done" }),
      makeProject({ id: "b", name: "b-idle", attention: "idle" }),
      makeProject({ id: "c", name: "c-needs", attention: "needs_you" }),
      makeProject({ id: "d", name: "d-offline", attention: "offline" }),
      makeProject({ id: "e", name: "e-working", attention: "working" }),
      makeProject({ id: "f", name: "f-empty", attention: "empty" }),
    ];
    expect(sortProjects(projects).map((p) => p.attention)).toEqual([
      "needs_you",
      "working",
      "idle",
      "offline",
      "empty",
      "done",
    ]);
  });

  it("orders a group by most recent activity, then by name", () => {
    const projects = [
      makeProject({ id: "a", name: "zeta", last_activity_at: "2026-11-19T09:00:00Z" }),
      makeProject({ id: "b", name: "alpha", last_activity_at: "2026-11-19T11:00:00Z" }),
      makeProject({ id: "c", name: "mid", last_activity_at: null }),
      makeProject({ id: "d", name: "beta", last_activity_at: null }),
    ];
    expect(sortProjects(projects).map((p) => p.name)).toEqual(["alpha", "zeta", "beta", "mid"]);
  });

  it("does not reorder the array it was given", () => {
    const projects = [makeProject({ id: "a", attention: "done" }), makeProject({ id: "b", attention: "needs_you" })];
    sortProjects(projects);
    expect(projects.map((p) => p.id)).toEqual(["a", "b"]);
  });
});

describe("nudgePrompt", () => {
  it("is the exact line the Copy prompt button copies", () => {
    expect(nudgePrompt("0x995")).toBe("Check AIPM for project 0x995: there are messages waiting for you.");
  });
});
