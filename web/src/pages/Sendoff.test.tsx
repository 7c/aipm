import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Sendoff, SendoffProject, SendoffResult } from "../api/client";
import { ConfirmHost } from "../components/kit";
import { makeDecision, makeSession } from "../test/fixtures";
import { mockApi, renderApp, type Call } from "../test/harness";
import { SendoffPage } from "./Sendoff";

const T0 = "2026-11-19T10:00:00Z";
const question = makeDecision({ id: "d3", code: "D3", project_handle: "0x111", project_name: "billing", question: "Keep the v1 webhooks?" });

function row(over: Partial<SendoffProject> & Pick<SendoffProject, "handle" | "name" | "outlook">): SendoffProject {
  return { line: "", up_next: 0, since: T0, next: { delivery: "now", ahead: 0 }, ...over };
}

const rows: SendoffProject[] = [
  row({ handle: "0x111", name: "billing", outlook: "stuck", line: "It waits for your answer to “Keep the v1 webhooks?” (D3).", decision: question,
    next: { delivery: "held", ahead: 0, holding: "A blocking question is open: the agent gets your answer first." } }),
  row({ handle: "0x222", name: "search", outlook: "terminal", line: "Claude waits for you in its terminal: permission to use Bash",
    session: makeSession({ id: "claude:t1", state: "attention" }), next: { delivery: "turn_end", ahead: 0 } }),
  row({ handle: "0x333", name: "docs", outlook: "paused", line: "Up next is paused: nothing goes out until you resume it. 2 lined up.", up_next: 2,
    next: { delivery: "behind", ahead: 2, holding: "Paused. Nothing is handed over until you resume." } }),
  row({ handle: "0x444", name: "mobile", outlook: "nobody", line: "No agent session is open. Wake the last one to carry on.",
    session: makeSession({ id: "claude:n1", state: "ended", resumable: true }),
    next: { delivery: "held", ahead: 0, holding: "No agent session is open." } }),
  row({ handle: "0x555", name: "shop", outlook: "stops", theme: "forest", line: "It works now, but nothing is lined up: it stops when this turn ends.",
    next: { delivery: "turn_end", ahead: 0 } }),
  row({ handle: "0x666", name: "blog", outlook: "idle", line: "It is idle and nothing is lined up.", next: { delivery: "now", ahead: 0 } }),
  row({ handle: "0x777", name: "infra", outlook: "keeps", line: "1 lined up: it takes the next one each time it finishes a turn.", up_next: 1,
    next: { delivery: "behind", ahead: 1 } }),
  row({ handle: "0x888", name: "old-site", outlook: "finished", line: "Launch (PL1) is finished, and nothing is lined up." }),
];

const sendoff: Sendoff = {
  as_of: T0,
  projects: rows,
  said_before: [
    { body: "Run the full test suite and fix what fails", times: 4, projects: 3, last_at: T0 },
    { body: "Update the README", times: 1, projects: 1, last_at: T0 },
  ],
};

const result: SendoffResult = {
  caught_up: true,
  lines: [
    { handle: "0x555", name: "shop", handover: { delivery: "turn_end", ahead: 0 } },
    { handle: "0x666", name: "blog", handover: { delivery: "now", ahead: 0 } },
  ],
};

function setup(data: Sendoff = sendoff) {
  const calls: Call[] = mockApi({
    "GET /api/v1/sendoff": { json: data },
    "POST /api/v1/sendoff": { status: 201, json: result },
    "POST /api/v1/decisions/d3/answer": { json: { ...question, status: "answered", answer_option: "drop" } },
    "PATCH /api/v1/projects/0x333/queue": { json: { project_handle: "0x333", paused: false, entries: [] } },
    "POST /api/v1/sessions/claude:n1/wake": { status: 202, json: { started: true, command: "claude -p --resume n1" } },
  });
  const user = userEvent.setup();
  renderApp(
    <>
      <SendoffPage />
      <ConfirmHost />
    </>,
    { route: "/sendoff" },
  );
  return { calls, user };
}

const rowOf = async (handle: string) => {
  const el = (await screen.findAllByTestId("sendoff-row")).find((r) => r.dataset.project === handle);
  if (!el) throw new Error(`no row for ${handle}`);
  return el;
};
const sent = (calls: Call[], method: string, path: string) => calls.filter((c) => c.method === method && c.path === path);

afterEach(() => vi.unstubAllGlobals());

describe("the send-off", () => {
  it("shows one row per project, problems first, each with its outlook, its line and since when", async () => {
    setup();
    const shown = await screen.findAllByTestId("sendoff-row");
    expect(shown.map((r) => r.dataset.project)).toEqual(rows.map((r) => r.handle));
    expect(shown.map((r) => within(r).getByTestId("sendoff-outlook").textContent)).toEqual([
      "Stuck on your answer",
      "Waiting in its terminal",
      "Paused",
      "Nobody home",
      "Stops when this turn ends",
      "Idle now",
      "Keeps working",
      "Plan finished",
    ]);
    expect(within(shown[1]!).getByTestId("sendoff-line").textContent).toContain("permission to use Bash");
    expect(within(shown[1]!).getByTestId("sendoff-terminal").textContent).toMatch(/terminal/);
    expect(shown[4]!.dataset.themeName).toBe("forest");
    expect(shown[7]!.dataset.muted).toBe("true");
    expect(screen.getByTestId("sendoff-summary").textContent).toContain("6 would stop while you are away");
  });

  it("answers the question that blocks an agent right in its row", async () => {
    const { calls, user } = setup();
    const billing = await rowOf("0x111");
    await user.click(within(billing).getByTestId("sendoff-answer"));
    const card = within(billing).getByTestId("decision-D3");
    await user.click(within(card).getByTestId("option-drop"));
    await user.click(within(card).getByTestId("answer-submit"));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/decisions/d3/answer")).toHaveLength(1));
    expect(sent(calls, "POST", "/api/v1/decisions/d3/answer")[0]!.body).toMatchObject({ option: "drop" });
  });

  it("resumes a paused list, and wakes nobody's last session only after asking", async () => {
    const { calls, user } = setup();
    await user.click(within(await rowOf("0x333")).getByTestId("sendoff-resume"));
    await waitFor(() => expect(sent(calls, "PATCH", "/api/v1/projects/0x333/queue")[0]?.body).toEqual({ paused: false }));

    await user.click(within(await rowOf("0x444")).getByTestId("sendoff-wake"));
    const dialog = await screen.findByRole("alertdialog");
    expect(sent(calls, "POST", "/api/v1/sessions/claude:n1/wake")).toHaveLength(0);
    await user.click(within(dialog).getByTestId("confirm-ok"));
    await waitFor(() => expect(sent(calls, "POST", "/api/v1/sessions/claude:n1/wake")).toHaveLength(1));
  });

  it("lines one instruction up in the ticked projects and says what happened in each", async () => {
    const { calls, user } = setup();
    const send = (await screen.findByTestId("sendoff-send")) as HTMLButtonElement;
    expect(send.disabled).toBe(true);

    await user.click(within(await rowOf("0x555")).getByTestId("sendoff-tick-fix"));
    await user.click(within(await rowOf("0x666")).getByRole("checkbox"));
    expect(within(await rowOf("0x666")).getByRole("checkbox").getAttribute("aria-checked")).toBe("true");
    expect(send.textContent).toBe("Line it up in 2 projects (1 gets it now)");
    expect(send.disabled).toBe(true); // nothing written yet

    await user.type(screen.getByTestId("sendoff-text"), "  Write the release notes  ");
    await user.click(screen.getByTestId("sendoff-catchup"));
    await user.click(send);

    await waitFor(() => expect(sent(calls, "POST", "/api/v1/sendoff")).toHaveLength(1));
    expect(sent(calls, "POST", "/api/v1/sendoff")[0]!.body).toEqual({
      body: "Write the release notes",
      projects: ["0x555", "0x666"],
      catch_up_from_now: true,
    });
    const lines = await screen.findAllByTestId("sendoff-result-line");
    expect(lines.map((l) => l.textContent)).toEqual([
      expect.stringContaining("Lined up for when this turn ends"),
      expect.stringContaining("Handed over now"),
    ]);
    expect(screen.getByTestId("sendoff-result").textContent).toContain("The catch-up starts from now");

    await user.click(screen.getByTestId("sendoff-again"));
    expect((screen.getByTestId("sendoff-text") as HTMLTextAreaElement).value).toBe("");
    expect(within(await rowOf("0x666")).getByRole("checkbox").getAttribute("aria-checked")).toBe("false");
  });

  it("ticks every project that would only stop for lack of something to do", async () => {
    const { user } = setup();
    await user.click(await screen.findByTestId("sendoff-tick-stopping"));
    const ticked = (await screen.findAllByTestId("sendoff-row")).filter(
      (r) => within(r).getByRole("checkbox").getAttribute("aria-checked") === "true",
    );
    expect(ticked.map((r) => r.dataset.project)).toEqual(["0x555", "0x666"]);
    expect(screen.queryByTestId("sendoff-tick-stopping")).toBeNull();
  });

  it("copies an earlier instruction into the box on a tap and sends nothing", async () => {
    const { calls, user } = setup();
    const chips = await screen.findAllByTestId("sendoff-chip");
    expect(chips[0]!.textContent).toContain("4 times in 3 projects");
    await user.click(chips[0]!);
    expect((screen.getByTestId("sendoff-text") as HTMLTextAreaElement).value).toBe("Run the full test suite and fix what fails");
    expect(calls.filter((c) => c.method !== "GET")).toHaveLength(0);
  });

  it("keeps the instruction and the ticks when sending fails", async () => {
    const calls = mockApi({
      "GET /api/v1/sendoff": { json: sendoff },
      "POST /api/v1/sendoff": { status: 400, json: { error: { code: "bad_request", message: "at most 50 instructions can be lined up" } } },
    });
    const user = userEvent.setup();
    renderApp(<SendoffPage />, { route: "/sendoff" });
    await user.click(within(await rowOf("0x666")).getByRole("checkbox"));
    await user.type(screen.getByTestId("sendoff-text"), "Write the release notes");
    await user.click(screen.getByTestId("sendoff-send"));
    expect((await within(screen.getByTestId("sendoff-composer")).findByRole("alert")).textContent).toMatch(/at most 50 instructions/);
    expect((screen.getByTestId("sendoff-text") as HTMLTextAreaElement).value).toBe("Write the release notes");
    expect(within(await rowOf("0x666")).getByRole("checkbox").getAttribute("aria-checked")).toBe("true");
    expect(sent(calls, "POST", "/api/v1/sendoff")).toHaveLength(1);
  });

  it("says so when there is nothing to send off", async () => {
    setup({ as_of: T0, projects: [], said_before: [] });
    expect((await screen.findByTestId("sendoff-empty")).textContent).toContain("No projects yet");
  });
});
