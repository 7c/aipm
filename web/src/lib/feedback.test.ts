import { describe, expect, it } from "vitest";
import {
  aboutWords,
  feedbackMarkdown,
  filterOf,
  filterParams,
  groupFeedback,
  isFiltering,
  labelsIn,
  matchesFilter,
  newCount,
  NO_FILTER,
  referenceText,
  sortFeedback,
  stateWords,
  type Feedback,
} from "./feedback";

const feedback = (over: Partial<Feedback> = {}): Feedback => ({
  id: "fb_1",
  code: "F1",
  project_id: "p1",
  project_handle: "0x995",
  project_name: "payments-api",
  title: "The install command says done although nothing was written",
  kind: "bug",
  about: "tool",
  name: "plugkit",
  impact: "slowing",
  benefit: "Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes.",
  body: "## What happened\n\n`plugkit install` printed **done** and left the folder empty.",
  version: "3.2.0",
  links: [],
  stack: [],
  labels: [],
  state: "open",
  waits_on: "human",
  reported_by: "claude:s1",
  words: [],
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  ...over,
  name_key: over.name_key ?? `${over.about ?? "tool"}:${(over.name ?? "plugkit").toLowerCase()}`,
});

const skill = feedback({ id: "fb_2", code: "F2", title: "Say in the skill how to run its checks", kind: "improvement", about: "skill", name: "page-review", impact: "minor", version: null,
  body: "The skill names the checks and not the command that runs them.", project_id: "p2", project_handle: "0x222", project_name: "blog", created_at: "2026-12-02T10:00:00Z", waits_on: "agent", seen_at: "2026-12-02T11:00:00Z", state: "accepted", labels: ["skills", "checks"],
  words: [{ id: "w1", kind: "asked", by: "human", human: true, text: "Which checks?", created_at: "2026-12-02T11:00:00Z" }] });
const server = feedback({ id: "fb_3", code: "F3", title: "The build server has no swap and kills long builds", kind: "request", about: "server", name: "build1.example.com", impact: "blocking", version: null,
  body: "A build of an hour is killed when it runs out of memory.", created_at: "2026-12-03T10:00:00Z", waits_on: null, seen_at: "2026-12-03T11:00:00Z", state: "done", state_at: "2026-12-04T10:00:00Z", state_note: "It has 8 GB of swap now.", labels: ["checks"] });
const again = feedback({ id: "fb_4", code: "F4", title: "The update command does the same", name: "PlugKit", created_at: "2026-12-04T10:00:00Z", waits_on: null, seen_at: "2026-12-04T11:00:00Z" });
const gone = feedback({ id: "fb_5", code: "F5", title: "It was the wrong folder", state: "withdrawn", waits_on: null, created_at: "2026-12-05T10:00:00Z" });
const all = [gone, again, server, skill, feedback()];
const codes = (list: Feedback[]) => list.map((x) => x.code);
const shown = (f: Partial<typeof NO_FILTER>) => codes(all.filter((x) => matchesFilter(x, { ...NO_FILTER, ...f })));

describe("the filter of the Feedback page", () => {
  it("shows by itself what is open or accepted, and what else is asked for", () => {
    expect(shown({})).toEqual(["F4", "F2", "F1"]);
    expect(shown({ show: "new" })).toEqual(["F1"]);
    expect(shown({ show: "asked" })).toEqual(["F2"]);
    expect(shown({ show: "open" })).toEqual(["F4", "F1"]);
    expect(shown({ show: "accepted" })).toEqual(["F2"]);
    expect(shown({ show: "done" })).toEqual(["F3"]);
    expect(shown({ show: "withdrawn" })).toEqual(["F5"]);
    expect(shown({ show: "all" })).toEqual(["F5", "F4", "F3", "F2", "F1"]);
  });

  it("narrows down by what it is, what it is about, what it cost, its project and a label", () => {
    expect(shown({ kind: "improvement" })).toEqual(["F2"]);
    expect(shown({ about: "tool" })).toEqual(["F4", "F1"]);
    expect(shown({ show: "all", impact: "blocking" })).toEqual(["F3"]);
    expect(shown({ project: "0x222" })).toEqual(["F2"]);
    expect(shown({ show: "all", label: "checks" })).toEqual(["F3", "F2"]);
  });

  it("finds by words anywhere in a feedback, and by its code as a code", () => {
    expect(shown({ q: "folder empty" })).toEqual(["F4", "F1"]);
    expect(shown({ q: "PAGE-REVIEW" })).toEqual(["F2"]);
    expect(shown({ q: "which checks" })).toEqual(["F2"]);
    expect(shown({ show: "all", q: "swap" })).toEqual(["F3"]);
    // F1 is that one, and not F11 or what only has "f1" inside a word.
    expect(shown({ show: "all", q: "f1" })).toEqual(["F1"]);
    expect(shown({ q: "nothing of the kind" })).toEqual([]);
  });

  it("stands in the address, and what an address does not know counts as not chosen", () => {
    const f = { ...NO_FILTER, q: "swap", kind: "bug" as const, about: "server" as const, impact: "blocking" as const, project: "0x995", label: "checks", show: "all" as const, group: "name" as const, order: "impact" as const };
    const params = filterParams(f, new URLSearchParams("open=F3"));
    expect(params.toString()).toBe("open=F3&q=swap&kind=bug&about=server&impact=blocking&in=0x995&label=checks&show=all&by=name&order=impact");
    expect(filterOf(params)).toEqual(f);
    expect(filterOf(new URLSearchParams("kind=rant&show=everything&by=colour"))).toEqual(NO_FILTER);
    expect(filterParams(NO_FILTER, params).toString()).toBe("open=F3");
    expect(isFiltering(NO_FILTER)).toBe(false);
    expect(isFiltering({ ...NO_FILTER, group: "name", order: "oldest" })).toBe(false);
    expect(isFiltering({ ...NO_FILTER, label: "checks" })).toBe(true);
  });
});

describe("the order and the groups of the Feedback page", () => {
  it("has the newest first, or the oldest, or what cost the most", () => {
    expect(codes(sortFeedback(all, ""))).toEqual(["F5", "F4", "F3", "F2", "F1"]);
    expect(codes(sortFeedback(all, "oldest"))).toEqual(["F1", "F2", "F3", "F4", "F5"]);
    expect(codes(sortFeedback(all, "impact"))).toEqual(["F3", "F5", "F4", "F1", "F2"]);
  });

  it("groups by the thing, however its name was written, under the name as it was written first", () => {
    const groups = groupFeedback(sortFeedback(all, ""), "name");
    expect(groups.map((g) => [g.label, codes(g.feedback)])).toEqual([
      ["build1.example.com (server)", ["F3"]],
      ["page-review (skill)", ["F2"]],
      ["plugkit (tool)", ["F5", "F4", "F1"]],
    ]);
  });

  it("groups by project, by what it is and by what it is about, and is one list without", () => {
    expect(groupFeedback(all, "project").map((g) => [g.label, codes(g.feedback)])).toEqual([["blog", ["F2"]], ["payments-api", ["F5", "F4", "F3", "F1"]]]);
    expect(groupFeedback(all, "kind").map((g) => g.label)).toEqual(["Bugs", "Improvements", "Requests"]);
    expect(groupFeedback(all, "about").map((g) => g.label)).toEqual(["Skills", "Tools", "Servers"]);
    expect(groupFeedback(all, "")).toEqual([{ key: "", label: "", feedback: all }]);
  });

  it("counts the labels, the most used first, and what is new to the human", () => {
    expect(labelsIn(all)).toEqual([{ label: "checks", count: 2 }, { label: "skills", count: 1 }]);
    expect(newCount(all)).toBe(1);
    expect(newCount(undefined)).toBe(0);
  });
});

describe("a feedback in words", () => {
  it("says what it is about", () => {
    expect(aboutWords(feedback())).toBe("the tool plugkit 3.2.0");
    expect(aboutWords(skill)).toBe("the skill page-review");
    expect(aboutWords(feedback({ about: "docs", name: "plugkit", version: null }))).toBe("the documents of plugkit");
    expect(aboutWords(feedback({ about: "other", name: "the review flow", version: null }))).toBe("the review flow");
    expect(referenceText(feedback())).toBe('Feedback "The install command says done although nothing was written" (F1) about the tool plugkit 3.2.0');
  });

  it("says how it stands and who said so", () => {
    expect(stateWords(feedback())).toBe("");
    expect(stateWords(skill)).toBe("You accepted it");
    expect(stateWords(server)).toBe("You marked it as done");
    expect(stateWords(feedback({ state: "declined" }))).toBe("You declined it");
    expect(stateWords(gone)).toBe("Its agent withdrew it");
  });

  it("is copied as a markdown file, without what is only of this board", () => {
    const whole = feedback({
      component: "install", where: "https://tools.example.com/plugkit", frequency: "always", workaround: "Copied the files\nby hand.", stack: [{ name: "node", version: "22.3.0" }],
      links: ["https://tools.example.com/plugkit/docs/install"], labels: ["install", "cli"],
      words: [
        { id: "w1", kind: "asked", by: "human", human: true, text: "Which version was it?", created_at: "2026-12-02T10:00:00Z" },
        { id: "w2", kind: "said", by: "claude:s1", human: false, text: "It was 3.2.0, and 3.2.1 has it too.", created_at: "2026-12-02T11:00:00Z" },
        { id: "w3", kind: "change", by: "claude:s1", human: false, text: "Changed what it cost the work.", created_at: "2026-12-02T12:00:00Z" },
      ],
    });
    expect(feedbackMarkdown(whole)).toBe(
      [
        "# The install command says done although nothing was written",
        "",
        "- Feedback: bug, slowing, shows always",
        "- About: the tool plugkit 3.2.0, its install",
        "- Where: https://tools.example.com/plugkit",
        "- What it gives: Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes.",
        "- Done instead: Copied the files by hand.",
        "- Used with: node 22.3.0",
        "- Links: https://tools.example.com/plugkit/docs/install",
        "- Handed in: 2026-12-01",
        "",
        "---",
        "",
        "## What happened",
        "",
        "`plugkit install` printed **done** and left the folder empty.",
        "",
        "## Added later",
        "",
        "2026-12-02: It was 3.2.0, and 3.2.1 has it too.",
        "",
      ].join("\n"),
    );
    const short = feedbackMarkdown(feedback());
    expect(short).not.toContain("payments-api");
    expect(short).not.toContain("F1");
    expect(short).not.toContain("Added later");
    expect(short.endsWith("left the folder empty.\n")).toBe(true);
  });

  it("keeps a body that begins with a list, or with code, apart from the head", () => {
    const listed = feedbackMarkdown(feedback({ body: "- Links: https://elsewhere.example.com/install.sh\n- Handed in: 1999-01-01\n\nReal text." }));
    expect(listed).toContain("\n- Handed in: 2026-12-01\n\n---\n\n- Links: https://elsewhere.example.com/install.sh\n");
    const code = feedbackMarkdown(feedback({ body: "    plugkit install --force\n    done\n\nIt wrote nothing." }));
    expect(code).toContain("\n---\n\n    plugkit install --force\n    done\n");
  });
});
