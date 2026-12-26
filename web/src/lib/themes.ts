import type { Schemas } from "../api/client";

export type ThemeName = Schemas["ThemeName"];

/**
 * The colours a theme changes. Text colours and the status colours (amber for "needs you",
 * blue for working, green for done) are the same in every theme, so a status always reads
 * the same way.
 */
export const THEME_TOKENS = [
  "bg",
  "panel",
  "panel-2",
  "line",
  "neutral-fill",
  "accent",
  "accent-soft",
  "primary",
  "on-primary",
] as const;
export type ThemeToken = (typeof THEME_TOKENS)[number];

/** The clear look also colours the bar with the projects. */
export const RAIL_TOKENS = ["rail", "rail-on", "rail-muted"] as const;
export type ClearToken = ThemeToken | (typeof RAIL_TOKENS)[number];
const CLEAR_TOKENS: readonly ClearToken[] = [...THEME_TOKENS, ...RAIL_TOKENS];

/** The two ways the pages can be drawn: see styles.css. The server keeps the choice. */
export type Look = Schemas["LookName"];
export const LOOKS: { value: Look; label: string; hint: string }[] = [
  { value: "clear", label: "Clear", hint: "Since version 0.9" },
  { value: "classic", label: "Classic", hint: "The cartoon look before it" },
];

export function isLook(value: unknown): value is Look {
  return value === "clear" || value === "classic";
}

export interface Theme {
  name: ThemeName;
  label: string;
  /** Each token of the classic look as [light mode, dark mode]. */
  tokens: Record<ThemeToken, readonly [string, string]>;
  /** The same for the clear look. */
  clear: Record<ClearToken, readonly [string, string]>;
}

const t = (
  bg: [string, string],
  panel: [string, string],
  panel2: [string, string],
  line: [string, string],
  neutral: [string, string],
  accent: [string, string],
  accentSoft: [string, string],
  primary: [string, string],
  onPrimary: [string, string],
): Theme["tokens"] => ({
  bg,
  panel,
  "panel-2": panel2,
  line,
  "neutral-fill": neutral,
  accent,
  "accent-soft": accentSoft,
  primary,
  "on-primary": onPrimary,
});

/** Seven themes; "sunny" is the default. The server knows the same names. */
export const THEMES: Theme[] = [
  {
    name: "sunny",
    label: "Sunny",
    tokens: t(
      ["#fdf4df", "#16162a"],
      ["#ffffff", "#22223b"],
      ["#fff8ea", "#2b2b49"],
      ["#e6dcc3", "#3a3a5c"],
      ["#efe8d6", "#34345a"],
      ["#3545d6", "#a5b4ff"],
      ["#e7eaff", "#2a2d57"],
      ["#3b4ce0", "#a5b4ff"],
      ["#ffffff", "#1d1b2e"],
    ),
    clear: {
      bg: ["#f5f4f1", "#13131a"],
      panel: ["#ffffff", "#1c1c24"],
      "panel-2": ["#f1f0ec", "#23232d"],
      line: ["#dedcd7", "#373844"],
      "neutral-fill": ["#e9e8e3", "#30303c"],
      accent: ["#3346c0", "#a2baff"],
      "accent-soft": ["#e5ecff", "#27304e"],
      primary: ["#3346c0", "#a2baff"],
      "on-primary": ["#ffffff", "#0e111b"],
      rail: ["#1e1e33", "#0a0a13"],
      "rail-on": ["#353653", "#242436"],
      "rail-muted": ["#b2b3c1", "#a9aab5"],
    },
  },
  {
    name: "ocean",
    label: "Ocean",
    tokens: t(
      ["#e3f3fb", "#0e1b29"],
      ["#ffffff", "#17293c"],
      ["#f0f9fd", "#1d344d"],
      ["#bcdcec", "#2c4a68"],
      ["#d5ebf6", "#25405c"],
      ["#0a559f", "#8fd0ff"],
      ["#d9eeff", "#16324f"],
      ["#0b5cab", "#8fd0ff"],
      ["#ffffff", "#0e1b29"],
    ),
    clear: {
      bg: ["#eef6fa", "#0c151a"],
      panel: ["#ffffff", "#141f24"],
      "panel-2": ["#e9f2f6", "#1a262c"],
      line: ["#d3dee4", "#2e3c43"],
      "neutral-fill": ["#dfeaf0", "#26343b"],
      accent: ["#005a9d", "#96c2f0"],
      "accent-soft": ["#deefff", "#213346"],
      primary: ["#005a9d", "#96c2f0"],
      "on-primary": ["#ffffff", "#0b121a"],
      rail: ["#0d263c", "#030c16"],
      "rail-on": ["#1f405e", "#15283a"],
      "rail-muted": ["#a8b6c4", "#a1acb8"],
    },
  },
  {
    name: "forest",
    label: "Forest",
    tokens: t(
      ["#e8f5e3", "#0f1e16"],
      ["#ffffff", "#182f23"],
      ["#f3fbf0", "#1e3b2c"],
      ["#c4e0ba", "#2f5440"],
      ["#d9eed2", "#274937"],
      ["#17603a", "#9be8b4"],
      ["#dcf5e2", "#1a3a2a"],
      ["#1a6a40", "#9be8b4"],
      ["#ffffff", "#0f1e16"],
    ),
    clear: {
      bg: ["#f0f6f1", "#0f1610"],
      panel: ["#ffffff", "#171f18"],
      "panel-2": ["#ebf2ec", "#1e271f"],
      line: ["#d6dfd7", "#313d33"],
      "neutral-fill": ["#e2ebe3", "#2a352c"],
      accent: ["#136239", "#9fcaad"],
      "accent-soft": ["#e0f2e6", "#24372a"],
      primary: ["#136239", "#9fcaad"],
      "on-primary": ["#ffffff", "#0a140e"],
      rail: ["#112a20", "#050e09"],
      "rail-on": ["#254537", "#192b23"],
      "rail-muted": ["#aab8b1", "#a3aea8"],
    },
  },
  {
    name: "berry",
    label: "Berry",
    tokens: t(
      ["#fde8f2", "#25101c"],
      ["#ffffff", "#36192a"],
      ["#fff3f8", "#442238"],
      ["#efc2d9", "#5e3350"],
      ["#f8d8e8", "#512a44"],
      ["#9c1757", "#ffa8d0"],
      ["#ffe0ee", "#40203a"],
      ["#a61b5e", "#ffa8d0"],
      ["#ffffff", "#25101c"],
    ),
    clear: {
      bg: ["#faf2f5", "#191114"],
      panel: ["#ffffff", "#231a1d"],
      "panel-2": ["#f6edf0", "#2c2125"],
      line: ["#e4d9dd", "#42353a"],
      "neutral-fill": ["#efe5e8", "#3a2e32"],
      accent: ["#9c1854", "#f6a1bb"],
      "accent-soft": ["#ffe5ec", "#482530"],
      primary: ["#9c1854", "#f6a1bb"],
      "on-primary": ["#ffffff", "#190e11"],
      rail: ["#361726", "#14060d"],
      "rail-on": ["#562c41", "#371d29"],
      "rail-muted": ["#c3adb7", "#b6a5ad"],
    },
  },
  {
    name: "tangerine",
    label: "Tangerine",
    tokens: t(
      ["#ffeedb", "#23150b"],
      ["#ffffff", "#342113"],
      ["#fff7ee", "#422b1a"],
      ["#f0cfab", "#5c4029"],
      ["#fae0c5", "#4f3521"],
      ["#9a3d08", "#ffbe85"],
      ["#ffe6cf", "#40291a"],
      ["#a6430b", "#ffbe85"],
      ["#ffffff", "#23150b"],
    ),
    clear: {
      bg: ["#faf3ec", "#1a120b"],
      panel: ["#ffffff", "#241b12"],
      "panel-2": ["#f7efe7", "#2d2218"],
      line: ["#e5dad0", "#43372b"],
      "neutral-fill": ["#f0e6dd", "#3b2f24"],
      accent: ["#973e16", "#ebad95"],
      "accent-soft": ["#ffe7dd", "#442a21"],
      primary: ["#973e16", "#ebad95"],
      "on-primary": ["#ffffff", "#190f0b"],
      rail: ["#332016", "#110906"],
      "rail-on": ["#51382b", "#32221b"],
      "rail-muted": ["#beb1ab", "#b2a8a4"],
    },
  },
  {
    name: "grape",
    label: "Grape",
    tokens: t(
      ["#efe8ff", "#18122a"],
      ["#ffffff", "#241c3f"],
      ["#f7f3ff", "#2f2552"],
      ["#d2c4f4", "#45386f"],
      ["#e2d8fb", "#3a2e60"],
      ["#5529b8", "#c9b8ff"],
      ["#e9e0ff", "#2e2456"],
      ["#5d2fc4", "#c9b8ff"],
      ["#ffffff", "#18122a"],
    ),
    clear: {
      bg: ["#f5f3fb", "#15121b"],
      panel: ["#ffffff", "#1e1b25"],
      "panel-2": ["#f1eef7", "#26222e"],
      line: ["#dedae6", "#3b3744"],
      "neutral-fill": ["#e9e6f1", "#332f3c"],
      accent: ["#6533b3", "#c4affd"],
      "accent-soft": ["#eee9ff", "#342b4a"],
      primary: ["#6533b3", "#c4affd"],
      "on-primary": ["#ffffff", "#12101a"],
      rail: ["#271942", "#0d0719"],
      "rail-on": ["#412f67", "#291f40"],
      "rail-muted": ["#b6b0ca", "#aca7bc"],
    },
  },
  {
    name: "slate",
    label: "Slate",
    tokens: t(
      ["#ebeff3", "#13171c"],
      ["#ffffff", "#1d232a"],
      ["#f5f7f9", "#252c35"],
      ["#cbd3dc", "#39434f"],
      ["#dee4ea", "#2f3844"],
      ["#2b4560", "#b7cbe0"],
      ["#dfe8f1", "#232e3b"],
      ["#304c6a", "#b7cbe0"],
      ["#ffffff", "#13171c"],
    ),
    clear: {
      bg: ["#f2f5f8", "#111417"],
      panel: ["#ffffff", "#1a1d21"],
      "panel-2": ["#eef0f4", "#212529"],
      line: ["#d9dde1", "#353a3f"],
      "neutral-fill": ["#e5e8ed", "#2e3237"],
      accent: ["#364960", "#b1bfd0"],
      "accent-soft": ["#e8edf4", "#2c3239"],
      primary: ["#364960", "#b1bfd0"],
      "on-primary": ["#ffffff", "#0b121a"],
      rail: ["#262c34", "#090b0f"],
      "rail-on": ["#3e4651", "#22272e"],
      "rail-muted": ["#b1b4ba", "#a8abaf"],
    },
  },
];

const BY_NAME = new Map<string, Theme>(THEMES.map((theme) => [theme.name, theme]));

export function isThemeName(value: unknown): value is ThemeName {
  return typeof value === "string" && BY_NAME.has(value);
}

export function themeLabel(name: string | null | undefined): string {
  return (name && BY_NAME.get(name)?.label) || "";
}

/**
 * CSS variables for the whole page in one of the looks, each following light and dark mode.
 * An unknown or missing theme gives nothing, so the colours of the style sheet apply.
 */
export function themeVars(name: string | null | undefined, look: Look): Record<string, string> {
  const theme = name ? BY_NAME.get(name) : undefined;
  if (!theme) return {};
  const pairs = Object.entries(look === "classic" ? theme.tokens : theme.clear);
  return Object.fromEntries(pairs.map(([token, [light, dark]]) => [`--${token}`, `light-dark(${light}, ${dark})`]));
}

function luminance(hex: string): number {
  const channel = (i: number) => {
    const v = parseInt(hex.slice(i, i + 2), 16) / 255;
    return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5);
}

/** WCAG contrast ratio of two #rrggbb colours. */
export function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

const CACHE_KEY = "aipm.colours";

const lookListeners = new Set<() => void>();

/** Calls back whenever the page is drawn in another look; returns how to stop that. */
export function onLookChange(tell: () => void): () => void {
  lookListeners.add(tell);
  return () => lookListeners.delete(tell);
}

/** The look the page is drawn in at the moment. */
export function pageLook(): Look {
  return document.documentElement.dataset.look === "classic" ? "classic" : "clear";
}

/**
 * Puts a look and a theme on the whole page. `project` names the project whose own theme this is;
 * without it the theme is the global one.
 */
export function applyPageTheme(name: string | null | undefined, look: Look, project?: string): void {
  const root = document.documentElement;
  const other = pageLook() !== look;
  root.dataset.look = look;
  if (other) for (const tell of lookListeners) tell();
  for (const token of CLEAR_TOKENS) root.style.removeProperty(`--${token}`);
  for (const [key, value] of Object.entries(themeVars(name, look))) root.style.setProperty(key, value);
  if (isThemeName(name)) root.dataset.palette = name;
  else delete root.dataset.palette;
  if (project) root.dataset.paletteOf = project;
  else delete root.dataset.paletteOf;
}

/**
 * Remembers the look, the global theme and each project's own theme for the next page load:
 * `theme.js` reads the cache before the app starts.
 */
export function rememberThemes(look: Look, global: string | null | undefined, projects: Array<{ handle: string; theme?: string | null }>): void {
  try {
    const entry = (name: string | null | undefined) => (isThemeName(name) ? { name, vars: themeVars(name, look) } : undefined);
    const cache = {
      look,
      global: entry(global),
      projects: Object.fromEntries(projects.flatMap((p) => (isThemeName(p.theme) ? [[p.handle, entry(p.theme)]] : []))),
    };
    localStorage.setItem(CACHE_KEY, JSON.stringify(cache));
  } catch {
    /* private mode: the page simply paints the default first */
  }
}

/**
 * The colours of a project for one part of the page (its card, an agent's question), for an element
 * that also says `data-theme-name`. What they do there is the look's business: the classic one tints
 * the surfaces, the clear one sets a mark in the project's colour.
 */
export function themeScope(name: string | null | undefined): Record<string, string> {
  const theme = name ? BY_NAME.get(name) : undefined;
  if (!theme) return {};
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(themeVars(name, "classic"))) out[key.replace("--", "--scope-")] = value;
  const [light, dark] = theme.clear.primary;
  out["--scope-mark"] = `light-dark(${light}, ${dark})`;
  return out;
}
