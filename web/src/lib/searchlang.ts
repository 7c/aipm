/**
 * The search language, as the page explains it and as the palette knows that it is being
 * written. The server reads it (`q` of `GET /api/v1/search`); nothing here reads a search.
 */
export const SEARCH_KEYS = ["in", "kind", "by", "where", "is", "after", "before", "on", "also", "sort"] as const;

export const LANGUAGE: { write: string; means: string }[] = [
  { write: "nginx reload", means: "has both words, in any case, also inside a longer word" },
  { write: '"worker processes"', means: "has these words together" },
  { write: "-staging", means: "leaves out what has the word" },
  { write: "nginx OR apache", means: "has either" },
  { write: "in:0x955   in:billing", means: "only in this project: its handle, or a piece of its name" },
  { write: "kind:question,todo", means: "only these kinds: question, todo, plan, item, words, activity, finding, feedback, project, rule, audit" },
  { write: "by:me   by:agent", means: "who wrote the part that has the words" },
  { write: "where:answer", means: "the part that has them: title, answer, background, details, note, document and more" },
  { write: "is:open", means: "how it stands: open, closed or answered" },
  { write: "after:2026-12-01   after:7d", means: "when that part was written, in UTC; also before: and on:, with today, yesterday, 12h or 2w" },
  { write: "also:audit", means: "reads the audit log too" },
  { write: "sort:oldest", means: "the oldest first" },
];

const QUALIFIER = new RegExp(`(^|\\s)-?(${SEARCH_KEYS.join("|")}):\\S`, "i");

/**
 * Whether what is typed in the palette asks for the words and not for a name: it begins with a
 * question mark, or it has a qualifier of the search language.
 */
export function asksForWords(text: string): boolean {
  const typed = text.trimStart();
  return typed.startsWith("?") || QUALIFIER.test(typed);
}

/** What is typed in the palette as the search that the server reads: without the question mark. */
export function wordsOf(text: string): string {
  return text.trim().replace(/^\?+\s*/, "");
}
