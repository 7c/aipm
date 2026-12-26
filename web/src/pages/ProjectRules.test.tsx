import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Outlet, Route, Routes } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { ProjectRules as Answer } from "../api/client";
import { ConfirmHost } from "../components/kit";
import { mockApi, renderApp, type Call } from "../test/harness";
import { makeDetail, makeRule, makeStanding } from "../test/fixtures";
import { ProjectRules } from "./ProjectRules";

function answer(over: Partial<Answer> = {}): Answer {
  return {
    version: 3,
    agents: ["claude"],
    files: [],
    standing: makeStanding(),
    rules: [
      { rule: makeRule(), applies: true, left_out: false },
      { rule: makeRule({ code: "R2", title: "Write in English", text: "" }), applies: false, left_out: true },
      { rule: makeRule({ code: "R3", title: "Run the type checker", text: "", scope: { to: "stacks", values: ["react"] } }), applies: false, left_out: false },
    ],
    ...over,
  };
}

function open(first: Answer, after = first) {
  let now = first;
  const calls = mockApi({
    "GET /api/v1/projects/0x995/rules": () => ({ json: now }),
    "PATCH /api/v1/projects/0x995/rules": () => ({ json: (now = after) }),
    "POST /api/v1/rules/tell": { json: { told: ["0x995"] } },
    "GET /api/v1/overview": { json: { projects: [], decisions: [] } },
  });
  renderApp(
    <>
      <Routes>
        <Route element={<Outlet context={{ detail: makeDetail(), handle: "0x995" }} />}>
          <Route path="*" element={<ProjectRules />} />
        </Route>
      </Routes>
      <ConfirmHost />
    </>,
  );
  return calls;
}
const patches = (calls: Call[]) => calls.filter((c) => c.method === "PATCH").map((c) => c.body);

describe("House rules of one project", () => {
  it("shows what holds here, what the human left out and what is for others", async () => {
    open(answer());
    expect((await screen.findByTestId("here-R1")).textContent).toContain("Commit after every tested step");
    expect(screen.getByTestId("not-here-R2").textContent).toContain("you left it out");
    expect(screen.getByTestId("not-here-R3").textContent).toContain("for projects built with react");
    expect(within(screen.getByTestId("not-here-R3")).queryByRole("button")).toBeNull();
  });

  it("leaves a rule out and takes it back", async () => {
    const calls = open(answer());
    fireEvent.click(within(await screen.findByTestId("here-R1")).getByTestId("rule-leave-out"));
    await waitFor(() => expect(patches(calls)).toEqual([{ leave_out: "R1" }]));
    fireEvent.click(within(screen.getByTestId("not-here-R2")).getByTestId("rule-take-in"));
    await waitFor(() => expect(patches(calls)).toEqual([{ leave_out: "R1" }, { take_in: "R2" }]));
  });

  it("asks before the rules go into a repository, as others may read it", async () => {
    const calls = open(answer(), answer({ standing: makeStanding({ kept: "repository", state: "missing", version: 0, told: true }) }));
    fireEvent.click(await screen.findByTestId("kept-repository"));
    expect((await screen.findByTestId("confirm-dialog")).textContent).toContain("Everyone who can read the repository");
    expect(patches(calls)).toEqual([]);
    fireEvent.click(screen.getByTestId("confirm-ok"));
    await waitFor(() => expect(patches(calls)).toEqual([{ kept: "repository" }]));
    expect((await screen.findByTestId("rules-standing")).textContent).toContain("not in the repository yet");
    expect(screen.getByTestId("rules-standing").textContent).toContain("agents were asked");
  });

  it("says what the files have, and asks the agents to bring them up to date", async () => {
    const calls = open(
      answer({
        standing: makeStanding({ kept: "repository", state: "behind", version: 2 }),
        files: [{ path: "AGENTS.md", version: 2, rules: ["R1@1"] }, { path: "docs/AGENTS.md", version: 0, rules: [] }],
        files_seen_at: "2026-12-25T10:00:00Z",
      }),
    );
    const files = await screen.findByTestId("rules-files");
    expect(files.textContent).toContain("AGENTS.md has version 2");
    expect(files.textContent).toContain("docs/AGENTS.md does not have them");
    fireEvent.click(screen.getByTestId("rules-tell-project"));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/rules/tell")?.body).toEqual({ projects: ["0x995"] }));
  });

  it("says when somebody changed the rules by hand in a file", async () => {
    open(
      answer({
        standing: makeStanding({ kept: "repository", state: "behind", version: 3 }),
        files: [{ path: "AGENTS.md", version: 3, rules: [] }],
        files_seen_at: "2026-12-25T10:00:00Z",
      }),
    );
    expect((await screen.findByTestId("rules-files")).textContent).toContain("In AGENTS.md they were changed by hand");
    expect(screen.getByTestId("rules-standing").textContent).not.toContain("version 3");
  });

  it("points to where the rules are written when there are none", async () => {
    open(answer({ version: 0, rules: [], standing: makeStanding({ state: "none", rules: 0, version: 0 }) }));
    expect((await screen.findByTestId("empty-state")).textContent).toContain("No house rules yet");
    expect(within(screen.getByTestId("empty-state")).getByRole("link").getAttribute("href")).toBe("/rules");
  });
});
