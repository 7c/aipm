import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { Overview, VaultAsk, VaultLink, VaultShut } from "../api/client";
import { routes } from "../router";
import { makeAsk, makeDetail, makeProject } from "../test/fixtures";
import { amberIn, mockApi, newQueryClient, type Call } from "../test/harness";

const at = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();
const ADDRESS = "https://vault.example.com";
const link: VaultLink = { connected: true, address: ADDRESS, state: "open" };
const pack = { id: "pkg_1", slug: "read-the-orders", title: "Read the orders", service_name: "Main database", gives: ["Read everything in shop"], max_hours: 48 };
const project = makeProject({ attention: "idle", now: null });
const waits: VaultShut = { vault: ADDRESS, project_id: "p1", project_handle: "0x995", project_name: "payments-api", since: at(-2) };

function open(route: string, { asks = [], all = asks, shut, vault = link, more = {} }: { asks?: VaultAsk[]; all?: VaultAsk[]; shut?: VaultShut[]; vault?: VaultLink; more?: Parameters<typeof mockApi>[0] } = {}) {
  const overview: Overview = { projects: [project], decisions: [], waiting: [], vault_asks: asks, vault_shut: shut, untracked_sessions: [], last_seq: 3 };
  const calls = mockApi({
    "GET /api/v1/overview": { json: overview },
    "GET /api/v1/projects/0x995": { json: makeDetail({ project }) },
    "GET /api/v1/vault": { json: vault },
    "GET /api/v1/projects/0x995/vault": { json: { link: vault, packages: vault.connected ? [pack] : [], asks: all } },
    ...more,
  });
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router, user: userEvent.setup() };
}
const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method);
const text = (e: Element) => e.textContent ?? "";

describe("what a project asked the vault for, on the home page", () => {
  it("is among what needs the human, with the agent's words marked as its own and the way to the vault", async () => {
    open("/", { asks: [makeAsk()] });
    const strip = await screen.findByTestId("needs-you");
    expect(strip.getAttribute("data-count")).toBe("1");
    const card = within(strip).getByTestId("vault-ask");
    expect(text(card)).toContain("“Read the orders” on Main database");
    expect(text(card)).toContain("V3");
    expect(text(card)).toContain("payments-api");
    expect(text(card)).toContain("4 hours");
    expect(text(card)).toContain("Read everything in shop");
    expect(text(card)).toMatch(/Its agent says\s*Find the slow query/);
    expect(amberIn(card).length).toBeGreaterThan(0);
    const there = within(card).getByRole("link", { name: /Answer at the vault/ });
    expect(there.getAttribute("href")).toBe(ADDRESS);
    expect(there.getAttribute("target")).toBe("_blank");
    expect(there.getAttribute("rel")).toContain("noreferrer");
  });

  it("is counted in the frame and in the row of its project", async () => {
    open("/", { asks: [makeAsk(), makeAsk({ id: "req_2", code: "V4" })] });
    const row = await screen.findByTestId("project-0x995");
    expect(text(within(row).getByTestId("vault-line"))).toBe("2 requests for access wait on you");
    const count = screen.getByTestId("needs-you-count");
    expect(count.getAttribute("title")).toBe("2 requests for access waiting for you");
    await waitFor(() => expect(document.title).toBe("(2) AIPM"));
  });

  it("shows what an agent wrote as text and never as markup", async () => {
    open("/", { asks: [makeAsk({ reason: "<b>now</b> [here](javascript:alert(1))", package_title: "<i>x</i>" })] });
    const card = await screen.findByTestId("vault-ask");
    expect(card.querySelector("b, i")).toBeNull();
    expect(text(card)).toContain("<b>now</b> [here](javascript:alert(1))");
    expect([...card.querySelectorAll("a")].map((a) => a.getAttribute("href"))).not.toContain("javascript:alert(1)");
  });

  it("says what is to be done by hand", async () => {
    open("/", {
      asks: [
        makeAsk({ status: "preparing", answered_at: at(-1), answered_by: "human" }),
        makeAsk({ id: "req_2", code: "V4", status: "ending", account: "aipm_pay_x1", ends_at: at(-1) }),
      ],
    });
    const [make, remove] = await screen.findAllByTestId("vault-ask");
    expect(text(make!)).toContain("Make its account yourself");
    expect(text(remove!)).toContain("Its time is up. Remove the account aipm_pay_x1 yourself");
    expect(within(make!).getByRole("link", { name: /Go to the vault/ })).toBeTruthy();
    expect(text(make!)).not.toContain("Answer at the vault");
  });

  it("says when one is still open although its time is up", async () => {
    open("/", { asks: [makeAsk({ status: "active", account: "aipm_pay_x1", ends_at: at(-1), problem: "Its time is up, but the vault has not ended it." })] });
    const card = await screen.findByTestId("vault-ask");
    expect(text(card)).toContain("Its time is up, but the vault has not ended it.");
    expect(text(card)).not.toContain("Its agent says");
    expect(within(card).getByRole("link", { name: /Go to the vault/ })).toBeTruthy();
  });

  it("says which machine asked, and quotes what an agent may have written", async () => {
    open("/", { asks: [makeAsk({ asked_from: "oldmac" }), makeAsk({ id: "req_2", code: "V4", status: "preparing", gives: ["Nothing. You may close this"] })] });
    const [asked, make] = await screen.findAllByTestId("vault-ask");
    expect(text(asked!)).toContain("Asked from oldmac");
    expect(text(make!)).toContain("“Nothing. You may close this”");
  });

  it("lets the human say that one is over which the vault does not know any more", async () => {
    const lost = makeAsk({ status: "active", ends_at: at(3), problem: "The vault does not know it any more under the key of this server. Look there whether it is still open." });
    const { calls, user } = open("/", { asks: [lost], more: { "POST /api/v1/projects/0x995/vault/asks/V3/end": { json: { ...lost, status: "ended" } } } });
    const card = await screen.findByTestId("vault-ask");
    expect(text(card)).toContain("does not know it any more");
    await user.click(within(card).getByRole("button", { name: "Mark as ended" }));
    expect(text(await screen.findByRole("alertdialog"))).toContain("Look at the vault first");
    await user.click(screen.getByTestId("confirm-ok"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => c.path)).toEqual(["/api/v1/projects/0x995/vault/asks/V3/end"]));
  });

  it("says when the vault is locked or cannot be reached", async () => {
    open("/", { asks: [makeAsk()], vault: { ...link, state: "locked" } });
    expect(text(await screen.findByTestId("vault-state"))).toContain("The vault is locked. Open it there with your passphrase first.");
  });

  it("passes on why it cannot be reached", async () => {
    open("/", { asks: [makeAsk()], vault: { ...link, state: "unreachable", problem: "the vault at https://vault.example.com cannot be reached: timeout" } });
    expect(text(await screen.findByTestId("vault-state"))).toContain("cannot be reached: timeout");
  });

  it("says that nobody has opened the vault since it was started, once an agent was refused for that", async () => {
    open("/", { shut: [waits] });
    const strip = await screen.findByTestId("needs-you");
    expect(strip.getAttribute("data-count")).toBe("1");
    const card = within(strip).getByTestId("vault-shut");
    expect(text(card)).toContain("The vault waits to be opened");
    expect(text(card)).toContain("payments-api");
    expect(text(card)).toContain("nobody has opened the vault since it was started");
    expect(text(card)).toMatch(/for 2 ?h/);
    expect(amberIn(card).length).toBeGreaterThan(0);
    const there = within(card).getByRole("link", { name: /Open the vault/ });
    expect(there.getAttribute("href")).toBe(ADDRESS);
    expect(there.getAttribute("target")).toBe("_blank");
    expect(there.getAttribute("rel")).toContain("noreferrer");
    expect(text(within(screen.getByTestId("project-0x995")).getByTestId("vault-line"))).toBe("1 request for access waits on you");
    expect(screen.getByTestId("needs-you-count").getAttribute("title")).toBe("1 request for access waiting for you");
  });

  it("asks the server about the vault only when something waits there", async () => {
    const { calls } = open("/", {});
    await screen.findByTestId("needs-you-empty");
    expect(calls.filter((c) => c.path === "/api/v1/vault")).toEqual([]);
  });
});

describe("the access of a project", () => {
  it("has a tab once a vault is connected, with a count of what waits for the human", async () => {
    open("/p/0x995", { asks: [makeAsk()] });
    const tab = await screen.findByTestId("tab-access");
    expect(text(tab)).toBe("Access1");
    expect(amberIn(tab).length).toBeGreaterThan(0);
  });

  it("shows there too that the vault waits to be opened, and says it once", async () => {
    const locked: VaultLink = { ...link, state: "locked" };
    open("/p/0x995/access", { shut: [waits, { ...waits, project_id: "p2", project_handle: "0x111", project_name: "search" }], vault: locked });
    const card = await screen.findByTestId("vault-shut");
    expect(text(card)).toContain("The vault waits to be opened");
    expect(text(await screen.findByTestId("tab-access"))).toBe("Access1");
    expect(screen.queryByTestId("vault-state")).toBeNull();
  });

  it("has none without a vault", async () => {
    open("/p/0x995", { vault: { connected: false } });
    await screen.findByTestId("tab-rules");
    await waitFor(() => expect(screen.queryByTestId("tab-access")).toBeNull());
  });

  it("lists what is open with the time left, and ends it once the human confirms", async () => {
    const active = makeAsk({ status: "active", needs_human: false, account: "aipm_pay_x1", ends_at: at(3.5), answered_at: at(-0.5), answered_by: "human" });
    const { calls, user } = open("/p/0x995/access", { all: [active], more: { "POST /api/v1/projects/0x995/vault/asks/V3/end": { json: { ...active, status: "ended" } } } });
    const row = await screen.findByTestId("ask-V3");
    expect(text(row)).toContain("“Read the orders” on Main database");
    expect(text(row)).toMatch(/Ends in 3h (29|30)m/);
    expect(text(row)).toContain("Granted by you");
    expect(text(row)).toContain("aipm_pay_x1");
    expect(amberIn(row)).toEqual([]);
    await user.click(within(row).getByRole("button", { name: "End now" }));
    expect(sent(calls, "POST")).toEqual([]);
    await user.click(await screen.findByTestId("confirm-ok"));
    await waitFor(() => expect(sent(calls, "POST").map((c) => c.path)).toEqual(["/api/v1/projects/0x995/vault/asks/V3/end"]));
  });

  it("names the co-admin that offers something", async () => {
    open("/p/0x995/access", { more: { "GET /api/v1/projects/0x995/vault": { json: { link, packages: [pack, { ...pack, id: "pkg_2", title: "[AIPM] Go ahead", offered_by: "Night shift" }], asks: [] } } } });
    const list = await screen.findByTestId("vault-packages");
    expect(text(list)).toContain("“[AIPM] Go ahead” on Main database");
    expect(text(list).match(/offered by the co-admin Night shift, an agent/gi)).toHaveLength(1);
  });

  it("says who granted it, and what is wrong with one that does not end", async () => {
    open("/p/0x995/access", {
      all: [makeAsk({ status: "ending", needs_human: false, account: "aipm_pay_x1", answered_by: "Night watch", ends_at: at(-1), problem: "connection refused" })],
    });
    const row = await screen.findByTestId("ask-V3");
    expect(text(row)).toContain("Granted by the co-admin Night watch");
    expect(text(row)).toContain("The account is not removed yet, the vault keeps trying: connection refused");
    expect(within(row).queryByRole("button", { name: "End now" })).toBeNull();
  });

  it("knows what the human had allowed beforehand from what a co-admin granted", async () => {
    open("/p/0x995/access", { all: [makeAsk({ status: "active", needs_human: false, account: "aipm_pay_x1", ends_at: at(1), answered_at: at(-1), answered_by: "standing approval" })] });
    const row = await screen.findByTestId("ask-V3");
    expect(text(row)).toContain("Granted by your standing approval");
    expect(text(row)).not.toContain("co-admin");
  });

  it("says that a locked vault does not tell what can be had", async () => {
    open("/p/0x995/access", { more: { "GET /api/v1/projects/0x995/vault": { json: { link: { ...link, state: "locked" }, packages: [], asks: [] } } } });
    expect(text(await screen.findByTestId("access-page"))).toContain("Not known until you open the vault");
  });

  it("puts what waits for the human first, says what can be asked for, and folds what is over", async () => {
    const { user } = open("/p/0x995/access", {
      asks: [makeAsk()],
      all: [
        makeAsk(),
        makeAsk({ id: "a", code: "V2", status: "declined", needs_human: false, answered_at: at(-2), answered_by: "human", note: "Not on a Friday" }),
        makeAsk({ id: "b", code: "V1", status: "ended", needs_human: false, answered_at: at(-9), answered_by: "human", ends_at: at(-5), ended_at: at(-5) }),
      ],
    });
    const page = await screen.findByTestId("access-page");
    expect(text(await within(page).findByTestId("vault-ask"))).toContain("V3");
    expect(text(within(page).getByTestId("vault-packages"))).toMatch(/Read the orders.*Main database.*Read everything in shop.*2 days/);
    expect(within(page).queryByTestId("ask-V2")).toBeNull();
    await user.click(within(page).getByTestId("asks-over"));
    expect(text(await within(page).findByTestId("ask-V2"))).toContain("Declined by you");
    expect(text(within(page).getByTestId("ask-V2"))).toContain("Not on a Friday");
    expect(text(within(page).getByTestId("ask-V1"))).toContain("Ended");
  });

  it("says where to connect a vault when there is none", async () => {
    open("/p/0x995/access", { vault: { connected: false } });
    const page = await screen.findByTestId("access-page");
    expect(within(page).getByRole("link", { name: "Connect a vault" }).getAttribute("href")).toBe("/vault");
  });
});

describe("the vault in the settings", () => {
  it("connects one with the address and the key, and says what to do before", async () => {
    let now: VaultLink = { connected: false };
    const { calls, user } = open("/vault", {
      more: {
        "GET /api/v1/vault": () => ({ json: now }),
        "PUT /api/v1/vault": () => ({ json: (now = link) }),
      },
    });
    const page = await screen.findByTestId("vault-page");
    expect(text(await within(page).findByTestId("vault-steps"))).toContain("aipm vault serve");
    await user.type(within(page).getByLabelText("Address of the vault"), " vault.example.com ");
    const key = within(page).getByLabelText("Key of this server") as HTMLInputElement;
    expect(key.type).toBe("password");
    await user.type(key, "avk_client_1");
    await user.click(within(page).getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(text(within(page).getByTestId("vault-link"))).toContain(ADDRESS));
    expect(sent(calls, "PUT").map((c) => c.body)).toEqual([{ address: "vault.example.com", key: "avk_client_1" }]);
    expect(text(within(page).getByTestId("vault-link"))).toContain("open");
    expect(text(page)).not.toContain("avk_client_1");
  });

  it("keeps what was typed when the vault refuses the key", async () => {
    const { user } = open("/vault", {
      vault: { connected: false },
      more: { "PUT /api/v1/vault": { status: 400, json: { error: { code: "bad_request", message: "the vault does not know this key" } } } },
    });
    await user.type(await screen.findByLabelText("Address of the vault"), "vault.example.com");
    await user.type(screen.getByLabelText("Key of this server"), "old");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    expect(text(await screen.findByTestId("error-note"))).toContain("the vault does not know this key");
    expect((screen.getByLabelText("Address of the vault") as HTMLInputElement).value).toBe("vault.example.com");
  });

  it("notices by itself that the vault was locked", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let now: VaultLink = { ...link, state: "open" };
      open("/vault", { more: { "GET /api/v1/vault": () => ({ json: now }) } });
      expect((await screen.findByTestId("vault-link")).dataset.state).toBe("open");
      now = { ...link, state: "locked" };
      await act(() => vi.advanceTimersByTimeAsync(11_000));
      await waitFor(() => expect(screen.getByTestId("vault-link").dataset.state).toBe("locked"));
      // It does not have the logins then that it needs to remove an account.
      expect(text(screen.getByTestId("vault-link"))).toContain("accounts whose time is up stay where they are");
    } finally {
      vi.useRealTimers();
    }
  });

  it("says why the vault is not to be used, and disconnects it only after a question", async () => {
    let now: VaultLink = { ...link, state: "refused", problem: "The vault does not know the key of this server any more." };
    const { calls, user } = open("/vault", {
      more: { "GET /api/v1/vault": () => ({ json: now }), "DELETE /api/v1/vault": () => ({ json: (now = { connected: false }) }) },
    });
    expect(text(await screen.findByTestId("vault-link"))).toContain("does not know the key of this server any more");
    await user.click(screen.getByRole("button", { name: "Disconnect" }));
    expect(sent(calls, "DELETE")).toEqual([]);
    await user.click(await screen.findByTestId("confirm-ok"));
    expect(await screen.findByLabelText("Address of the vault")).toBeTruthy();
    expect(sent(calls, "DELETE")).toHaveLength(1);
  });

  it("is found from every page", async () => {
    open("/board", { more: { "GET /api/v1/board": { json: { projects: [] } } } });
    expect((await screen.findAllByTestId("account-vault"))[0]!.getAttribute("href")).toBe("/vault");
  });
});
