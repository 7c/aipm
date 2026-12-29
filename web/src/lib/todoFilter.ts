import type { Todo } from "../api/client";
import { lastWord } from "../components/TodoAnswer";
import { dueWords } from "./todos";

/**
 * Narrowing a long list of todos down. What is chosen stands in the address of the page, so a view
 * can be kept, sent to oneself and survives a reload. All that is chosen has to hold at once.
 */
export interface TodoFilter {
  /** Words: each has to be in the title, code, details, metadata, item or exchange of a todo. */
  q: string;
  /** Who it is for; "" for anyone. */
  owner: string;
  /** Only what is late, has a day, was put off, was answered by an agent or comes back. */
  show: "" | "late" | "due" | "later" | "answered" | "recurring";
  /** One value of the metadata, as "key=value". */
  meta: string;
  /** Within each section: as they come, or the oldest, the newest or what is due first. */
  order: "" | "oldest" | "newest" | "due";
  /** Also what is finished. */
  list: "" | "all";
}

export const NO_FILTER: TodoFilter = { q: "", owner: "", show: "", meta: "", order: "", list: "" };

export const SHOWS: { value: TodoFilter["show"]; label: string }[] = [
  { value: "", label: "Everything" },
  { value: "late", label: "Late" },
  { value: "due", label: "With a day" },
  { value: "later", label: "Put off" },
  { value: "answered", label: "An agent answered" },
  { value: "recurring", label: "Comes back" },
];

export const ORDERS: { value: TodoFilter["order"]; label: string }[] = [
  { value: "", label: "As listed" },
  { value: "oldest", label: "Oldest first" },
  { value: "newest", label: "Newest first" },
  { value: "due", label: "Due first" },
];

const PARAMS = ["q", "for", "show", "meta", "order", "list"] as const;

const oneOf = <T extends string>(known: { value: T }[], given: string | null): T | "" => known.find((k) => k.value === given)?.value ?? "";

/** The filter that an address asks for. What it does not know counts as not chosen. */
export function filterOf(params: URLSearchParams): TodoFilter {
  return {
    q: params.get("q") ?? "",
    owner: params.get("for") ?? "",
    show: oneOf(SHOWS, params.get("show")),
    meta: /^[^=]+=/.test(params.get("meta") ?? "") ? params.get("meta")! : "",
    order: oneOf(ORDERS, params.get("order")),
    list: params.get("list") === "all" ? "all" : "",
  };
}

/** The address for a filter: what is chosen and no more, beside what else stands there. */
export function filterParams(f: TodoFilter, before?: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(before);
  for (const p of PARAMS) next.delete(p);
  const set = (name: (typeof PARAMS)[number], value: string) => value && next.set(name, value);
  set("q", f.q.trim() === "" ? "" : f.q);
  set("for", f.owner);
  set("show", f.show);
  set("meta", f.meta);
  set("order", f.order);
  set("list", f.list);
  return next;
}

/** Whether it hides anything of what is to be done. An order hides nothing. */
export function isFiltering(f: TodoFilter): boolean {
  return f.q.trim() !== "" || f.owner !== "" || f.show !== "" || f.meta !== "";
}

/** A code such as T1 is a whole word: it finds T1 and not T12. Anything else is found anywhere. */
function has(todo: Todo, word: string, text: string): boolean {
  if (/^t\d+$/.test(word)) return todo.code.toLowerCase() === word;
  return text.includes(word);
}

function textOf(todo: Todo): string {
  return [
    todo.title,
    todo.notes,
    todo.item_path ?? "",
    todo.item_title ?? "",
    ...Object.entries(todo.metadata).flat(),
    ...todo.replies.map((r) => r.text),
  ]
    .join("\n")
    .toLowerCase();
}

export function matchesFilter(todo: Todo, f: TodoFilter, now: number): boolean {
  if (f.owner && todo.owner !== f.owner) return false;
  if (f.meta) {
    const at = f.meta.indexOf("=");
    if (todo.metadata[f.meta.slice(0, at)] !== f.meta.slice(at + 1)) return false;
  }
  switch (f.show) {
    case "late":
      if (!dueWords(todo, now)?.late) return false;
      break;
    case "due":
      if (!todo.due_at || todo.state === "done") return false;
      break;
    case "later":
      if (!todo.later_until) return false;
      break;
    case "answered":
      if (lastWord(todo) === "") return false;
      break;
    case "recurring":
      if (!todo.recurrence) return false;
      break;
  }
  const words = f.q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const text = textOf(todo);
  return words.every((w) => has(todo, w, text));
}

/** Who the todos are for, the human first, then the agents, the system and the others by name. */
export function ownersOf(todos: Todo[]): string[] {
  const rank: Record<string, number> = { human: 0, ai: 1, system: 2 };
  return [...new Set(todos.map((t) => t.owner))].sort((a, b) => (rank[a] ?? 3) - (rank[b] ?? 3) || a.localeCompare(b));
}

/** The todos in an order, as a new list. What has no day comes after what has one. */
export function sortTodos(todos: Todo[], order: TodoFilter["order"]): Todo[] {
  const at = (iso?: string | null) => (iso ? Date.parse(iso) : Number.POSITIVE_INFINITY);
  switch (order) {
    case "oldest":
      return [...todos].sort((a, b) => at(a.created_at) - at(b.created_at));
    case "newest":
      return [...todos].sort((a, b) => at(b.created_at) - at(a.created_at));
    case "due":
      return [...todos].sort((a, b) => at(a.due_at) - at(b.due_at));
  }
  return todos;
}
