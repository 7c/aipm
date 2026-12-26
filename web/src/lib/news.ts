import type { NewsItem } from "../api/client";
import { ITEM_STATUS } from "./status";

/** A module or phase in the news of a project, which can be of several plans. */
export function newsKey(item: Pick<NewsItem, "plan_code" | "path">): string {
  return `${item.plan_code}/${item.path}`;
}

/** What became of it since the human looked, in the words of the page. */
export function newsWords(item: NewsItem): string {
  const status = ITEM_STATUS[item.status].label;
  const asked = item.questions.length > 1 ? `${item.questions.slice(0, -1).join(", ")} and ${item.questions.at(-1)}` : item.questions[0];
  return [
    item.added && (item.status === "todo" ? "new in the plan" : `new in the plan, ${status}`),
    item.from && `${ITEM_STATUS[item.from].label} → ${status}`,
    item.note && "a new note",
    asked && `asked ${asked}`,
  ]
    .filter(Boolean)
    .join(", ");
}

/**
 * The next one the human has not looked at, after the one they are at and then from the start.
 * `seen` has the event up to which they saw each: what an agent changes again comes again.
 */
export function nextNews(items: NewsItem[], seen: ReadonlyMap<string, number>, at: string | null): NewsItem | null {
  const here = items.findIndex((it) => newsKey(it) === at);
  const inTurn = [...items.slice(here + 1), ...items.slice(0, here + 1)];
  return inTurn.find((it) => seen.get(newsKey(it)) !== it.seq) ?? null;
}
