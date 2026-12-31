import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, Schemas } from "../api/client";
import { routes } from "../router";
import { makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

type Token = Schemas["SecurityToken"];

// The human asked for tokens of the Security list's own (2026-12-31): with a name, read and
// write scopes, on and off, an end and addresses if wanted, to be seen again, and a prompt to copy.
const token = (over: Partial<Token> = {}): Token => ({
  id: "stk_1",
  name: "The checker",
  token: "aipmsec_0123456789abcdef0123456789abcdef",
  scopes: ["read", "write"],
  enabled: true,
  addresses: [],
  state: "usable",
  created_at: "2026-12-30T10:00:00Z",
  uses: 0,
  prompt: "You have a token for the Security list of an AIPM board.\n\nBoard: https://aipm.example.com\nToken: aipmsec_0123456789abcdef0123456789abcdef\n",
  ...over,
});
const reader = token({ id: "stk_2", name: "Reader", token: "aipmsec_fedcba9876543210fedcba9876543210", scopes: ["read"], expires_at: "2099-01-01T00:00:00Z", addresses: ["203.0.113.0/24"], uses: 3,
  last_used_at: "2026-12-31T09:00:00Z", last_used_from: "203.0.113.7" });

function open(list: Token[] = [token(), reader], more: Parameters<typeof mockApi>[0] = {}) {
  const overview: Overview = { projects: [makeProject({ attention: "idle", now: null })], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/security-tokens": { json: list },
    ...more,
  });
  const router = createMemoryRouter(routes, { initialEntries: ["/security/tokens"] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}
const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method);
const text = (e: Element) => e.textContent ?? "";
const rows = () => screen.getAllByTestId("token-row");

describe("the tokens for the Security list", () => {
  it("lists them with what each may do and how it stands, and hides their values", async () => {
    open();
    await waitFor(() => expect(rows()).toHaveLength(2));
    const [first, second] = rows();
    expect(text(within(first!).getByTestId("token-name"))).toBe("The checker");
    expect(text(within(first!).getByTestId("token-state"))).toBe("On");
    expect(text(within(first!).getByTestId("token-scopes"))).toBe("reads and writes");
    expect(text(within(first!).getByTestId("token-about"))).toContain("no end");
    expect(text(within(first!).getByTestId("token-about"))).toContain("from any address");
    expect(text(within(first!).getByTestId("token-about"))).toContain("not used yet");
    expect(text(within(second!).getByTestId("token-scopes"))).toBe("reads only");
    expect(text(within(second!).getByTestId("token-about"))).toContain("only from 203.0.113.0/24");
    expect(text(within(second!).getByTestId("token-about"))).toMatch(/used 3 times, last .* from 203\.0\.113\.7/);
    // A value is not read over a shoulder: hidden until asked for.
    const value = within(first!).getByTestId("token-value");
    expect(text(value)).toBe("aipmsec_••••••••••••cdef");
    expect(text(screen.getByTestId("security-tokens-page"))).not.toContain("0123456789abcdef0123");
    // Nothing here waits on the human: no amber.
    expect(amberIn(screen.getByTestId("security-tokens-page"))).toEqual([]);
    expect(screen.getByTestId("security-tokens-back").getAttribute("href")).toBe("/security");
  });

  it("shows a value when asked, and hides it again", async () => {
    const { user } = open();
    await waitFor(() => expect(rows()).toHaveLength(2));
    const row = rows()[0]!;
    await user.click(within(row).getByTestId("token-show"));
    expect(text(within(row).getByTestId("token-value"))).toBe("aipmsec_0123456789abcdef0123456789abcdef");
    expect(within(row).getByTestId("token-show").getAttribute("aria-pressed")).toBe("true");
    await user.click(within(row).getByTestId("token-show"));
    expect(text(within(row).getByTestId("token-value"))).toBe("aipmsec_••••••••••••cdef");
  });

  it("copies the prompt for the agent that gets the token, and the token alone", async () => {
    const { user } = open();
    const written = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    await waitFor(() => expect(rows()).toHaveLength(2));
    await user.click(within(rows()[0]!).getByTestId("token-copy-prompt"));
    expect(written).toHaveBeenLastCalledWith(token().prompt);
    await user.click(within(rows()[0]!).getByTestId("token-copy"));
    expect(written).toHaveBeenLastCalledWith("aipmsec_0123456789abcdef0123456789abcdef");
  });

  it("makes a token with a name, scopes, an end and addresses, and shows its value at once", async () => {
    const made = token({ id: "stk_9", name: "Night checker", token: "aipmsec_9999999999999999aaaaaaaaaaaaaaaa", scopes: ["read", "write"], addresses: ["203.0.113.7", "198.51.100.0/24"], expires_at: "2099-01-01T00:00:00Z" });
    const { user, calls } = open([reader], { "POST /api/v1/security-tokens": { status: 201, json: made } });
    await waitFor(() => expect(rows()).toHaveLength(1));
    const form = screen.getByTestId("token-new");
    // Nothing to make until it has a name.
    expect(within(form).getByTestId("token-new-make")).toHaveProperty("disabled", true);
    await user.type(within(form).getByTestId("token-new-name"), "Night checker");
    // Read is chosen to begin with; write is added.
    expect(within(form).getByTestId("token-new-read")).toHaveProperty("checked", true);
    await user.click(within(form).getByTestId("token-new-write"));
    await user.click(within(form).getByTestId("token-new-end"));
    await user.click(await screen.findByTestId("token-new-end-option-7"));
    await user.type(within(form).getByTestId("token-new-addresses"), "203.0.113.7, 198.51.100.0/24");
    const before = Date.now();
    await user.click(within(form).getByTestId("token-new-make"));
    await waitFor(() => expect(sent(calls, "POST")).toHaveLength(1));
    const body = sent(calls, "POST")[0]!.body as Schemas["SecurityTokenCreate"];
    expect(body.name).toBe("Night checker");
    expect(body.scopes).toEqual(["read", "write"]);
    expect(body.addresses).toEqual(["203.0.113.7", "198.51.100.0/24"]);
    const days = (Date.parse(body.expires_at!) - before) / (24 * 3600 * 1000);
    expect(days).toBeGreaterThan(6.99);
    expect(days).toBeLessThan(7.01);
    // The new one stands first, with its value shown: that is what the human came for.
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(text(within(rows()[0]!).getByTestId("token-value"))).toBe("aipmsec_9999999999999999aaaaaaaaaaaaaaaa");
    expect(text(within(rows()[1]!).getByTestId("token-value"))).toContain("••••");
    // And the form is empty for the next one.
    expect(within(form).getByTestId("token-new-name")).toHaveProperty("value", "");
  });

  it("makes nothing without something the token may do, and says so", async () => {
    const { user, calls } = open([]);
    const form = await screen.findByTestId("token-new");
    await user.type(within(form).getByTestId("token-new-name"), "Nothing");
    await user.click(within(form).getByTestId("token-new-read"));
    expect(text(form)).toContain("A token needs something it may do");
    expect(within(form).getByTestId("token-new-make")).toHaveProperty("disabled", true);
    expect(sent(calls, "POST")).toHaveLength(0);
    expect(screen.getByTestId("tokens-empty")).toBeTruthy();
  });

  it("shows what the server says of a token it does not take", async () => {
    const { user } = open([], { "POST /api/v1/security-tokens": { status: 400, json: { error: { code: "bad_request", message: '"example.com" is no address that a token can be bound to' } } } });
    const form = await screen.findByTestId("token-new");
    await user.type(within(form).getByTestId("token-new-name"), "Bound");
    await user.type(within(form).getByTestId("token-new-addresses"), "example.com");
    await user.click(within(form).getByTestId("token-new-make"));
    expect(await within(form).findByText(/is no address that a token can be bound to/)).toBeTruthy();
    // What was typed stays, to be put right.
    expect(within(form).getByTestId("token-new-name")).toHaveProperty("value", "Bound");
  });

  it("switches a token off and on", async () => {
    const { user, calls } = open([token()], { "PATCH /api/v1/security-tokens/stk_1": { json: token({ enabled: false, state: "off" }) } });
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(text(within(rows()[0]!).getByTestId("token-switch"))).toBe("Switch off");
    await user.click(within(rows()[0]!).getByTestId("token-switch"));
    await waitFor(() => expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security-tokens/stk_1", { enabled: false }]]));
    await waitFor(() => expect(text(within(rows()[0]!).getByTestId("token-state"))).toBe("Off"));
    expect(text(within(rows()[0]!).getByTestId("token-switch"))).toBe("Switch on");
    expect(rows()[0]!.getAttribute("data-state")).toBe("off");
  });

  it("changes a token: its name, what it may do, its end and its addresses, and keeps its value", async () => {
    const { user, calls } = open([reader], {
      "PATCH /api/v1/security-tokens/stk_2": { json: { ...reader, name: "Reader of nights", scopes: ["read", "write"], expires_at: null, addresses: [] } },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    const row = rows()[0]!;
    await user.click(within(row).getByTestId("token-edit"));
    const form = within(row).getByTestId("token-change");
    const name = within(form).getByTestId("token-change-name");
    expect(name).toHaveProperty("value", "Reader");
    expect(within(form).getByTestId("token-change-addresses")).toHaveProperty("value", "203.0.113.0/24");
    await user.type(name, " of nights");
    await user.click(within(form).getByTestId("token-change-write"));
    await user.click(within(form).getByTestId("token-change-end"));
    await user.click(await screen.findByTestId("token-change-end-option-never"));
    await user.clear(within(form).getByTestId("token-change-addresses"));
    await user.click(within(form).getByTestId("token-change-save"));
    await waitFor(() =>
      expect(sent(calls, "PATCH").map((c) => [c.path, c.body])).toEqual([["/api/v1/security-tokens/stk_2", { name: "Reader of nights", scopes: ["read", "write"], addresses: [], no_end: true }]]),
    );
    await waitFor(() => expect(text(within(row).getByTestId("token-name"))).toBe("Reader of nights"));
    expect(within(row).queryByTestId("token-change")).toBeNull();
    expect(text(within(row).getByTestId("token-about"))).toContain("no end");
  });

  it("leaves the end as it is unless another one is chosen", async () => {
    const { user, calls } = open([reader], { "PATCH /api/v1/security-tokens/stk_2": { json: reader } });
    await waitFor(() => expect(rows()).toHaveLength(1));
    await user.click(within(rows()[0]!).getByTestId("token-edit"));
    await user.click(within(rows()[0]!).getByTestId("token-change-save"));
    await waitFor(() => expect(sent(calls, "PATCH")).toHaveLength(1));
    const body = sent(calls, "PATCH")[0]!.body as Schemas["SecurityTokenPatch"];
    expect(body.expires_at).toBeUndefined();
    expect(body.no_end).toBeUndefined();
    expect(body.addresses).toEqual(["203.0.113.0/24"]);
  });

  it("removes a token after asking: it stops at once", async () => {
    const { user, calls } = open([token(), reader], { "DELETE /api/v1/security-tokens/stk_1": { status: 204 } });
    await waitFor(() => expect(rows()).toHaveLength(2));
    await user.click(within(rows()[0]!).getByTestId("token-remove"));
    const sure = await screen.findByRole("alertdialog");
    expect(text(sure)).toContain("Remove the token The checker?");
    expect(text(sure)).toContain("It stops working at once");
    expect(sent(calls, "DELETE")).toHaveLength(0);
    await user.click(within(sure).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(sent(calls, "DELETE").map((c) => c.path)).toEqual(["/api/v1/security-tokens/stk_1"]));
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(text(within(rows()[0]!).getByTestId("token-name"))).toBe("Reader");
  });

  it("says that a token has ended, without amber", async () => {
    open([token({ state: "ended", expires_at: "2026-12-01T00:00:00Z" })]);
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(text(within(rows()[0]!).getByTestId("token-state"))).toBe("Ended");
    expect(text(within(rows()[0]!).getByTestId("token-about"))).toContain("ended");
    expect(amberIn(rows()[0]!)).toEqual([]);
  });

  it("is reached from the Security list", async () => {
    mockApi({
      "GET /api/v1/overview": { json: { projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 3 } },
      "GET /api/v1/security": { json: [] },
      "GET /api/v1/security-tokens": { json: [] },
    });
    const router = createMemoryRouter(routes, { initialEntries: ["/security"] });
    render(
      <QueryClientProvider client={newQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByTestId("security-tokens-link"));
    expect(await screen.findByTestId("security-tokens-page")).toBeTruthy();
    expect(router.state.location.pathname).toBe("/security/tokens");
  });
});
