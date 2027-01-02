import { describe, expect, it } from "vitest";
import { makeProject } from "../test/fixtures";
import { byPresence, nudgePrompt, sortProjects } from "./projects";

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

  it("orders by the time of the activity and not by its text", () => {
    // The API cuts the zeros at the end: as text, ".04Z" stands behind ".049Z".
    const projects = [
      makeProject({ id: "a", name: "earlier", last_activity_at: "2026-11-19T09:00:00.04Z" }),
      makeProject({ id: "b", name: "later", last_activity_at: "2026-11-19T09:00:00.049Z" }),
      makeProject({ id: "c", name: "on the second", last_activity_at: "2026-11-19T09:00:00Z" }),
    ];
    expect(sortProjects(projects).map((p) => p.name)).toEqual(["later", "earlier", "on the second"]);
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

describe("byPresence", () => {
  const at = (name: string, presence: "in_progress" | "silent", last_sign_at: string | null = null) => makeProject({ name, presence, last_sign_at });
  const names = (projects: ReturnType<typeof at>[], waiting = "") =>
    byPresence(projects, (p) => p, (p) => waiting.includes(p.name)).map((g) => [g.label, g.items.map((p) => p.name).join("")]);

  it("parts the projects as the server says and keeps their order", () => {
    expect(names([at("a", "silent"), at("b", "in_progress"), at("c", "silent"), at("d", "in_progress")])).toEqual([
      ["In progress", "bd"],
      ["Silent", "ac"],
    ]);
  });

  it("has among the silent ones the last that was heard from on top, after those that need the human", () => {
    const silent = [at("a", "silent", "2026-11-19T09:00:00Z"), at("b", "silent"), at("c", "silent", "2026-11-19T11:00:00Z"), at("d", "silent", "2026-11-18T09:00:00Z")];
    expect(names(silent, "d")[1]).toEqual(["Silent", "dcab"]);
  });

  it("names both groups also when one is empty", () => {
    expect(names([at("a", "silent")])).toEqual([
      ["In progress", ""],
      ["Silent", "a"],
    ]);
  });
});
