import { describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import {
  closedWords, filterOf, filterParams, groupFindings, isFiltering, matchesFilter, nameWords, NO_FILTER, notesOf, reporterWords, reportText, referenceText, sortFindings, tagSetBy, tagsIn, tokenName,
  waitingCount,
  type SecurityFilter,
} from "./security";

type Finding = Schemas["SecurityFinding"];

export function aFinding(over: Partial<Finding> = {}): Finding {
  return {
    id: "sec_1",
    code: "S1",
    project_id: "prj_1",
    project_handle: "0x111",
    project_name: "Shop",
    title: "The parser runs code from a crafted archive",
    severity: "high",
    kind: "package",
    name: "tarsplit",
    version: "2.4.1",
    stack: [
      { name: "node", version: "22.3.0" },
      { name: "Debian", version: "12.8" },
    ],
    details: "Unpacking an archive with a long path writes outside the folder.",
    advisories: [],
    links: [],
    tags: [],
    state: "open",
    waits_on: "human",
    times: 1,
    reported_by: "claude:s1",
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    words: [],
    ...over,
    // What names have in common, as the server says it: here whatever the capitals.
    name_key: over.name_key ?? `${over.ecosystem ? `${over.ecosystem}:` : ""}${(over.name ?? "tarsplit").toLowerCase()}`,
  };
}

const list: Finding[] = [
  aFinding(),
  aFinding({ id: "sec_2", code: "S2", title: "The admin page answers without a login", severity: "critical", kind: "service", name: "Acme Mail", version: "seen 2026-12-02", project_handle: "0x222", project_name: "Blog", created_at: "2026-12-02T10:00:00Z", waits_on: "agent", details: "Anybody reaches the admin page." }),
  aFinding({ id: "sec_3", code: "S3", title: "An old TLS version is still offered", severity: "low", kind: "service", name: "acme mail", version: "seen 2026-12-03", created_at: "2026-12-03T10:00:00Z", waits_on: null, state: "addressed", closed_note: "Told their support.", details: "TLS 1.0 is accepted." }),
  aFinding({ id: "sec_12", code: "S12", title: "The base image ships a shell with a known hole", severity: "medium", kind: "image", name: "example/base", version: "sha256:ab12", created_at: "2026-12-04T10:00:00Z", waits_on: null, details: "The shell in the image is old.",
    words: [{ id: "w1", kind: "answer", by: "claude:s2", human: false, text: "Fixed upstream in the tag 9.1.", created_at: "2026-12-05T10:00:00Z" }] }),
];

const shown = (f: Partial<SecurityFilter>) => list.filter((x) => matchesFilter(x, { ...NO_FILTER, ...f })).map((x) => x.code);

describe("the filter of the Security list", () => {
  it("shows what is not dealt with unless asked otherwise", () => {
    expect(shown({})).toEqual(["S1", "S2", "S12"]);
    expect(shown({ show: "all" })).toEqual(["S1", "S2", "S3", "S12"]);
    expect(shown({ show: "needs" })).toEqual(["S1"]);
    expect(shown({ show: "asked" })).toEqual(["S2"]);
    expect(shown({ show: "addressed" })).toEqual(["S3"]);
    expect(shown({ show: "dismissed" })).toEqual([]);
  });

  it("takes a severity as that one or worse", () => {
    expect(shown({ severity: "critical" })).toEqual(["S2"]);
    expect(shown({ severity: "high" })).toEqual(["S1", "S2"]);
    expect(shown({ severity: "medium" })).toEqual(["S1", "S2", "S12"]);
    expect(shown({ severity: "low", show: "all" })).toEqual(["S1", "S2", "S3", "S12"]);
  });

  it("narrows by kind and by project", () => {
    expect(shown({ kind: "service", show: "all" })).toEqual(["S2", "S3"]);
    expect(shown({ project: "0x222" })).toEqual(["S2"]);
  });

  it("finds words anywhere in a finding, and a code as a whole word", () => {
    expect(shown({ q: "archive" })).toEqual(["S1"]);
    expect(shown({ q: "ACME", show: "all" })).toEqual(["S2", "S3"]);
    expect(shown({ q: "debian 12.8" })).toEqual(["S1", "S2", "S12"]);
    expect(shown({ q: "blog" })).toEqual(["S2"]);
    expect(shown({ q: "upstream" })).toEqual(["S12"]);
    expect(shown({ q: "support", show: "all" })).toEqual(["S3"]);
    expect(shown({ q: "s1" })).toEqual(["S1"]);
    expect(shown({ q: "S12" })).toEqual(["S12"]);
    expect(shown({ q: "sha256:ab12" })).toEqual(["S12"]);
  });

  it("takes a word like s3 as a code and as a word of its own", () => {
    const more = [
      ...list,
      aFinding({ id: "sec_7", code: "S7", title: "The S3 bucket of the vendor lists its files", name: "Amazon S3", details: "Anybody can list it." }),
      aFinding({ id: "sec_8", code: "S8", title: "An old protocol is offered", name: "mailer", details: "It still speaks tls1.0 and ss3." }),
    ];
    const found = (q: string) => more.filter((x) => matchesFilter(x, { ...NO_FILTER, show: "all", q })).map((x) => x.code);
    // The finding with that code, and the one that is about S3. Not "ss3", which is another word.
    expect(found("s3")).toEqual(["S3", "S7"]);
    expect(found("S3 bucket")).toEqual(["S7"]);
    expect(found("s1")).toEqual(["S1"]);
    expect(found("tls1.0")).toEqual(["S8"]);
  });

  it("stands in the address and comes back from it", () => {
    const f: SecurityFilter = { q: "acme mail", severity: "high", kind: "service", project: "0x222", tag: "needs retest", show: "all", group: "name", order: "severe" };
    const params = filterParams(f, new URLSearchParams("open=S2"));
    expect(params.toString()).toBe("open=S2&q=acme+mail&sev=high&kind=service&in=0x222&tag=needs+retest&show=all&by=name&order=severe");
    expect(filterOf(params)).toEqual(f);
    expect(filterParams(NO_FILTER, params).toString()).toBe("open=S2");
    expect(filterOf(new URLSearchParams("sev=urgent&kind=plugin&show=everything&by=colour&order=random"))).toEqual(NO_FILTER);
  });

  it("knows whether it hides anything", () => {
    expect(isFiltering(NO_FILTER)).toBe(false);
    expect(isFiltering({ ...NO_FILTER, group: "project", order: "severe" })).toBe(false);
    expect(isFiltering({ ...NO_FILTER, q: " " })).toBe(false);
    expect(isFiltering({ ...NO_FILTER, severity: "high" })).toBe(true);
    expect(isFiltering({ ...NO_FILTER, show: "all" })).toBe(true);
  });
});

describe("the order and the groups of the Security list", () => {
  const codes = (some: Finding[]) => some.map((x) => x.code);

  it("orders by time or by how severe", () => {
    expect(codes(sortFindings(list, ""))).toEqual(["S12", "S3", "S2", "S1"]);
    expect(codes(sortFindings(list, "oldest"))).toEqual(["S1", "S2", "S3", "S12"]);
    expect(codes(sortFindings(list, "severe"))).toEqual(["S2", "S1", "S12", "S3"]);
  });

  it("groups by project, by name, by kind and by severity", () => {
    expect(groupFindings(list, "")).toEqual([{ key: "", label: "", findings: list }]);
    expect(groupFindings(list, "project").map((g) => [g.label, codes(g.findings)])).toEqual([
      ["Blog", ["S2"]],
      ["Shop", ["S1", "S3", "S12"]],
    ]);
    // The same service, whatever the capitals: under the name as it was written first.
    expect(groupFindings(list, "name").map((g) => [g.label, codes(g.findings)])).toEqual([
      ["Acme Mail", ["S2", "S3"]],
      ["example/base", ["S12"]],
      ["tarsplit", ["S1"]],
    ]);
    expect(groupFindings(list, "kind").map((g) => g.label)).toEqual(["Packages", "Services", "Images"]);
    expect(groupFindings(list, "severity").map((g) => [g.label, codes(g.findings)])).toEqual([
      ["Critical", ["S2"]],
      ["High", ["S1"]],
      ["Medium", ["S12"]],
      ["Low", ["S3"]],
    ]);
  });

  it("counts what waits for the human", () => {
    expect(waitingCount(list)).toBe(1);
    expect(waitingCount(undefined)).toBe(0);
  });
});

describe("what is copied of a finding", () => {
  it("is a reference for the chat", () => {
    expect(referenceText(list[0])).toBe('Security finding "The parser runs code from a crafted archive" (S1) about the package tarsplit 2.4.1');
  });

  it("is the whole report, without what is only ours", () => {
    const text = reportText({ ...list[3], reference: "CVE-2026-0001" });
    expect(text).toBe(
      [
        "# The base image ships a shell with a known hole",
        "",
        "- Severity: medium",
        "- About: the image example/base, version sha256:ab12",
        "- Seen with: node 22.3.0, Debian 12.8",
        "- Reference: CVE-2026-0001",
        "- Found: 2026-12-04",
        "",
        "The shell in the image is old.",
        "",
        "## Added later",
        "",
        "2026-12-05: Fixed upstream in the tag 9.1.",
        "",
      ].join("\n"),
    );
    expect(text).not.toContain("Shop");
    expect(text).not.toContain("S12");
    // The human's questions are theirs and stay out.
    const asked = reportText({ ...list[0], words: [{ id: "w", kind: "question", by: "human", human: true, text: "Since when?", created_at: "2026-12-02T10:00:00Z" }] });
    expect(asked).not.toContain("Since when?");
    expect(asked).not.toContain("Added later");
    // So are their own notes.
    const noted = reportText({ ...list[0], words: [{ id: "n", kind: "note", by: "human", human: true, text: "Told the maintainers.", created_at: "2026-12-02T10:00:00Z" }] });
    expect(noted).not.toContain("maintainers");
    expect(noted).not.toContain("Added later");
  });

  it("says the registry of a package, the advisories and the links", () => {
    const x = aFinding({ ecosystem: "npm", reference: "CVE-2026-0001", advisories: ["https://advisories.example.com/tarsplit-9"], links: ["https://registry.example.org/package/tarsplit", "https://code.example.org/tarsplit"] });
    const text = reportText(x);
    expect(text).toContain("- About: the package tarsplit (npm), version 2.4.1");
    expect(text).toContain("- Reference: CVE-2026-0001\n- Advisories: https://advisories.example.com/tarsplit-9\n- Links: https://registry.example.org/package/tarsplit, https://code.example.org/tarsplit\n- Found: 2026-12-01");
    expect(referenceText(x)).toBe('Security finding "The parser runs code from a crafted archive" (S1) about the package tarsplit (npm) 2.4.1');
    expect(nameWords(x)).toBe("tarsplit (npm)");
    expect(nameWords(aFinding({ kind: "service", name: "Acme Mail" }))).toBe("Acme Mail");
  });
});

// The human asked that names have one standard form, "so grouping by package name shall appear
// properly" (2026-12-31). The server says what names have in common; the page groups by that.
describe("findings about the same thing", () => {
  const same = [
    aFinding({ id: "a", code: "S1", ecosystem: "pypi", name: "Flask_SQLAlchemy", name_key: "pypi:flask-sqlalchemy", created_at: "2026-12-01T10:00:00Z" }),
    aFinding({ id: "b", code: "S2", ecosystem: "pypi", name: "flask-sqlalchemy", name_key: "pypi:flask-sqlalchemy", created_at: "2026-12-02T10:00:00Z" }),
    aFinding({ id: "c", code: "S3", ecosystem: "npm", name: "flask-sqlalchemy", name_key: "npm:flask-sqlalchemy", created_at: "2026-12-03T10:00:00Z" }),
    aFinding({ id: "d", code: "S4", kind: "image", name: "docker.io/library/nginx", name_key: "image:nginx", created_at: "2026-12-04T10:00:00Z" }),
    aFinding({ id: "e", code: "S5", kind: "image", name: "nginx", name_key: "image:nginx", created_at: "2026-12-05T10:00:00Z" }),
  ];
  const codes = (xs: Finding[]) => xs.map((x) => x.code);

  it("are one group, under the name as it was written first, with the registry of a package beside it", () => {
    expect(groupFindings(same, "name").map((g) => [g.label, codes(g.findings)])).toEqual([
      ["docker.io/library/nginx", ["S4", "S5"]],
      ["Flask_SQLAlchemy (pypi)", ["S1", "S2"]],
      ["flask-sqlalchemy (npm)", ["S3"]],
    ]);
  });

  it("are found by their registry, by an address that came with them, and by a note of the human's", () => {
    const x = aFinding({ ecosystem: "npm", advisories: ["https://advisories.example.com/tarsplit-9"], links: ["https://registry.example.org/package/tarsplit"],
      words: [{ id: "n", kind: "note", by: "human", human: true, text: "Told the maintainers by mail.", created_at: "2026-12-02T10:00:00Z" }] });
    for (const q of ["npm", "advisories.example.com", "registry.example.org", "maintainers"]) expect(matchesFilter(x, { ...NO_FILTER, q }), q).toBe(true);
    expect(matchesFilter(x, { ...NO_FILTER, q: "pypi" })).toBe(false);
    expect(notesOf(x).map((w) => w.id)).toEqual(["n"]);
  });
});

// A token with write reports, closes and removes findings (the human, 2026-12-31: "it shuold be
// able to CRUD whole security part"). The page says who did it.
describe("what the holder of a token did to a finding", () => {
  it("is said by the name of the token", () => {
    expect(tokenName("token:Night checker")).toBe("Night checker");
    expect(tokenName("claude:s1")).toBe("");
    expect(tokenName(null)).toBe("");
    expect(closedWords({ state: "removed", closed_by: "token:Checker" })).toBe("The token Checker removed it");
    expect(closedWords({ state: "dismissed", closed_by: "token:Checker" })).toBe("The token Checker dismissed it");
    expect(closedWords({ state: "addressed", closed_by: "human" })).toBe("You addressed it");
    // Closed before it was written down who did it: by the human, the only one who could then.
    expect(closedWords({ state: "dismissed", closed_by: null })).toBe("You dismissed it");
    expect(closedWords({ state: "open", closed_by: null })).toBe("");
  });

  it("keeps what was removed off the list, but for where it is asked for and while it waits for the human", () => {
    const removed = aFinding({ state: "removed", closed_by: "token:Checker", waits_on: null });
    const waiting = aFinding({ id: "sec_2", code: "S2", state: "removed", closed_by: "token:Checker", waits_on: "human" });
    const shows = (x: Finding, show: SecurityFilter["show"]) => matchesFilter(x, { ...NO_FILTER, show });
    expect([shows(removed, ""), shows(removed, "all"), shows(removed, "removed"), shows(removed, "dismissed")]).toEqual([false, false, true, false]);
    expect([shows(waiting, ""), shows(waiting, "all"), shows(waiting, "removed"), shows(waiting, "needs")]).toEqual([false, true, true, true]);
    expect(filterOf(new URLSearchParams("show=removed")).show).toBe("removed");
  });

  it("groups what was reported with a token under that token, since it has no project", () => {
    const own = aFinding({ id: "sec_9", code: "S9", project_id: null, project_handle: "", project_name: "", reported_by: "token:Checker" });
    expect(reporterWords(own)).toBe("Reported with the token Checker");
    expect(groupFindings([own, aFinding()], "project").map((g) => [g.label, g.findings.map((x) => x.code)])).toEqual([
      ["Reported with the token Checker", ["S9"]],
      ["Shop", ["S1"]],
    ]);
  });
});

// The human, 2026-12-31: "we will introduce tagging from tokens". A tag is a word or two on a finding.
describe("the tags of findings", () => {
  const at = "2026-12-06T10:00:00Z";
  const tagged = [
    aFinding({ tags: [{ tag: "confirmed", by: "token:Checker", at }, { tag: "poc", by: "human", at }] }),
    aFinding({ id: "sec_2", code: "S2", tags: [{ tag: "confirmed", by: "token:Checker", at }] }),
    aFinding({ id: "sec_3", code: "S3" }),
  ];
  const codes = (f: Partial<SecurityFilter>) => tagged.filter((x) => matchesFilter(x, { ...NO_FILTER, ...f })).map((x) => x.code);

  it("are counted over the list, the most used first", () => {
    expect(tagsIn(tagged)).toEqual([
      { tag: "confirmed", count: 2 },
      { tag: "poc", count: 1 },
    ]);
    expect(tagsIn([])).toEqual([]);
  });

  it("narrow the list down, by choice and by a word", () => {
    expect(codes({ tag: "confirmed" })).toEqual(["S1", "S2"]);
    expect(codes({ tag: "poc" })).toEqual(["S1"]);
    expect(codes({ tag: "nosuchtag" })).toEqual([]);
    expect(codes({ q: "poc" })).toEqual(["S1"]);
    expect(isFiltering({ ...NO_FILTER, tag: "poc" })).toBe(true);
  });

  it("say who set them", () => {
    expect(tagSetBy("human")).toBe("you");
    expect(tagSetBy("token:Night checker")).toBe("the token Night checker");
  });
});

