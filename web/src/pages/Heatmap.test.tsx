import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import { makeSession } from "../test/fixtures";
import { amberIn, mockApi, renderApp } from "../test/harness";
import { Heatmap } from "./Heatmap";

type Map = Schemas["Heatmap"];
type Row = Schemas["HeatmapProject"];

const zeros = (n: number) => Array.from({ length: n }, () => 0);

/** Work in the steps counted from the end: { 0: 40 } is 40 minutes in the step that is going on. */
function heat(n: number, work: Record<number, number> = {}, most = 1): Row["heat"] {
  const minutes = zeros(n);
  for (const [back, m] of Object.entries(work)) minutes[n - 1 - Number(back)] = m;
  return { minutes, most: minutes.map((m) => (m > 0 ? most : 0)), total_minutes: minutes.reduce((a, b) => a + b, 0) };
}

const row = (over: Partial<Row>): Row => ({ id: "p1", handle: "0x995", name: "payments-api", theme: null, presence: "in_progress", last_sign_at: null, sessions: [], heat: heat(24), ...over });

/** Answers as the server does: the steps between the edges that the page asked for. */
function serve(projects: (steps: number) => Row[], together: (steps: number) => Row["heat"] = (n) => heat(n, { 0: 5, 3: 60 }, 2), counted: (asked: string[]) => string[] = (asked) => asked) {
  return mockApi({
    "GET /api/v1/heatmap": (call) => {
      const edges = counted(call.search.get("edges")!.split(","));
      const steps = edges.length - 1;
      const json: Map = { from: edges[0]!, until: edges.at(-1)!, step_minutes: Number(call.search.get("step_minutes")), edges, together: together(steps), projects: projects(steps) };
      return { json };
    },
  });
}

const busy = (n: number) => row({ sessions: [makeSession(), makeSession({ id: "codex:77", agent: "codex", native_id: "77", state: "idle" })], heat: heat(n, { 0: 5, 3: 60, 4: 10 }, 2) });
const quietOne = (n: number) => row({ id: "p2", handle: "0x7aa", name: "search", presence: "silent", heat: heat(n, { 9: 20 }) });
const none = (n: number) => row({ id: "p3", handle: "0x111", name: "old-site", presence: "silent", last_sign_at: "2026-11-01T10:00:00Z", heat: heat(n) });

const strip = (handle: string) => screen.findByTestId(`heat-strip-${handle}`);

describe("the heatmap", () => {
  it("says who is at work now, and shows a row of steps for each project", async () => {
    const calls = serve((n) => [busy(n), quietOne(n), none(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    expect((await screen.findByTestId("heat-now")).textContent).toContain("1 agent at work in 1 project now");
    const first = await strip("0x995");
    expect(within(first).getAllByTestId("heat-step")).toHaveLength(24);
    expect(within(first).getAllByTestId("heat-step").map((s) => s.dataset.level).join("")).toMatch(/^0{19}1400[1-4]$/);
    const line = screen.getByTestId("heat-row-0x995");
    expect(within(line).getByRole("link", { name: /payments-api/ }).getAttribute("href")).toBe("/p/0x995");
    expect(line.textContent).toContain("0x995");
    expect(within(line).getByTestId("heat-total").textContent).toContain("1h 15m");
    expect(within(line).getAllByTestId("agent-face").map((f) => f.dataset.mood)).toEqual(["working", "idle"]);
    // All projects together come first.
    expect(screen.getAllByTestId(/^heat-row-/)[0].textContent).toContain("All projects");
    // The page names every step by its edges: 24 hours of this browser's clock, up to the end of the one that is going on.
    const query = calls[0]!.search;
    expect(query.get("step_minutes")).toBe("60");
    const asked = query.get("edges")!.split(",").map((e) => new Date(e));
    expect(asked).toHaveLength(25);
    expect(asked.every((e) => e.getMinutes() === 0 && e.getSeconds() === 0)).toBe(true);
    expect(asked.at(-1)!.getTime()).toBeGreaterThan(Date.now());
    expect(asked.at(-1)!.getTime() - Date.now()).toBeLessThanOrEqual(3_600_000);
    expect(asked[24]!.getTime() - asked[0]!.getTime()).toBe(24 * 3_600_000);
    expect([query.has("until"), query.has("steps")]).toEqual([false, false]);
  });

  it("folds the projects in which nobody worked", async () => {
    serve((n) => [busy(n), none(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    await strip("0x995");
    expect(screen.queryByTestId("heat-row-0x111")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: /1 project without work in the last 24 hours/ }));
    expect(screen.getByRole("link", { name: /old-site/ }).getAttribute("href")).toBe("/p/0x111");
  });

  it("changes the range and keeps it in the address", async () => {
    const calls = serve((n) => [busy(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    await strip("0x995");
    await userEvent.click(screen.getByTestId("heat-range-week"));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toContain("/heatmap?range=week"));
    await waitFor(async () => expect(within(await strip("0x995")).getAllByTestId("heat-step")).toHaveLength(28));
    expect(calls.at(-1)!.search.get("step_minutes")).toBe("360");
    expect(screen.getByTestId("heat-legend").textContent).toContain("3h");
    await userEvent.click(screen.getByTestId("heat-range-day"));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toMatch(/^\/heatmap$/));
  });

  it("opens with the range of the address", async () => {
    const calls = serve((n) => [busy(n)]);
    renderApp(<Heatmap />, { route: "/heatmap?range=month" });
    await strip("0x995");
    expect(calls[0]!.search.get("step_minutes")).toBe("1440");
  });

  it("says what a step stands for, by the keys as well as by the pointer", async () => {
    serve((n) => [busy(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    const s = await strip("0x995");
    expect(screen.queryByTestId("heat-tip")).toBeNull();
    fireEvent.focus(s);
    expect(s.getAttribute("aria-valuetext")).toMatch(/since .*: 5m at work, up to 2 agents at once/);
    expect(screen.getByTestId("heat-tip").textContent).toContain("5m at work");
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    expect(screen.getByTestId("heat-tip").textContent).toContain("no agent at work");
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    expect(screen.getByTestId("heat-tip").textContent).toContain("1h at work, up to 2 agents at once");
    fireEvent.keyDown(s, { key: "Home" });
    expect(s.getAttribute("aria-valuenow")).toBe("1");
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    expect(s.getAttribute("aria-valuenow")).toBe("1");
    fireEvent.keyDown(s, { key: "End" });
    expect(s.getAttribute("aria-valuenow")).toBe("24");
    fireEvent.keyDown(s, { key: "Escape" });
    expect(screen.queryByTestId("heat-tip")).toBeNull();
    fireEvent.blur(s);

    s.getBoundingClientRect = () => ({ left: 100, width: 240, right: 340, top: 0, bottom: 20, height: 20, x: 100, y: 0, toJSON: () => "" });
    fireEvent.pointerMove(s, { clientX: 100 + 20 * 10 + 5 });
    expect(screen.getByTestId("heat-tip").textContent).toContain("1h at work");
    fireEvent.pointerLeave(s);
    expect(screen.queryByTestId("heat-tip")).toBeNull();
  });

  it("names each step by the edges that were counted, which are not all equally long", async () => {
    // The step before the one that is going on began an hour early: as long as two.
    serve(
      (n) => [busy(n)],
      undefined,
      (asked) => asked.map((e, i) => (i === asked.length - 3 ? new Date(new Date(e).getTime() - 3_600_000).toISOString() : e)),
    );
    renderApp(<Heatmap />, { route: "/heatmap" });
    const s = await strip("0x995");
    const clock = (d: Date) => d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
    const end = new Date();
    end.setHours(end.getHours(), 0, 0, 0); // where the step that is going on began
    const start = new Date(end.getTime() - 2 * 3_600_000);
    fireEvent.focus(s);
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    expect(screen.getByTestId("heat-tip").textContent).toContain(`${clock(start)} to ${clock(end)}`);
    // The one before it is shorter by that hour... it ends where this one begins.
    fireEvent.keyDown(s, { key: "ArrowLeft" });
    expect(screen.getByTestId("heat-tip").textContent).toContain(`to ${clock(start)}`);
  });

  it("keeps what a tap asked for until something else is tapped", async () => {
    serve((n) => [busy(n), quietOne(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    const s = await strip("0x995");
    s.getBoundingClientRect = () => ({ left: 0, width: 240, right: 240, top: 0, bottom: 20, height: 20, x: 0, y: 0, toJSON: () => "" });
    const touch = { pointerType: "touch", clientX: 205 };
    fireEvent.pointerDown(s, touch);
    fireEvent.pointerUp(s, touch);
    fireEvent.pointerLeave(s, touch);
    expect(screen.getByTestId("heat-tip").textContent).toContain("1h at work");
    fireEvent.pointerDown(document.body, touch);
    expect(screen.queryByTestId("heat-tip")).toBeNull();
    // A finger that scrolls the page did not ask.
    fireEvent.pointerDown(s, touch);
    fireEvent.pointerCancel(s, touch);
    expect(screen.queryByTestId("heat-tip")).toBeNull();
  });

  it("uses no amber where nobody needs the human", async () => {
    serve((n) => [busy(n), quietOne(n)]);
    renderApp(<Heatmap />, { route: "/heatmap" });
    await strip("0x995");
    expect(amberIn(screen.getByTestId("heatmap"))).toEqual([]);
  });

  it("says so when no agent is at work, and when there is no project yet", async () => {
    serve((n) => [quietOne(n)]);
    const { unmount } = renderApp(<Heatmap />, { route: "/heatmap" });
    expect((await screen.findByTestId("heat-now")).textContent).toContain("No agent is at work now");
    unmount();
    serve(() => [], (n) => heat(n));
    renderApp(<Heatmap />, { route: "/heatmap" });
    expect((await screen.findByTestId("empty-state")).textContent).toContain("No projects yet");
  });

  it("says what went wrong", async () => {
    mockApi({ "GET /api/v1/heatmap": { status: 500, json: { error: { code: "internal", message: "the disk is full" } } } });
    renderApp(<Heatmap />, { route: "/heatmap" });
    expect((await screen.findByTestId("error-note")).textContent).toContain("the disk is full");
  });
});
