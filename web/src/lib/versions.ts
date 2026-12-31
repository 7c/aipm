import type { Schemas } from "../api/client";
import { agentLabel } from "./status";

/**
 * The version map: which AIPM the agents on each machine ran, day by day. A row is one agent on
 * one machine for one user there, since AIPM is installed for a user.
 */
export type VersionMap = Schemas["VersionMap"];
export type Machine = Schemas["VersionMachine"];
export type Day = Schemas["VersionDay"];

/** What `go install` gets the command from. */
const SOURCE = "github.com/7c/aipm/cmd/aipm";

/**
 * What each step of colour stands for, by level. A machine is compared with the oldest version
 * that is enough for its agents, which is the newest one unless a version changed only the board.
 */
export function levelWords(newest: string | null | undefined, enough?: string | null): string[] {
  const than = enough || newest;
  return ["no sign", "up to date", "files older than the command", than ? `older than ${than}` : "older than the newest version", "says no version"];
}

/** Whether versions went out that gave agents nothing: then an older one is enough. */
export function olderIsEnough(newest: string | null | undefined, enough: string | null | undefined): boolean {
  return !!newest && !!enough && enough !== newest;
}

/** "Claude on mac", and with the user where a host has more than one. */
export function machineName(m: Machine, all: Machine[]): string {
  const users = new Set(all.filter((x) => x.host === m.host).map((x) => x.user));
  return `${agentLabel(m.agent)} on ${m.host}${users.size > 1 && m.user ? ` (${m.user})` : ""}`;
}

/** "aipm 0.12.0", "aipm 0.12.0 with files of 0.10.0", "an aipm that says no version". */
export function ranWords(tools: string, plugin: string): string {
  if (tools === "") return "an aipm that says no version";
  return plugin !== "" && plugin !== tools ? `aipm ${tools} with files of ${plugin}` : `aipm ${tools}`;
}

/** What it ran on one day, and on the day it was updated what it ran before. */
export function dayWords(day: Day): string {
  if (day.level === 0 || day.tools == null) return "no sign";
  return [...(day.before ?? []).map((tools) => ranWords(tools, "")), ranWords(day.tools, day.plugin ?? "")].join(", then ");
}

/** The commands that bring a machine up to date, in the order to run them. None when it is, or when nobody knows what to install. */
export function toRun(m: Pick<Machine, "level">, newest: string | null | undefined): string[] {
  if (m.level >= 3) return newest ? [`go install ${SOURCE}@v${newest}`, "aipm install available"] : [];
  return m.level === 2 ? ["aipm install available"] : [];
}

export function behindCount(machines: Machine[]): number {
  return machines.filter((m) => m.level >= 2).length;
}
