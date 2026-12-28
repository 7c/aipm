import { focusManager, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "../lib/uiBuild";
import { routes } from "../router";
import { makeDecision } from "../test/fixtures";
import { mockApi, newQueryClient, type Call } from "../test/harness";

const MINUTE = 60_000;
const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const notice = () => screen.queryByTestId("update-notice");
const reload = () => screen.getByTestId("update-reload");
const later = () => screen.getByTestId("update-later");
const said = () => screen.getByTestId("update-status").textContent;
const asked = (calls: Call[]) => calls.filter((c) => c.path === "/api/v1/health").length;

/** The page as the server of build `loaded` sent it, and a server that has another one once told so. */
async function open(loaded: string | null, over: Parameters<typeof mockApi>[0] = {}, route = "/docs") {
  if (loaded !== null) {
    const mark = Object.assign(document.createElement("meta"), { name: "aipm-ui", content: loaded });
    document.head.append(mark);
  }
  const server = { build: loaded ?? "aaa", up: true };
  const calls = mockApi({
    "GET /api/v1/me": { json: { auth_required: false, role: "human" } },
    "GET /api/v1/overview": { json: { projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 } },
    "GET /api/v1/settings": { json: { theme: "sunny" } },
    "GET /api/v1/health": () => {
      if (!server.up) throw new TypeError("connection refused");
      return { json: { status: "ok", version: "0.1.0-dev", time: "2026-12-15T20:00:00Z", ui_build: server.build } };
    },
    ...over,
  });
  const client = newQueryClient();
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={createMemoryRouter(routes, { initialEntries: [route] })} />
    </QueryClientProvider>,
  );
  await screen.findByTestId("nav-home");
  return { server, calls, client };
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
});
afterEach(() => {
  document.querySelectorAll('meta[name="aipm-ui"]').forEach((m) => m.remove());
  focusManager.setFocused(undefined);
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("a tab that is older than the server", () => {
  it("asks from time to time, and says nothing while both are the same", async () => {
    const { calls } = await open("aaa");
    await waitFor(() => expect(asked(calls)).toBe(1));
    await pass(5 * MINUTE + 100);
    expect(asked(calls)).toBe(2);
    await pass(5 * MINUTE + 100);
    expect(asked(calls)).toBe(3);
    expect(notice()).toBeNull();
    expect(said()).toBe("");
  });

  it("offers to reload once the server has another web UI, and never does it by itself", async () => {
    const load = vi.spyOn(page, "reload").mockImplementation(() => {});
    const { server } = await open("aaa");
    await pass(1_000);
    expect(notice()).toBeNull();
    server.build = "bbb";
    await pass(5 * MINUTE + 100);
    expect(notice()?.textContent).toContain("AIPM was updated");
    expect(said()).toContain("AIPM was updated");
    await pass(30 * MINUTE);
    expect(load).not.toHaveBeenCalled();
    await user.click(reload());
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("asks at once when the live stream is back, as after a restart, and when the human returns to the tab", async () => {
    const { server, client, calls } = await open("aaa");
    await waitFor(() => expect(asked(calls)).toBe(1));
    server.build = "bbb";
    await act(() => client.invalidateQueries()); // what the stream does when it is open again
    await waitFor(() => expect(notice()).not.toBeNull());
    server.build = "aaa"; // the update was taken back
    await pass(6_000);
    act(() => focusManager.setFocused(false));
    act(() => focusManager.setFocused(true));
    await waitFor(() => expect(notice()).toBeNull());
  });

  it("says nothing about a server that does not answer", async () => {
    const { server, calls } = await open("aaa");
    await waitFor(() => expect(asked(calls)).toBe(1));
    server.up = false;
    await pass(5 * MINUTE + 100);
    expect(asked(calls)).toBeGreaterThan(1);
    expect(notice()).toBeNull();
  });

  it("does not ask where no build is written in the page, as on the dev server", async () => {
    const { calls } = await open(null, {}, "/board"); // the docs ask once, for the version they show
    await pass(6 * MINUTE);
    expect(asked(calls)).toBe(0);
    expect(notice()).toBeNull();
  });
});

describe("the notice does not get in the way", () => {
  async function shown(...args: Parameters<typeof open>) {
    const w = await open(...args);
    w.server.build = "bbb";
    await act(() => w.client.invalidateQueries());
    await waitFor(() => expect(notice()).not.toBeNull());
    return w;
  }

  it("lies over the page instead of moving it, and takes no focus", async () => {
    await open("aaa").then(async ({ server, client }) => {
      const link = screen.getByTestId("nav-docs");
      act(() => link.focus());
      server.build = "bbb";
      await act(() => client.invalidateQueries());
      await waitFor(() => expect(notice()).not.toBeNull());
      expect(document.activeElement).toBe(link);
    });
    expect(notice()!.className.split(" ")).toContain("fixed");
  });

  it("takes no press in the first second: it was meant for what was there before", async () => {
    const load = vi.spyOn(page, "reload").mockImplementation(() => {});
    await shown("aaa");
    fireEvent.click(reload());
    fireEvent.click(later());
    expect(load).not.toHaveBeenCalled();
    expect(notice()).not.toBeNull();
    await pass(1_050);
    fireEvent.click(reload());
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("takes none either in the first second after the human comes back to a tab that heard of it meanwhile", async () => {
    const load = vi.spyOn(page, "reload").mockImplementation(() => {});
    await shown("aaa");
    await pass(10_000); // nobody was looking
    fireEvent.focus(window);
    fireEvent.click(reload());
    expect(load).not.toHaveBeenCalled();
    await pass(1_050);
    fireEvent.click(reload());
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("leaves the focus where the human writes, so typing goes on after Later", async () => {
    await shown("aaa", {}, "/docs/api");
    const field = await screen.findByTestId<HTMLInputElement>("docs-filter");
    await user.type(field, "sno");
    await pass(1_050);
    await user.click(later());
    expect(notice()).toBeNull();
    expect(document.activeElement).toBe(field);
    await user.click(screen.getByTestId("update-shield")); // the second press of a double click
    expect(document.activeElement).toBe(field);
    await user.keyboard("oze");
    expect(field.value).toBe("snooze");
  });

  it("gives the focus back when Later was pressed with the keyboard", async () => {
    await shown("aaa");
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await pass(1_050);
    act(() => later().focus());
    await user.keyboard("{Enter}");
    expect(notice()).toBeNull();
    expect(document.activeElement).toBe(link);
  });

  it("keeps the focus on its button when the server is updated once more", async () => {
    const load = vi.spyOn(page, "reload").mockImplementation(() => {});
    const { server, client } = await shown("aaa");
    await pass(1_050);
    act(() => reload().focus());
    server.build = "ccc";
    await act(() => client.invalidateQueries());
    await pass(100);
    expect(document.activeElement).toBe(reload());
    await user.keyboard("{Enter}");
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("gives the focus back and catches clicks when the update is taken back", async () => {
    const { server, client } = await shown("aaa");
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await pass(1_050);
    act(() => reload().focus());
    server.build = "aaa";
    await act(() => client.invalidateQueries());
    await waitFor(() => expect(notice()).toBeNull());
    expect(document.activeElement).toBe(link);
    expect(screen.getByTestId("update-shield")).toBeTruthy();
    await pass(1_050);
    expect(screen.queryByTestId("update-shield")).toBeNull();
  });

  it("leaves its room at the end of the page when it goes, so the page does not jump", async () => {
    delete document.documentElement.dataset.noticeRoom;
    await shown("aaa");
    expect(document.documentElement.dataset.noticeRoom).toBe("");
    await pass(1_050);
    await user.click(later());
    expect(document.documentElement.dataset.noticeRoom).toBe("");
  });

  it("goes away for an hour on Later, and catches a second click meanwhile", async () => {
    await shown("aaa");
    await pass(1_050);
    await user.click(later());
    expect(screen.queryByRole("button", { name: "Reload" })).toBeNull();
    expect(said()).toBe("");
    expect(screen.getByTestId("update-shield").className.split(" ")).toContain("fixed");
    await pass(1_050);
    expect(screen.queryByTestId("update-shield")).toBeNull();
    await pass(50 * MINUTE);
    expect(notice()).toBeNull();
    await pass(11 * MINUTE);
    expect(notice()).not.toBeNull();
  });

  it("comes back before that when the server is updated once more", async () => {
    const { server } = await shown("aaa");
    await pass(1_050);
    await user.click(later());
    await pass(2_000);
    expect(notice()).toBeNull();
    server.build = "ccc";
    await pass(5 * MINUTE + 100);
    expect(notice()).not.toBeNull();
  });

  it("keeps its keys from the page: on the rounds Enter would answer an agent", async () => {
    const load = vi.spyOn(page, "reload").mockImplementation(() => {});
    const decision = makeDecision({ id: "dec_1", code: "D1", question: "Keep the old API?" });
    const stop = {
      id: "decision:dec_1",
      kind: "question",
      project_handle: "0x995",
      project_name: "payments-api",
      title: decision.question,
      waiting_seconds: 60,
      url: "/p/0x995/decisions?d=D1",
      decision,
    };
    const { calls } = await shown("aaa", { "GET /api/v1/rounds": { json: { stops: [stop], snoozed: 0 } } }, "/rounds");
    await screen.findByText("Keep the old API?");
    await pass(1_050);
    act(() => reload().focus());
    await user.keyboard("{Enter}");
    expect(load).toHaveBeenCalledTimes(1);
    act(() => later().focus());
    await user.keyboard("1");
    await user.keyboard("{Enter}");
    await user.keyboard("{Enter}"); // pressed twice
    await pass(500);
    expect(calls.filter((c) => c.method !== "GET")).toEqual([]);
  });
});
