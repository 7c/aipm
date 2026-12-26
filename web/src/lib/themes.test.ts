// @ts-expect-error The app has no types of Node; only this test reads files.
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it } from "vitest";
import {
  applyPageTheme,
  contrast,
  isLook,
  isThemeName,
  LOOKS,
  pageLook,
  RAIL_TOKENS,
  rememberThemes,
  THEME_TOKENS,
  themeLabel,
  THEMES,
  themeScope,
  themeVars,
} from "./themes";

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
    for (const [look, tokens] of [["classic", THEME_TOKENS], ["clear", [...THEME_TOKENS, ...RAIL_TOKENS]]] as const) {
      const vars = themeVars("ocean", look);
      expect(Object.keys(vars).sort()).toEqual(tokens.map((t) => `--${t}`).sort());
      expect(vars["--bg"]).toMatch(/^light-dark\(#[0-9a-f]{6}, #[0-9a-f]{6}\)$/);
      expect(themeVars(null, look)).toEqual({});
      expect(themeVars("neon", look)).toEqual({});
    }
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

/** The value of a token of the clear look that is the same in every theme: [light mode, dark mode]. */
function clearToken(name: string): [string, string] {
  const css = readFileSync("src/look-clear.css", "utf8");
  const value = css.match(new RegExp(`  --${name}: ([^;]+);`))?.[1] ?? "";
  const pair = value.match(/^light-dark\((#[0-9a-f]{6}), (#[0-9a-f]{6})\)$/);
  return pair ? [pair[1]!, pair[2]!] : [value, value];
}

describe("the clear look", () => {
  const modes = [0, 1] as const;

  it("keeps text readable and controls visible in every theme, in light and in dark mode", () => {
    for (const theme of THEMES) {
      for (const mode of modes) {
        const t = (token: keyof typeof theme.clear) => theme.clear[token][mode];
        const where = `${theme.name} ${mode === 0 ? "light" : "dark"}`;
        for (const surface of ["bg", "panel", "panel-2", "neutral-fill", "accent-soft"] as const) {
          expect(contrast(clearToken("fg")[mode], t(surface)), `${where}: text on ${surface}`).toBeGreaterThanOrEqual(7);
          for (const words of ["muted", "accent"] as const) {
            const colour = words === "accent" ? t("accent") : clearToken(words)[mode];
            expect(contrast(colour, t(surface)), `${where}: ${words} on ${surface}`).toBeGreaterThanOrEqual(AA);
          }
        }
        for (const surface of ["bg", "panel"] as const) {
          expect(contrast(clearToken("faint")[mode], t(surface)), `${where}: faint text on ${surface}`).toBeGreaterThanOrEqual(AA);
          expect(contrast(clearToken("ink")[mode], t(surface)), `${where}: the outline of a control on ${surface}`).toBeGreaterThanOrEqual(3);
          for (const status of ["warn", "info", "ok", "bad", "rev"]) {
            expect(contrast(clearToken(status)[mode], t(surface)), `${where}: ${status} on ${surface}`).toBeGreaterThanOrEqual(AA);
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
        expect(contrast(clearToken(status)[mode], clearToken(`${status}-soft`)[mode]), `${status} on its tint`).toBeGreaterThanOrEqual(AA);
        expect(contrast(clearToken("on-fill")[mode], clearToken(`${status}-fill`)[mode]), `text on the fill of ${status}`).toBeGreaterThanOrEqual(7);
      }
    }
  });

  it("has the first theme's colours in its style sheet, for a page that knows none yet", () => {
    for (const [token, pair] of Object.entries(THEMES[0]!.clear)) expect(clearToken(token), token).toEqual([...pair]);
  });

  it("tells the projects apart by their colour", () => {
    for (const mode of modes) expect(new Set(THEMES.map((t) => t.clear.primary[mode])).size).toBe(THEMES.length);
  });
});

describe("the look of the page", () => {
  const root = document.documentElement;
  afterEach(() => {
    applyPageTheme(null, "clear");
    delete root.dataset.look;
    localStorage.clear();
  });

  it("is clear or classic, and clear while nobody has said so", () => {
    expect(LOOKS.map((l) => l.value)).toEqual(["clear", "classic"]);
    expect(isLook("classic")).toBe(true);
    expect(isLook("cartoon")).toBe(false);
    expect(pageLook()).toBe("clear");
  });

  it("takes all colours of one look away before it puts on those of the other", () => {
    applyPageTheme("ocean", "clear", "0x995");
    expect(root.dataset).toMatchObject({ look: "clear", palette: "ocean", paletteOf: "0x995" });
    expect(root.style.getPropertyValue("--rail")).toContain("light-dark(");
    applyPageTheme("ocean", "classic");
    expect(pageLook()).toBe("classic");
    expect(root.dataset.paletteOf).toBeUndefined();
    expect(root.style.getPropertyValue("--rail")).toBe("");
    expect(root.style.getPropertyValue("--bg")).toBe(themeVars("ocean", "classic")["--bg"]);
  });

  it("is painted at once on the next visit, with colours that belong to it", () => {
    const start = () => new Function(readFileSync("public/theme.js", "utf8"))();
    rememberThemes("classic", "ocean", [{ handle: "0x995", theme: "berry" }, { handle: "0x7aa" }]);
    root.dataset.look = "classic"; // as the server sends the page
    start();
    expect(root.dataset).toMatchObject({ look: "classic", palette: "ocean" });
    expect(root.style.getPropertyValue("--bg")).toBe(themeVars("ocean", "classic")["--bg"]);

    // Changed in another browser meanwhile: the page is right, and the colours kept here are not.
    applyPageTheme(null, "clear");
    start();
    expect(root.dataset.look).toBe("clear");
    expect(root.style.getPropertyValue("--bg")).toBe("");

    // What a version before the looks left there are colours of the classic one.
    localStorage.setItem("aipm.colours", JSON.stringify({ global: { name: "ocean", vars: { "--bg": "red" } }, projects: {} }));
    start();
    expect(root.dataset.look).toBe("clear");
    expect(root.style.getPropertyValue("--bg")).toBe("");
  });

  it("gives a part of the page its project's surfaces in one look and its mark in the other", () => {
    const scope = themeScope("berry");
    expect(scope["--scope-bg"]).toBe(themeVars("berry", "classic")["--bg"]);
    expect(scope["--scope-mark"]).toBe(themeVars("berry", "clear")["--primary"]);
    expect(Object.keys(scope).every((k) => k.startsWith("--scope-"))).toBe(true);
    expect(themeScope(undefined)).toEqual({});
  });
});
