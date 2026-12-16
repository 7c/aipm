import { describe, expect, it } from "vitest";
import { contrast, THEME_TOKENS, themeLabel, THEMES, themeVars, isThemeName } from "./themes";

// Text colours that stay the same in every theme: [light mode, dark mode].
const FG = ["#1d1b2e", "#f6f1e4"] as const;
const MUTED = ["#55516b", "#bcb8d1"] as const;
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

  it("keeps text readable in every theme, in light and in dark mode", () => {
    for (const theme of THEMES) {
      for (const mode of [0, 1] as const) {
        const t = (token: (typeof THEME_TOKENS)[number]) => theme.tokens[token][mode];
        const where = `${theme.name} ${mode === 0 ? "light" : "dark"}`;
        for (const surface of ["bg", "panel", "panel-2", "neutral-fill", "accent-soft"] as const) {
          expect(contrast(FG[mode], t(surface)), `${where}: text on ${surface}`).toBeGreaterThanOrEqual(7);
          expect(contrast(MUTED[mode], t(surface)), `${where}: muted text on ${surface}`).toBeGreaterThanOrEqual(AA);
          expect(contrast(t("accent"), t(surface)), `${where}: accent on ${surface}`).toBeGreaterThanOrEqual(AA);
        }
        expect(contrast(t("on-primary"), t("primary")), `${where}: text on primary`).toBeGreaterThanOrEqual(AA);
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
