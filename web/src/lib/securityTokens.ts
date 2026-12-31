import type { Schemas } from "../api/client";

/**
 * The tokens for the Security list: what the page says of one, and what it sends to make or
 * change one. The human makes them for agents that check findings.
 */
export type Token = Schemas["SecurityToken"];

/** When a token ends, as it is chosen: no date to type, the common spans to pick. */
export const ENDS: { value: string; label: string; days: number }[] = [
  { value: "never", label: "No end", days: 0 },
  { value: "1", label: "Ends in a day", days: 1 },
  { value: "7", label: "Ends in a week", days: 7 },
  { value: "30", label: "Ends in 30 days", days: 30 },
  { value: "90", label: "Ends in 90 days", days: 90 },
];

/** The end that a choice means, counted from now; null for no end. */
export function endOf(choice: string, now: Date = new Date()): string | null {
  const days = ENDS.find((e) => e.value === choice)?.days ?? 0;
  return days > 0 ? new Date(now.getTime() + days * 24 * 3600 * 1000).toISOString() : null;
}

/** The addresses that were typed, parted at commas and spaces. The server says what is none. */
export function addressesOf(typed: string): string[] {
  return typed.split(/[\s,;]+/).filter(Boolean);
}

/** What a token may do, in words. */
export function scopeWords(t: Pick<Token, "scopes">): string {
  const read = t.scopes.includes("read");
  const write = t.scopes.includes("write");
  return read && write ? "reads and writes" : read ? "reads only" : write ? "writes only" : "does nothing";
}

/** How a token stands, in a word. Nothing of it waits on the human, so none of it is amber. */
export const STATE: Record<Token["state"], { label: string; tone: "ok" | "faint" }> = {
  usable: { label: "On", tone: "ok" },
  off: { label: "Off", tone: "faint" },
  ended: { label: "Ended", tone: "faint" },
};

/** The value of a token with all but its end hidden: enough to tell two apart. */
export function masked(token: string): string {
  const prefix = token.startsWith("aipmsec_") ? "aipmsec_" : "";
  return `${prefix}${"•".repeat(12)}${token.slice(-4)}`;
}
