import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { meansThisMachine } from "../components/ConnectCommand";
import { routes } from "../router";
import { mockApi, newQueryClient, type Call } from "../test/harness";
import type { AgentToken, SignedInBrowser } from "../api/client";
import { keys } from "../api/queries";

const emptyOverview = { projects: [], decisions: [], waiting: [], vault_asks: [], untracked_sessions: [], last_seq: 0 };

interface World {
  calls: Call[];
  user: ReturnType<typeof userEvent.setup>;
  state: { role: "human" | "none"; tokens: AgentToken[]; browsers: SignedInBrowser[] };
  client: ReturnType<typeof newQueryClient>;
}

function open(route: string, start: { role: "human" | "none"; authRequired: boolean }): World {
  const state: World["state"] = {
    role: start.role,
    tokens: [
      { id: "tok_build", name: "build1 claude", created_at: "2026-11-18T10:00:00Z", last_used_at: "2026-11-19T09:00:00Z" },
      { id: "tok_local", name: "agents on this machine (studio)", created_at: "2026-11-18T09:00:00Z", last_used_at: null },
    ],
    browsers: [
      { id: "brw_here", name: "Firefox on Linux", address: "100.64.0.2", created_at: "2026-11-17T09:00:00Z", expires_at: "2026-12-17T09:00:00Z", current: true },
      { id: "brw_phone", name: "Safari on iPhone", address: "100.64.0.9", created_at: "2026-11-18T09:00:00Z", expires_at: "2026-12-18T09:00:00Z", current: false },
      { id: "brw_old", name: "A browser", address: null, created_at: "2026-11-01T09:00:00Z", expires_at: "2026-12-01T09:00:00Z", current: false },
    ],
  };
  const guarded = (json: unknown) => () => (start.authRequired && state.role !== "human" ? { status: 401, json: { error: { code: "unauthorized", message: "sign in" } } } : { json });
  const calls = mockApi({
    "GET /api/v1/me": () => ({ json: { role: start.authRequired ? state.role : "human", auth_required: start.authRequired } }),
    "POST /api/v1/login": (call) => {
      if ((call.body as { token: string }).token !== "the-admin-token") {
        return { status: 401, json: { error: { code: "unauthorized", message: "that is not the admin token of this server" } } };
      }
      state.role = "human";
      return { json: { role: "human", auth_required: true } };
    },
    "POST /api/v1/logout": () => {
      state.role = "none";
      return { status: 204 };
    },
    "GET /api/v1/overview": guarded(emptyOverview),
    "GET /api/v1/tokens": () => ({ json: state.tokens }),
    "POST /api/v1/tokens": (call) => {
      const made = { id: "tok_new", name: (call.body as { name: string }).name, created_at: "2026-11-19T12:00:00Z", last_used_at: null };
      state.tokens = [...state.tokens, made];
      return { status: 201, json: { ...made, token: "aipm_an-example-token" } };
    },
    "GET /api/v1/pairings": { json: [] },
    "GET /api/v1/browsers": () => ({ json: state.browsers }),
    "DELETE /api/v1/browsers/brw_phone": () => {
      state.browsers = state.browsers.filter((b) => b.id !== "brw_phone");
      return { status: 204 };
    },
    "DELETE /api/v1/tokens/tok_build": () => {
      state.tokens = state.tokens.filter((t) => t.id !== "tok_build");
      return { status: 204 };
    },
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  const client = newQueryClient();
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, user: userEvent.setup(), state, client };
}

describe("a server that asks who you are", () => {
  it("shows the sign-in page instead of the app, and asks the server for nothing else", async () => {
    const w = open("/", { role: "none", authRequired: true });
    const page = await screen.findByTestId("sign-in");
    expect(page.textContent).toContain("Admin token");
    expect(screen.queryByTestId("nav-home")).toBeNull();
    expect(w.calls.some((c) => c.path === "/api/v1/overview")).toBe(false);
    expect((screen.getByTestId("sign-in-token") as HTMLInputElement).type).toBe("password");
  });

  it("refuses a wrong token and says so", async () => {
    const w = open("/", { role: "none", authRequired: true });
    await w.user.type(await screen.findByTestId("sign-in-token"), "not-it{Enter}");
    expect((await screen.findByTestId("sign-in-error")).textContent).toContain("not the admin token");
    expect(screen.queryByTestId("nav-home")).toBeNull();
  });

  it("lets the human in with the admin token", async () => {
    const w = open("/", { role: "none", authRequired: true });
    await w.user.type(await screen.findByTestId("sign-in-token"), "  the-admin-token ");
    await w.user.click(screen.getByTestId("sign-in-submit"));
    await screen.findByTestId("nav-home");
    expect(screen.queryByTestId("sign-in")).toBeNull();
    const login = w.calls.find((c) => c.path === "/api/v1/login")!;
    expect(login.body).toEqual({ token: "the-admin-token" });
    await waitFor(() => expect(w.calls.some((c) => c.path === "/api/v1/overview")).toBe(true));
  });

  it("signs out and shows the sign-in page again", async () => {
    const w = open("/", { role: "human", authRequired: true });
    await w.user.click(await screen.findByTestId("sign-out"));
    await screen.findByTestId("sign-in");
    expect(w.calls.some((c) => c.method === "POST" && c.path === "/api/v1/logout")).toBe(true);
    expect(screen.queryByTestId("nav-home")).toBeNull();
  });

  it("links to the agent tokens from the header", async () => {
    open("/", { role: "human", authRequired: true });
    expect((await screen.findByTestId("account-tokens")).getAttribute("href")).toBe("/tokens");
  });
});

describe("a server on your own machine", () => {
  it("needs no sign-in and offers no sign-out", async () => {
    open("/", { role: "human", authRequired: false });
    await screen.findByTestId("nav-home");
    expect(screen.queryByTestId("sign-in")).toBeNull();
    expect(screen.queryByTestId("sign-out")).toBeNull();
  });
});

describe("agent tokens", () => {
  it("lists the tokens with when they were last used, never their values", async () => {
    open("/tokens", { role: "human", authRequired: true });
    const rows = await screen.findAllByTestId("token-row");
    expect(rows).toHaveLength(2);
    expect(rows[0]!.textContent).toContain("build1 claude");
    expect(rows[0]!.textContent).toContain("tok_build");
    expect(rows[0]!.textContent).toContain("last used");
    expect(rows[1]!.textContent).toContain("never used");
    expect(screen.getByTestId("tokens-page").textContent).not.toContain("aipm_");
  });

  it("makes a token and shows its value once, with the command for the other machine", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    await screen.findAllByTestId("token-row");
    expect((screen.getByTestId("token-create") as HTMLButtonElement).disabled).toBe(true);
    await w.user.type(screen.getByTestId("token-name"), "laptop codex{Enter}");
    const made = await screen.findByTestId("token-made");
    expect(made.textContent).toContain("aipm_an-example-token");
    expect(made.textContent).toContain(`aipm connect ${window.location.origin} --token aipm_an-example-token`);
    expect(made.textContent).toContain("only now");
    expect(w.calls.find((c) => c.method === "POST" && c.path === "/api/v1/tokens")!.body).toEqual({ name: "laptop codex" });
    await waitFor(() => expect(screen.getAllByTestId("token-row")).toHaveLength(3));
    // Closing the note takes the value off the page for good.
    await w.user.click(within(made).getByTestId("token-made-close"));
    expect(screen.queryByTestId("token-made")).toBeNull();
    expect(screen.getByTestId("tokens-page").textContent).not.toContain("aipm_0123");
  });

  it("revokes a token after asking", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    const rows = await screen.findAllByTestId("token-row");
    await w.user.click(within(rows[0]!).getByTestId("token-revoke"));
    await w.user.click(await screen.findByTestId("confirm-ok"));
    await waitFor(() => expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/tokens/tok_build")).toBe(true));
    await waitFor(() => expect(screen.getAllByTestId("token-row")).toHaveLength(1));
  });
});

describe("connecting another machine", () => {
  it("comes first on the tokens page, with the command to copy", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    const written = vi.spyOn(navigator.clipboard, "writeText");
    const command = await screen.findByTestId("connect-command");
    expect(command.textContent).toBe(`aipm connect ${window.location.origin}`);
    await screen.findAllByTestId("token-row");
    const headings = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
    expect(headings).toEqual(["Connect a machine", "Tokens", "Make a token by hand", "Signed-in browsers"]);
    await w.user.click(screen.getByRole("button", { name: "Copy the command" }));
    expect(written).toHaveBeenCalledWith(`aipm connect ${window.location.origin}`);
  });

  it("says so when the address is one that means another machine over there", async () => {
    open("/tokens", { role: "human", authRequired: true });
    await screen.findByTestId("connect-command");
    // The tests run on such an address themselves.
    expect(screen.getByTestId("connect-elsewhere").textContent).toBe(
      `${window.location.hostname} always means the machine it is used on. On another machine, put the address it reaches this server by in its place.`,
    );
  });

  it.each([
    ["localhost", true],
    ["127.0.0.1", true],
    ["127.1.2.3", true],
    ["[::1]", true],
    ["aipm.localhost", true],
    ["aipm.example.net", false],
    ["100.64.0.7", false],
    ["127.example.com", false],
    ["localhost.example.com", false],
  ])("%s: is it an address that only works on the machine itself? %s", (host, only) => {
    expect(meansThisMachine(host)).toBe(only);
  });

  it("is not offered by a server that other machines cannot reach, and neither are its browsers", async () => {
    const w = open("/tokens", { role: "human", authRequired: false });
    await screen.findAllByTestId("token-row");
    expect(screen.queryByTestId("connect-command")).toBeNull();
    expect(screen.queryByTestId("browser-row")).toBeNull();
    expect(w.calls.some((c) => c.path === "/api/v1/browsers")).toBe(false);
    expect(screen.getByTestId("token-create")).toBeTruthy();
  });

  it("is what an empty home is about, without a line for the local API", async () => {
    open("/", { role: "human", authRequired: true });
    const empty = await screen.findByTestId("empty-state");
    expect(within(empty).getByTestId("connect-command").textContent).toBe(`aipm connect ${window.location.origin}`);
    expect(empty.textContent).toMatch(/On the machine.*approve it.*Start Claude Code, Codex or Antigravity/s);
    expect(empty.textContent).not.toContain("curl");
  });

  it("is not what an empty home on your own machine is about", async () => {
    open("/", { role: "human", authRequired: false });
    const empty = await screen.findByTestId("empty-state");
    expect(within(empty).queryByTestId("connect-command")).toBeNull();
    expect(empty.textContent).toContain("aipm install claude");
  });

  it("says where a machine was paired from", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    w.state.tokens = [{ id: "tok_mac", name: "macbook", address: "100.64.0.7", created_at: "2026-11-18T10:00:00Z", last_used_at: null }, w.state.tokens[0]!];
    const rows = await screen.findAllByTestId("token-row");
    expect(rows[0]!.textContent).toContain("paired from 100.64.0.7");
    expect(rows[1]!.textContent).not.toContain("paired");
  });

  it("drops a token from the list that was revoked elsewhere", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    expect(await screen.findAllByTestId("token-row")).toHaveLength(2);
    w.state.tokens = w.state.tokens.slice(1);
    await w.client.invalidateQueries({ queryKey: keys.tokens }); // what a token.revoked event does
    await waitFor(() => expect(screen.getAllByTestId("token-row")).toHaveLength(1));
  });
});

describe("signed-in browsers", () => {
  it("lists them with where they signed in, and marks this one", async () => {
    open("/tokens", { role: "human", authRequired: true });
    const rows = await screen.findAllByTestId("browser-row");
    expect(rows).toHaveLength(3);
    expect(rows[0]!.textContent).toContain("Firefox on Linux");
    expect(rows[0]!.textContent).toContain("This browser");
    expect(rows[1]!.textContent).toContain("Safari on iPhone");
    expect(rows[1]!.textContent).toMatch(/signed in .* from 100\.64\.0\.9/);
    expect(rows[1]!.textContent).not.toContain("This browser");
    // Signed in before browsers were listed: nothing is known about it.
    expect(rows[2]!.textContent).toContain("A browser");
    expect(rows[2]!.textContent).not.toContain("from");
  });

  it("signs another one out after asking, and it leaves the list", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    const rows = await screen.findAllByTestId("browser-row");
    await w.user.click(within(rows[1]!).getByTestId("browser-sign-out"));
    expect((await screen.findByTestId("confirm-dialog")).textContent).toContain("Safari on iPhone");
    await w.user.click(screen.getByTestId("confirm-ok"));
    await waitFor(() => expect(screen.getAllByTestId("browser-row")).toHaveLength(2));
    expect(w.calls.filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/api/v1/browsers/brw_phone"]);
    expect(w.calls.some((c) => c.path === "/api/v1/logout")).toBe(false);
  });

  it("drops one from the list that signed out by itself", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    expect(await screen.findAllByTestId("browser-row")).toHaveLength(3);
    w.state.browsers = w.state.browsers.slice(0, 1);
    await w.client.invalidateQueries({ queryKey: keys.browsers }); // what a browser.signed_out event does
    await waitFor(() => expect(screen.getAllByTestId("browser-row")).toHaveLength(1));
  });

  it("signing out this one is the same as signing out in the header", async () => {
    const w = open("/tokens", { role: "human", authRequired: true });
    const rows = await screen.findAllByTestId("browser-row");
    await w.user.click(within(rows[0]!).getByTestId("browser-sign-out"));
    await w.user.click(await screen.findByTestId("confirm-ok"));
    await screen.findByTestId("sign-in");
    expect(w.calls.some((c) => c.path === "/api/v1/logout")).toBe(true);
    expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  });
});
