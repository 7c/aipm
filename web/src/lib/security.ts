import type { Schemas } from "../api/client";

/**
 * The Security list: what agents found in things of third parties. Narrowing it down, ordering
 * and grouping it, and what is copied of a finding. What is chosen stands in the address of the
 * page, so a view can be kept and survives a reload.
 */
export type Finding = Schemas["SecurityFinding"];
export type Severity = Finding["severity"];
export type Kind = Finding["kind"];

export const SEVERITIES: { value: Severity; label: string }[] = [
  { value: "critical", label: "Critical" },
  { value: "high", label: "High" },
  { value: "medium", label: "Medium" },
  { value: "low", label: "Low" },
  { value: "info", label: "Info" },
];

export const KINDS: { value: Kind; label: string; one: string; many: string }[] = [
  { value: "package", label: "Package", one: "package", many: "Packages" },
  { value: "service", label: "Service", one: "service", many: "Services" },
  { value: "image", label: "Image", one: "image", many: "Images" },
  { value: "tool", label: "Tool", one: "tool", many: "Tools" },
  { value: "other", label: "Other", one: "thing", many: "Other things" },
];

/** The worst first. */
const rank = (s: Severity): number => SEVERITIES.findIndex((x) => x.value === s);
export const severityLabel = (s: Severity): string => SEVERITIES.find((x) => x.value === s)?.label ?? s;
export const kindWord = (k: Kind): string => KINDS.find((x) => x.value === k)?.one ?? k;

export interface SecurityFilter {
  /** Words: each has to be somewhere in a finding. */
  q: string;
  /** This severity or worse; "" for any. */
  severity: "" | Exclude<Severity, "info">;
  kind: "" | Kind;
  /** The handle of the project that reported it. */
  project: string;
  /** A tag that it has. */
  tag: string;
  /** "": what is not dealt with. */
  show: "" | "needs" | "asked" | "addressed" | "dismissed" | "removed" | "all";
  group: "" | "project" | "name" | "kind" | "severity";
  /** "": the newest first. */
  order: "" | "severe" | "oldest";
}

export const NO_FILTER: SecurityFilter = { q: "", severity: "", kind: "", project: "", tag: "", show: "", group: "", order: "" };

export const SEVERITY_OPTIONS: { value: SecurityFilter["severity"]; label: string }[] = [
  { value: "", label: "Any severity" },
  { value: "critical", label: "Critical" },
  { value: "high", label: "High or worse" },
  { value: "medium", label: "Medium or worse" },
  { value: "low", label: "Low or worse" },
];

export const SHOWS: { value: SecurityFilter["show"]; label: string }[] = [
  { value: "", label: "Not dealt with" },
  { value: "needs", label: "Waiting for you" },
  { value: "asked", label: "Waiting for an agent" },
  { value: "addressed", label: "Addressed" },
  { value: "dismissed", label: "Dismissed" },
  { value: "removed", label: "Removed" },
  { value: "all", label: "Everything" },
];

export const GROUPS: { value: SecurityFilter["group"]; label: string }[] = [
  { value: "", label: "One list" },
  { value: "project", label: "By project" },
  { value: "name", label: "By name" },
  { value: "kind", label: "By kind" },
  { value: "severity", label: "By severity" },
];

export const ORDERS: { value: SecurityFilter["order"]; label: string }[] = [
  { value: "", label: "Newest first" },
  { value: "severe", label: "Most severe first" },
  { value: "oldest", label: "Oldest first" },
];

const PARAMS = ["q", "sev", "kind", "in", "tag", "show", "by", "order"] as const;

const oneOf = <T extends string>(known: { value: T }[], given: string | null): T | "" => known.find((k) => k.value !== "" && k.value === given)?.value ?? "";

/** The filter that an address asks for. What it does not know counts as not chosen. */
export function filterOf(params: URLSearchParams): SecurityFilter {
  return {
    q: params.get("q") ?? "",
    severity: oneOf(SEVERITY_OPTIONS, params.get("sev")),
    kind: oneOf(KINDS, params.get("kind")),
    project: params.get("in") ?? "",
    tag: params.get("tag") ?? "",
    show: oneOf(SHOWS, params.get("show")),
    group: oneOf(GROUPS, params.get("by")),
    order: oneOf(ORDERS, params.get("order")),
  };
}

/** The address for a filter: what is chosen and no more, beside what else stands there. */
export function filterParams(f: SecurityFilter, before?: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(before);
  for (const p of PARAMS) next.delete(p);
  const set = (name: (typeof PARAMS)[number], value: string) => value && next.set(name, value);
  set("q", f.q.trim() === "" ? "" : f.q);
  set("sev", f.severity);
  set("kind", f.kind);
  set("in", f.project);
  set("tag", f.tag);
  set("show", f.show);
  set("by", f.group);
  set("order", f.order);
  return next;
}

/** Whether it shows another part of the list than the page does by itself. Groups and an order do not. */
export function isFiltering(f: SecurityFilter): boolean {
  return f.q.trim() !== "" || f.severity !== "" || f.kind !== "" || f.project !== "" || f.tag !== "" || f.show !== "";
}

function textOf(x: Finding): string {
  return [
    x.title, x.name, x.ecosystem ?? "", x.version, x.kind, x.severity, x.details, x.reference ?? "", x.project_name, x.project_handle, x.closed_note ?? "",
    ...x.advisories, ...x.links, ...x.tags.map((t) => t.tag), ...x.stack.flatMap((p) => [p.name, p.version]), ...x.words.map((w) => w.text),
  ]
    .join("\n")
    .toLowerCase();
}

/** The tags that the findings of a list have, each with how many have it: the most used first. */
export function tagsIn(list: Finding[]): { tag: string; count: number }[] {
  const counts = new Map<string, number>();
  for (const x of list) for (const t of x.tags) counts.set(t.tag, (counts.get(t.tag) ?? 0) + 1);
  return [...counts].map(([tag, count]) => ({ tag, count })).sort((a, b) => b.count - a.count || a.tag.localeCompare(b.tag));
}

/** Who set a tag, in words: "you", "the token Checker". */
export const tagSetBy = (by: string): string => (by === "human" ? "you" : tokenName(by) ? `the token ${tokenName(by)}` : by);

/** The name of the token that did something, when a token did it: "token:Checker" is "Checker". */
export const tokenName = (by: string | null | undefined): string => (by?.startsWith("token:") ? by.slice(6) : "");

/** Who reported a finding that belongs to no project, in words. */
export const reporterWords = (x: Pick<Finding, "reported_by" | "project_name">): string =>
  tokenName(x.reported_by) ? `Reported with the token ${tokenName(x.reported_by)}` : x.project_name || "No project";

/** What became of a finding that is not open, with who did it: "You addressed it", "The token Checker removed it". */
export function closedWords(x: Pick<Finding, "state" | "closed_by">): string {
  if (x.state === "open") return "";
  const who = tokenName(x.closed_by) ? `The token ${tokenName(x.closed_by)}` : "You";
  return `${who} ${x.state} it`;
}

/** What a finding is about by its name, with the registry of a package beside it: "lodash (npm)". */
export const nameWords = (x: Finding): string => (x.ecosystem ? `${x.name} (${x.ecosystem})` : x.name);

/** The human's own notes on a finding. */
export const notesOf = (x: Finding) => x.words.filter((w) => w.kind === "note");

export function matchesFilter(x: Finding, f: SecurityFilter): boolean {
  switch (f.show) {
    case "":
      if (x.state !== "open") return false;
      break;
    case "needs":
      if (x.waits_on !== "human") return false;
      break;
    case "asked":
      if (x.waits_on !== "agent") return false;
      break;
    case "addressed":
    case "dismissed":
    case "removed":
      if (x.state !== f.show) return false;
      break;
    case "all":
      // What was removed is off the list: it shows where it is asked for, and while it waits.
      if (x.state === "removed" && x.waits_on !== "human") return false;
      break;
  }
  if (f.severity && rank(x.severity) > rank(f.severity)) return false;
  if (f.kind && x.kind !== f.kind) return false;
  if (f.project && x.project_handle !== f.project) return false;
  if (f.tag && !x.tags.some((t) => t.tag === f.tag)) return false;
  const words = f.q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const text = textOf(x);
  // A word such as s3 is a code, which finds S3 and not S31. It is also a word that findings are
  // about, as Amazon S3 is: then it has to stand there as a word of its own.
  const asWord = (w: string) => new RegExp(`(^|[^a-z0-9])${w}([^a-z0-9]|$)`).test(text);
  return words.every((w) => (/^s\d+$/.test(w) ? x.code.toLowerCase() === w || asWord(w) : text.includes(w)));
}

/** The findings in an order, as a new list. */
export function sortFindings(list: Finding[], order: SecurityFilter["order"]): Finding[] {
  const at = (x: Finding) => Date.parse(x.created_at);
  switch (order) {
    case "oldest":
      return [...list].sort((a, b) => at(a) - at(b));
    case "severe":
      return [...list].sort((a, b) => rank(a.severity) - rank(b.severity) || at(b) - at(a));
  }
  return [...list].sort((a, b) => at(b) - at(a));
}

export interface FindingGroup {
  key: string;
  label: string;
  findings: Finding[];
}

/** The list in groups, each in the order the list has. Without a group it is one. */
export function groupFindings(list: Finding[], group: SecurityFilter["group"]): FindingGroup[] {
  if (group === "") return [{ key: "", label: "", findings: list }];
  const keyOf = (x: Finding): [string, string] => {
    switch (group) {
      case "project":
        // What was reported with a token belongs to no project: by the token, then.
        return x.project_handle ? [x.project_handle, x.project_name] : [x.reported_by, reporterWords(x)];
      case "name":
        // The same thing, however its name was written: the server says what names have in common.
        return [x.name_key, nameWords(x)];
      case "kind":
        return [x.kind, KINDS.find((k) => k.value === x.kind)?.many ?? x.kind];
    }
    return [x.severity, severityLabel(x.severity)];
  };
  const groups = new Map<string, FindingGroup>();
  // Under the name as it was written first.
  for (const x of [...list].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))) {
    const [key, label] = keyOf(x);
    if (!groups.has(key)) groups.set(key, { key, label, findings: [] });
  }
  for (const x of list) groups.get(keyOf(x)[0])!.findings.push(x);
  const fixed = group === "kind" ? KINDS.map((k) => k.value as string) : group === "severity" ? SEVERITIES.map((s) => s.value as string) : null;
  return [...groups.values()].sort((a, b) => (fixed ? fixed.indexOf(a.key) - fixed.indexOf(b.key) : a.label.localeCompare(b.label, undefined, { sensitivity: "base" })));
}

/** How many findings wait for the human: new ones, and ones an agent wrote on. */
export function waitingCount(list: Finding[] | undefined): number {
  return (list ?? []).filter((x) => x.waits_on === "human").length;
}

/** What it is about, in words: "the package tarsplit 2.4.1". */
export const aboutWords = (x: Finding): string => `the ${kindWord(x.kind)} ${nameWords(x)} ${x.version}`;

/** A reference to a finding, for the human to name it in a chat. */
export function referenceText(x: Finding): string {
  return `Security finding "${x.title}" (${x.code}) about ${aboutWords(x)}`;
}

/**
 * The whole finding as text, to hand to whoever fixes it: the maintainers, a vendor, an agent.
 * Without what is only ours: the project that met it, its code on this board, what the human
 * asked and what they noted for themselves. What agents added later belongs to the finding.
 */
export function reportText(x: Finding): string {
  const day = (iso: string) => iso.slice(0, 10);
  const lines = [
    `# ${x.title}`,
    "",
    `- Severity: ${x.severity}`,
    `- About: the ${kindWord(x.kind)} ${nameWords(x)}, version ${x.version}`,
    `- Seen with: ${x.stack.map((p) => `${p.name} ${p.version}`).join(", ")}`,
    ...(x.reference ? [`- Reference: ${x.reference}`] : []),
    ...(x.advisories.length > 0 ? [`- Advisories: ${x.advisories.join(", ")}`] : []),
    ...(x.links.length > 0 ? [`- Links: ${x.links.join(", ")}`] : []),
    `- Found: ${day(x.created_at)}`,
    "",
    x.details.trim(),
    "",
  ];
  const added = x.words.filter((w) => !w.human);
  if (added.length > 0) {
    lines.push("## Added later", "");
    for (const w of added) lines.push(`${day(w.created_at)}: ${w.text.trim()}`, "");
  }
  return lines.join("\n");
}
