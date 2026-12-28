import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fmtDateTime, span } from "../lib/time";
import { amberIn, mockApi, renderApp, type Call } from "../test/harness";
import { VaultApp } from "./App";
import { b64, bytes } from "./passkey";

const at = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();
const buffer = (text: string) => new TextEncoder().encode(text).buffer;

const challenge = { id: "chl_1", challenge: b64(buffer("sign this")), rp_id: "vault.example.com", credentials: [b64(buffer("phone"))], expires_at: at(1) };

const request = {
  id: "req_1", project: { handle: "0x995", name: "Web shop" }, client_id: "key_1", client_name: "AIPM", package_id: "pkg_1", package_title: "Read the orders",
  service_name: "Main database", gives: ["Read everything in shop"], hours: 12, asked_from: "oldmac", reason: "Find the slow query", status: "waiting", asked_at: at(-0.1),
};
const access = {
  id: "acc_1", request_id: "req_0", project: { handle: "0x995", name: "Web shop" }, service_name: "Main database", package_title: "Read the orders",
  gives: ["Read everything in shop"], account: "aipm_web_shop_abcd2345", state: "active", needs_owner: false, granted_by: "owner", created_at: at(-1), ends_at: at(3),
};
const service = {
  id: "srv_1", name: "Main database", driver: "mysql", address: "db1.example.com:3306", ceiling: { rights: { level: "write", databases: "shop" }, max_hours: 72 },
  allows: ["Read, add, change and delete rows in shop", "For 72 hours (3 days) at most"], created_at: at(-99), created_by: "owner", open_accesses: 1,
};
const drivers = [
  {
    kind: "mysql", title: "MySQL or MariaDB", example: "db1.example.com:3306",
    login: [{ name: "user", title: "Admin user", required: true }, { name: "password", title: "Password", secret: true, required: true }, { name: "certificate", title: "Certificate of the server", help: "Its fingerprint, or itself", long: true }],
    rights: [{ name: "level", title: "What it may do", required: true, choices: [{ value: "read", title: "Read" }, { value: "write", title: "Read and write" }] }, { name: "databases", title: "Databases" }],
    ceiling: [{ name: "level", title: "The most a package may give", choices: [{ value: "read", title: "Read" }, { value: "write", title: "Read and write" }] }, { name: "databases", title: "In these databases" }],
  },
];
const linux = {
  kind: "ssh", title: "Linux server (SSH)", own_key: true, example: "web1.example.com",
  login: [{ name: "user", title: "Admin user", help: "root when you leave this empty" }, { name: "host_key", title: "Host key of the server" }],
  rights: [{ name: "groups", title: "Groups" }], ceiling: [{ name: "groups", title: "Groups" }],
};
const pack = {
  id: "pkg_1", service_id: "srv_1", service_name: "Main database", title: "Read the orders", rights: { level: "read", databases: "shop" }, gives: ["Read everything in shop"],
  max_hours: 48, created_by: "owner", changed_at: at(-50),
};
const confirmation = {
  id: "cnf_1", operation: "Approve", summary: "Give Web shop “Read the orders” on Main database for 12 hours.",
  details: [{ label: "It gets", text: "Read everything in shop" }, { label: "Its agent says", text: "Find the slow query", said_by_agent: true }], challenge,
};

const open = {
  "GET /api/v1/state": { json: { state: "open", version: "test", passkeys: true, opened: true } },
  "GET /api/v1/me": { json: { role: "owner" } },
  "GET /api/v1/requests": { json: [request] },
  "GET /api/v1/accesses": (c: Call) => ({ json: c.search.get("open") ? [access] : [access, { ...access, id: "acc_0", state: "ended", ended_at: at(-2), ended_by: "time" }] }),
  "GET /api/v1/standing": { json: [] },
  "GET /api/v1/drivers": { json: drivers },
  "GET /api/v1/services": { json: [service] },
  "GET /api/v1/packages": { json: [pack] },
  "GET /api/v1/coadmins": { json: [] },
  "GET /api/v1/clients": { json: [{ id: "key_1", name: "AIPM", created_at: at(-99) }] },
  "GET /api/v1/passkeys": { json: [{ id: "psk_1", name: "Phone", created_at: at(-99) }] },
  "GET /api/v1/log": { json: [{ seq: 3, at: at(-1), by: "owner", action: "access.grant", summary: "Web shop got “Read the orders” on Main database for 4 hours", project: "0x995" }] },
};

/** A phone that agrees; asked is what it was asked to sign. */
function phone() {
  const asked: PublicKeyCredentialRequestOptions[] = [];
  const get = vi.fn(async ({ publicKey }: { publicKey: PublicKeyCredentialRequestOptions }) => {
    asked.push(publicKey);
    return { rawId: buffer("phone"), response: { clientDataJSON: buffer("client"), authenticatorData: buffer("device"), signature: buffer("signed") } };
  });
  const create = vi.fn(async (_: { publicKey: PublicKeyCredentialCreationOptions }) => ({
    rawId: buffer("phone"),
    response: { clientDataJSON: buffer("client"), getAuthenticatorData: () => buffer("device"), getPublicKey: () => buffer("public") },
  }));
  Object.defineProperty(navigator, "credentials", { configurable: true, value: { get, create } });
  return { asked, get, create };
}

const sent = (calls: Call[], method: string, path: string) => calls.filter((c) => c.method === method && c.path === path);

let user: ReturnType<typeof userEvent.setup>;
beforeEach(() => {
  user = userEvent.setup();
});

describe("a new vault", () => {
  it("is set up with the code from the terminal, a passphrase and a passkey", async () => {
    let state = "new", passkeys = false, role = "none";
    const calls = mockApi({
      ...open,
      "GET /api/v1/state": () => ({ json: { state, version: "test", passkeys, opened: state === "open" } }),
      "GET /api/v1/me": () => ({ json: { role } }),
      "POST /api/v1/setup": () => ((state = "open"), (role = "owner"), { status: 204 }),
      "POST /api/v1/passkeys/challenge": { json: { ...challenge, credentials: [] } },
      "POST /api/v1/passkeys": () => ((passkeys = true), { status: 201, json: { id: "psk_1" } }),
    });
    const device = phone();
    renderApp(<VaultApp />);
    await user.type(await screen.findByLabelText("Code from the terminal"), " 1a2b3c4d5e ");
    await user.type(screen.getByLabelText("Passphrase"), "correct horse battery");
    await user.type(screen.getByLabelText("The same again"), "correct horse batery");
    await user.click(screen.getByRole("button", { name: "Set up the vault" }));
    expect((await screen.findByTestId("error-note")).textContent).toContain("not the same");
    expect(sent(calls, "POST", "/api/v1/setup")).toHaveLength(0);
    await user.clear(screen.getByLabelText("The same again"));
    await user.type(screen.getByLabelText("The same again"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Set up the vault" }));
    await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
    expect(sent(calls, "POST", "/api/v1/setup")[0]!.body).toEqual({ code: "1a2b3c4d5e", passphrase: "correct horse battery" });
    expect(await screen.findByRole("heading", { name: "Waiting for you" })).toBeTruthy();
    const options = device.create.mock.calls[0]![0].publicKey;
    expect(options.rp.id).toBe("vault.example.com");
    expect(options.authenticatorSelection).toMatchObject({ userVerification: "required", residentKey: "required" });
    expect(sent(calls, "POST", "/api/v1/passkeys")[0]!.body).toMatchObject({ challenge_id: "chl_1", public_key: b64(buffer("public")) });
  });
});

describe("a browser that is not signed in", () => {
  it("signs in with a passkey and sees nothing before", async () => {
    let role = "none";
    const calls = mockApi({
      ...open,
      "GET /api/v1/me": () => ({ json: { role } }),
      "POST /api/v1/signin/challenge": { json: { ...challenge, credentials: undefined } },
      "POST /api/v1/signin": () => ((role = "owner"), { status: 204 }),
    });
    phone();
    renderApp(<VaultApp />);
    await user.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
    expect(await screen.findByRole("heading", { name: "Waiting for you" })).toBeTruthy();
    expect(sent(calls, "GET", "/api/v1/requests").length).toBeGreaterThan(0);
    const first = calls.findIndex((c) => c.path === "/api/v1/requests");
    expect(calls.findIndex((c) => c.path === "/api/v1/signin")).toBeLessThan(first);
  });

  it("says so when the passkey is not taken", async () => {
    mockApi({ ...open, "GET /api/v1/me": { json: { role: "none" } }, "POST /api/v1/signin/challenge": { json: challenge }, "POST /api/v1/signin": { status: 403, json: { error: { code: "forbidden", message: "this passkey was not accepted" } } } });
    phone();
    renderApp(<VaultApp />);
    await user.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
    expect((await screen.findByTestId("error-note")).textContent).toContain("this passkey was not accepted");
  });
});

describe("what waits", () => {
  it("is approved only by a passkey, after the vault has said what will happen", async () => {
    const calls = mockApi({
      ...open,
      "POST /api/v1/requests/req_1/approve": { status: 428, json: confirmation },
      "POST /api/v1/confirmations/cnf_1": { json: { operation: "Approve", id: "acc_2" } },
    });
    const device = phone();
    renderApp(<VaultApp />);
    const card = await screen.findByTestId("request");
    expect((card).textContent).toContain("Web shop wants “Read the orders”");
    expect((card).textContent).toContain("Read everything in shop");
    expect((card).textContent).toContain("asked from oldmac");
    expect(amberIn(card).length).toBeGreaterThan(0);
    await user.click(within(card).getByRole("button", { name: "Approve…" }));
    const dialog = await screen.findByTestId("confirm-power");
    expect((dialog).textContent).toContain("Give Web shop “Read the orders” on Main database for 12 hours.");
    // The agent's words are marked as its own.
    expect((within(dialog).getByTestId("agent-words")).textContent).toContain("Find the slow query");
    expect(sent(calls, "POST", "/api/v1/requests/req_1/approve")[0]!.body).toEqual({ hours: 12 });
    expect(device.get).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Confirm with a passkey" }));
    await waitFor(() => expect(screen.queryByTestId("confirm-power")).toBeNull());
    expect(new Uint8Array(device.asked[0]!.challenge as ArrayBuffer)).toEqual(new Uint8Array(buffer("sign this")));
    expect(device.asked[0]!.userVerification).toBe("required");
    expect(sent(calls, "POST", "/api/v1/confirmations/cnf_1")[0]!.body).toEqual({
      challenge_id: "chl_1", credential_id: b64(buffer("phone")), client_data: b64(buffer("client")), authenticator_data: b64(buffer("device")), signature: b64(buffer("signed")),
    });
  });

  it("stays when the owner thinks better of it", async () => {
    const calls = mockApi({ ...open, "POST /api/v1/requests/req_1/approve": { status: 428, json: confirmation } });
    const device = phone();
    renderApp(<VaultApp />);
    await user.click(await screen.findByRole("button", { name: "Approve…" }));
    const dialog = await screen.findByTestId("confirm-power");
    device.get.mockRejectedValueOnce(new DOMException("The operation was cancelled", "NotAllowedError"));
    await user.click(within(dialog).getByRole("button", { name: "Confirm with a passkey" }));
    expect((await within(dialog).findByTestId("error-note")).textContent).toContain("Nothing has happened");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByTestId("confirm-power")).toBeNull());
    expect(calls.some((c) => c.path.startsWith("/api/v1/confirmations"))).toBe(false);
    expect(screen.getByTestId("request")).toBeTruthy();
  });

  it("is asked anew when the vault did not take the answer, since each one counts once", async () => {
    let n = 0;
    const calls = mockApi({
      ...open,
      "POST /api/v1/requests/req_1/approve": () => ({ status: 428, json: { ...confirmation, id: `cnf_${++n}` } }),
      "POST /api/v1/confirmations/cnf_1": { status: 403, json: { error: { code: "forbidden", message: "this was used or took too long: start again" } } },
      "POST /api/v1/confirmations/cnf_2": { json: { operation: "Approve", id: "acc_2" } },
    });
    phone();
    renderApp(<VaultApp />);
    await user.click(await screen.findByRole("button", { name: "Approve…" }));
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    expect((await screen.findByTestId("error-note")).textContent).toContain("took too long");
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    await waitFor(() => expect(screen.queryByTestId("confirm-power")).toBeNull());
    expect(sent(calls, "POST", "/api/v1/confirmations/cnf_2")).toHaveLength(1);
  });

  it("shows the words of a co-admin as its words", async () => {
    mockApi({ ...open, "GET /api/v1/requests": { json: [{ ...request, gives: ["Admin rights"], gives_said_by: "Night shift (co-admin)" }] } });
    renderApp(<VaultApp />);
    const words = within(await screen.findByTestId("request")).getByTestId("gives-said");
    expect(words.textContent).toContain("In the words of Night shift (co-admin)");
    expect(words.textContent).toContain("Admin rights");
  });

  it("can be declined with a word for the agent", async () => {
    const calls = mockApi({ ...open, "POST /api/v1/requests/req_1/decline": { json: { id: "req_1" } } });
    renderApp(<VaultApp />);
    await user.click(await screen.findByRole("button", { name: "Decline" }));
    await user.type(screen.getByLabelText("Why not (optional)"), "Use the copy instead");
    await user.click(screen.getByRole("button", { name: "Decline it" }));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/requests/req_1/decline")[0]?.body).toEqual({ note: "Use the copy instead" }));
  });
});

describe("what is open", () => {
  it("is ended at once after a question, without a passkey", async () => {
    const calls = mockApi({ ...open, "GET /api/v1/requests": { json: [] }, "POST /api/v1/accesses/acc_1/end": { json: { ...access, state: "ended" } } });
    renderApp(<VaultApp />);
    const row = await screen.findByTestId("access");
    expect((row).textContent).toContain("Web shop");
    expect((row).textContent).toContain("aipm_web_shop_abcd2345");
    expect(amberIn(row)).toEqual([]);
    await user.click(within(row).getByRole("button", { name: "End now" }));
    await user.click(await screen.findByTestId("confirm-ok"));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/accesses/acc_1/end")).toHaveLength(1));
  });

  it("says why an account is not removed yet", async () => {
    mockApi({ ...open, "GET /api/v1/accesses": { json: [{ ...access, state: "ending", ended_by: "time", problem: "dial tcp: connection refused" }] } });
    renderApp(<VaultApp />);
    const row = await screen.findByTestId("access");
    expect((row).textContent).toContain("The account is not removed yet");
    expect((row).textContent).toContain("connection refused");
  });

  it("shows what stays of an access until the owner has seen to it", async () => {
    const left = { ...access, id: "acc_2", state: "ended", ended_by: "time", ended_at: at(-1), needs_owner: true, problem: "A database is read-only now." };
    const calls = mockApi({ ...open, "GET /api/v1/requests": { json: [] }, "GET /api/v1/accesses": { json: [left, access] }, "POST /api/v1/accesses/acc_2/removed": { json: { ...left, needs_owner: false } } });
    renderApp(<VaultApp />);
    const card = await screen.findByTestId("stays");
    expect(amberIn(card).length).toBeGreaterThan(0);
    expect(card.textContent).toContain("Something stays on Main database");
    expect(card.textContent).toContain("A database is read-only now.");
    expect(card.textContent).toContain("aipm_web_shop_abcd2345");
    expect(screen.getAllByTestId("access")).toHaveLength(1); // it is not open any more
    expect(screen.queryByText(/^Nothing\. Projects ask/)).toBeNull();
    await waitFor(() => expect(document.title).toBe("(1) AIPM Vault"));
    await user.click(within(card).getByRole("button", { name: "I have seen to it" }));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/accesses/acc_2/removed")).toHaveLength(1));
  });

  it("needs the owner where an account is made by hand", async () => {
    const calls = mockApi({ ...open, "GET /api/v1/requests": { json: [] }, "GET /api/v1/accesses": { json: [{ ...access, state: "by_hand", needs_owner: true }] }, "PUT /api/v1/accesses/acc_1/login": { json: access } });
    renderApp(<VaultApp />);
    const row = await screen.findByTestId("access");
    expect(amberIn(row).length).toBeGreaterThan(0);
    expect(row.textContent).toContain("Web shop waits for “Read the orders” on Main database"); // it has nothing yet
    expect(row.textContent).toContain("Granted by you");
    await user.type(within(row).getByLabelText("User"), "guest");
    await user.type(within(row).getByLabelText("Password"), "by-hand");
    await user.click(within(row).getByRole("button", { name: "The account is made" }));
    await waitFor(() => expect(sent(calls, "PUT", "/api/v1/accesses/acc_1/login")[0]?.body).toEqual({ login: { user: "guest", password: "by-hand" } }));
  });
});

const stands = {
  id: "std_1", project: { handle: "0x995", name: "Web shop" }, client_name: "AIPM", asked_from: "oldmac", package_title: "Read the orders", service_name: "Main database",
  gives: ["Read everything in shop"], max_hours: 12, per_day: 3, granted_today: 2, created_at: at(-24), ends_at: at(24 * 20),
};

describe("a standing approval", () => {
  it("is given from what waits, within limits that the owner sets", async () => {
    const calls = mockApi({
      ...open,
      "POST /api/v1/standing": { status: 428, json: { ...confirmation, operation: "AddStanding", summary: "Give a project this access from now on without asking you.", details: [] } },
      "POST /api/v1/confirmations/cnf_1": { json: { operation: "AddStanding", id: "std_1" } },
    });
    phone();
    renderApp(<VaultApp />);
    const card = await screen.findByTestId("request");
    await user.click(await within(card).findByRole("button", { name: "Always allow…" }));
    const form = within(card).getByTestId("always");
    expect(form.textContent).toContain("Web shop gets “Read the orders” on Main database without asking you");
    await user.clear(within(form).getByLabelText("How many a day"));
    await user.type(within(form).getByLabelText("How many a day"), "5");
    await user.click(within(form).getByTestId("stand-days"));
    await user.click(await screen.findByRole("option", { name: "90 days" }));
    await user.click(within(form).getByRole("button", { name: "Allow it from now on…" }));
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    await waitFor(() => expect(screen.queryByTestId("confirm-power")).toBeNull());
    expect(sent(calls, "POST", "/api/v1/standing")[0]!.body).toEqual({ client_id: "key_1", project: { handle: "0x995", name: "Web shop" }, asked_from: "oldmac", package_id: "pkg_1", max_hours: 12, per_day: 5, days: 90 });
  });

  it("may be for every machine, and longer than this one request", async () => {
    const calls = mockApi({ ...open, "POST /api/v1/standing": { status: 400, json: { error: { code: "bad_request", message: "not now" } } } });
    renderApp(<VaultApp />);
    const card = await screen.findByTestId("request");
    await user.click(await within(card).findByRole("button", { name: "Always allow…" }));
    const form = within(card).getByTestId("always");
    await user.click(within(form).getByTestId("stand-hours"));
    await user.click(await screen.findByRole("option", { name: "2 days" })); // the most that the package gives
    await user.click(within(form).getByRole("checkbox", { name: "Only when it is asked from oldmac" }));
    await user.click(within(form).getByRole("button", { name: "Allow it from now on…" }));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/standing")).toHaveLength(1));
    const body = sent(calls, "POST", "/api/v1/standing")[0]!.body as Record<string, unknown>;
    expect(body).toMatchObject({ max_hours: 48, per_day: 3, days: 30 });
    expect("asked_from" in body).toBe(false);
    expect(within(card).getByTestId("always")).toBeTruthy(); // what was typed is still there
  });

  it("is not offered where the owner makes each account by hand", async () => {
    mockApi({ ...open, "GET /api/v1/services": { json: [{ ...service, driver: "by_hand" }] } });
    renderApp(<VaultApp />);
    await screen.findByTestId("request");
    await screen.findByTestId("access");
    await new Promise((done) => setTimeout(done, 50));
    expect(screen.queryByRole("button", { name: "Always allow…" })).toBeNull();
  });

  it("says why something waits all the same", async () => {
    mockApi({ ...open, "GET /api/v1/requests": { json: [{ ...request, beyond_standing: "it is for 4 hours at most" }] } });
    renderApp(<VaultApp />);
    expect((await screen.findByTestId("request")).textContent).toContain("Your standing approval does not cover this: it is for 4 hours at most.");
  });

  it("is shown with its limits, and is taken back without a passkey", async () => {
    const calls = mockApi({
      ...open,
      "GET /api/v1/requests": { json: [] },
      "GET /api/v1/accesses": { json: [{ ...access, granted_by: "standing approval" }] },
      "GET /api/v1/standing": { json: [stands, { ...stands, id: "std_2", project: { handle: "0x111", name: "Blog" }, asked_from: undefined, problem: "this is more than the ceiling of the service allows" }] },
      "DELETE /api/v1/standing/std_1": { json: { id: "std_1" } },
    });
    renderApp(<VaultApp />);
    expect((await screen.findByTestId("access")).textContent).toContain("Granted by your standing approval");
    const [first, second] = await screen.findAllByTestId("standing");
    expect(first!.textContent).toContain("Web shop gets “Read the orders” on Main database");
    expect(first!.textContent).toContain("For 12 hours at most, 3 times a day");
    expect(first!.textContent).toContain("only from oldmac");
    expect(first!.textContent).toContain("2 in the last 24 hours");
    expect(second!.textContent).toContain("Grants nothing now: this is more than the ceiling of the service allows");
    expect(second!.textContent).not.toContain("only from");
    expect(amberIn(first!)).toEqual([]);
    await user.click(within(first!).getByRole("button", { name: "Ask me again" }));
    await user.click(within(first!).getByLabelText("End what it has granted too"));
    await user.click(within(first!).getByRole("button", { name: "Take it back now" }));
    await waitFor(() => expect(sent(calls, "DELETE", "/api/v1/standing/std_1")[0]?.search.get("end_accesses")).toBe("true"));
  });

  it("takes no room while there is none", async () => {
    mockApi({ ...open });
    renderApp(<VaultApp />);
    await screen.findByTestId("access");
    expect(screen.queryByRole("heading", { name: "Standing approvals" })).toBeNull();
  });
});

describe("a locked vault", () => {
  it("asks for the passphrase on every page and says what waits for it", async () => {
    let state = "locked";
    const calls = mockApi({ ...open, "GET /api/v1/state": () => ({ json: { state, version: "test", passkeys: true, opened: true } }), "POST /api/v1/unlock": () => ((state = "open"), { status: 204 }) });
    renderApp(<VaultApp />, { route: "/log" });
    const card = await screen.findByTestId("locked");
    expect(amberIn(card).length).toBeGreaterThan(0);
    await user.type(within(card).getByLabelText("Passphrase"), "correct horse battery");
    await user.click(within(card).getByRole("button", { name: "Open the vault" }));
    await waitFor(() => expect(screen.queryByTestId("locked")).toBeNull());
    expect(sent(calls, "POST", "/api/v1/unlock")[0]!.body).toEqual({ passphrase: "correct horse battery" });
  });

  it("shows nothing but the door after a start, and when its file was written last", async () => {
    const locked = { status: 423, json: { error: { code: "locked", message: "the vault was not opened since it was started" } } };
    const calls = mockApi({
      ...open,
      "GET /api/v1/state": { json: { state: "locked", version: "test", passkeys: true, opened: false } },
      "GET /api/v1/me": { json: { role: "owner", saved_at: "2026-11-19T10:05:00Z" } },
      "GET /api/v1/requests": locked, "GET /api/v1/accesses": locked, "GET /api/v1/standing": locked,
    });
    renderApp(<VaultApp />);
    const card = await screen.findByTestId("locked");
    expect(card.textContent).toContain("knows nothing until you open it");
    expect(card.textContent).toContain(`Last change in its file: ${fmtDateTime("2026-11-19T10:05:00Z")}.`);
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(screen.queryByTestId("error-note")).toBeNull();
    expect(calls.filter((c) => /requests|accesses|standing/.test(c.path))).toEqual([]);
  });

  it("goes on showing what is there when it was only locked", async () => {
    mockApi({ ...open, "GET /api/v1/state": { json: { state: "locked", version: "test", passkeys: true, opened: true } }, "GET /api/v1/me": { json: { role: "owner", saved_at: at(-1) } } });
    renderApp(<VaultApp />);
    expect((await screen.findByTestId("locked")).textContent).not.toContain("Last change");
    expect(await screen.findByTestId("access")).toBeTruthy();
  });
});

describe("a vault that cannot write its file", () => {
  it("tells its owner on every page", async () => {
    mockApi({ ...open, "GET /api/v1/me": { json: { role: "owner", problem: "no space left on device" } } });
    renderApp(<VaultApp />, { route: "/log" });
    const card = await screen.findByTestId("unsaved");
    expect(card.textContent).toContain("no space left on device");
    expect(card.textContent).toContain("lost if it stopped");
    expect(amberIn(card).length).toBeGreaterThan(0);
  });
});

describe("services", () => {
  it("show their ceiling and packages, and a new one asks for what its kind needs", async () => {
    const calls = mockApi({ ...open, "POST /api/v1/services": { status: 428, json: { ...confirmation, operation: "AddService", summary: "Add Second at db2.example.com:3306.", details: [] } } });
    renderApp(<VaultApp />, { route: "/services" });
    const card = await screen.findByTestId("service");
    expect((card).textContent).toContain("Main database");
    expect((card).textContent).toContain("Read, add, change and delete rows in shop");
    expect((within(card).getByTestId("package")).textContent).toContain("Read the orders");
    await user.click(screen.getByRole("button", { name: "Add a service" }));
    const form = await screen.findByTestId("add-service");
    await user.type(within(form).getByLabelText("Name"), "Second");
    await user.type(within(form).getByLabelText("Address"), "db2.example.com:3306");
    await user.type(within(form).getByLabelText("Admin user"), "vault");
    const secret = within(form).getByLabelText("Password");
    expect(secret.getAttribute("type")).toBe("password");
    expect(secret.getAttribute("autocomplete")).toBe("off");
    await user.type(secret, "admin-pass");
    await user.click(within(form).getByRole("button", { name: "Add the service…" }));
    expect((await screen.findByTestId("confirm-power")).textContent).toContain("Add Second at db2.example.com:3306.");
    expect(sent(calls, "POST", "/api/v1/services")[0]!.body).toEqual({ name: "Second", driver: "mysql", address: "db2.example.com:3306", login: { user: "vault", password: "admin-pass" } });
  });

  it("keep what was typed when the server's certificate is not known, and the fingerprint in sight", async () => {
    const print = "3F:A0:".repeat(16).slice(0, -1);
    const calls = mockApi({ ...open, "POST /api/v1/services": { status: 400, json: { error: { code: "bad_request", message: `the server is not known to be the right one. Its fingerprint is ${print}` } } } });
    renderApp(<VaultApp />, { route: "/services" });
    await user.click(await screen.findByRole("button", { name: "Add a service" }));
    const form = await screen.findByTestId("add-service");
    await user.type(within(form).getByLabelText("Name"), "Second");
    await user.type(within(form).getByLabelText("Address"), "db2.example.com:3306");
    await user.type(within(form).getByLabelText("Admin user"), "vault");
    await user.type(within(form).getByLabelText("Password"), "admin-pass");
    await user.click(within(form).getByRole("button", { name: "Add the service…" }));
    expect((await within(form).findByTestId("error-note")).textContent).toContain(print);
    const certificate = within(form).getByLabelText("Certificate of the server (optional)");
    expect(certificate.tagName).toBe("TEXTAREA");
    await user.click(certificate);
    await user.paste("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----");
    await user.click(within(form).getByRole("button", { name: "Add the service…" }));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/services")).toHaveLength(2));
    expect(sent(calls, "POST", "/api/v1/services")[1]!.body).toMatchObject({ login: { user: "vault", password: "admin-pass", certificate: "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----" } });
  });

  it("show the line that lets the vault in at a server, for the address that was typed", async () => {
    const line = "restrict ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB aipm-vault";
    const calls = mockApi({
      ...open,
      "GET /api/v1/drivers": { json: [...drivers, linux] },
      "GET /api/v1/drivers/ssh/key": (c: Call) => (c.search.get("address") === "web1.example.com" ? { json: { address: "web1.example.com:22", let_in: line } } : { status: 400, json: { error: { code: "bad_request", message: "this is no address of a server" } } }),
      "POST /api/v1/services": { status: 400, json: { error: { code: "bad_request", message: "this admin login cannot be used: the server is not known to be the right one. It showed SHA256:abc" } } },
    });
    renderApp(<VaultApp />, { route: "/services" });
    await user.click(await screen.findByRole("button", { name: "Add a service" }));
    const form = await screen.findByTestId("add-service");
    expect(within(form).queryByTestId("own-key")).toBeNull(); // a database takes a login
    await user.click(within(form).getByTestId("kind"));
    await user.click(await screen.findByRole("option", { name: "Linux server (SSH)" }));
    const box = within(form).getByTestId("own-key");
    expect(box.textContent).toContain("Type the address first");
    await user.type(within(form).getByLabelText("Name"), "Web server");
    await user.type(within(form).getByLabelText("Address"), "web1.example.com");
    expect(box.textContent).toContain("in a moment");
    await waitFor(() => expect(box.textContent).toContain(line));
    expect(box.textContent).toContain("web1.example.com:22");
    expect(box.textContent).toContain("~/.ssh/authorized_keys");
    expect(sent(calls, "GET", "/api/v1/drivers/ssh/key").length).toBeLessThan(4); // not one for every letter
    await user.click(within(box).getByRole("button", { name: "Copy the line" }));
    expect(await navigator.clipboard.readText()).toBe(line);
    await user.click(within(form).getByRole("button", { name: "Add the service…" }));
    expect((await within(form).findByTestId("error-note")).textContent).toContain("SHA256:abc");
    expect(sent(calls, "POST", "/api/v1/services")[0]!.body).toEqual({ name: "Web server", driver: "ssh", address: "web1.example.com", login: {} });
    await user.clear(within(form).getByLabelText("Address"));
    await user.type(within(form).getByLabelText("Address"), "no address");
    await waitFor(() => expect(box.textContent).toContain("this is no address of a server"));
    expect(box.textContent).not.toContain(line);
    expect(within(form).getByLabelText<HTMLInputElement>("Address").placeholder).toBe("web1.example.com");
    // What went wrong with one kind says nothing about another, and what was typed stays.
    await user.click(within(form).getByTestId("kind"));
    await user.click(await screen.findByRole("option", { name: "MySQL or MariaDB" }));
    expect(within(form).queryByTestId("error-note")).toBeNull();
    expect(within(form).getByLabelText<HTMLInputElement>("Address").value).toBe("no address");
    expect(within(form).getByLabelText<HTMLInputElement>("Address").placeholder).toBe("db1.example.com:3306");
  });

  it("say which program of the owner's does a kind that the vault does not know", async () => {
    const queue = { kind: "queue", title: "Message queue", own_key: false, renews: false, program: "queue.py", example: "queue1.example.com:5672", login: [], rights: [], ceiling: [] };
    mockApi({ ...open, "GET /api/v1/drivers": { json: [...drivers, queue] } });
    renderApp(<VaultApp />, { route: "/services" });
    await user.click(await screen.findByRole("button", { name: "Add a service" }));
    const form = await screen.findByTestId("add-service");
    expect(within(form).queryByTestId("program")).toBeNull();
    await user.click(within(form).getByTestId("kind"));
    await user.click(await screen.findByRole("option", { name: "Message queue" }));
    expect(within(form).getByTestId("program").textContent).toBe("Your own program queue.py does this kind of service. It gets the admin login.");
  });

  it("say who is connected right now when their login is tried", async () => {
    mockApi({
      ...open,
      "POST /api/v1/services/srv_1/check": { json: { ok: true, message: "The admin login works.", leftovers: ["aipm_old_x"], connected: [{ account: "aipm_web_shop_x", project: "Web shop", connections: 2 }, { account: "aipm_old_x", connections: 1 }] } },
    });
    renderApp(<VaultApp />, { route: "/services" });
    await user.click(await screen.findByRole("button", { name: "Try the login" }));
    const check = await screen.findByTestId("check");
    expect(check.textContent).toContain("The admin login works.");
    expect(check.textContent).toContain("Web shop, as aipm_web_shop_x, with 2 connections");
    expect(check.textContent).toContain("Nobody the vault knows, as aipm_old_x, with 1 connection");
    expect(check.textContent).toContain("it does not know them: aipm_old_x");
  });

  it("can be let go of when the vault cannot remove what it made there", async () => {
    const calls = mockApi({
      ...open,
      "DELETE /api/v1/services/srv_1": (c: Call) =>
        c.search.get("leave_accounts") === "true"
          ? { status: 428, json: { ...confirmation, operation: "RemoveService", summary: "Remove “Main database” with its packages, although accounts may still be there.", details: [{ label: "Remove these accounts there yourself", text: "aipm_web_shop_abcd2345" }] } }
          : { status: 409, json: { error: { code: "accounts_left", message: "the vault has not been able to remove what it made" } } },
    });
    renderApp(<VaultApp />, { route: "/services" });
    await user.click(within(await screen.findByTestId("service")).getByRole("button", { name: "Remove…" }));
    const dialog = await screen.findByTestId("confirm-power");
    expect(dialog.textContent).toContain("although accounts may still be there");
    expect(dialog.textContent).toContain("aipm_web_shop_abcd2345");
    expect(sent(calls, "DELETE", "/api/v1/services/srv_1")).toHaveLength(2);
  });

  it("get a new admin password from the vault, now and again", async () => {
    const calls = mockApi({
      ...open,
      "GET /api/v1/services": { json: [{ ...service, password: { every_days: 0 } }] },
      "PUT /api/v1/services/srv_1/password": { status: 428, json: { ...confirmation, operation: "SetPassword", summary: "Change the password now, and again every 90 days.", details: [] } },
      "POST /api/v1/confirmations/cnf_1": { json: { operation: "SetPassword", id: "srv_1" } },
    });
    phone();
    renderApp(<VaultApp />, { route: "/services" });
    const card = await screen.findByTestId("service");
    expect(within(card).getByTestId("password").textContent).toBe("Its admin password is the one that was typed in.");
    await user.click(within(card).getByRole("button", { name: "New password" }));
    const form = within(card).getByTestId("password-form");
    expect(form.textContent).toContain("Whatever else signs in with this account stops working");
    await user.click(within(form).getByTestId("password-every"));
    await user.click(await screen.findByRole("option", { name: "Every 90 days" }));
    expect(form.textContent).not.toContain("The first time");
    await user.click(within(form).getByRole("checkbox", { name: "Change it now" }));
    expect(form.textContent).toContain("The first time in 90 days.");
    await user.click(within(form).getByRole("checkbox", { name: "Change it now" }));
    await user.click(within(form).getByRole("button", { name: "Change the password…" }));
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    await waitFor(() => expect(screen.queryByTestId("password-form")).toBeNull());
    expect(sent(calls, "PUT", "/api/v1/services/srv_1/password")[0]!.body).toEqual({ now: true, every_days: 90 });
  });

  it("say since when only the vault knows their password, and why it could not be changed", async () => {
    const next = new Date(Date.now() + 9 * 24 * 3600_000).toISOString();
    const calls = mockApi({
      ...open,
      "GET /api/v1/services": { json: [{ ...service, password: { changed_at: "2026-11-19T10:05:00Z", every_days: 45, next_at: next, problem: "the old one works" } }] },
      "PUT /api/v1/services/srv_1/password": { status: 502, json: { error: { code: "service", message: "changing the password did not work: nobody answers" } } },
    });
    renderApp(<VaultApp />, { route: "/services" });
    const card = await screen.findByTestId("service");
    const line = within(card).getByTestId("password");
    expect(line.textContent).toContain(`known only to the vault, since ${fmtDateTime("2026-11-19T10:05:00Z")}. The vault changes it every 45 days, next on ${fmtDateTime(next)}.`);
    expect(line.textContent).toContain("It could not be changed: the old one works. The vault tries again.");
    expect(amberIn(card)).toEqual([]);
    await user.click(within(card).getByRole("button", { name: "New password" }));
    const form = within(card).getByTestId("password-form");
    expect(within(form).getByTestId("password-every").textContent).toContain("Every 45 days");
    await user.click(within(form).getByRole("checkbox", { name: "Change it now" }));
    const save = within(form).getByRole<HTMLButtonElement>("button", { name: "Keep it like this…" });
    expect(save.disabled).toBe(true); // nothing would change
    await user.click(within(form).getByTestId("password-every"));
    await user.click(await screen.findByRole("option", { name: "Never by itself" }));
    await user.click(save);
    expect((await within(form).findByTestId("error-note")).textContent).toContain("nobody answers");
    expect(sent(calls, "PUT", "/api/v1/services/srv_1/password")[0]!.body).toEqual({ now: false, every_days: 0 });
  });

  it("offer no new password where the vault cannot set one", async () => {
    mockApi({ ...open });
    renderApp(<VaultApp />, { route: "/services" });
    const card = await screen.findByTestId("service");
    expect(within(card).queryByTestId("password")).toBeNull();
    expect(within(card).queryByRole("button", { name: "New password" })).toBeNull();
  });

  it("say which package a co-admin wrote", async () => {
    mockApi({ ...open, "GET /api/v1/packages": { json: [pack, { ...pack, id: "pkg_2", title: "Fix the orders", created_by: "Helper (co-admin)" }] } });
    renderApp(<VaultApp />, { route: "/services" });
    await waitFor(() => expect(screen.getAllByTestId("package")).toHaveLength(2));
    const [mine, its] = screen.getAllByTestId("package");
    expect(mine?.textContent).not.toContain("Written by");
    expect(its?.textContent).toContain("Written by Helper (co-admin)");
  });

  it("need the owner while they have no ceiling", async () => {
    mockApi({ ...open, "GET /api/v1/services": { json: [{ ...service, ceiling: undefined, allows: [], created_by: "Helper (co-admin)" }] }, "GET /api/v1/packages": { json: [] } });
    renderApp(<VaultApp />, { route: "/services" });
    const card = await screen.findByTestId("service");
    expect((card).textContent).toContain("No ceiling yet");
    expect(amberIn(card).length).toBeGreaterThan(0);
    expect(within(card).queryByRole("button", { name: "Offer a package" })).toBeNull();
  });
});

describe("who may in", () => {
  it("shows the key of a co-admin once, until the owner has it", async () => {
    const calls = mockApi({
      ...open,
      "POST /api/v1/coadmins": { status: 428, json: { ...confirmation, operation: "AddCoadmin", summary: "Let in the co-admin “Night shift”.", details: [] } },
      "POST /api/v1/confirmations/cnf_1": { json: { operation: "AddCoadmin", id: "key_9", key: "aipm_vault_0123456789abcdef" } },
    });
    phone();
    renderApp(<VaultApp />, { route: "/keys" });
    await user.click(await screen.findByRole("button", { name: "Let in a co-admin" }));
    const form = await screen.findByTestId("coadmin-form");
    await user.type(within(form).getByLabelText("Name"), "Night shift");
    await user.click(within(form).getByLabelText("Approve requests without you"));
    await user.type(within(form).getByLabelText("Projects"), "0x995, 0x111");
    await user.click(within(form).getByRole("button", { name: "Let it in…" }));
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    const shown = await screen.findByTestId("new-key");
    expect(shown.textContent).toContain("aipm_vault_0123456789abcdef");
    expect(within(shown).getByTestId("key-command").textContent).toBe(`aipm vault admin connect ${window.location.origin}`);
    expect(shown.textContent).toContain("aipm vault admin guide");
    expect(sent(calls, "POST", "/api/v1/coadmins")[0]!.body).toEqual({
      name: "Night shift", rights: { offer: false, add_services: false, grant: { clients: ["key_1"], projects: ["0x995", "0x111"], services: ["*"], max_hours: 8, per_day: 10 } },
    });
    await user.click(screen.getByRole("button", { name: "I have it" }));
    await waitFor(() => expect(screen.queryByTestId("new-key")).toBeNull());
    expect(document.body.textContent).not.toContain("aipm_vault_0123456789abcdef");
  });

  it("binds a co-admin to the AIPM servers whose requests it may answer", async () => {
    const refused = { status: 400, json: { error: { code: "bad_request", message: "not now" } } };
    const calls = mockApi({ ...open, "POST /api/v1/coadmins": refused });
    const first = renderApp(<VaultApp />, { route: "/keys" });
    const fill = async () => {
      await user.click(await screen.findByRole("button", { name: "Let in a co-admin" }));
      const form = await screen.findByTestId("coadmin-form");
      await user.type(within(form).getByLabelText("Name"), "Night shift");
      await user.click(within(form).getByRole("checkbox", { name: "Approve requests without you" }));
      return form;
    };
    const send = (form: HTMLElement) => user.click(within(form).getByRole("button", { name: "Let it in…" }));
    let form = await fill();
    expect(form.textContent).not.toContain("From every AIPM server"); // there is only one, and it is bound to that
    await send(form);
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/coadmins")).toHaveLength(1));
    expect(sent(calls, "POST", "/api/v1/coadmins")[0]!.body).toMatchObject({ rights: { grant: { clients: ["key_1"], projects: ["*"], services: ["*"] } } });
    first.unmount();

    const two = mockApi({ ...open, "POST /api/v1/coadmins": refused, "GET /api/v1/clients": { json: [{ id: "key_1", name: "Office", created_at: at(-99) }, { id: "key_2", name: "Home", created_at: at(-9) }] } });
    renderApp(<VaultApp />, { route: "/keys" });
    form = await fill();
    await user.click(within(form).getByRole("checkbox", { name: "From every AIPM server" }));
    expect((within(form).getByRole("button", { name: "Let it in…" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(form).getByRole("checkbox", { name: "From Home" }));
    await send(form);
    await waitFor(() => expect(sent(two, "POST", "/api/v1/coadmins")).toHaveLength(1));
    expect(sent(two, "POST", "/api/v1/coadmins")[0]!.body).toMatchObject({ rights: { grant: { clients: ["key_2"] } } });
  });

  it("does not offer to remove the only passkey", async () => {
    mockApi({ ...open });
    renderApp(<VaultApp />, { route: "/keys" });
    expect((await screen.findByTestId("passkey")).textContent).toContain("Phone");
    expect(screen.queryByRole("button", { name: "Remove Phone" })).toBeNull();
  });

  it("lets in an AIPM server and says which command wants the key", async () => {
    mockApi({ ...open, "POST /api/v1/clients": { status: 428, json: confirmation }, "POST /api/v1/confirmations/cnf_1": { json: { operation: "AddClient", id: "key_3", key: "aipm_vault_00ff" } } });
    phone();
    renderApp(<VaultApp />, { route: "/keys" });
    await user.click(await screen.findByRole("button", { name: "Let in an AIPM server" }));
    await user.click(screen.getByRole("button", { name: "Let it in…" }));
    await user.click(await screen.findByRole("button", { name: "Confirm with a passkey" }));
    const shown = await screen.findByTestId("new-key");
    expect(shown.textContent).toContain("aipm_vault_00ff");
    expect(within(shown).getByTestId("key-command").textContent).toBe(`aipm vault connect ${window.location.origin}`);
  });

  it("takes a key away, and ends what it granted if that is wanted", async () => {
    const coadmin = { id: "key_9", name: "Night shift", rights: { offer: true, add_services: false }, may: ["It may write packages."], created_at: at(-9), granted_today: 0 };
    const calls = mockApi({ ...open, "GET /api/v1/coadmins": { json: [coadmin] }, "DELETE /api/v1/coadmins/key_9": { json: { id: "key_9" } } });
    renderApp(<VaultApp />, { route: "/keys" });
    const row = await screen.findByTestId("coadmin");
    await user.click(within(row).getByRole("button", { name: "Take its key away" }));
    await user.click(within(row).getByLabelText("End what it has granted too"));
    await user.click(within(row).getByRole("button", { name: "Take it away now" }));
    await waitFor(() => expect(sent(calls, "DELETE", "/api/v1/coadmins/key_9")[0]?.search.get("end_accesses")).toBe("true"));
  });
});

describe("the log", () => {
  it("tells who did what, and goes back in time", async () => {
    const line = (seq: number) => ({ seq, at: at(-seq), by: "vault", action: "x", summary: `Line ${seq}` });
    const calls = mockApi({ ...open, "GET /api/v1/log": (c) => ({ json: c.search.get("before") ? [line(1)] : Array.from({ length: 50 }, (_, i) => line(100 - i)) }) });
    renderApp(<VaultApp />, { route: "/log" });
    expect(await screen.findByText("Line 100")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Show older" }));
    expect(await screen.findByText("Line 1")).toBeTruthy();
    expect(sent(calls, "GET", "/api/v1/log").at(-1)!.search.get("before")).toBe("51");
  });
});

it("writes bytes the way the vault reads them", () => {
  const raw = new Uint8Array([0, 251, 255, 62, 63, 1]);
  expect(b64(raw.buffer)).toBe("APv_Pj8B");
  expect(new Uint8Array(bytes("APv_Pj8B"))).toEqual(raw);
});

it("says hours as people do", () => {
  expect([1, 5, 24, 48, 72, 168, 100].map(span)).toEqual(["1 hour", "5 hours", "24 hours", "2 days", "3 days", "7 days", "100 hours"]);
});
