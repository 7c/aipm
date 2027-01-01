import type { ReactNode } from "react";
import type { Pairing, Project } from "../api/client";
import type { NotifyState, ThemeChoice } from "../lib/prefs";
import type { LiveState } from "../live";

/** What the frame of the app shows and does, at the side or at the top. */
export interface FrameProps {
  children: ReactNode;
  live: LiveState;
  /** How many things wait on the human, somebody who asks to be let in included. */
  calling: number;
  needsYou: { count: number; words: string };
  /** How many findings of the Security list wait for the human. They are part of needsYou too. */
  security: number;
  /** How much feedback is new to the human. It asks nothing of them and is no part of needsYou. */
  feedback: number;
  /** Every project, what needs the human first, and how much waits on them in each. */
  projects: { project: Project; needs: number }[];
  notify: { state: NotifyState; toggle: () => unknown };
  /** Only on a server that asks who is there. */
  account?: { signOut: () => void; leaving: boolean };
  pairings: Pairing[] | undefined;
  theme: ThemeChoice;
  setTheme: (next: string) => void;
  colour: string;
  setColour: (next: string) => void;
}

export const LIVE_META: Record<LiveState, { label: string; tone: "ok" | "warn" | "bad"; title: string }> = {
  live: { label: "live", tone: "ok", title: "Connected: changes appear as they happen" },
  connecting: { label: "connecting", tone: "warn", title: "Connecting to the live stream…" },
  offline: {
    label: "reconnecting",
    tone: "bad",
    title: "The live stream dropped. Retrying; data refreshes every 30 seconds meanwhile.",
  },
};

export const THEMES: Array<{ value: ThemeChoice; label: string; hint: string }> = [
  { value: "system", label: "Auto", hint: "Follow the system" },
  { value: "light", label: "Light", hint: "Paper" },
  { value: "dark", label: "Dark", hint: "Night" },
];

export const NOTIFY_META: Record<NotifyState, { label: string; title: string }> = {
  on: { label: "Alerts on", title: "Browser notifications are on: for new decisions, requests for access, and when somebody asks to be let in. Press to turn off." },
  off: { label: "Alerts off", title: "Get a browser notification when an agent asks for a decision or for access, or somebody asks to be let in." },
  blocked: { label: "Alerts blocked", title: "Notifications are blocked for this site in the browser settings." },
  unsupported: { label: "", title: "" },
};

/**
 * Where to go. An entry with `menu` stands at the side like the others, and behind the button
 * with the three dots where there is no side: a phone has room for seven in a row.
 */
export const NAV: { to: string; label: string; testId: string; icon: string; menu?: boolean }[] = [
  { to: "/", label: "Home", testId: "nav-home", icon: "M3 9.5 10 3l7 6.5V17h-4.5v-4.5h-5V17H3z" },
  { to: "/board", label: "Board", testId: "nav-board", icon: "M3 4h4v12H3zM8 4h4v8H8zM13 4h4v5h-4z" },
  { to: "/heatmap", label: "Heatmap", testId: "nav-heatmap", icon: "M3 3h4v4H3zM8 3h4v4H8zM13 3h4v4h-4zM3 8h4v4H3zM8 8h4v4H8zM13 8h4v4h-4zM3 13h4v4H3zM8 13h4v4H8zM13 13h4v4h-4z" },
  { to: "/security", label: "Security", testId: "nav-security", icon: "M10 2.5 4 5v4.5c0 3.7 2.5 6.6 6 8 3.5-1.4 6-4.3 6-8V5zM7.5 10l2 2 3.5-4" },
  { to: "/feedback", label: "Feedback", testId: "nav-feedback", icon: "M3.5 4h13v9.5H9.5L6 16.5v-3H3.5z" },
  { to: "/rules", label: "Rules", testId: "nav-rules", icon: "M4 3h12v14H4zM7 7.5h6M7 10.5h6M7 13.5h3.5" },
  { to: "/docs", label: "Docs", testId: "nav-docs", icon: "M5 3h7l3 3v11H5zM12 3v3h3M8 10h4M8 13h4", menu: true },
];

export const FIND_ICON = "M8.5 14a5.5 5.5 0 1 1 0-11 5.5 5.5 0 0 1 0 11zM13 13l4 4";

export const COMMAND_KEY = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl K";
