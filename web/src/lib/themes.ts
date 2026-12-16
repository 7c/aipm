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

export interface Theme {
  name: ThemeName;
  label: string;
  /** Each token as [light mode, dark mode]. */
  tokens: Record<ThemeToken, readonly [string, string]>;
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
 * CSS variables for a theme, each following light and dark mode. Set them on the page for
 * the global theme, or on any element to colour just that part (a project's card, say).
 * An unknown or missing theme gives nothing, so the surrounding colours apply.
 */
export function themeVars(name: string | null | undefined): Record<string, string> {
  const theme = name ? BY_NAME.get(name) : undefined;
  if (!theme) return {};
  const out: Record<string, string> = {};
  for (const token of THEME_TOKENS) {
    const [light, dark] = theme.tokens[token];
    out[`--${token}`] = `light-dark(${light}, ${dark})`;
  }
  return out;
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

/**
 * Puts a theme on the whole page and remembers it for the next visit: `theme.js` reads the
 * cache before the app starts. `project` names the project whose own theme this is; without
 * it the theme is the global one.
 */
export function applyPageTheme(name: string | null | undefined, project?: string): void {
  const root = document.documentElement;
  for (const token of THEME_TOKENS) root.style.removeProperty(`--${token}`);
  const vars = themeVars(name);
  for (const [key, value] of Object.entries(vars)) root.style.setProperty(key, value);
  if (isThemeName(name)) root.dataset.palette = name;
  else delete root.dataset.palette;
  if (project) root.dataset.paletteOf = project;
  else delete root.dataset.paletteOf;
}

/** Remembers the global theme and each project's own theme for the next page load. */
export function rememberThemes(global: string | null | undefined, projects: Array<{ handle: string; theme?: string | null }>): void {
  try {
    const entry = (name: string | null | undefined) => (isThemeName(name) ? { name, vars: themeVars(name) } : undefined);
    const cache = {
      global: entry(global),
      projects: Object.fromEntries(projects.flatMap((p) => (isThemeName(p.theme) ? [[p.handle, entry(p.theme)]] : []))),
    };
    localStorage.setItem(CACHE_KEY, JSON.stringify(cache));
  } catch {
    /* private mode: the page simply paints the default first */
  }
}

/**
 * A theme for one part of the page (a project's card, an agent's question): the theme's
 * variables, with surfaces inside it tinted in the theme's background colour so the part
 * stands out from its surroundings.
 */
export function themeScope(name: string | null | undefined): Record<string, string> {
  const vars = themeVars(name);
  if (!vars["--bg"]) return vars;
  return { ...vars, "--panel": vars["--bg"] };
}
