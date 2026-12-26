import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ConfirmHost } from "../components/kit";
import { keys } from "../api/queries";
import { Rules } from "./Rules";
import { amberIn, mockApi, renderApp, type Call } from "../test/harness";
import { makeProject, makeRule, makeStanding } from "../test/fixtures";

const RULES = [makeRule(), makeRule({ code: "R2", title: "Use the task list", text: "", scope: { to: "agents", values: ["codex"] }, changed_in: 3 })];
const REACH = { live: [{ handle: "0x995", name: "payments-api" }], in_repository: [], sessions: 2 };

/** A server with these rules; what is saved is there afterwards. */
function server(over: Record<string, unknown> = {}) {
  let now = { version: 3, note: "", rules: RULES, ...(over.now as object) };
  const saved = (call: Call) => {
    const body = call.body as { base_version: number; dry_run?: boolean; rules: { code?: string; title: string; text: string; scope: never }[] };
    const rules = body.rules.map((r, i) => ({ ...r, code: r.code ?? `R${i + 7}`, changed_in: now.version + 1 }));
    const next = { version: now.version + 1, note: "", rules };
    if (!body.dry_run) now = next;
    return { json: { saved: !body.dry_run, house_rules: now, changes: [], reach: REACH, warnings: over.warnings ?? [] } };
  };
  return mockApi({
    "GET /api/v1/rules": () => ({ json: now }),
    "PUT /api/v1/rules": saved,
    "GET /api/v1/rules/versions": { json: over.versions ?? [] },
    "GET /api/v1/rules/projects": { json: over.projects ?? [] },
    "GET /api/v1/rules/suggestions": { json: over.suggestions ?? [] },
    "GET /api/v1/settings": { json: { theme: "sunny", themes: [], cross_project: false } },
    "GET /api/v1/overview": { json: { projects: [makeProject({ stacks: ["go"] }), makeProject({ id: "p2", handle: "0x1ad", name: "Mobile app", stacks: ["react", "go"] })], decisions: [] } },
    ...(over.table as object),
  });
}
const saves = (calls: Call[]) => calls.filter((c) => c.method === "PUT" && !(c.body as { dry_run?: boolean }).dry_run);
const type = (id: string, value: string) => fireEvent.change(screen.getByTestId(id), { target: { value } });

const show = (route?: Parameters<typeof renderApp>[1]) =>
  renderApp(
    <>
      <Rules />
      <ConfirmHost />
    </>,
    route,
  );

describe("Work across projects", () => {
  it("is off until the human turns it on, and says what holds", async () => {
    let settings = { theme: "sunny", themes: [], cross_project: false };
    const calls = server({
      table: {
        "GET /api/v1/settings": () => ({ json: settings }),
        "PATCH /api/v1/settings": (call: Call) => ({ json: (settings = { ...settings, ...(call.body as object) }) }),
      },
    });
    show();
    const part = await screen.findByTestId("cross-project");
    const toggle = within(part).getByRole("switch", { name: "Agents may work across projects" });
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(part.textContent).toContain("Every agent stays in its own project");
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("true"));
    expect(calls.filter((c) => c.method === "PATCH").map((c) => c.body)).toEqual([{ cross_project: true }]);
    expect(part.textContent).toContain("Every agent can read and change every project");
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("false"));
    expect(amberIn(part)).toEqual([]);
  });

  it("stays as it was when the server refuses, and says so", async () => {
    server({ table: { "PATCH /api/v1/settings": { status: 403, json: { error: { code: "forbidden", message: "only the human can do this" } } } } });
    show();
    const part = await screen.findByTestId("cross-project");
    fireEvent.click(within(part).getByRole("switch"));
    expect(await within(part).findByText(/only the human can do this/)).toBeTruthy();
    expect(within(part).getByRole("switch").getAttribute("aria-checked")).toBe("false");
  });
});

describe("House rules", () => {
  it("shows every rule with its code and who it is for", async () => {
    server();
    show();
    const first = await screen.findByTestId("rule-R1");
    expect(first.textContent).toContain("Commit after every tested step");
    expect(first.textContent).toContain("R1");
    expect(first.textContent).toContain("Say why.");
    expect(screen.getByTestId("rule-R2").textContent).toContain("Codex only");
    expect(screen.getByTestId("rules-version").textContent).toContain("version 3");
    expect(amberIn(screen.getByTestId("rules-page"))).toEqual([]);
  });

  it("starts with an invitation when there are none", async () => {
    const calls = server({ now: { version: 0, rules: [] } });
    show();
    expect((await screen.findByTestId("empty-state")).textContent).toContain("No house rules yet");
    fireEvent.click(screen.getByTestId("rule-new"));
    type("rule-title", "  Write in English ");
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect(saves(calls)[0]!.body).toEqual({ base_version: 0, rules: [{ title: "Write in English", text: "", scope: { to: "everyone", values: [] } }] });
    expect((await screen.findByTestId("rule-R7")).textContent).toContain("Write in English");
    expect(screen.queryByTestId("rule-form")).toBeNull();
  });

  it("says before saving how far a change reaches and what does not belong in a rule", async () => {
    const calls = server({ warnings: [{ rule: 2, title: "Deploy", found: "a password" }, { rule: 2, title: "Deploy", found: "an IP address" }, { rule: 0, title: "Other", found: "a private key" }] });
    show();
    fireEvent.click(await screen.findByTestId("rule-new"));
    expect((screen.getByTestId("rule-save") as HTMLButtonElement).disabled).toBe(true);
    type("rule-title", "Deploy");
    expect((await screen.findByTestId("rule-reach")).textContent).toContain("AIPM tells the agents of 1 project. 2 open sessions hear it at their next step.");
    expect(screen.getByTestId("rule-warning").textContent).toContain("looks like a password and an IP address. Every");
    expect(saves(calls)).toHaveLength(0);
    expect((screen.getByTestId("rule-save") as HTMLButtonElement).disabled).toBe(false);
  });

  it("changes one rule and leaves the others as they are", async () => {
    const calls = server();
    show();
    fireEvent.click(within(await screen.findByTestId("rule-R2")).getByTestId("rule-edit"));
    expect((screen.getByTestId("rule-title") as HTMLInputElement).value).toBe("Use the task list");
    type("rule-text", "Always.");
    type("rule-note", "It was forgotten");
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect(saves(calls)[0]!.body).toMatchObject({
      base_version: 3,
      note: "It was forgotten",
      rules: [{ code: "R1", title: "Commit after every tested step" }, { code: "R2", text: "Always.", scope: { to: "agents", values: ["codex"] } }],
    });
  });

  it("takes a rule out once the human agrees", async () => {
    const calls = server();
    show();
    fireEvent.click(within(await screen.findByTestId("rule-R1")).getByTestId("rule-edit"));
    fireEvent.click(screen.getByTestId("rule-remove"));
    expect((await screen.findByTestId("confirm-dialog")).textContent).toContain("Take out “Commit after every tested step”?");
    expect(saves(calls)).toHaveLength(0);
    fireEvent.click(screen.getByTestId("confirm-ok"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect((saves(calls)[0]!.body as { rules: { code: string }[] }).rules.map((r) => r.code)).toEqual(["R2"]);
    await waitFor(() => expect(screen.queryByTestId("rule-R1")).toBeNull());
  });

  it("starts with the words that another page handed over", async () => {
    server();
    show({ route: { pathname: "/rules", state: { rule: { title: "Which licence?", text: "MIT" } } } as never });
    expect(((await screen.findByTestId("rule-title")) as HTMLInputElement).value).toBe("Which licence?");
    fireEvent.click(screen.getByTestId("rule-cancel"));
    expect(screen.queryByTestId("rule-form")).toBeNull();
  });

  it("lets the human choose who a rule is for, from what there is", async () => {
    const calls = server();
    show();
    fireEvent.click(await screen.findByTestId("rule-new"));
    type("rule-title", "Run the type checker");
    fireEvent.click(screen.getByTestId("rule-for-stacks"));
    expect((screen.getByTestId("rule-save") as HTMLButtonElement).disabled).toBe(true); // for nobody yet
    fireEvent.click(await screen.findByRole("checkbox", { name: "react" }));
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect((saves(calls)[0]!.body as { rules: unknown[] }).rules[2]).toEqual({ title: "Run the type checker", text: "", scope: { to: "stacks", values: ["react"] } });
  });

  it("keeps what was typed when another version was saved meanwhile", async () => {
    let refused = false;
    const calls = server({
      table: {
        "PUT /api/v1/rules": (call: Call) => {
          if ((call.body as { dry_run?: boolean }).dry_run) return { json: { saved: false, house_rules: { version: 3, note: "", rules: RULES }, changes: [], reach: REACH, warnings: [] } };
          refused = true;
          return { status: 409, json: { error: { code: "conflict", message: "version 4 was saved meanwhile" } } };
        },
        "GET /api/v1/rules": () => ({ json: refused ? { version: 4, note: "", rules: [RULES[0]] } : { version: 3, note: "", rules: RULES } }),
      },
    });
    show();
    fireEvent.click(await screen.findByTestId("rule-new"));
    type("rule-title", "Write in English");
    fireEvent.click(screen.getByTestId("rule-save"));
    expect((await screen.findByTestId("rule-conflict")).textContent).toContain("Another version was saved meanwhile");
    await waitFor(() => expect(screen.queryByTestId("rule-R2")).toBeNull());
    expect((screen.getByTestId("rule-title") as HTMLInputElement).value).toBe("Write in English");
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(2));
    expect(saves(calls)[1]!.body).toMatchObject({ base_version: 4, rules: [{ code: "R1" }, { title: "Write in English" }] });
  });

  it("shows what each version did, and brings an earlier one back", async () => {
    const calls = server({
      versions: [
        {
          version: 3,
          note: "Codex forgot",
          saved_at: "2026-12-25T10:00:00Z",
          rules: RULES,
          changes: [
            { kind: "added", code: "R2", title: "Use the task list", after: RULES[1] },
            { kind: "changed", code: "R1", title: RULES[0]!.title, before: { ...RULES[0], text: "Big ones." }, after: RULES[0] },
            { kind: "removed", code: "R3", title: "Write in French", before: makeRule({ code: "R3", title: "Write in French" }) },
          ],
        },
        { version: 2, note: "", saved_at: "2026-12-24T10:00:00Z", rules: [RULES[0]], changes: [{ kind: "added", code: "R1", title: RULES[0]!.title, after: RULES[0] }] },
      ],
      table: { "POST /api/v1/rules/versions/2/restore": { json: { saved: true, house_rules: { version: 4, note: "", rules: [RULES[0]] }, changes: [], reach: REACH, warnings: [] } } },
    });
    show();
    fireEvent.click(await screen.findByTestId("rules-history-toggle"));
    const third = await screen.findByTestId("rules-version-3");
    expect(third.textContent).toContain("Codex forgot");
    expect(third.textContent).toContain("New: Use the task list");
    expect(third.textContent).toContain("Taken out: Write in French");
    expect(within(third).getByTestId("rule-before").textContent).toContain("Big ones.");
    expect(within(third).getByTestId("rule-after").textContent).toContain("Small ones.");
    expect(within(third).queryByTestId("rules-restore")).toBeNull(); // it is the one that holds
    fireEvent.click(within(screen.getByTestId("rules-version-2")).getByTestId("rules-restore"));
    fireEvent.click(await screen.findByTestId("confirm-ok"));
    const restores = () => calls.filter((c) => c.path === "/api/v1/rules/versions/2/restore").length;
    await waitFor(() => expect(restores()).toBe(1));
    expect((await screen.findByTestId("toast")).textContent).toContain("Version 4 is saved");

    // Saved again at once: one note says so. A second one would lie over the history on a phone.
    fireEvent.click(within(screen.getByTestId("rules-version-2")).getByTestId("rules-restore"));
    fireEvent.click(await screen.findByTestId("confirm-ok"));
    await waitFor(() => expect(restores()).toBe(2));
    await act(async () => { await new Promise((done) => setTimeout(done, 50)); });
    expect(screen.getAllByTestId("toast")).toHaveLength(1);
  });

  it("says which projects are behind and asks their agents once", async () => {
    const calls = server({
      projects: [
        makeStanding({ kept: "repository", state: "behind", version: 2 }),
        makeStanding({ project: "0x1ad", name: "Mobile app", kept: "repository", state: "missing", version: 0, told: true }),
        makeStanding({ project: "0x7d5", name: "Data pipeline", sessions: 3, sessions_current: 2 }),
        makeStanding({ project: "0x0e7", name: "Docs site" }),
      ],
      table: { "POST /api/v1/rules/tell": { json: { told: ["0x995"] } } },
    });
    show();
    expect((await screen.findByTestId("standing-0x995")).textContent).toContain("version 2 is in its repository");
    expect(screen.getByTestId("standing-0x1ad").textContent).toContain("its agents were asked");
    expect(screen.getByTestId("standing-0x7d5").textContent).toContain("1 open session has not heard them yet");
    expect(within(screen.getByTestId("standing-0x995")).getByRole("link").getAttribute("href")).toBe("/p/0x995/rules");
    fireEvent.click(screen.getByTestId("rules-tell"));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/rules/tell")?.body).toEqual({}));
  });

  it("offers what the human said in several projects as a rule", async () => {
    const calls = server({
      suggestions: [{ id: "abcdef012345", kind: "answer", title: "Which licence?", text: "MIT", projects: [{ handle: "0x995", name: "payments-api" }, { handle: "0x1ad", name: "Mobile app" }] }],
      table: { "POST /api/v1/rules/suggestions/abcdef012345/dismiss": { status: 204 } },
    });
    show();
    const offer = await screen.findByTestId("suggestion-abcdef012345");
    expect(offer.textContent).toContain("MIT");
    expect(offer.textContent).toContain("payments-api (0x995) and Mobile app (0x1ad)");
    fireEvent.click(within(offer).getByTestId("suggestion-use"));
    expect((screen.getByTestId("rule-title") as HTMLInputElement).value).toBe("Which licence?");
    expect((screen.getByTestId("rule-text") as HTMLInputElement).value).toBe("MIT");
    fireEvent.click(within(offer).getByTestId("suggestion-dismiss"));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/dismiss"))).toBe(true));
  });

  it("works with an older server by saying so", async () => {
    mockApi({});
    show();
    expect(await screen.findByTestId("error-note")).toBeTruthy();
  });
});

/** The rules page on a server where somebody else works on the rules too. */
function shared() {
  const state = { now: { version: 3, note: "", rules: RULES }, down: false };
  const calls = server({
    suggestions: [{ id: "abc", kind: "note", title: "Show me a picture of every page", text: "Show me a picture of every page", projects: [{ handle: "0x995", name: "payments-api" }] }],
    versions: [{ version: 3, note: "", rules: RULES, changes: [] }, { version: 2, note: "", rules: RULES, changes: [] }],
    table: {
      "GET /api/v1/rules": () => (state.down ? { status: 502, json: { error: { code: "bad_gateway", message: "The server restarts" } } } : { json: state.now }),
      "POST /api/v1/rules/versions/2/restore": () => ({ json: { saved: false, house_rules: state.now, changes: [], reach: { live: [], in_repository: [], sessions: 0 }, warnings: [] } }),
    },
  });
  const { client } = show();
  const again = () => act(async () => void (await client.invalidateQueries({ queryKey: keys.rules })));
  return { state, calls, again };
}
const edit = async (code: string) => fireEvent.click(within(await screen.findByTestId(`rule-${code}`)).getByTestId("rule-edit"));
const value = (id: string) => (screen.getByTestId(id) as HTMLInputElement).value;

describe("What was typed into a rule", () => {
  it("stays when the rules cannot be loaded again for a moment", async () => {
    const { state, again } = shared();
    fireEvent.click(await screen.findByTestId("rule-new"));
    type("rule-title", "A long thought");
    state.down = true;
    await again();
    expect(value("rule-title")).toBe("A long thought");
    state.down = false;
    await again();
    expect(value("rule-title")).toBe("A long thought");
  });

  it("does not go over what somebody else wrote into the same rule unseen", async () => {
    const { state, calls, again } = shared();
    await edit("R1");
    type("rule-text", "Mine, from the old words.");
    expect(screen.queryByTestId("rule-changed")).toBeNull();
    state.now = { version: 4, note: "", rules: [{ ...RULES[0]!, text: "Written on the phone.", changed_in: 4 }, RULES[1]!] };
    await again();
    const told = await screen.findByTestId("rule-changed");
    expect(told.textContent).toContain("Written on the phone.");
    expect(value("rule-text")).toBe("Mine, from the old words.");
    expect(screen.getByTestId("rule-save").textContent).toBe("Replace it with mine, as version 5");

    // Theirs instead: the form starts from the words as they are now.
    fireEvent.click(within(told).getByTestId("rule-take-theirs"));
    expect(value("rule-text")).toBe("Written on the phone.");
    expect(screen.queryByTestId("rule-changed")).toBeNull();
    type("rule-text", "Written on the phone, and more.");
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect(saves(calls)[0]!.body).toMatchObject({ base_version: 4, rules: [{ code: "R1", text: "Written on the phone, and more." }, { code: "R2" }] });
  });

  it("is left for another rule only when the human says so", async () => {
    shared();
    await edit("R1");
    type("rule-text", "Typed and not saved.");
    await edit("R2");
    fireEvent.click(await screen.findByTestId("confirm-cancel"));
    await waitFor(() => expect(screen.queryByTestId("confirm-dialog")).toBeNull());
    expect(value("rule-text")).toBe("Typed and not saved.");
    fireEvent.click(await screen.findByTestId("suggestion-use"));
    fireEvent.click(await screen.findByTestId("confirm-ok"));
    await waitFor(() => expect(value("rule-title")).toBe("Show me a picture of every page"));
    // Nothing was typed since: nothing to ask about.
    await edit("R2");
    await waitFor(() => expect(value("rule-title")).toBe("Use the task list"));
    expect(screen.queryByTestId("confirm-dialog")).toBeNull();
  });

  it("becomes a new rule when the rule is taken out elsewhere", async () => {
    const { state, calls, again } = shared();
    await edit("R2");
    type("rule-text", "Typed and not saved.");
    state.now = { version: 4, note: "", rules: [RULES[0]!] };
    await again();
    await waitFor(() => expect(screen.queryByTestId("rule-R2")).toBeNull());
    expect(value("rule-text")).toBe("Typed and not saved.");
    expect(screen.getByTestId("rule-form").textContent).toContain("was taken out meanwhile");
    fireEvent.click(screen.getByTestId("rule-save"));
    await waitFor(() => expect(saves(calls)).toHaveLength(1));
    expect(saves(calls)[0]!.body).toMatchObject({ base_version: 4, rules: [{ code: "R1" }, { title: "Use the task list", text: "Typed and not saved." }] });
  });

  it("says so when an earlier version is what holds already", async () => {
    shared();
    fireEvent.click(await screen.findByTestId("rules-history-toggle"));
    fireEvent.click(within(await screen.findByTestId("rules-version-2")).getByTestId("rules-restore"));
    fireEvent.click(await screen.findByTestId("confirm-ok"));
    expect((await screen.findByTestId("toast")).textContent).toContain("These rules hold already");
  });
});
