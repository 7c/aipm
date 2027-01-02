import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { routes } from "../router";
import { makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

type VersionMap = Schemas["VersionMap"];
type Day = Schemas["VersionDay"];

const none: Day = { level: 0 };
const days = (...last: Day[]): Day[] => [...Array.from({ length: 28 - last.length }, () => none), ...last];
const at = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();
/** The end of today by the clock of this browser, as the page asks for it. */
const midnight = () => {
  const d = new Date();
  d.setHours(24, 0, 0, 0);
  return d;
};

/** The 28 days up to the end of today, each from one midnight of this browser to the next. */
const edges = () =>
  Array.from({ length: 29 }, (_, i) => {
    const d = midnight();
    d.setDate(d.getDate() - (28 - i));
    return d.toISOString();
  });

const map = (over: Partial<VersionMap> = {}): VersionMap => ({
  from: edges()[0]!,
  until: midnight().toISOString(),
  days: 28,
  edges: edges(),
  server: "0.13.0-dev+1a2b3c4",
  newest: "0.12.0",
  machines: [
    { host: "attic", user: "root", agent: "claude", tools: "", plugin: "", level: 4, behind: "an aipm that says no version, older than the newest version (0.12.0)", last_at: at(-50), projects: [],
      days: days({ level: 4, tools: "", plugin: "" }, none, none) },
    { host: "build", user: "root", agent: "codex", tools: "0.12.0", plugin: "0.10.0", level: 2, behind: "files of 0.10.0, older than its aipm (0.12.0)", last_at: at(-3),
      projects: [{ handle: "0x222", name: "blog" }], days: days({ level: 2, tools: "0.12.0", plugin: "0.10.0" }) },
    { host: "mac", user: "ada", agent: "claude", tools: "0.12.0", plugin: "0.12.0", level: 1, last_at: at(-1),
      projects: [{ handle: "0x995", name: "payments-api" }, { handle: "0x222", name: "blog" }],
      days: days({ level: 3, tools: "0.11.0", plugin: "0.11.0" }, { level: 1, tools: "0.12.0", plugin: "0.12.0", before: ["0.11.0"] }, none, { level: 1, tools: "0.12.0", plugin: "0.12.0" }) },
  ],
  ...over,
});

function open(route: string, data: VersionMap = map()) {
  const overview: Overview = { projects: [makeProject({ attention: "idle", now: null })], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/versions": { json: data },
    "GET /api/v1/heatmap": { json: { from: at(-24), until: at(0), step_minutes: 60, edges: Array.from({ length: 25 }, (_, i) => at(i - 24)), together: { minutes: Array(24).fill(0), most: Array(24).fill(0), total_minutes: 0 }, projects: [] } },
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}
/** What an element says, with a space between what stands side by side in it. */
const text = (e: Element): string => {
  const parts: string[] = [];
  const walk = (n: Node) => {
    if (n.nodeType === Node.TEXT_NODE) parts.push(n.textContent ?? "");
    else n.childNodes.forEach(walk);
  };
  walk(e);
  return parts
    .map((p) => p.trim())
    .filter(Boolean)
    .join(" ")
    .replace(/ ([.;,:])/g, "$1");
};
const asked = (calls: Call[]) => calls.filter((c) => c.path === "/api/v1/versions");

describe("the version map", () => {
  it("has a row for each agent on each machine, with what it runs and where, those behind first", async () => {
    const { calls } = open("/heatmap/versions");
    const rows = await screen.findAllByTestId("version-row");
    expect(rows.map((r) => `${r.dataset.agent}@${r.dataset.host}:${r.dataset.level}`)).toEqual(["claude@attic:4", "codex@build:2", "claude@mac:1"]);
    const [attic, build, mac] = rows as [HTMLElement, HTMLElement, HTMLElement];
    expect(text(within(mac).getByTestId("version-name"))).toBe("Claude on mac");
    expect(text(within(mac).getByTestId("version-runs"))).toBe("aipm 0.12.0");
    expect(within(mac).queryByTestId("version-behind")).toBeNull();
    expect(within(mac).queryByTestId("version-run")).toBeNull();
    expect(within(mac).getByRole("link", { name: "payments-api" }).getAttribute("href")).toBe("/p/0x995");
    expect(within(mac).getByRole("link", { name: "blog" }).getAttribute("href")).toBe("/p/0x222");

    expect(text(within(build).getByTestId("version-runs"))).toBe("aipm 0.12.0 with files of 0.10.0");
    expect(text(within(build).getByTestId("version-behind"))).toBe("Behind: files of 0.10.0, older than its aipm (0.12.0)");
    expect(text(within(build).getByTestId("version-run"))).toBe("Run there: aipm install available Copy");

    expect(text(within(attic).getByTestId("version-runs"))).toBe("an aipm that says no version");
    expect(text(within(attic).getByTestId("version-run"))).toBe("Run there: go install github.com/7c/aipm/cmd/aipm@v0.12.0 then aipm install available Copy");
    // Behind is to be known here. It is not one of the things that wait for the human on this board.
    for (const row of rows) expect(amberIn(row)).toEqual([]);

    // Four weeks, a day each, ending with the day that is going on by the clock of this browser.
    await waitFor(() => expect(asked(calls).length).toBeGreaterThan(0));
    // The page names every day by its edges, the midnights of this browser: only it knows a day of 23 or 25 hours.
    const query = asked(calls)[0]!.search;
    const sent = query.get("edges")!.split(",").map((e) => new Date(e));
    expect(sent).toHaveLength(29);
    expect(sent.every((e) => e.getHours() === 0 && e.getMinutes() === 0)).toBe(true);
    const until = sent.at(-1)!;
    expect(until.getTime()).toBeGreaterThan(Date.now());
    expect(until.getTime() - Date.now()).toBeLessThanOrEqual(24 * 3_600_000);
    expect([query.has("days"), query.has("until")]).toEqual([false, false]);
  });

  it("says how many are behind, which version is the newest and what the board runs", async () => {
    open("/heatmap/versions");
    expect(text(await screen.findByTestId("versions-now"))).toBe("AIPM is set up in 3 agents on 3 machines. 2 are behind. The newest version is 0.12.0; this board runs 0.13.0-dev+1a2b3c4.");
    expect(text(screen.getByTestId("version-legend"))).toBe("What it ran that day: no sign up to date files older than the command older than 0.12.0 says no version");
  });

  it("says so when all are up to date, and when the board itself runs the newest version", async () => {
    const one = map().machines[2]!;
    open("/heatmap/versions", map({ server: "0.12.0", machines: [one] }));
    expect(text(await screen.findByTestId("versions-now"))).toBe("AIPM is set up in 1 agent on 1 machine. It is up to date. The newest version is 0.12.0.");
  });

  // The human, 2026-12-31: a machine counts as behind only when the agents' side changed.
  it("says since when nothing changed for agents, when a version changed only the board", async () => {
    open("/heatmap/versions", map({ newest: "0.12.0", enough: "0.11.0", machines: [{ ...map().machines[0]!, tools: "0.11.0", plugin: "0.11.0", level: 1, behind: null }] }));
    expect(text(await screen.findByTestId("versions-now"))).toBe(
      "AIPM is set up in 1 agent on 1 machine. It is up to date. The newest version is 0.12.0; this board runs 0.13.0-dev+1a2b3c4. For agents nothing changed since 0.11.0: a machine on that version or a newer one is up to date.",
    );
    expect(text(screen.getByTestId("version-legend"))).toContain("older than 0.11.0");
  });

  it("says nothing of that when the newest version is the one that changed things for agents", async () => {
    open("/heatmap/versions", map({ newest: "0.12.0", enough: "0.12.0" }));
    await screen.findByTestId("versions-now");
    expect(screen.queryByTestId("versions-enough")).toBeNull();
  });

  it("calls nobody behind when the server cannot say which version is the newest", async () => {
    open("/heatmap/versions", map({ server: "dev", newest: null, machines: [{ ...map().machines[0]!, level: 1, behind: null }] }));
    expect(text(await screen.findByTestId("versions-now"))).toBe("AIPM is set up in 1 agent on 1 machine. It is up to date. This server runs dev and cannot say which version is the newest, so nobody is called behind.");
    expect(screen.queryByTestId("version-run")).toBeNull();
  });

  it("has a cell for each day, and says what a machine ran on the day under the pointer or the keys", async () => {
    open("/heatmap/versions");
    const strip = await screen.findByTestId("version-strip-claude-mac");
    const cells = within(strip).getAllByTestId("version-day");
    expect(cells).toHaveLength(28);
    expect(cells.map((c) => c.dataset.level).join("")).toBe(`${"0".repeat(24)}3101`);
    expect(strip.getAttribute("role")).toBe("slider");
    expect(strip.getAttribute("aria-label")).toBe("Claude on mac: which AIPM it ran, day by day");
    expect(screen.queryByTestId("version-tip")).toBeNull();

    fireEvent.focus(strip);
    expect(text(screen.getByTestId("version-tip"))).toBe("aipm 0.12.0 Today so far");
    fireEvent.keyDown(strip, { key: "ArrowLeft" });
    expect(text(screen.getByTestId("version-tip"))).toBe("no sign Yesterday");
    fireEvent.keyDown(strip, { key: "ArrowLeft" });
    // The day it was updated.
    expect(text(screen.getByTestId("version-tip"))).toContain("aipm 0.11.0, then aipm 0.12.0");
    fireEvent.keyDown(strip, { key: "ArrowLeft" });
    expect(text(screen.getByTestId("version-tip"))).toContain("aipm 0.11.0");
    expect(strip.getAttribute("aria-valuetext")).toMatch(/: aipm 0\.11\.0$/);
    fireEvent.keyDown(strip, { key: "Escape" });
    expect(screen.queryByTestId("version-tip")).toBeNull();
  });

  it("copies what to run on a machine that is behind as one line", async () => {
    const { user } = open("/heatmap/versions");
    const written = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const attic = (await screen.findAllByTestId("version-row"))[0]!;
    await user.click(within(attic).getByRole("button", { name: "Copy what to run for Claude on attic" }));
    expect(written).toHaveBeenLastCalledWith("go install github.com/7c/aipm/cmd/aipm@v0.12.0 && aipm install available");
  });

  it("explains itself while no machine has said a version", async () => {
    open("/heatmap/versions", map({ machines: [] }));
    expect(await screen.findByText("No machine has said which AIPM it runs yet")).toBeTruthy();
    // Agents say it since 0.12; the record is the server's, and it begins with 0.13.
    expect(screen.getByText(/The server keeps it since version 0\.13, from the day it first ran that\./)).toBeTruthy();
    expect(screen.queryByTestId("version-legend")).toBeNull();
  });

  it("is one of two views of the Heatmap page, which stays the open entry of the navigation", async () => {
    const { user, router } = open("/heatmap");
    await screen.findByTestId("heatmap");
    expect(screen.getByTestId("heat-view-work").getAttribute("aria-current")).toBe("page");
    expect(screen.getByTestId("heat-view-versions").getAttribute("aria-current")).toBeNull();
    await user.click(screen.getByTestId("heat-view-versions"));
    await screen.findByTestId("versions");
    expect(router.state.location.pathname).toBe("/heatmap/versions");
    expect(screen.getByTestId("heat-view-versions").getAttribute("aria-current")).toBe("page");
    expect(screen.getByTestId("heat-view-work").getAttribute("aria-current")).toBeNull();
    expect(screen.getAllByTestId("nav-heatmap").some((n) => n.getAttribute("aria-current") === "page")).toBe(true);
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Heatmap");
    await user.click(screen.getByTestId("heat-view-work"));
    await screen.findByTestId("heatmap");
    expect(router.state.location.pathname).toBe("/heatmap");
  });
});
