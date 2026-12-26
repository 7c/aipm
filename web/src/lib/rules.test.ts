import { describe, expect, it } from "vitest";
import { makeRule, makeStanding } from "../test/fixtures";
import { forWhom, listToSave, needsSync, reachWords, standingWords, SYNC_ASKED, unheard } from "./rules";

const names = { "0x995": "payments-api", "0x1ad": "Mobile app" };

describe("house rules in words", () => {
  it("says how many open sessions have not heard them yet, and nothing when all have", () => {
    expect(unheard(makeStanding({ sessions: 1, sessions_current: 0 }))).toBe("1 open session has not heard them yet");
    expect(unheard(makeStanding({ sessions: 3, sessions_current: 1 }))).toBe("2 open sessions have not heard them yet");
    expect(unheard(makeStanding({ sessions: 2, sessions_current: 2 }))).toBe("");
  });

  it("knows the request that AIPM words itself", () => {
    expect(SYNC_ASKED).toBe("Bring the house rules in this project's repository up to date");
  });

  it("says who a rule is for, a project by its name first", () => {
    expect(forWhom({ to: "everyone", values: [] }, names)).toBe("every project");
    expect(forWhom({ to: "stacks", values: ["go", "react"] }, names)).toBe("projects built with go or react");
    expect(forWhom({ to: "agents", values: ["codex"] }, names)).toBe("Codex only");
    expect(forWhom({ to: "agents", values: ["claude", "antigravity"] }, names)).toBe("Claude Code and Antigravity only");
    expect(forWhom({ to: "projects", values: ["0x995", "0x1ad"] }, names)).toBe("payments-api (0x995) and Mobile app (0x1ad) only");
    // A project that was deleted has no name any more.
    expect(forWhom({ to: "projects", values: ["0xfff"] }, names)).toBe("a project that is gone (0xfff) only");
  });

  it("says how far a change reaches", () => {
    const some = (n: number) => Array.from({ length: n }, (_, i) => ({ handle: `0x${i}`, name: `P${i}` }));
    expect(reachWords({ live: [], in_repository: [], sessions: 0 })).toEqual(["It changes nothing for any project."]);
    expect(reachWords({ live: some(12), in_repository: [], sessions: 3 })).toEqual(["AIPM tells the agents of 12 projects. 3 open sessions hear it at their next step."]);
    expect(reachWords({ live: some(1), in_repository: some(2), sessions: 0 })).toEqual([
      "AIPM tells the agents of 1 project. No session is open there now.",
      "2 projects keep the rules in their repository. You can ask their agents to write them there once this is saved.",
    ]);
    expect(reachWords({ live: [], in_repository: some(1), sessions: 1 })).toEqual([
      "1 project keeps the rules in its repository. You can ask its agents to write them there once this is saved.",
      "1 open session hears it at its next step.",
    ]);
  });

  it("says where a project stands, and whether its agents have something to do", () => {
    expect(standingWords(makeStanding())).toBe("AIPM tells its agents");
    expect(standingWords(makeStanding({ kept: "repository" }))).toBe("in its repository, up to date");
    expect(standingWords(makeStanding({ kept: "repository", state: "behind", version: 2 }))).toBe("version 2 is in its repository");
    expect(standingWords(makeStanding({ kept: "repository", state: "missing", version: 0 }))).toBe("not in its repository yet");
    expect(standingWords(makeStanding({ state: "leftover", version: 2 }))).toBe("still in its repository, where you do not want them");
    expect(standingWords(makeStanding({ state: "none", rules: 0 }))).toBe("no rule is for this project");
    expect((["current", "behind", "missing", "leftover", "none"] as const).filter((state) => needsSync(makeStanding({ state })))).toEqual(["behind", "missing", "leftover"]);
  });

  it("sends the whole list, with one rule changed, added or taken out", () => {
    const [a, b] = [makeRule(), makeRule({ code: "R2", title: "Write in English", text: "" })];
    const plain = (code: string, title: string, text: string) => ({ code, title, text, scope: { to: "everyone", values: [] } });
    expect(listToSave([a, b], { title: "New", text: "", scope: { to: "agents", values: ["codex"] } })).toEqual([
      plain("R1", a.title, a.text),
      plain("R2", b.title, ""),
      { title: "New", text: "", scope: { to: "agents", values: ["codex"] } },
    ]);
    expect(listToSave([a, b], { code: "R2", title: "Write in English, always", text: "x", scope: b.scope })[1]).toEqual(plain("R2", "Write in English, always", "x"));
    // Somebody took it out meanwhile: what was written is not lost.
    expect(listToSave([a], { code: "R2", title: "Write in English", text: "", scope: b.scope })[1]).toEqual({ title: "Write in English", text: "", scope: { to: "everyone", values: [] } });
    expect(listToSave([a, b], undefined, "R1")).toEqual([plain("R2", b.title, "")]);
  });
});
