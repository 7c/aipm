import type { Schemas } from "../api/client";

/**
 * The Feedback page: what agents would improve in the things their projects use. Narrowing it
 * down, ordering and grouping it, and what is copied of a feedback. What is chosen stands in the
 * address of the page, so a view can be kept and survives a reload.
 */
export type Feedback = Schemas["Feedback"];
export type Kind = Feedback["kind"];
export type About = Feedback["about"];
export type Impact = Feedback["impact"];
export type State = Feedback["state"];

export const KINDS: { value: Kind; label: string; many: string }[] = [
  { value: "bug", label: "Bug", many: "Bugs" },
  { value: "improvement", label: "Improvement", many: "Improvements" },
  { value: "request", label: "Request", many: "Requests" },
  { value: "other", label: "Other", many: "Other feedback" },
];

export const ABOUTS: { value: About; one: string; many: string }[] = [
  { value: "skill", one: "skill", many: "Skills" },
  { value: "tool", one: "tool", many: "Tools" },
  { value: "package", one: "package", many: "Packages" },
  { value: "service", one: "service", many: "Services" },
  { value: "server", one: "server", many: "Servers" },
  { value: "product", one: "product", many: "Products" },
  { value: "docs", one: "documents", many: "Documents" },
  { value: "other", one: "thing", many: "Other things" },
];

/** What it cost the work, the most first. */
export const IMPACTS: { value: Impact; label: string }[] = [
  { value: "blocking", label: "Blocking" },
  { value: "slowing", label: "Slowing" },
  { value: "minor", label: "Minor" },
];

export const STATES: { value: State; label: string }[] = [
  { value: "open", label: "Open" },
  { value: "accepted", label: "Accepted" },
  { value: "done", label: "Done" },
  { value: "declined", label: "Declined" },
  { value: "withdrawn", label: "Withdrawn" },
];

const rank = (i: Impact): number => IMPACTS.findIndex((x) => x.value === i);
export const kindLabel = (k: Kind): string => KINDS.find((x) => x.value === k)?.label ?? k;
export const aboutWord = (a: About): string => ABOUTS.find((x) => x.value === a)?.one ?? a;
export const impactLabel = (i: Impact): string => IMPACTS.find((x) => x.value === i)?.label ?? i;
export const stateLabel = (s: State): string => STATES.find((x) => x.value === s)?.label ?? s;

export interface FeedbackFilter {
  /** Words: each has to be somewhere in a feedback. */
  q: string;
  kind: "" | Kind;
  about: "" | About;
  impact: "" | Impact;
  /** The handle of the project that handed it in. */
  project: string;
  /** A label that it has. */
  label: string;
  /** "": what is open or accepted. */
  show: "" | "new" | "asked" | State | "all";
  group: "" | "name" | "project" | "kind" | "about";
  /** "": the newest first. */
  order: "" | "impact" | "oldest";
}

export const NO_FILTER: FeedbackFilter = { q: "", kind: "", about: "", impact: "", project: "", label: "", show: "", group: "", order: "" };

export const SHOWS: { value: FeedbackFilter["show"]; label: string }[] = [
  { value: "", label: "Open and accepted" },
  { value: "new", label: "New to you" },
  { value: "asked", label: "Waiting for an agent" },
  { value: "open", label: "Open" },
  { value: "accepted", label: "Accepted" },
  { value: "done", label: "Done" },
  { value: "declined", label: "Declined" },
  { value: "withdrawn", label: "Withdrawn" },
  { value: "all", label: "Everything" },
];

export const GROUPS: { value: FeedbackFilter["group"]; label: string }[] = [
  { value: "", label: "One list" },
  { value: "name", label: "By thing" },
  { value: "project", label: "By project" },
  { value: "kind", label: "By what it is" },
  { value: "about", label: "By kind of thing" },
];

export const ORDERS: { value: FeedbackFilter["order"]; label: string }[] = [
  { value: "", label: "Newest first" },
  { value: "impact", label: "What cost the most first" },
  { value: "oldest", label: "Oldest first" },
];

const PARAMS = ["q", "kind", "about", "impact", "in", "label", "show", "by", "order"] as const;

const oneOf = <T extends string>(known: { value: T }[], given: string | null): T | "" => known.find((k) => k.value !== "" && k.value === given)?.value ?? "";

/** The filter that an address asks for. What it does not know counts as not chosen. */
export function filterOf(params: URLSearchParams): FeedbackFilter {
  return {
    q: params.get("q") ?? "",
    kind: oneOf(KINDS, params.get("kind")),
    about: oneOf(ABOUTS, params.get("about")),
    impact: oneOf(IMPACTS, params.get("impact")),
    project: params.get("in") ?? "",
    label: params.get("label") ?? "",
    show: oneOf(SHOWS, params.get("show")),
    group: oneOf(GROUPS, params.get("by")),
    order: oneOf(ORDERS, params.get("order")),
  };
}

/** The address for a filter: what is chosen and no more, beside what else stands there. */
export function filterParams(f: FeedbackFilter, before?: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(before);
  for (const p of PARAMS) next.delete(p);
  const set = (name: (typeof PARAMS)[number], value: string) => value && next.set(name, value);
  set("q", f.q.trim() === "" ? "" : f.q);
  set("kind", f.kind);
  set("about", f.about);
  set("impact", f.impact);
  set("in", f.project);
  set("label", f.label);
  set("show", f.show);
  set("by", f.group);
  set("order", f.order);
  return next;
}

/** Whether it shows another part of the list than the page does by itself. Groups and an order do not. */
export function isFiltering(f: FeedbackFilter): boolean {
  return f.q.trim() !== "" || f.kind !== "" || f.about !== "" || f.impact !== "" || f.project !== "" || f.label !== "" || f.show !== "";
}

function textOf(x: Feedback): string {
  return [
    x.title, x.name, x.kind, x.about, x.impact, x.benefit, x.body, x.version ?? "", x.component ?? "", x.where ?? "", x.workaround ?? "", x.project_name, x.project_handle, x.state_note ?? "",
    ...x.links, ...x.labels, ...x.stack.flatMap((p) => [p.name, p.version]), ...x.words.map((w) => w.text),
  ]
    .join("\n")
    .toLowerCase();
}

export function matchesFilter(x: Feedback, f: FeedbackFilter): boolean {
  switch (f.show) {
    case "":
      if (x.state !== "open" && x.state !== "accepted") return false;
      break;
    case "new":
      if (x.waits_on !== "human") return false;
      break;
    case "asked":
      if (x.waits_on !== "agent") return false;
      break;
    case "all":
      break;
    default:
      if (x.state !== f.show) return false;
  }
  if (f.kind && x.kind !== f.kind) return false;
  if (f.about && x.about !== f.about) return false;
  if (f.impact && x.impact !== f.impact) return false;
  if (f.project && x.project_handle !== f.project) return false;
  if (f.label && !x.labels.includes(f.label)) return false;
  const words = f.q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const text = textOf(x);
  // A word such as f1 is a code, which finds F1 and not F11, or it stands there as a word of its own.
  const asWord = (w: string) => new RegExp(`(^|[^a-z0-9])${w}([^a-z0-9]|$)`).test(text);
  return words.every((w) => (/^f\d+$/.test(w) ? x.code.toLowerCase() === w || asWord(w) : text.includes(w)));
}

/** The feedback in an order, as a new list. */
export function sortFeedback(list: Feedback[], order: FeedbackFilter["order"]): Feedback[] {
  const at = (x: Feedback) => Date.parse(x.created_at);
  switch (order) {
    case "oldest":
      return [...list].sort((a, b) => at(a) - at(b));
    case "impact":
      return [...list].sort((a, b) => rank(a.impact) - rank(b.impact) || at(b) - at(a));
  }
  return [...list].sort((a, b) => at(b) - at(a));
}

export interface FeedbackGroup {
  key: string;
  label: string;
  feedback: Feedback[];
}

/** The list in groups, each in the order the list has. Without a group it is one. */
export function groupFeedback(list: Feedback[], group: FeedbackFilter["group"]): FeedbackGroup[] {
  if (group === "") return [{ key: "", label: "", feedback: list }];
  const keyOf = (x: Feedback): [string, string] => {
    switch (group) {
      case "project":
        return [x.project_handle, x.project_name];
      case "name":
        // The same thing, however its name was written: the server says what names have in common.
        return [x.name_key, `${x.name} (${aboutWord(x.about)})`];
      case "kind":
        return [x.kind, KINDS.find((k) => k.value === x.kind)?.many ?? x.kind];
    }
    return [x.about, ABOUTS.find((a) => a.value === x.about)?.many ?? x.about];
  };
  const groups = new Map<string, FeedbackGroup>();
  // Under the name as it was written first.
  for (const x of [...list].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))) {
    const [key, label] = keyOf(x);
    if (!groups.has(key)) groups.set(key, { key, label, feedback: [] });
  }
  for (const x of list) groups.get(keyOf(x)[0])!.feedback.push(x);
  const fixed = group === "kind" ? KINDS.map((k) => k.value as string) : group === "about" ? ABOUTS.map((a) => a.value as string) : null;
  return [...groups.values()].sort((a, b) => (fixed ? fixed.indexOf(a.key) - fixed.indexOf(b.key) : a.label.localeCompare(b.label, undefined, { sensitivity: "base" })));
}

/** The labels that the feedback of a list has, each with how many have it: the most used first. */
export function labelsIn(list: Feedback[]): { label: string; count: number }[] {
  const counts = new Map<string, number>();
  for (const x of list) for (const l of x.labels) counts.set(l, (counts.get(l) ?? 0) + 1);
  return [...counts].map(([label, count]) => ({ label, count })).sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
}

/** How much feedback is new to the human: handed in, or written on by an agent, since they looked. */
export function newCount(list: Feedback[] | undefined): number {
  return (list ?? []).filter((x) => x.waits_on === "human").length;
}

/** What it is about, in words: "the tool plugkit 3.2.0". */
export function aboutWords(x: Pick<Feedback, "about" | "name" | "version">): string {
  const about = x.about === "other" ? x.name : x.about === "docs" ? `the documents of ${x.name}` : `the ${aboutWord(x.about)} ${x.name}`;
  return x.version ? `${about} ${x.version}` : about;
}

/** How a feedback stands that is not open, with who said so: "You accepted it". */
export function stateWords(x: Pick<Feedback, "state">): string {
  switch (x.state) {
    case "accepted":
      return "You accepted it";
    case "done":
      return "You marked it as done";
    case "declined":
      return "You declined it";
    case "withdrawn":
      return "Its agent withdrew it";
  }
  return "";
}

/** A reference to a feedback, for the human to name it in a chat. */
export function referenceText(x: Feedback): string {
  return `Feedback "${x.title}" (${x.code}) about ${aboutWords(x)}`;
}

/**
 * The whole feedback as a markdown file, to hand to whoever can change the thing: its makers, a
 * colleague, an agent. Without what is only of this board: the project that handed it in, its
 * code, its labels (the human's way to sort the list), what the human wrote and how it stands.
 * What agents added later belongs to it.
 */
export function feedbackMarkdown(x: Feedback): string {
  const day = (iso: string) => iso.slice(0, 10);
  const oneLine = (text: string) => text.split(/\s+/).filter(Boolean).join(" ");
  const lines = [
    `# ${x.title}`,
    "",
    `- Feedback: ${x.kind}, ${x.impact}${x.frequency ? `, shows ${x.frequency}` : ""}`,
    `- About: ${aboutWords(x)}${x.component ? `, its ${x.component}` : ""}`,
    ...(x.where ? [`- Where: ${x.where}`] : []),
    `- What it gives: ${x.benefit}`,
    ...(x.workaround ? [`- Done instead: ${oneLine(x.workaround)}`] : []),
    ...(x.stack.length > 0 ? [`- Used with: ${x.stack.map((p) => `${p.name} ${p.version}`).join(", ")}`] : []),
    ...(x.links.length > 0 ? [`- Links: ${x.links.join(", ")}`] : []),
    `- Handed in: ${day(x.created_at)}`,
    "",
    // A line ends the head: a body that begins with a list would else go on with the list above it.
    "---",
    "",
    // The first line keeps the spaces before it: four of them make it code.
    x.body.replace(/^(?:[ \t]*\n)+/, "").trimEnd(),
    "",
  ];
  const added = x.words.filter((w) => !w.human && w.kind === "said");
  if (added.length > 0) {
    lines.push("## Added later", "");
    for (const w of added) lines.push(`${day(w.created_at)}: ${w.text.trim()}`, "");
  }
  return lines.join("\n");
}
