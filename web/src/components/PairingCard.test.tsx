import { focusManager, onlineManager, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Pairing, RoundStop } from "../api/client";
import { keys } from "../api/queries";
import { routes } from "../router";
import { makeDecision, makePairing } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

const macbook = makePairing();
const server2 = makePairing({ id: "pair_2", name: "build server", code: "BBBB-CCCC", address: "100.64.0.8" });
const iphone = makePairing({ id: "pair_3", kind: "browser", name: "Safari on iPhone", code: "FFFF-GGGG", address: "100.64.0.9" });

type Answer = { status?: number; json?: unknown };

/** The app, signed in to a server in remote mode where somebody asks to be let in. */
async function open(pairings: Pairing[], over: { authRequired?: boolean; tokens?: string[]; decisions?: number; stops?: RoundStop[]; route?: string } = {}) {
  const w = {
    pairings,
    calls: [] as Call[],
    client: newQueryClient(),
    /** What the server says to an answer instead of doing it. */
    trouble: undefined as Answer | Error | Promise<Answer> | undefined,
    sent: () => w.calls.filter((c) => /approve$|refuse$/.test(c.path)).map((c) => c.path.replace("/api/v1/pairings/", "")),
    /** The list changes on the server and the live stream says so. */
    change: async (next: Pairing[]) => {
      w.pairings = next;
      await act(async () => {
        await w.client.invalidateQueries({ queryKey: keys.pairings });
        await vi.advanceTimersByTimeAsync(1); // the query library tells the page in the next tick
      });
    },
  };
  const answer = (id: string, state: Pairing["state"]) => () => {
    if (w.trouble instanceof Error) throw w.trouble;
    if (w.trouble) return w.trouble;
    w.pairings = w.pairings.map((p) => (p.id === id ? { ...p, state } : p));
    return { status: 204 };
  };
  const table: Parameters<typeof mockApi>[0] = {
    "GET /api/v1/me": { json: { role: "human", auth_required: over.authRequired ?? true } },
    "GET /api/v1/overview": {
      json: { projects: [], decisions: Array.from({ length: over.decisions ?? 0 }, (_, i) => makeDecision({ id: `d${i}`, code: `D${i}` })), waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 },
    },
    "GET /api/v1/rounds": { json: { stops: over.stops ?? [], snoozed: 0 } },
    "GET /api/v1/pairings": () => ({ json: w.pairings }),
    "GET /api/v1/tokens": { json: (over.tokens ?? []).map((name, i) => ({ id: `tok_${i}`, name, created_at: "2026-11-18T10:00:00Z" })) },
  };
  for (const id of ["pair_1", "pair_2", "pair_3"]) {
    table[`POST /api/v1/pairings/${id}/approve`] = answer(id, "approved");
    table[`POST /api/v1/pairings/${id}/refuse`] = answer(id, "refused");
  }
  w.calls = mockApi(table);
  const router = createMemoryRouter(routes, { initialEntries: [over.route ?? "/"] });
  const view = render(
    <QueryClientProvider client={w.client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByTestId("nav-home");
  // A change that comes while the list is read for the first time would be lost in it.
  if (over.authRequired !== false) await waitFor(() => expect(w.client.getQueryData(keys.pairings)).toBeDefined());
  return { ...w, w, router, view };
}

const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
/** The button of the second question, once it takes an answer. */
const confirmAwake = async () => {
  const yes = await screen.findByTestId("confirm-ok");
  await pass(700);
  return yes;
};
const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const card = () => screen.findByTestId("pairing-card");
const button = (what: "approve" | "refuse") => screen.getByTestId(`pairing-${what}`) as HTMLButtonElement;
/** Asleep a button does nothing, but it can still have the focus. */
const asleep = (what: "approve" | "refuse") => button(what).getAttribute("aria-disabled") === "true";
const result = () => screen.findByTestId("pairing-result");
const sentence = () => screen.getByTestId("pairing-status").textContent;

/** Wait out the second in which nothing can be pressed, then press. */
async function press(what: "approve" | "refuse") {
  await card();
  await pass(1_050);
  await user.click(button(what));
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.setSystemTime(new Date("2026-11-19T10:00:20Z"));
});
afterEach(() => {
  focusManager.setFocused(undefined);
  onlineManager.setOnline(true);
  vi.useRealTimers();
});

describe("a machine that asks to be let in", () => {
  it("is shown on any page with its code, where it is and what it may do", async () => {
    await open([macbook], { route: "/board" });
    const c = await card();
    expect(c.dataset).toMatchObject({ id: "pair_1", kind: "agent", state: "waiting" });
    expect(within(c).getByRole("heading").textContent).toBe("“macbook” wants to connect");
    expect(c.textContent).toContain("Does its terminal show this code?");
    expect(screen.getByTestId("pairing-code").textContent).toBe("WDJB-MJHT");
    // The card asks for the human, with its outline and the face; the code in it is only there to be compared.
    expect([...new Set(amberIn(screen.getByTestId("pairing-card")))]).toEqual(["card-warn", "fill=var(--warn-fill)"]);
    expect(c.textContent).toMatch(
      /Asked 2\ds ago from 100\.64\.0\.7\. It can read every project and report work\. It can never answer for you\. You can revoke it any time\./,
    );
    expect(c.textContent).not.toContain("Full access");
    expect(screen.queryByTestId("pairing-close")).toBeNull();
  });

  it("is in the sticky header and takes no room, so the page does not move", async () => {
    await open([macbook]);
    const c = await card();
    const header = screen.getByRole("banner");
    expect(header.className).toContain("sticky");
    expect(header.contains(c)).toBe(true);
    const place = screen.getByTestId("pairing-place");
    expect(place.className.split(" ")).toEqual(expect.arrayContaining(["absolute", "top-full"]));
  });

  it("does not take the focus from what the human is doing", async () => {
    const { w } = await open([]);
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await w.change([macbook]);
    await card();
    await pass(1_500);
    expect(document.activeElement).toBe(link);
  });

  it("asks for no requests on a server that asks nobody for credentials", async () => {
    const { calls } = await open([macbook], { authRequired: false });
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/overview")).toBe(true));
    await pass(40_000);
    expect(calls.some((c) => c.path.startsWith("/api/v1/pairings"))).toBe(false);
    expect(screen.queryByTestId("pairing-card")).toBeNull();
  });

  it("ignores requests that were over before the page was opened", async () => {
    await open([{ ...macbook, state: "collected" }, { ...server2, state: "refused" }, { ...iphone, state: "approved" }]);
    await pass(100);
    expect(screen.queryByTestId("pairing-card")).toBeNull();
  });
});

describe("nothing is approved by accident", () => {
  it("wakes the buttons only after a second", async () => {
    const { sent } = await open([macbook]);
    await card();
    expect(asleep("approve")).toBe(true);
    expect(asleep("refuse")).toBe(true);
    fireEvent.click(button("approve"));
    await pass(900);
    expect(asleep("approve")).toBe(true);
    await pass(150);
    expect(asleep("approve")).toBe(false);
    expect(asleep("refuse")).toBe(false);
    expect(sent()).toEqual([]);
  });

  it.each([
    ["the window gets the focus back", () => window.dispatchEvent(new Event("focus"))],
    ["the page is visible again", () => document.dispatchEvent(new Event("visibilitychange"))],
  ])("puts them to sleep again when %s", async (_, happens) => {
    const { sent } = await open([macbook]);
    await card();
    await pass(1_050);
    expect(asleep("approve")).toBe(false);
    act(() => button("approve").focus());
    // The click that brings the window forward arrives together with the focus.
    act(() => {
      happens();
      button("approve").click();
    });
    expect(asleep("approve")).toBe(true);
    expect(sent()).toEqual([]);
    await pass(900);
    expect(asleep("approve")).toBe(true);
    await pass(150);
    expect(asleep("approve")).toBe(false);
    expect(sent()).toEqual([]);
  });

  it("leaves the focus on a button that falls asleep, so that no key meant for it reaches the page", async () => {
    const { sent } = await open([macbook]);
    await card();
    await pass(1_050);
    const approve = button("approve");
    act(() => approve.focus());
    // The human looks at the code in the terminal and comes back.
    fireEvent.blur(approve);
    act(() => void window.dispatchEvent(new Event("focus")));
    expect(asleep("approve")).toBe(true);
    expect(asleep("refuse")).toBe(true);
    // A browser takes the focus off a button that is disabled for real; jsdom does not.
    expect(approve.disabled).toBe(false);
    expect(button("refuse").disabled).toBe(false);
    expect(document.activeElement).toBe(approve);
    await user.keyboard("{Enter}");
    expect(sent()).toEqual([]);
    await pass(1_050);
    await user.keyboard("{Enter}");
    await result();
    expect(sent()).toEqual(["pair_1/approve"]);
  });

  it("leaves the focus where the human put it while the buttons slept", async () => {
    await open([macbook]);
    await card();
    await pass(1_050);
    act(() => button("approve").focus());
    act(() => void window.dispatchEvent(new Event("focus")));
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await pass(1_050);
    expect(document.activeElement).toBe(link);
    act(() => void window.dispatchEvent(new Event("focus")));
    act(() => link.blur());
    await pass(1_050);
    expect(document.activeElement).toBe(document.body);
  });

  it("keeps a request that ended on screen; the next one comes only after closing, with sleeping buttons", async () => {
    const { w, sent } = await open([macbook, server2]);
    await card();
    await pass(1_050);
    await w.change([{ ...macbook, state: "cancelled" }, server2]);
    expect((await result()).textContent).toContain("“macbook” gave up. Nothing was let in.");
    expect((await card()).dataset).toMatchObject({ id: "pair_1", state: "cancelled" });
    expect(screen.queryByTestId("pairing-approve")).toBeNull();
    expect(screen.queryByTestId("pairing-refuse")).toBeNull();
    await pass(10_000);
    expect((await card()).dataset.id).toBe("pair_1");

    await user.click(screen.getByTestId("pairing-close"));
    expect((await card()).dataset.id).toBe("pair_2");
    expect(screen.getByTestId("pairing-code").textContent).toBe("BBBB-CCCC");
    expect(asleep("approve")).toBe(true);
    await pass(1_050);
    expect(asleep("approve")).toBe(false);
    expect(sent()).toEqual([]);
  });

  it("never changes to another request by itself, whatever the list does", async () => {
    const { w } = await open([server2]);
    expect((await card()).dataset.id).toBe("pair_2");
    await w.change([macbook, server2]); // an older one turns up
    expect((await card()).dataset.id).toBe("pair_2");
    await w.change([macbook]); // and this one is gone
    expect((await card()).dataset.id).toBe("pair_2");
    expect((await result()).textContent).toContain("The code of “build server” ran out, or the server was restarted. Nothing was let in.");
  });
});

describe("answering", () => {
  it("approves, waits for the machine to pick it up and says that it is connected", async () => {
    const { w, sent } = await open([macbook]);
    await press("approve");
    expect((await result()).textContent).toContain("Approved. Waiting for “macbook” to pick it up…");
    expect(sent()).toEqual(["pair_1/approve"]);
    expect(screen.queryByTestId("confirm-dialog")).toBeNull();

    await w.change([{ ...macbook, state: "collected" }]);
    await waitFor(() => expect(screen.getByTestId("pairing-result").textContent).toContain("“macbook” is connected"));
    expect(within(await card()).getByRole("link").getAttribute("href")).toBe("/tokens");
    // It stays when the request itself is forgotten.
    await w.change([]);
    expect((await result()).textContent).toContain("“macbook” is connected");
    await user.click(screen.getByTestId("pairing-close"));
    expect(screen.queryByTestId("pairing-card")).toBeNull();
  });

  it("says when nobody picked it up", async () => {
    const { w } = await open([macbook]);
    await press("approve");
    await result();
    await w.change([]);
    expect((await result()).textContent).toContain("“macbook” never picked it up. Nothing was let in.");
  });

  it("refuses", async () => {
    const { sent } = await open([macbook]);
    await press("refuse");
    expect((await result()).textContent).toContain("“macbook” was refused. Nothing was let in.");
    expect(sent()).toEqual(["pair_1/refuse"]);
  });

  it("follows an answer given in another browser", async () => {
    const { w } = await open([macbook]);
    await card();
    await w.change([{ ...macbook, state: "collected" }]);
    expect((await result()).textContent).toContain("“macbook” is connected");
  });

  it("is not asked again by a list from before the answer", async () => {
    const { w, calls } = await open([macbook]);
    await press("approve");
    await result();
    // The list says what the server knows; a slow older answer is thrown away.
    await w.change(w.pairings);
    expect((await card()).dataset.state).toBe("approved");
    expect(calls.filter((c) => c.path === "/api/v1/pairings").length).toBeGreaterThan(1);
  });

  it("says when the server could not be told, and can be pressed again", async () => {
    const { w } = await open([macbook]);
    w.trouble = new TypeError("Failed to fetch");
    await press("approve");
    expect((await within(await card()).findByRole("alert")).textContent).toBe("Cannot reach the AIPM server.");
    w.trouble = undefined;
    await waitFor(() => expect(asleep("approve")).toBe(false));
    await user.click(button("approve"));
    expect((await result()).textContent).toContain("Approved.");
    expect(within(await card()).queryByRole("alert")).toBeNull();
  });

  it("shows how it ended when the request was over a moment before the answer", async () => {
    const { w } = await open([macbook]);
    await card();
    w.pairings = [];
    w.trouble = { status: 404, json: { error: { code: "not_found", message: "that request is over" } } };
    await press("approve");
    expect((await result()).textContent).toContain("ran out");
    expect(within(await card()).queryByRole("alert")).toBeNull();
  });

  it("does not say both that the server cannot be reached and what it did", async () => {
    const { w } = await open([macbook]);
    await card();
    // The approval arrived; the answer to it was lost on the way back.
    w.pairings = [{ ...macbook, state: "approved" }];
    w.trouble = new TypeError("Failed to fetch");
    await press("approve");
    expect((await result()).textContent).toContain("Approved. Waiting for “macbook”");
    expect(within(await card()).queryByRole("alert")).toBeNull();
  });

  it("says when something in between answered instead of AIPM", async () => {
    const { w } = await open([macbook]);
    w.trouble = { status: 404, json: {} };
    await press("approve");
    expect((await within(await card()).findByRole("alert")).textContent).toBe("Request failed (404)");
    expect((await card()).dataset.state).toBe("waiting");
  });

  it("says at once when this browser is offline, instead of answering later by itself", async () => {
    const { w, sent } = await open([macbook]);
    await card();
    onlineManager.setOnline(false);
    w.trouble = new TypeError("Failed to fetch");
    await press("approve");
    expect((await within(await card()).findByRole("alert")).textContent).toBe("Cannot reach the AIPM server.");
    expect(sent()).toHaveLength(1);
    w.trouble = undefined;
    act(() => onlineManager.setOnline(true));
    await pass(2_000);
    expect(sent()).toHaveLength(1);
    expect((await card()).dataset.state).toBe("waiting");
  });

  it.each(["approve", "refuse"] as const)("gives up on a server that does not answer, says so and can be pressed again: %s", async (what) => {
    const { w } = await open([macbook]);
    w.trouble = new Promise<never>(() => {});
    await press(what);
    await pass(14_000);
    expect(asleep(what)).toBe(true);
    expect(within(await card()).queryByRole("alert")).toBeNull();
    await pass(1_500);
    expect((await within(await card()).findByRole("alert")).textContent).toBe("The AIPM server did not answer in time.");
    expect(asleep("approve")).toBe(false);
    expect(asleep("refuse")).toBe(false);
    w.trouble = undefined;
    await user.click(button(what));
    expect((await result()).textContent).toContain(what === "approve" ? "Approved." : "was refused");
  });

  it("says what to do when refusing comes too late", async () => {
    const { w } = await open([macbook]);
    await card();
    w.pairings = [{ ...macbook, state: "collected" }];
    w.trouble = { status: 409, json: { error: { code: "conflict", message: "macbook already has its access; to take it away, revoke its token on the Agent tokens page" } } };
    await press("refuse");
    expect((await result()).textContent).toContain("“macbook” is connected");
    expect(within(await card()).getByRole("alert").textContent).toContain("revoke its token");
  });

  it("moves the focus to the result, and after closing back to where it was", async () => {
    await open([macbook]);
    await card();
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await pass(1_050);
    act(() => button("approve").focus());
    await user.keyboard("{Enter}");
    const said = await result();
    await waitFor(() => expect(document.activeElement).toBe(said));
    await user.click(screen.getByTestId("pairing-close"));
    expect(document.activeElement).toBe(link);
  });

  it("goes back to where the focus was also when a second question came in between", async () => {
    await open([iphone]);
    await card();
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await press("approve");
    await user.click(await confirmAwake());
    const said = await result();
    await waitFor(() => expect(document.activeElement).toBe(said));
    await user.click(screen.getByTestId("pairing-close"));
    expect(document.activeElement).toBe(link);
  });

  it("does not lose the focus when nothing was focused before, or when another request follows", async () => {
    const { w } = await open([macbook, server2]);
    await press("refuse");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByTestId("pairing-result")));
    await user.click(screen.getByTestId("pairing-close"));
    // The next request took the place of the one that was closed.
    const next = await card();
    expect(next.contains(document.activeElement)).toBe(true);
    expect(document.activeElement?.textContent).toBe("“build server” wants to connect");
    await press("refuse");
    await result();
    await user.click(screen.getByTestId("pairing-close"));
    expect(document.activeElement).toBe(screen.getByRole("main"));
    // And again, now that the focus comes from the page itself.
    await w.change([iphone]);
    await press("refuse");
    await result();
    await user.click(screen.getByTestId("pairing-close"));
    expect(document.activeElement).toBe(screen.getByRole("main"));
  });

  it("moves the focus to the result when the request ends under it, and leaves it alone otherwise", async () => {
    const { w } = await open([macbook, server2]);
    await card();
    await pass(1_050);
    act(() => button("approve").focus());
    await w.change([{ ...macbook, state: "cancelled" }, server2]);
    expect(document.activeElement).toBe(await result());

    await user.click(screen.getByTestId("pairing-close"));
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await w.change([{ ...server2, state: "cancelled" }]);
    await result();
    expect(document.activeElement).toBe(link);
  });
});

describe("on the rounds page, where one key answers an agent", () => {
  const question = (n: number): RoundStop => {
    const decision = makeDecision({ id: `d${n}`, code: `D${n}`, question: `Question ${n}?` });
    const { project_handle, project_name } = decision;
    return { id: `decision:d${n}`, kind: "question", project_handle, project_name, title: decision.question, waiting_seconds: 60, url: "/", decision, agent: "claude" };
  };
  const onRounds = async (request: Pairing) => {
    const w = await open([request], { route: "/rounds", stops: [question(1), question(2), question(3)] });
    await screen.findByTestId("round-stop");
    await card();
    await pass(1_050);
    return w;
  };
  const untouched = () => {
    expect(screen.getByTestId("round-progress").textContent).toBe("1 of 3");
    expect(screen.queryByTestId("round-undo")).toBeNull();
  };
  /** The result has been read for a while when the human goes to Close. */
  const toClose = async () => {
    await pass(1_050);
    act(() => screen.getByTestId("pairing-close").focus());
  };

  it("a key pressed in the card is not for the page, also on what is no button", async () => {
    await onRounds(macbook);
    act(() => button("approve").focus());
    await user.keyboard("2s");
    untouched();
    await user.keyboard("{Enter}");
    expect(document.activeElement).toBe(await result());
    await pass(1_050);
    await user.keyboard("{Enter}2s");
    untouched();
  });

  it("nor is one pressed while a question is open on top of it", async () => {
    await onRounds(iphone);
    await user.click(button("approve"));
    await screen.findByTestId("confirm-dialog");
    await user.keyboard("2s");
    untouched();
  });

  it("the second Enter on Close does nothing, wherever the focus went", async () => {
    await onRounds(macbook);
    act(() => button("refuse").focus());
    await user.keyboard("{Enter}");
    await result();
    await toClose();
    await user.keyboard("{Enter}{Enter}2");
    expect(screen.queryByTestId("pairing-card")).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("main"));
    untouched();
    // The human has seen by now that the card is gone.
    await pass(1_050);
    await user.keyboard("{Enter}");
    expect(screen.getByTestId("round-progress").textContent).toBe("2 of 3");
  });

  it("not even when it went back to a button of the page", async () => {
    await onRounds(macbook);
    act(() => screen.getByTestId("round-accept").focus());
    act(() => button("refuse").focus());
    await user.keyboard("{Enter}");
    await result();
    await toClose();
    await user.keyboard("{Enter}{Enter}");
    expect(document.activeElement).toBe(screen.getByTestId("round-accept"));
    untouched();
    await pass(1_050);
    await user.keyboard("{Enter}");
    expect(screen.getByTestId("round-progress").textContent).toBe("2 of 3");
  });

  it("nor does Enter that is still held down on Close, however long", async () => {
    await onRounds(macbook);
    act(() => screen.getByTestId("round-accept").focus());
    act(() => button("refuse").focus());
    await user.keyboard("{Enter}");
    await result();
    await toClose();
    await user.keyboard("{Enter}");
    const accept = screen.getByTestId("round-accept");
    expect(document.activeElement).toBe(accept);
    // A browser presses the button again with every repeat that nobody stops.
    const repeats = () => fireEvent.keyDown(accept, { key: "Enter", repeat: true });
    for (let i = 0; i < 5; i++) {
      expect(repeats()).toBe(false);
      await pass(500);
    }
    untouched();
    await pass(550);
    await user.keyboard("{Enter}");
    expect(screen.getByTestId("round-progress").textContent).toBe("2 of 3");
  });

  it("but Close works right after an answer, and so do the keys for the quick actions after Close", async () => {
    await onRounds(macbook);
    act(() => button("refuse").focus());
    await user.keyboard("{Enter}");
    await result();
    act(() => screen.getByTestId("pairing-close").focus());
    await user.keyboard("{Enter}");
    expect(screen.queryByTestId("pairing-card")).toBeNull();
    await user.keyboard("{Control>}k{/Control}");
    expect(await screen.findByTestId("palette-input")).toBeTruthy();
    untouched();
  });

  it("or to the words being written, where the human can go on typing at once", async () => {
    await onRounds(macbook);
    await user.click(screen.getByTestId("round-add-note"));
    await user.keyboard("only after");
    act(() => button("refuse").focus());
    await user.keyboard("{Enter}");
    await result();
    await toClose();
    await user.keyboard("{Enter}{Enter} the backup");
    const note = screen.getByTestId("round-note") as HTMLTextAreaElement;
    expect(document.activeElement).toBe(note);
    expect(note.value).toBe("only after the backup");
    untouched();
  });

  it("an answer given with the mouse leaves no key for the page either", async () => {
    const { w } = await onRounds(macbook);
    let arrives = (_: Answer) => {};
    w.trouble = new Promise((resolve) => (arrives = resolve));
    await user.click(button("approve"));
    act(() => button("approve").blur()); // Safari gives a button that is clicked no focus
    await user.keyboard("{Enter}");
    untouched();
    // The answer takes its time; what is pressed after it arrived counts as little.
    await pass(1_050);
    w.pairings = [{ ...macbook, state: "approved" }];
    await act(async () => arrives({ status: 204 }));
    await result();
    act(() => (document.activeElement as HTMLElement).blur());
    await user.keyboard("{Enter}");
    untouched();
    await pass(1_050);
    await user.keyboard("{Enter}");
    expect(screen.getByTestId("round-progress").textContent).toBe("2 of 3");
  });
});

describe("what the page did not see", () => {
  /** The computer sleeps: the time is another one afterwards, and nothing ran meanwhile. */
  const sleep = (minutes: number) => vi.setSystemTime(Date.now() + minutes * 60_000);

  it.each<[string, Pairing, string, string]>([
    ["a machine", macbook, "The request of “macbook” ended while this page was not looking. It may have been let in.", "See the agent tokens"],
    ["a browser", iphone, "The request of “Safari on iPhone” ended while this page was not looking. It may have been let in.", "See the signed-in browsers"],
  ])("does not claim that nothing was let in: %s", async (_, request, words, link) => {
    const { w } = await open([request]);
    await card();
    await pass(1_050);
    sleep(45); // approved on the phone meanwhile, and forgotten by the server since
    await w.change([]);
    expect((await result()).textContent).toBe(words);
    expect(sentence()).toBe(words);
    const a = within(await card()).getByRole("link");
    expect(a.textContent).toBe(link);
    expect(a.getAttribute("href")).toBe("/tokens");
  });

  it("nor that an approved one was never picked up", async () => {
    const { w } = await open([macbook]);
    await press("approve");
    await result();
    sleep(45);
    await w.change([]);
    expect((await result()).textContent).toBe("The request of “macbook” ended while this page was not looking. It may have been let in.");
  });

  it("keeps what it did see, however long the card stays open", async () => {
    const { w } = await open([macbook]);
    await card();
    await w.change([]);
    const words = "The code of “macbook” ran out, or the server was restarted. Nothing was let in.";
    expect((await result()).textContent).toBe(words);
    expect(within(await card()).queryByRole("link")).toBeNull();
    sleep(45);
    await w.change([server2]);
    expect((await result()).textContent).toBe(words);
  });
});

describe("a browser that asks to sign in", () => {
  it("is marked as full access and says what that means", async () => {
    await open([iphone]);
    const c = await card();
    expect(c.dataset.kind).toBe("browser");
    expect(c.textContent).toContain("Full access");
    expect(within(c).getByRole("heading").textContent).toBe("“Safari on iPhone” wants to sign in as you");
    expect(c.textContent).toContain("Does that browser show this code?");
    expect(c.textContent).toContain("from 100.64.0.9");
    expect(c.textContent).toContain("It can do everything you can: answer agents, delete projects, let others in.");
    expect(c.textContent).not.toContain("It can never answer for you");
  });

  it("is approved only after a second question, where Cancel has the focus", async () => {
    const { sent, w } = await open([iphone]);
    await press("approve");
    const dialog = await screen.findByTestId("confirm-dialog");
    expect(within(dialog).getByRole("heading").textContent).toBe("Let this browser act as you?");
    expect(dialog.textContent).toContain(
      "Approve only if you opened AIPM on that device yourself and see the code FFFF-GGGG on its screen now. " +
        "No agent ever needs this: if an agent, a message or a web page asked you to approve it, refuse.",
    );
    const yes = screen.getByTestId("confirm-ok");
    expect(yes.textContent).toBe("Yes, this is my browser");
    expect(yes.className).toContain("bg-bad");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByTestId("confirm-cancel")));
    expect(sent()).toEqual([]);

    await user.click(screen.getByTestId("confirm-cancel"));
    await waitFor(() => expect(screen.queryByTestId("confirm-dialog")).toBeNull());
    expect(sent()).toEqual([]);
    expect((await card()).dataset.state).toBe("waiting");

    await user.click(button("approve"));
    await user.click(await confirmAwake());
    expect((await result()).textContent).toContain("Approved. Waiting for “Safari on iPhone” to pick it up…");
    expect(sent()).toEqual(["pair_3/approve"]);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByTestId("pairing-result")));
    await w.change([{ ...iphone, state: "collected" }]);
    await waitFor(() => expect(screen.getByTestId("pairing-result").textContent).toContain("“Safari on iPhone” is signed in"));
  });

  it("does not take the second click of a double click on Approve for the second answer", async () => {
    const { sent } = await open([iphone]);
    await press("approve");
    const yes = await screen.findByTestId("confirm-ok");
    // On a low window the dialog's button can be right where Approve was.
    fireEvent.click(yes, { detail: 2 });
    // A phone may report two quick taps as two single ones.
    fireEvent.click(yes, { detail: 1 });
    await pass(300);
    fireEvent.click(yes, { detail: 1 });
    await pass(400);
    expect(screen.getByTestId("confirm-dialog")).toBeTruthy();
    expect(sent()).toEqual([]);
    fireEvent.click(yes, { detail: 1 });
    await result();
    expect(sent()).toEqual(["pair_3/approve"]);
  });

  it("is refused without a second question", async () => {
    const { sent } = await open([iphone]);
    await press("refuse");
    await result();
    expect(sent()).toEqual(["pair_3/refuse"]);
  });
});

describe("several requests", () => {
  it("shows one at a time, the oldest first, and how many there are", async () => {
    await open([macbook, server2, iphone]);
    const c = await card();
    expect(screen.getAllByTestId("pairing-card")).toHaveLength(1);
    expect(c.dataset.id).toBe("pair_1");
    expect(screen.getByTestId("pairing-count").textContent).toBe("1 of 3");
    await press("refuse");
    await result();
    expect(screen.getByTestId("pairing-count").textContent).toBe("2 more waiting");
  });

  it("does not count a single one", async () => {
    await open([macbook, { ...server2, state: "refused" }]);
    await card();
    expect(screen.queryByTestId("pairing-count")).toBeNull();
  });

  it("warns when two waiting requests use one name", async () => {
    const { w } = await open([macbook, { ...server2, name: "macbook" }, { ...iphone, name: "macbook", state: "refused" }]);
    const warning = "2 requests use this name. Approve only the one with your code.";
    expect((await card()).textContent).toContain(warning);
    await w.change([macbook, server2]);
    await waitFor(() => expect(screen.getByTestId("pairing-card").textContent).not.toContain("use this name"));
  });

  it("says when a token of that name exists", async () => {
    await open([macbook], { tokens: ["build1 claude", "macbook"] });
    const c = await card();
    await waitFor(() => expect(c.textContent).toContain("There is already a token called “macbook”. This one gets a number behind its name."));
  });

  it("says nothing about tokens when the name is new, and does not ask for them for a browser", async () => {
    const { calls } = await open([iphone], { tokens: ["Safari on iPhone"] });
    await card();
    await pass(100);
    expect(screen.getByTestId("pairing-card").textContent).not.toContain("already");
    expect(calls.some((c) => c.path === "/api/v1/tokens")).toBe(false);
  });
});

describe("telling that somebody asks", () => {
  it("says it once to a screen reader, with the code spelled, and not again as time passes", async () => {
    const { w } = await open([]);
    expect(sentence()).toBe("");
    await w.change([macbook]);
    await card();
    expect(screen.getByTestId("pairing-status").getAttribute("role")).toBe("status");
    expect(sentence()).toBe("“macbook” wants to connect. Its code: W D J B, M J H T.");
    const age = () => screen.getByTestId("pairing-card").querySelector("time")!.textContent;
    const before = age();
    await pass(45_000);
    await w.change([{ ...macbook, expires_in: 550 }]);
    expect(age()).not.toBe(before);
    expect(sentence()).toBe("“macbook” wants to connect. Its code: W D J B, M J H T.");
    // How it ended is said as well, as nobody pressed anything.
    await w.change([{ ...macbook, state: "cancelled" }]);
    expect(sentence()).toContain("“macbook” gave up");
  });

  it("does not say twice what the focus already reads after an answer", async () => {
    const { w } = await open([macbook]);
    await press("approve");
    await result();
    expect(sentence()).toBe("");
    await w.change([{ ...macbook, state: "collected" }]);
    await waitFor(() => expect(sentence()).toContain("“macbook” is connected"));
  });

  it("says that others wait while a request that ended is still on the card", async () => {
    const { w } = await open([macbook]);
    await card();
    await w.change([{ ...macbook, state: "collected" }]);
    expect(sentence()).toBe("“macbook” is connected.");
    await w.change([{ ...macbook, state: "collected" }, server2]);
    expect(sentence()).toBe("“macbook” is connected. 1 more request is waiting. Close this one to see it.");
    await w.change([{ ...macbook, state: "collected" }, server2, iphone]);
    expect(sentence()).toBe("“macbook” is connected. 2 more requests are waiting. Close this one to see the next.");
    await user.click(screen.getByTestId("pairing-close"));
    expect(sentence()).toBe("“build server” wants to connect. Its code: B B B B, C C C C.");
  });

  it("says it also right after an answer, when the focus reads the rest", async () => {
    const { w } = await open([macbook]);
    await press("refuse");
    await result();
    expect(sentence()).toBe("");
    await w.change([{ ...macbook, state: "refused" }, server2]);
    expect(sentence()).toBe("1 more request is waiting. Close this one to see it.");
  });

  it("counts waiting requests in the title together with open decisions", async () => {
    const { w } = await open([macbook, server2, { ...iphone, state: "refused" }], { decisions: 2 });
    await waitFor(() => expect(document.title).toBe("(4) AIPM"));
    expect(screen.getByTestId("needs-you-count").textContent).toBe("2need you");
    await w.change([]);
    await waitFor(() => expect(document.title).toBe("(2) AIPM"));
  });

  it("keeps the number in the title of a hidden tab true: a request that runs out is not announced", async () => {
    const { w, calls } = await open([{ ...macbook, expires_in: 20 }]);
    await waitFor(() => expect(document.title).toBe("(1) AIPM"));
    const reads = () => calls.filter((c) => c.path === "/api/v1/pairings").length;
    focusManager.setFocused(false);
    w.pairings = [];
    await pass(21_000);
    expect(document.title).toBe("AIPM");
    // With nobody waiting a hidden tab has nothing to look for; the live stream tells it of a new one.
    const before = reads();
    await pass(120_000);
    expect(reads()).toBe(before);
  });

  it("notifies of a new request when alerts are on, without the code", async () => {
    const shown: Array<{ title: string; body?: string; tag?: string }> = [];
    class FakeNotification {
      static permission = "granted";
      onclick: (() => void) | null = null;
      constructor(title: string, options: NotificationOptions) {
        shown.push({ title, body: options.body, tag: options.tag });
      }
      close() {}
    }
    vi.stubGlobal("Notification", FakeNotification);
    localStorage.setItem("aipm.notify", "1");
    const { w } = await open([macbook]);
    await card();
    // It was there when the page was opened: the human is looking at it.
    expect(shown).toEqual([]);
    await w.change([macbook, iphone]);
    await w.change([macbook, iphone]);
    expect(shown).toEqual([{ title: "AIPM: “Safari on iPhone” wants to sign in as you", body: "Open AIPM and compare the code.", tag: "pair_3" }]);
    expect(JSON.stringify(shown)).not.toContain("FFFF");
  });

  it("notifies of nothing when alerts are off", async () => {
    const made = vi.fn();
    vi.stubGlobal("Notification", Object.assign(made, { permission: "granted" }));
    const { w } = await open([]);
    await w.change([macbook]);
    await card();
    expect(made).not.toHaveBeenCalled();
  });
});

describe("room for the card", () => {
  it("keeps what gets the focus clear of the card while it is open", async () => {
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(240);
    await open([macbook]);
    await card();
    const taken = () => document.documentElement.style.getPropertyValue("--pairing-card");
    expect(taken()).toBe("240px");
    await press("refuse");
    await result();
    await user.click(screen.getByTestId("pairing-close"));
    expect(taken()).toBe("");
  });

  it("catches clicks where the buttons were for a moment, so that a second one does not hit the page below", async () => {
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(240);
    await open([macbook]);
    await press("refuse");
    await result();
    const shield = screen.getByTestId("pairing-shield");
    expect(shield.contains(await card())).toBe(true);
    expect(shield.style.minHeight).toBe("240px");
    await pass(1_100);
    expect(shield.style.minHeight).toBe("");
  });

  it("leaves the focus where the human was when Close is pressed twice", async () => {
    const { w } = await open([]);
    const link = screen.getByTestId("nav-docs");
    act(() => link.focus());
    await w.change([macbook]);
    await press("refuse");
    await result();
    await user.click(screen.getByTestId("pairing-close"));
    expect(document.activeElement).toBe(link);
    await user.click(screen.getByTestId("pairing-shield")); // the second press of a double click
    expect(document.activeElement).toBe(link);
  });

  it("goes on catching them for a moment after Close, also when that was a link", async () => {
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(240);
    const { w } = await open([macbook]);
    await card();
    await w.change([{ ...macbook, state: "collected" }]);
    await user.click(within(await card()).getByRole("link"));
    expect(screen.queryByTestId("pairing-card")).toBeNull();
    const shield = screen.getByTestId("pairing-shield");
    expect(shield.className).toContain("pointer-events-auto");
    expect(screen.getByTestId("pairing-place").style.height).toBe("240px");
    await pass(900);
    expect(screen.queryByTestId("pairing-shield")).not.toBeNull();
    await pass(200);
    expect(screen.queryByTestId("pairing-place")).toBeNull();
    // Somebody else who asks in that moment gets a card as usual.
    await w.change([server2]);
    expect((await card()).dataset.id).toBe("pair_2");
    await w.change([{ ...server2, state: "cancelled" }]);
    await user.click(screen.getByTestId("pairing-close"));
    await w.change([iphone]);
    expect((await card()).dataset.id).toBe("pair_3");
    expect(screen.getAllByTestId("pairing-place")).toHaveLength(1);
    await pass(1_100);
    expect((await card()).dataset.id).toBe("pair_3");
  });
});
