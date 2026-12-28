import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StrictMode } from "react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Pairing } from "../api/client";
import { keys } from "../api/queries";
import { takeLoginLink } from "../lib/loginLink";
import { routes } from "../router";
import { makePairing } from "../test/fixtures";
import { amberIn, mockApi, mockChannels, newQueryClient, type Call } from "../test/harness";

const SECRET = `aipm_ask_${"1".repeat(64)}`;
const asked = (over: object = {}) => ({
  status: 201,
  json: {
    id: "pair_1",
    kind: "browser",
    name: "Safari on iPhone",
    code: "WDJB-MJHT",
    secret: SECRET,
    expires_at: "2026-11-19T10:10:00Z",
    expires_in: 600,
    ...over,
  },
});
const over = { status: 404, json: { error: { code: "not_found", message: "that request is over" } } };
type Answer = { status?: number; json?: unknown };

/** A server in remote mode. A collect is held open, as the real one does, until the test answers it. */
function server(start: { role?: "human" | "none"; authRequired?: boolean } = {}) {
  const s = {
    role: start.role ?? "none",
    authRequired: start.authRequired ?? true,
    ask: (): Answer => asked(),
    /** Answers to "who am I" in turn, before the true one; "held" is never answered. */
    me: [] as Array<Error | "held">,
    /** Answers to collects in turn; a collect without one is held open. */
    answers: [] as Array<Answer | Error>,
    held: [] as Array<(a: Answer) => void>,
    calls: [] as Call[],
    to: (path: string) => s.calls.filter((c) => c.path === path),
    pairings: [] as Pairing[],
    cancel: (): Answer | Promise<Answer> => ({ status: 204 }),
    /** Keep the answer to a cancel back until the function that comes back is called. */
    holdCancel: () => {
      let done = () => {};
      const held = new Promise<Answer>((resolve) => (done = () => resolve({ status: 204 })));
      s.cancel = () => held;
      return () => done();
    },
    /** Answer the collect that is waiting now. */
    answer: (a: Answer) => act(async () => s.held.pop()!(a)),
    approve: () => {
      s.role = "human";
      return s.answer({ json: { state: "approved", name: "Safari on iPhone", expires_in: 500 } });
    },
  };
  s.calls = mockApi({
    "GET /api/v1/me": () => {
      const next = s.me.shift();
      if (next instanceof Error) throw next;
      return next ? new Promise<Answer>(() => {}) : { json: { role: s.role, auth_required: s.authRequired } };
    },
    "POST /api/v1/login": () => {
      s.role = "human";
      return { json: { role: "human", auth_required: true } };
    },
    "POST /api/v1/pairings": () => s.ask(),
    "POST /api/v1/pairings/collect": () => {
      const next = s.answers.shift();
      if (next instanceof Error) throw next;
      return next ?? new Promise<Answer>((resolve) => s.held.push(resolve));
    },
    "POST /api/v1/pairings/cancel": () => s.cancel(),
    "GET /api/v1/overview": { json: { projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 } },
    "GET /api/v1/pairings": () => ({ json: s.pairings }),
  });
  return s;
}

function openPage(client = newQueryClient()) {
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={createMemoryRouter(routes, { initialEntries: ["/"] })} />
    </QueryClientProvider>,
  );
}

const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const inTheApp = () => screen.findByTestId("nav-home");

async function askFromHere() {
  await user.click(await screen.findByTestId("pair-start"));
  await screen.findByTestId("pair-waiting");
}

/** Open the page, press the button and wait for the code. */
async function askFrom(s: ReturnType<typeof server>) {
  const view = openPage();
  await askFromHere();
  await waitFor(() => expect(s.to("/api/v1/pairings/collect")).not.toHaveLength(0));
  return view;
}

beforeEach(() => {
  // Time passes by itself, so that waiting for an element works, and can be moved on at will.
  vi.useFakeTimers({ shouldAdvanceTime: true });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
  takeLoginLink();
});

describe("the sign-in page", () => {
  it("says where you are and what to do, and asks for nothing before the button is pressed", async () => {
    const s = server();
    openPage();
    const page = await screen.findByTestId("sign-in");
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("AIPM");
    const text = page.textContent!;
    const order = [
      "This browser is not signed in yet.",
      "Ask a browser that is signed in",
      "First browser? On the server run aipm login and open the link it prints.",
      "Admin token",
      "Came to approve a machine? Sign in first, its request waits inside.",
    ].map((part) => text.indexOf(part));
    expect(order.every((at) => at >= 0)).toBe(true);
    expect([...order].sort((a, b) => a - b)).toEqual(order);
    // A phone's keyboard must not cover the button that needs none.
    expect(document.activeElement).toBe(document.body);
    await pass(5_000);
    expect(s.calls.map((c) => `${c.method} ${c.path}`)).toEqual(["GET /api/v1/me"]);
  });

  it("shows the code to compare and waits for the answer", async () => {
    const s = server();
    await askFrom(s);
    expect(s.to("/api/v1/pairings")[0]!.body).toEqual({ kind: "browser" });
    expect(s.to("/api/v1/pairings/collect")[0]!.body).toEqual({ secret: SECRET, wait: 25 });
    const view = screen.getByTestId("pair-waiting");
    expect(screen.getByTestId("pair-code").textContent).toBe("WDJB-MJHT");
    expect(view.textContent).toContain("aipm login");
    expect(view.textContent).not.toContain("aipm_ask_");
    // The button that was pressed is gone, so the focus went to what took its place.
    expect(view.contains(document.activeElement)).toBe(true);
    // Read letter by letter, not as a word.
    expect(view.textContent).toContain("W D J B, M J H T");
    // It waits for another browser; nothing here calls for the human in amber.
    expect(amberIn(view)).toEqual([]);
  });

  it("counts down the time that is left", async () => {
    const s = server();
    await askFrom(s);
    const left = () => screen.getByTestId("pair-left").textContent;
    expect(left()).toMatch(/^(10:00|9:5\d)$/);
    await pass(60_000);
    expect(left()).toMatch(/^(9:00|8:5\d)$/);
  });

  it("opens the app once somebody approved, and forgets the request", async () => {
    const s = server();
    await askFrom(s);
    await s.approve();
    await inTheApp();
    expect(screen.queryByTestId("sign-in")).toBeNull();
    expect(sessionStorage.length).toBe(0);
  });

  it("keeps waiting with the same code after a reload", async () => {
    const s = server();
    const first = await askFrom(s);
    first.unmount();
    openPage();
    expect((await screen.findByTestId("pair-code")).textContent).toBe("WDJB-MJHT");
    expect(s.to("/api/v1/pairings")).toHaveLength(1);
    await waitFor(() => expect(s.to("/api/v1/pairings/collect")).toHaveLength(2));
    expect((s.to("/api/v1/pairings/collect")[1]!.body as { secret: string }).secret).toBe(SECRET);
    await s.approve();
    await inTheApp();
  });

  it("says that the code ran out when the page is opened again too late", async () => {
    const s = server();
    const first = await askFrom(s);
    first.unmount();
    vi.setSystemTime(Date.now() + 11 * 60_000);
    openPage();
    expect((await screen.findByTestId("pair-ended")).textContent).toContain("ran out");
    expect(sessionStorage.length).toBe(0);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
  });

  it("can be cancelled, which takes the request back", async () => {
    const s = server();
    await askFrom(s);
    await user.click(screen.getByTestId("pair-cancel"));
    const start = await screen.findByTestId("pair-start");
    expect(document.activeElement).toBe(start);
    expect(s.to("/api/v1/pairings/cancel")[0]!.body).toEqual({ secret: SECRET });
    expect(sessionStorage.length).toBe(0);
    await pass(5_000);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
  });
});

describe("a browser that was signed out elsewhere and comes back", () => {
  it("does not start with who asked to be let in before that", async () => {
    const s = server({ role: "human" });
    s.pairings = [makePairing()];
    const client = newQueryClient();
    openPage(client);
    await screen.findByTestId("pairing-card");
    s.role = "none";
    await act(() => client.invalidateQueries({ queryKey: keys.me }));
    await askFromHere();
    // Approved on the phone and over by now.
    s.pairings = [];
    const seen: string[] = [];
    const watch = new MutationObserver(() => seen.push(screen.queryByTestId("pairing-card")?.textContent ?? ""));
    watch.observe(document.body, { childList: true, subtree: true });
    await s.approve();
    await inTheApp();
    await pass(1_000);
    watch.disconnect();
    expect(seen.filter(Boolean)).toEqual([]);
  });
});

describe("several tabs of one browser", () => {
  const lists = (s: ReturnType<typeof server>) => s.calls.filter((c) => c.method === "GET" && c.path === "/api/v1/pairings");
  const said = (heard: unknown[]) => heard.map((m) => (m as { t: string }).t);

  it("opens the app and takes its request back when another tab is signed in", async () => {
    const other = mockChannels().other("aipm-sign-in");
    const s = server();
    await askFrom(s);
    await pass(5_000);
    expect(said(other.heard)).toEqual([]);
    s.role = "human"; // by a link that opened in a new tab
    const cancel = s.holdCancel();
    act(() => other.say({ tab: "new", t: "in" }));
    // The other tab waits for this one before it asks who wants to be let in.
    expect(said(other.heard)).toEqual(["wait"]);
    await inTheApp();
    await pass(100);
    expect(s.to("/api/v1/pairings/cancel").map((c) => c.body)).toEqual([{ secret: SECRET }]);
    expect(said(other.heard)).toEqual(["wait"]);
    await act(async () => cancel());
    await waitFor(() => expect(said(other.heard)).toEqual(["wait", "in"]));
    expect(new Set(other.heard.map((m) => (m as { tab: string }).tab)).size).toBe(1);
    expect(JSON.stringify(other.heard)).not.toContain("aipm_ask_");
  });

  it("stays as it is when it cannot be opened after all", async () => {
    const other = mockChannels().other("aipm-sign-in");
    const s = server();
    await askFrom(s);
    s.me = [new TypeError("Failed to fetch")];
    act(() => other.say({ tab: "new", t: "in" }));
    await pass(1_000);
    expect(screen.getByTestId("pair-code").textContent).toBe("WDJB-MJHT");
    await s.approve();
    await inTheApp();
  });

  it("signed in here, with the admin token too: tells the others, and waits until they took their requests back", async () => {
    const other = mockChannels().other("aipm-sign-in");
    const s = server();
    s.pairings = [makePairing({ kind: "browser" })];
    openPage();
    await user.type(await screen.findByTestId("sign-in-token"), "the-admin-token{Enter}");
    await inTheApp();
    await waitFor(() => expect(said(other.heard)).toEqual(["in"]));
    act(() => other.say({ tab: "first", t: "wait" }));
    act(() => other.say({ tab: "second", t: "wait" }));
    await pass(1_000);
    act(() => other.say({ tab: "second", t: "in" }));
    await pass(500);
    expect(lists(s)).toHaveLength(0);
    s.pairings = [];
    act(() => other.say({ tab: "first", t: "in" }));
    await pass(100); // at once, not only when the time for it is over
    expect(lists(s)).toHaveLength(1);
    expect(screen.queryByTestId("pairing-card")).toBeNull();
  });

  it("reads the list in the end, also when the other tab never gets that far", async () => {
    const channels = mockChannels();
    const other = channels.other("aipm-sign-in");
    const s = server({ role: "human" });
    openPage();
    await inTheApp();
    await waitFor(() => expect(said(other.heard)).toEqual(["in"]));
    act(() => other.say({ tab: "stuck", t: "wait" }));
    await pass(2_000);
    expect(lists(s)).toHaveLength(0);
    await pass(1_100);
    await waitFor(() => expect(lists(s)).toHaveLength(1));
    expect([...channels.open]).toEqual([other.channel]);
  });

  it("hardly waits when there is no other tab", async () => {
    mockChannels();
    const s = server({ role: "human" });
    openPage();
    await inTheApp();
    await pass(450);
    await waitFor(() => expect(lists(s)).toHaveLength(1));
  });

  it("works alone in a browser that refuses the tabs a way to talk", async () => {
    vi.stubGlobal("BroadcastChannel", function () {
      throw new DOMException("denied", "SecurityError");
    });
    const s = server();
    await askFrom(s);
    await s.approve();
    await inTheApp();
    await waitFor(() => expect(lists(s)).toHaveLength(1));
  });
});

describe("a browser that keeps nothing for the page", () => {
  it("can still take its request back", async () => {
    const s = server();
    const no = () => {
      throw new DOMException("denied", "SecurityError");
    };
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(no);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(no);
    await askFrom(s);
    await user.click(screen.getByTestId("pair-cancel"));
    await screen.findByTestId("pair-start");
    expect(s.to("/api/v1/pairings/cancel").map((c) => c.body)).toEqual([{ secret: SECRET }]);
  });
});

describe("how a request to sign in ends", () => {
  it("refused: says so and offers a new code", async () => {
    const s = server();
    await askFrom(s);
    await s.answer({ json: { state: "refused", expires_in: 400 } });
    const ended = await screen.findByTestId("pair-ended");
    expect(ended.textContent).toContain("refused");
    expect(screen.queryByTestId("pair-waiting")).toBeNull();
    expect(sessionStorage.length).toBe(0);
    // The way in by admin token is still there.
    expect(screen.getByTestId("sign-in-token")).toBeTruthy();
    const again = screen.getByTestId("pair-again");
    expect(again.textContent).toBe("Get a new code");
    expect(document.activeElement).toBe(again);

    s.ask = () => asked({ code: "BBBB-CCCC", secret: `aipm_ask_${"2".repeat(64)}` });
    await user.click(again);
    expect((await screen.findByTestId("pair-code")).textContent).toBe("BBBB-CCCC");
    expect(screen.queryByTestId("pair-ended")).toBeNull();
  });

  it("no longer known to the server: the code ran out or the server was restarted", async () => {
    const s = server();
    await askFrom(s);
    await s.answer(over);
    expect((await screen.findByTestId("pair-ended")).textContent).toMatch(/ran out.*restarted/);
    expect(screen.getByTestId("pair-again")).toBeTruthy();
  });

  it("run out by its own count, also when the server cannot be reached", async () => {
    const s = server();
    s.ask = () => asked({ expires_in: 20 });
    s.answers = Array.from({ length: 50 }, () => new TypeError("Failed to fetch"));
    await askFrom(s);
    await pass(21_000);
    expect((await screen.findByTestId("pair-ended")).textContent).toContain("ran out");
  });

  it("too many requests: says to wait", async () => {
    const s = server();
    s.ask = () => ({ status: 429, json: { error: { code: "too_many_requests", message: "too many requests to be let in" } } });
    openPage();
    await user.click(await screen.findByTestId("pair-start"));
    expect((await screen.findByTestId("pair-ended")).textContent).toContain("Too many requests");
    expect(screen.getByTestId("pair-again")).toBeTruthy();
  });

  it("cannot ask: repeats what the server says, or that it cannot be reached", async () => {
    const s = server();
    s.ask = () => ({ status: 403, json: { error: { code: "forbidden", message: "open AIPM at https://aipm.example.com to sign in there" } } });
    openPage();
    await user.click(await screen.findByTestId("pair-start"));
    expect((await screen.findByTestId("pair-ended")).textContent).toContain("open AIPM at https://aipm.example.com");
    s.ask = () => {
      throw new TypeError("Failed to fetch");
    };
    await user.click(screen.getByTestId("pair-again"));
    await waitFor(() => expect(screen.getByTestId("pair-ended").textContent).toContain("Cannot reach the AIPM server"));
  });

  it.each(["Failed to fetch", "Load failed", "NetworkError when attempting to fetch resource."])(
    "no connection, as Chrome, Safari and Firefox call it: %s",
    async (words) => {
      const s = server();
      s.ask = () => {
        throw new TypeError(words);
      };
      openPage();
      await user.click(await screen.findByTestId("pair-start"));
      expect((await screen.findByTestId("pair-ended")).textContent).toBe("Cannot reach the AIPM server.");
    },
  );

  it.each(["TimeoutError", "AbortError"])("a request that was given up has words of its own, whatever the browser calls it: %s", async (name) => {
    const s = server();
    s.ask = () => {
      throw new DOMException("signal timed out", name);
    };
    openPage();
    await user.click(await screen.findByTestId("pair-start"));
    expect((await screen.findByTestId("pair-ended")).textContent).toBe("The AIPM server did not answer in time.");
  });

  it("let in, but the browser kept no cookie: says that instead of trying for ever", async () => {
    const s = server();
    await askFrom(s);
    await s.answer({ json: { state: "approved", expires_in: 400 } }); // and /me still says nobody
    expect((await screen.findByTestId("pair-ended")).textContent).toContain("cookies");
    await pass(5_000);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
  });

  it("looks first whether this browser is signed in by now, and opens the app then", async () => {
    const s = server();
    await askFrom(s);
    s.role = "human"; // with the admin token, in another tab
    await s.answer(over);
    await inTheApp();
  });

  it("looks first whether the server still asks for credentials at all", async () => {
    const s = server();
    openPage();
    await screen.findByTestId("pair-start");
    s.authRequired = false;
    s.role = "human";
    s.ask = () => ({ status: 409, json: { error: { code: "conflict", message: "this server asks nobody for credentials" } } });
    await user.click(screen.getByTestId("pair-start"));
    await inTheApp();
  });
});

describe("waiting through a bad connection", () => {
  it.each<[string, Answer | Error]>([
    ["no connection", new TypeError("Failed to fetch")],
    ["a proxy whose server is down", { status: 502, json: {} }],
    ["a 404 that is not AIPM's", { status: 404, json: {} }],
    ["too many requests", { status: 429, json: { error: { code: "too_many_requests", message: "slow down" } } }],
  ])("keeps the code and tries again: %s", async (_, trouble) => {
    const s = server();
    s.answers = [trouble, trouble];
    await askFrom(s);
    expect((await screen.findByTestId("pair-waiting")).textContent).toContain("Reconnecting…");
    expect(screen.getByTestId("pair-code").textContent).toBe("WDJB-MJHT");
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
    await pass(2_100);
    await pass(2_100);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(3);
    // The server answers again: nothing happened yet, and nothing is wrong any more.
    await s.answer({ json: { state: "waiting", expires_in: 500 } });
    await waitFor(() => expect(screen.getByTestId("pair-waiting").textContent).not.toContain("Reconnecting…"));
    await pass(1_100);
    await s.approve();
    await inTheApp();
  });

  it("does not say that it reconnects for as long as the server holds the next answer", async () => {
    const s = server();
    s.answers = [new TypeError("Failed to fetch")];
    await askFrom(s);
    expect((await screen.findByTestId("pair-waiting")).textContent).toContain("Reconnecting…");
    await pass(2_100);
    await pass(1_100);
    // An answer that is not held tells whether the server is there; only then is one held again.
    const waits = () => s.to("/api/v1/pairings/collect").map((c) => (c.body as { wait: number }).wait);
    expect(waits()).toEqual([25, 0]);
    await s.answer({ json: { state: "waiting", expires_in: 500 } });
    await waitFor(() => expect(screen.getByTestId("pair-waiting").textContent).not.toContain("Reconnecting…"));
    await pass(1_100);
    expect(waits()).toEqual([25, 0, 25]);
  });

  it("gives up on an answer that is overdue and asks again", async () => {
    const s = server();
    await askFrom(s);
    await pass(34_000);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
    await pass(4_000);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(2);
  });

  it.each([
    ["the page is looked at again", () => document.dispatchEvent(new Event("visibilitychange"))],
    ["the network is back", () => window.dispatchEvent(new Event("online"))],
  ])("asks again at once when %s", async (_, happens) => {
    const s = server();
    await askFrom(s);
    // A request from before the phone slept may never be answered.
    act(happens);
    await pass(10);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(2);
    expect(screen.getByTestId("pair-waiting").textContent).not.toContain("Reconnecting…");
    // Also while it was about to try again.
    s.answers = [new TypeError("Failed to fetch")];
    act(happens);
    await pass(10);
    expect(screen.getByTestId("pair-waiting").textContent).toContain("Reconnecting…");
    act(happens);
    await pass(10);
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(4);
  });

  it("asks at most once a second when the server does not hold the answer", async () => {
    const s = server();
    s.answers = Array.from({ length: 50 }, () => ({ json: { state: "waiting", expires_in: 500 } }));
    await askFrom(s);
    await pass(4_500);
    const n = s.to("/api/v1/pairings/collect").length;
    expect(n).toBeGreaterThanOrEqual(4);
    expect(n).toBeLessThanOrEqual(7);
  });
});

describe("a one-time sign-in link", () => {
  const follow = (secret = SECRET) => window.history.replaceState(null, "", `/#login=${secret}`);

  it("signs this browser in, and is off the address at once", async () => {
    const s = server();
    s.answers = [];
    follow();
    openPage();
    await waitFor(() => expect(s.to("/api/v1/pairings/collect")).toHaveLength(1));
    expect(window.location.hash).toBe("");
    expect(s.to("/api/v1/pairings/collect")[0]!.body).toEqual({ secret: SECRET, wait: 0 });
    expect(screen.getByTestId("sign-in").textContent).toContain("Signing you in");
    await s.approve();
    await inTheApp();
    expect(s.calls.some((c) => c.method === "POST" && c.path === "/api/v1/pairings")).toBe(false);
  });

  it("is used once, also when React mounts the page twice", async () => {
    const s = server();
    follow();
    render(
      <StrictMode>
        <QueryClientProvider client={newQueryClient()}>
          <RouterProvider router={createMemoryRouter(routes, { initialEntries: ["/"] })} />
        </QueryClientProvider>
      </StrictMode>,
    );
    await waitFor(() => expect(s.to("/api/v1/pairings/collect")).toHaveLength(1));
    await s.approve();
    await inTheApp();
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
  });

  it("says when it no longer works, with the other ways to sign in", async () => {
    const s = server();
    s.answers = [over];
    follow();
    openPage();
    expect((await screen.findByTestId("login-link-error")).textContent).toContain("This link no longer works");
    expect(screen.getByTestId("pair-start")).toBeTruthy();
    expect(screen.getByTestId("sign-in-token")).toBeTruthy();
    // Asking a signed-in browser takes the old news away.
    await user.click(screen.getByTestId("pair-start"));
    await screen.findByTestId("pair-waiting");
    expect(screen.queryByTestId("login-link-error")).toBeNull();
  });

  it("does not claim that the link is spent when the server could not be reached", async () => {
    const s = server();
    s.answers = [new TypeError("Failed to fetch")];
    follow();
    openPage();
    const error = await screen.findByTestId("login-link-error");
    expect(error.textContent).toBe("Cannot reach the AIPM server. Open the link again in a moment.");
  });

  it("does not claim it either when something in between answered instead of AIPM", async () => {
    const s = server();
    s.answers = [{ status: 404, json: {} }];
    follow();
    openPage();
    const error = await screen.findByTestId("login-link-error");
    expect(error.textContent).toBe("Request failed (404). Open the link again in a moment.");
  });

  it("says that a new link is needed when the browser kept no cookie, as this one is used up", async () => {
    const s = server();
    s.answers = [{ json: { state: "approved", expires_in: 400 } }]; // and /me still says nobody
    follow();
    openPage();
    expect((await screen.findByTestId("login-link-error")).textContent).toMatch(/cookies.*new link/);
  });

  describe("when only asking who this browser is now goes wrong", () => {
    /** The page knows that nobody is signed in; the link then works, and the next questions fail. */
    const followed = async (trouble: Array<Error | "held">) => {
      const s = server();
      openPage();
      await screen.findByTestId("pair-start");
      s.answers = [{ json: { state: "approved", expires_in: 400 } }];
      s.role = "human";
      s.me = trouble;
      follow();
      act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
      return s;
    };
    const lost = () => new TypeError("Failed to fetch");
    const YOU_ARE_IN = "You were let in, but the AIPM server cannot be reached. Reload this page.";

    it("asks again and opens the app", async () => {
      await followed([lost(), lost()]);
      expect((await screen.findByTestId("sign-in")).textContent).toContain("Signing you in…");
      await pass(2_100);
      await inTheApp();
    });

    it("does not blame the cookies or the link when it stays so", async () => {
      const s = await followed(Array.from({ length: 9 }, lost));
      await pass(2_100);
      expect((await screen.findByTestId("login-link-error")).textContent).toBe(YOU_ARE_IN);
      expect(s.to("/api/v1/me")).toHaveLength(1 + 3);
    });

    it("gives up when the server stays silent", async () => {
      await followed(["held", "held", "held"]);
      await pass(14_000);
      expect(screen.getByTestId("sign-in").textContent).toContain("Signing you in");
      await pass(1_500);
      expect((await screen.findByTestId("login-link-error")).textContent).toBe(YOU_ARE_IN);
    });
  });

  it("gives up on a server that does not answer, and says that the link may be used up by then", async () => {
    const s = server(); // and it holds the answer
    openPage();
    await screen.findByTestId("pair-start");
    s.me = ["held"];
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await pass(14_000);
    expect(screen.getByTestId("sign-in").textContent).toContain("Signing you in");
    await pass(16_500);
    expect((await screen.findByTestId("login-link-error")).textContent).toBe(
      "The AIPM server did not answer in time. Open the link again in a moment. If it no longer works, you need a new one.",
    );
    expect(screen.getByTestId("pair-start")).toBeTruthy();
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(1);
  });

  it("says that it no longer works also on a page that shows a code, and keeps the code", async () => {
    const s = server();
    await askFrom(s);
    // The page itself says to open a link here.
    expect(screen.getByTestId("pair-waiting").textContent).toContain("open the link it prints here");
    s.answers = [over];
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    expect((await screen.findByTestId("login-link-error")).textContent).toContain("This link no longer works");
    expect(screen.getByTestId("pair-code").textContent).toBe("WDJB-MJHT");
    await s.approve();
    await inTheApp();
  });

  it("takes the request of this page back before the app asks who wants to be let in", async () => {
    const s = server();
    await askFrom(s);
    s.role = "human";
    s.answers = [{ json: { state: "approved", expires_in: 500 } }];
    const cancel = s.holdCancel();
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await inTheApp();
    await pass(1_000);
    const read = () => s.calls.filter((c) => c.method === "GET" && c.path === "/api/v1/pairings");
    expect(s.to("/api/v1/pairings/cancel").map((c) => c.body)).toEqual([{ secret: SECRET }]);
    // Asked now, the server would still name this very browser.
    expect(read()).toHaveLength(0);
    await act(async () => cancel());
    await waitFor(() => expect(read()).toHaveLength(1));
  });

  it("asks in the end, also when the server never answers that the request is taken back", async () => {
    const s = server();
    await askFrom(s);
    s.role = "human";
    s.answers = [{ json: { state: "approved", expires_in: 500 } }];
    s.holdCancel();
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await inTheApp();
    const read = () => s.calls.filter((c) => c.method === "GET" && c.path === "/api/v1/pairings");
    await pass(14_000);
    expect(read()).toHaveLength(0);
    await pass(1_500);
    await waitFor(() => expect(read()).toHaveLength(1));
  });

  it("does not show the sign-in form for a moment between signing in and the app", async () => {
    const s = server();
    follow();
    const { container } = openPage();
    await waitFor(() => expect(s.held).toHaveLength(1));
    const seen: string[] = [];
    const watch = new MutationObserver(() => seen.push(container.textContent ?? ""));
    watch.observe(container, { childList: true, subtree: true, characterData: true });
    await s.approve();
    await inTheApp();
    watch.disconnect();
    expect(seen.length).toBeGreaterThan(0);
    expect(seen.filter((text) => text.includes("not signed in yet"))).toEqual([]);
  });

  it("opens the app when the answer was lost but the sign-in was not", async () => {
    const s = server();
    follow();
    openPage();
    await waitFor(() => expect(s.held).toHaveLength(1));
    s.role = "human";
    await s.answer(over);
    await inTheApp();
  });

  it("works when it is opened in a tab that already shows the sign-in page", async () => {
    const s = server();
    openPage();
    await screen.findByTestId("pair-start");
    // The browser does not load the page again for an address that differs only after the #.
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await waitFor(() => expect(s.to("/api/v1/pairings/collect")).toHaveLength(1));
    expect(window.location.hash).toBe("");
    await s.approve();
    await inTheApp();
  });

  it("is ignored in a browser that is signed in, and stays usable for another", async () => {
    const s = server({ role: "human" });
    follow();
    openPage();
    await inTheApp();
    expect(window.location.hash).toBe("");
    follow();
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    expect(window.location.hash).toBe("");
    // Nor is it kept for when this browser signs out.
    expect(takeLoginLink()).toBeNull();
    expect(s.to("/api/v1/pairings/collect")).toHaveLength(0);
  });
});
