// @ts-expect-error The app has no types of Node; only this test reads files.
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it } from "vitest";
import {
  applyPageTheme,
  contrast,
  isThemeName,
  rememberThemes,
  THEME_TOKENS,
  themeLabel,
  THEMES,
  themeScope,
  themeVars,
} from "./themes";

const AA = 4.5;

describe("colour themes", () => {
  it("offers at least five, with the default first", () => {
    expect(THEMES.length).toBeGreaterThanOrEqual(5);
    expect(THEMES[0]!.name).toBe("sunny");
    expect(THEMES.map((t) => t.name)).toEqual(["sunny", "ocean", "forest", "berry", "tangerine", "grape", "slate"]);
    expect(new Set(THEMES.map((t) => t.label)).size).toBe(THEMES.length);
  });

  it("every theme defines every token for light and for dark mode", () => {
    for (const theme of THEMES) {
      for (const token of THEME_TOKENS) {
        const pair = theme.tokens[token];
        expect(pair, `${theme.name} ${token}`).toHaveLength(2);
        for (const hex of pair) expect(hex, `${theme.name} ${token}`).toMatch(/^#[0-9a-f]{6}$/);
      }
    }
  });

  it("themes look different from each other, so a project is recognised by its colour", () => {
    for (const mode of [0, 1] as const) {
      expect(new Set(THEMES.map((t) => t.tokens.bg[mode])).size).toBe(THEMES.length);
      expect(new Set(THEMES.map((t) => t.tokens.primary[mode])).size).toBe(THEMES.length);
    }
  });

  it("turns a theme into CSS variables that follow light and dark mode", () => {
    const vars = themeVars("ocean");
    expect(Object.keys(vars).sort()).toEqual(THEME_TOKENS.map((t) => `--${t}`).sort());
    expect(vars["--bg"]).toMatch(/^light-dark\(#[0-9a-f]{6}, #[0-9a-f]{6}\)$/);
    expect(themeVars(null)).toEqual({});
    expect(themeVars("neon")).toEqual({});
  });

  it("knows its names and labels", () => {
    expect(isThemeName("berry")).toBe(true);
    expect(isThemeName("neon")).toBe(false);
    expect(themeLabel("tangerine")).toBe("Tangerine");
    expect(themeLabel(undefined)).toBe("");
  });

  it("computes contrast the way WCAG does", () => {
    expect(contrast("#000000", "#ffffff")).toBeCloseTo(21, 0);
    expect(contrast("#777777", "#ffffff")).toBeCloseTo(4.48, 1);
  });
});

/** The value of a colour that is the same in every theme, from the style sheet: [light mode, dark mode]. */
function fixed(name: string): [string, string] {
  const css = readFileSync("src/look.css", "utf8");
  const value = css.match(new RegExp(`  --${name}: ([^;]+);`))?.[1] ?? "";
  const pair = value.match(/^light-dark\((#[0-9a-f]{6}), (#[0-9a-f]{6})\)$/);
  return pair ? [pair[1]!, pair[2]!] : [value, value];
}

describe("the colours of the page", () => {
  const modes = [0, 1] as const;

  it("keeps text readable and controls visible in every theme, in light and in dark mode", () => {
    for (const theme of THEMES) {
      for (const mode of modes) {
        const t = (token: keyof typeof theme.tokens) => theme.tokens[token][mode];
        const where = `${theme.name} ${mode === 0 ? "light" : "dark"}`;
        for (const surface of ["bg", "panel", "panel-2", "neutral-fill", "accent-soft"] as const) {
          expect(contrast(fixed("fg")[mode], t(surface)), `${where}: text on ${surface}`).toBeGreaterThanOrEqual(7);
          for (const words of ["muted", "accent"] as const) {
            const colour = words === "accent" ? t("accent") : fixed(words)[mode];
            expect(contrast(colour, t(surface)), `${where}: ${words} on ${surface}`).toBeGreaterThanOrEqual(AA);
          }
        }
        for (const surface of ["bg", "panel"] as const) {
          expect(contrast(fixed("faint")[mode], t(surface)), `${where}: faint text on ${surface}`).toBeGreaterThanOrEqual(AA);
          expect(contrast(fixed("ink")[mode], t(surface)), `${where}: the outline of a control on ${surface}`).toBeGreaterThanOrEqual(3);
          for (const status of ["warn", "info", "ok", "bad", "rev"]) {
            expect(contrast(fixed(status)[mode], t(surface)), `${where}: ${status} on ${surface}`).toBeGreaterThanOrEqual(AA);
          }
        }
        expect(contrast(t("on-primary"), t("primary")), `${where}: text on primary`).toBeGreaterThanOrEqual(AA);
        for (const surface of ["rail", "rail-on"] as const) {
          expect(contrast("#ffffff", t(surface)), `${where}: text on ${surface}`).toBeGreaterThanOrEqual(7);
          expect(contrast(t("rail-muted"), t(surface)), `${where}: muted text on ${surface}`).toBeGreaterThanOrEqual(AA);
        }
      }
    }
  });

  it("keeps a status readable on its own tint and on its fill", () => {
    for (const status of ["warn", "info", "ok", "bad", "rev"]) {
      for (const mode of modes) {
        expect(contrast(fixed(status)[mode], fixed(`${status}-soft`)[mode]), `${status} on its tint`).toBeGreaterThanOrEqual(AA);
        expect(contrast(fixed("on-fill")[mode], fixed(`${status}-fill`)[mode]), `text on the fill of ${status}`).toBeGreaterThanOrEqual(7);
      }
    }
  });

  it("has the first theme's colours in its style sheet, for a page that knows none yet", () => {
    for (const [token, pair] of Object.entries(THEMES[0]!.tokens)) expect(fixed(token), token).toEqual([...pair]);
  });

  it("tells the projects apart by their colour", () => {
    for (const mode of modes) expect(new Set(THEMES.map((t) => t.tokens.primary[mode])).size).toBe(THEMES.length);
  });
});

describe("the theme of the page", () => {
  const root = document.documentElement;
  afterEach(() => {
    applyPageTheme(null);
    localStorage.clear();
  });

  it("takes all colours of one theme away before it puts on those of the next", () => {
    applyPageTheme("ocean", "0x995");
    expect(root.dataset).toMatchObject({ palette: "ocean", paletteOf: "0x995" });
    expect(root.style.getPropertyValue("--rail")).toContain("light-dark(");
    applyPageTheme("neon");
    expect(root.dataset.palette).toBeUndefined();
    expect(root.dataset.paletteOf).toBeUndefined();
    expect(root.style.getPropertyValue("--rail")).toBe("");
  });

  it("is painted at once on the next visit", () => {
    const start = () => new Function(readFileSync("public/theme.js", "utf8"))();
    rememberThemes("ocean", [{ handle: "0x995", theme: "berry" }, { handle: "0x7aa" }]);
    start();
    expect(root.dataset).toMatchObject({ palette: "ocean" });
    expect(root.style.getPropertyValue("--bg")).toBe(themeVars("ocean")["--bg"]);
  });

  it("leaves out colours that an earlier version kept there: they were of a look that is gone", () => {
    const start = () => new Function(readFileSync("public/theme.js", "utf8"))();
    const old = { global: { name: "ocean", vars: { "--bg": "red" } }, projects: {} };
    for (const kept of [old, { ...old, look: "classic" }]) {
      localStorage.setItem("aipm.colours", JSON.stringify(kept));
      start();
      expect(root.style.getPropertyValue("--bg")).toBe("");
    }
  });

  it("gives a part of the page the mark of its project", () => {
    expect(themeScope("berry")).toEqual({ "--mark": themeVars("berry")["--primary"] });
    expect(themeScope(undefined)).toEqual({});
  });
});
