import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  DrawnOrWritten,
  emphasisOf,
  emphasisWeightOf,
  followable,
  Markdown,
  nestingOf,
} from "./Markdown";

describe("an address in the text of an agent", () => {
  const here = "https://aipm.example.com";
  it("is followed when it is on the web, elsewhere, and has no login in it", () => {
    expect(followable("https://docs.example.org/plugkit#install", here)).toBe(
      true,
    );
    expect(followable("http://192.0.2.7:8080/status", here)).toBe(true);
  });
  it.each([
    ["into the board's own API", "/api/v1/projects/0x0b3/inbox"],
    [
      "to the board by its whole address",
      "https://aipm.example.com/api/v1/projects/0x0b3/inbox",
    ],
    ["to the board in other letters", "HTTPS://AIPM.EXAMPLE.COM/p/0x0b3"],
    ["without saying how", "//evil.example.com/a"],
    ["with a login", "https://deploy:secret@git.example.com/org/repo"],
    [
      "with a name before the host",
      "https://aipm.example.com@evil.example.com/",
    ],
    // Whole to whoever reads it alone, and a path of the board to the browser, which reads it
    // from the page it is on.
    ["into the board with one slash", "https:/api/v1/projects/0x0b3/inbox"],
    ["into the board with no slash", "https:api/v1/projects/0x0b3/inbox"],
    ["into the board with one slash, in other letters", "HTTPS:/p/0x0b3"],
    ["into the board with slashes the other way", "https:\\aipm.example.com\api\v1\me"],
    ["by mail", "mailto:someone@example.com"],
    ["to a chat", "irc://irc.example.com/room"],
    ["to a script", "javascript:alert(1)"],
    ["within the page", "#goals"],
    ["nowhere", ""],
    ["none", undefined],
  ])("is not followed when it leads %s", (_, href) => {
    expect(followable(href, here)).toBe(false);
  });

  it.each([
    ["by its name", "http://localhost:7717/api/v1/projects/0x0b3/inbox"],
    ["by its name with a dot", "http://LOCALHOST.:7717/p/0x0b3"],
    ["by a name below that", "http://board.localhost:7717/p/0x0b3"],
    ["by its number, short", "http://127.1:7717/p/0x0b3"],
    ["by another of its numbers", "http://127.0.0.2:7717/p/0x0b3"],
    ["by no number", "http://0.0.0.0:7717/p/0x0b3"],
    ["by its number of the newer kind", "http://[::1]:7717/p/0x0b3"],
  ])("is not followed to a board on this machine %s", (_, href) => {
    expect(followable(href, "http://127.0.0.1:7717/feedback")).toBe(false);
    expect(followable(href, "http://localhost:7717/feedback")).toBe(false);
  });

  it("is followed to something else on this machine, and from a board elsewhere", () => {
    expect(followable("http://localhost:3000/docs", "http://127.0.0.1:7717/feedback")).toBe(true);
    expect(followable("http://localhost:7717/docs", "https://aipm.example.com/feedback")).toBe(true);
  });

  it("reads an address as the browser will, from the page it is on", () => {
    // The page of these tests is on http, so this is a path of it to the browser.
    expect(new URL("http:/api/v1/me", document.baseURI).origin).toBe(window.location.origin);
    render(
      <Markdown>
        {"See [the inbox](http:/api/v1/projects/0x0b3/inbox), <http:/api/v1/me> and [the manual](https://docs.example.org)."}
      </Markdown>,
    );
    // What is followed is written out whole, as it was read.
    expect(screen.getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["https://docs.example.org/"]);
    expect(screen.getByText("(http:/api/v1/projects/0x0b3/inbox)")).not.toBeNull();
  });

  it("fetches a picture only from where a link may lead", () => {
    const { container } = render(
      <Markdown>
        {"![the inbox](/api/v1/projects/0x0b3/inbox) ![the same](http:/api/v1/projects/0x0b3/inbox) ![a chart](https://pictures.example.com/chart.png)"}
      </Markdown>,
    );
    const pictures = [...container.querySelectorAll("img")];
    expect(pictures.map((i) => i.getAttribute("src"))).toEqual(["https://pictures.example.com/chart.png"]);
    expect(pictures[0]!.getAttribute("alt")).toBe("a chart");
    expect(screen.getByText("(/api/v1/projects/0x0b3/inbox)")).not.toBeNull();
    expect(screen.getByText("(http:/api/v1/projects/0x0b3/inbox)")).not.toBeNull();
  });

  it("stands there as its words and where it would lead, and is no link", () => {
    render(
      <Markdown>
        {
          "See [its documents](/api/v1/projects/0x0b3/inbox), [the mirror](https://deploy:secret@git.example.com/org/repo) and [the manual](https://docs.example.org/plugkit)."
        }
      </Markdown>,
    );
    const links = screen.getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual([
      "https://docs.example.org/plugkit",
    ]);
    expect(links[0]!.getAttribute("target")).toBe("_blank");
    expect(links[0]!.getAttribute("rel")).toBe("noreferrer noopener");
    expect(screen.getByText(/its documents/)).not.toBeNull();
    expect(screen.getByText("(/api/v1/projects/0x0b3/inbox)")).not.toBeNull();
    expect(
      screen.getByText("(https://deploy:secret@git.example.com/org/repo)"),
    ).not.toBeNull();
  });

  it("does not follow the board's own address as the browser has it", () => {
    render(
      <Markdown>{`[the inbox](${window.location.origin}/api/v1/projects/0x0b3/inbox)`}</Markdown>,
    );
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByText(/the inbox/)).not.toBeNull();
  });

  it("is an address as written when nothing else was said about it", () => {
    render(
      <Markdown>
        {"<mailto:someone@example.com> and a [heading](#goals)"}
      </Markdown>,
    );
    expect(screen.queryByRole("link")).toBeNull();
    expect(
      screen.getByText(/mailto:someone@example.com/).textContent,
    ).not.toMatch(/\(mailto/);
    expect(screen.getByText(/heading/).textContent).not.toMatch(/#goals/);
  });
});

describe("a text that is nested deeper than a page can be drawn", () => {
  it("counts how deep a line is nested by the marks at its beginning", () => {
    expect(nestingOf(">>>> x")).toBe(4);
    expect(nestingOf("a - b > c")).toBe(0);
    expect(nestingOf(">".repeat(5000) + " x")).toBe(5000);
    // Never less than it is: the space between marks counts as room for a level, two signs each.
    expect(nestingOf("> > > quoted thrice")).toBe(4);
    expect(nestingOf("- - 1. 2) * + x")).toBe(8);
  });

  it("counts the levels that a line is indented by, below the lines before it", () => {
    expect(nestingOf("Plain words.\n\n- one\n  - two\n    - three")).toBe(3);
    expect(nestingOf("> - a\n>   - b\n>     - c")).toBe(4);
    // A tab is up to four signs wide.
    expect(nestingOf("- a\n\t- b\n\t\t- c")).toBe(5);
    // What is indented and begins with no mark opens nothing.
    expect(nestingOf("- a\n" + " ".repeat(400) + "more of a")).toBe(1);
  });

  it.each([
    ["spaces", (i: number) => "  ".repeat(i)],
    ["tabs", (i: number) => "\t".repeat(i)],
  ])("shows lists that %s put within each other three hundred times as written, at once", (_, indent) => {
    const text = Array.from({ length: 300 }, (_, i) => `${indent(i)}- level ${i}`).join("\n");
    expect(nestingOf(text)).toBeGreaterThanOrEqual(300);
    const began = performance.now();
    render(<Markdown>{text}</Markdown>);
    expect(performance.now() - began).toBeLessThan(2000);
    expect(screen.getByTestId("md-as-written").textContent).toContain("- level 299");
  });

  it.each([
    ["quotes", ">".repeat(5000) + " x"],
    ["lists", "- ".repeat(3300) + "x"],
    ["numbered lists", "1. ".repeat(2500) + "x"],
    ["quotes and lists", "> - ".repeat(1500) + "x"],
  ])(
    "shows %s within each other a thousand times as written, at once",
    (_, text) => {
      const began = performance.now();
      render(<Markdown>{text}</Markdown>);
      expect(performance.now() - began).toBeLessThan(2000);
      expect(screen.getByTestId("md-as-written").textContent).toContain(text);
      expect(screen.getByText(/cannot be drawn/)).not.toBeNull();
    },
  );

  it("draws what is nested as people nest", () => {
    render(
      <Markdown>
        {"> - one\n>   - two\n>     1. three\n\n> > a quote in a quote"}
      </Markdown>,
    );
    expect(screen.queryByTestId("md-as-written")).toBeNull();
    expect(screen.getAllByRole("list").length).toBe(3);
  });

  it("counts the marks of emphasis of a paragraph, and not those of code or of a list", () => {
    // By signs, not by runs: a run of two thousand stars opens a thousand levels.
    expect(emphasisOf("Plain *words* and **more** of ~~them~~.")).toBe(10);
    expect(emphasisOf("one *a*\n\ntwo *b* *c*\n\nthree")).toBe(4);
    expect(emphasisOf("snake_case_names and __init__ and _this_")).toBe(6);
    expect(emphasisOf("*".repeat(9999) + "x" + "*".repeat(9999))).toBe(19998);
    expect(
      emphasisOf(
        Array.from({ length: 900 }, (_, i) => `* item ${i}`).join("\n"),
      ),
    ).toBe(0);
    expect(
      emphasisOf(
        "```python\n" +
          "def __init__(self, *args, **kwargs): pass\n".repeat(300) +
          "```\n\nDone *now*.",
      ),
    ).toBe(2);
    // Each bullet of a list begins anew: emphasis does not reach from one into the next.
    expect(emphasisOf("- **One:** a\n".repeat(900))).toBe(4);
    expect(emphasisOf("Words.\n" + "  * *a* and *b*\n".repeat(900))).toBe(4);
    expect(emphasisOf("1. *a*\n1. *b* *c*")).toBe(4);
    expect(emphasisOf("~~~\n" + "*a ".repeat(500) + "\n~~~")).toBe(0);
    // A fence that is none: backticks in what follows it make it words.
    expect(emphasisOf("```a`b\n" + "*a ".repeat(500))).toBe(500);
    expect(emphasisOf("*a ".repeat(4000) + "x" + " a*".repeat(4000))).toBe(
      8000,
    );
  });

  it("does not take for a new beginning what only looks like one", () => {
    // Indented by four, a line goes on with the paragraph before it, whatever it begins with.
    expect(emphasisOf("Words\n" + "    - *a *a\n".repeat(1500))).toBe(3000);
    expect(emphasisOf("Words\n" + "\t- *a *a\n".repeat(1500))).toBe(3000);
    // So does a number other than 1, and a bullet with nothing behind it.
    expect(emphasisOf("Words\n" + "2. *a *a\n".repeat(1500))).toBe(3000);
    expect(emphasisOf("Words *a *a\n-\n*a *a")).toBe(4);
    // A row of a table is one only below its head, which is not looked for.
    expect(emphasisOf("Words\n" + "| *a *a |\n".repeat(1500))).toBe(3000);
    // Within a block that is left as it is, a fence is none: what comes after it counts.
    expect(emphasisOf("<!--\n```\n-->\n\n" + "*a ".repeat(3000))).toBe(3000);
    expect(emphasisOf("  <div>\n```\n\n" + "*a ".repeat(3000) + "\n```")).toBe(3000);
    // A fence ends also where its end is indented a little: what comes after it counts.
    expect(emphasisOf("```\ncode *a\n  ```\n" + "*a ".repeat(3000))).toBe(3000);
    expect(emphasisOf("~~~~\ncode *a\n   ~~~~~  \n" + "*a ".repeat(3000))).toBe(3000);
    // And not where it is indented as code is, or is shorter than its beginning.
    expect(emphasisOf("````\n" + "*a ".repeat(3000) + "\n    ````\n```\n")).toBe(0);
  });

  it("weighs what stands together by its square: deep costs more than long", () => {
    expect(emphasisWeightOf("*a*\n\n**b**")).toBe(4 + 16);
    expect(emphasisWeightOf("- *a*\n- *b*\n- *c*")).toBe(12);
    expect(emphasisWeightOf("*a ".repeat(1000))).toBe(1_000_000);
  });

  it("shows many paragraphs as written that are each nearly too deep, at once", () => {
    const deep = "*a ".repeat(600) + "x" + " a*".repeat(600);
    expect(emphasisOf(deep)).toBe(1200);
    const text = Array.from({ length: 12 }, () => deep).join("\n\n");
    const began = performance.now();
    render(<Markdown>{text}</Markdown>);
    expect(performance.now() - began).toBeLessThan(2000);
    expect(screen.getByTestId("md-as-written")).not.toBeNull();
  });

  it.each([
    ["a run of stars", "*".repeat(9999) + "x" + "*".repeat(9999)],
    ["a shorter run of stars", "*".repeat(4000) + "x" + "*".repeat(4000)],
    ["a fence that is none", "<!--\n```\n-->\n\n" + "*a ".repeat(3000) + "x" + " a*".repeat(3000)],
    ["lines that only look like a list", "Words\n" + "    - *a *a\n".repeat(1500) + "x" + " a*".repeat(3000)],
  ])("shows %s as written, at once", (_, text) => {
    const began = performance.now();
    render(<Markdown>{text}</Markdown>);
    expect(performance.now() - began).toBeLessThan(2000);
    expect(screen.getByTestId("md-as-written")).not.toBeNull();
  });

  it.each([
    ["a list of hundreds of points", Array.from({ length: 600 }, (_, i) => `- **Point ${i}:** what it *gives* and ~~took~~`).join("\n"), "li", 600],
    ["a table of hundreds of rows", "| Name | What |\n|---|---|\n" + Array.from({ length: 210 }, (_, i) => `| **row ${i}** | words |`).join("\n"), "tbody tr", 210],
    ["code within a point of a list", "- The files:\n\n  ```\n" + "  web/src/**/*.tsx internal/**/*_test.go\n".repeat(150) + "  ```\n", "pre", 1],
    ["a list of patterns for files", Array.from({ length: 150 }, () => "- `web/src/**/*.tsx` and `internal/**/*.go`").join("\n"), "li", 150],
  ])("draws %s", (_, text, what, count) => {
    const { container } = render(<Markdown>{text}</Markdown>);
    expect(screen.queryByTestId("md-as-written")).toBeNull();
    expect(container.querySelectorAll(what)).toHaveLength(count);
  });

  it.each([
    ["emphasis", "*a ".repeat(3000) + "x" + " a*".repeat(3000)],
    ["underlines", "_a ".repeat(3000) + "x" + " a_".repeat(3000)],
    ["what is struck out", "~~a ".repeat(2000) + "x" + " a~~".repeat(2000)],
  ])(
    "shows %s within each other a thousand times as written, at once",
    (_, text) => {
      const began = performance.now();
      render(<Markdown>{text}</Markdown>);
      expect(performance.now() - began).toBeLessThan(2000);
      expect(screen.getByTestId("md-as-written").textContent).toContain(text);
    },
  );

  it("draws a page with much emphasis and much code", () => {
    const text =
      Array.from(
        { length: 60 },
        (_, i) => `- **Point ${i}:** what it *gives* and ~~took~~`,
      ).join("\n") +
      "\n\n```\n" +
      "a_b = *c * __d__\n".repeat(400) +
      "```";
    const began = performance.now();
    render(<Markdown>{text}</Markdown>);
    expect(performance.now() - began).toBeLessThan(3000);
    expect(screen.queryByTestId("md-as-written")).toBeNull();
    expect(screen.getAllByRole("listitem")).toHaveLength(60);
  });

  it("shows a text as written when drawing it fails, and leaves the page around it", () => {
    const quiet = vi.spyOn(console, "error").mockImplementation(() => {});
    const Fails = (): never => {
      throw new RangeError("Maximum call stack size exceeded");
    };
    render(
      <div>
        <p>Around it</p>
        <DrawnOrWritten
          written={<pre data-testid="written">as it was written</pre>}
        >
          <Fails />
        </DrawnOrWritten>
      </div>,
    );
    expect(screen.getByText("Around it")).not.toBeNull();
    expect(screen.getByTestId("written").textContent).toBe("as it was written");
    quiet.mockRestore();
  });
});
