import type { SharedServer } from "../api/client";

/** How a person calls a server: by its name in the ssh configuration when it has one. */
export function serverName(s: { server: string; called?: string | null }): string {
  return s.called || s.server;
}

const some = (names: string[], most: number) => {
  const shown = names.slice(0, most);
  if (names.length > most) return `${shown.join(", ")} and ${names.length - most} more`;
  return shown.length < 2 ? (shown[0] ?? "") : `${shown.slice(0, -1).join(", ")} and ${shown[shown.length - 1]}`;
};

/** "shares db1 with Web shop and Mobile app". */
export function sharedWords(servers: SharedServer[]): string {
  const projects = [...new Set(servers.flatMap((s) => s.with.map((w) => w.name)))];
  return `shares ${some(servers.map(serverName), 2)} with ${some(projects, 2)}`;
}
