import { describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import { filterOf, filterParams, groupFindings, isFiltering, matchesFilter, NO_FILTER, reportText, referenceText, sortFindings, waitingCount, type SecurityFilter } from "./security";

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
    state: "open",
    waits_on: "human",
    times: 1,
    reported_by: "claude:s1",
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    words: [],
    ...over,
  };
}

const list: Finding[] = [
  aFinding(),
  aFinding({ id: "sec_2", code: "S2", title: "The admin page answers without a login", severity: "critical", kind: "service", name: "Acme Mail", version: "seen 2026-12-02", project_handle: "0x222", project_name: "Blog", created_at: "2026-12-02T10:00:00Z", waits_on: "agent", details: "Anybody reaches the admin page." }),
  aFinding({ id: "sec_3", code: "S3", title: "An old TLS version is still offered", severity: "low", kind: "service", name: "acme mail", version: "seen 2026-12-03", created_at: "2026-12-03T10:00:00Z", waits_on: null, state: "addressed", closed_note: "Told their support.", details: "TLS 1.0 is accepted." }),
  aFinding({ id: "sec_12", code: "S12", title: "The base image ships a shell with a known hole", severity: "medium", kind: "image", name: "example/base", version: "sha256:ab12", created_at: "2026-12-04T10:00:00Z", waits_on: null, details: "The shell in the image is old.",
    words: [{ id: "w1", by: "claude:s2", human: false, text: "Fixed upstream in the tag 9.1.", created_at: "2026-12-05T10:00:00Z" }] }),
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
    const f: SecurityFilter = { q: "acme mail", severity: "high", kind: "service", project: "0x222", show: "all", group: "name", order: "severe" };
    const params = filterParams(f, new URLSearchParams("open=S2"));
    expect(params.toString()).toBe("open=S2&q=acme+mail&sev=high&kind=service&in=0x222&show=all&by=name&order=severe");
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
    const asked = reportText({ ...list[0], words: [{ id: "w", by: "human", human: true, text: "Since when?", created_at: "2026-12-02T10:00:00Z" }] });
    expect(asked).not.toContain("Since when?");
    expect(asked).not.toContain("Added later");
  });
});
