import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeTodo } from "../test/fixtures";
import { mockApi, renderApp } from "../test/harness";
import { WaitsOnYou } from "./WaitsOnYou";

const look = makeTodo({ id: "t5", code: "T5", title: "Look through the site", owner: "human" });

describe("what a module or phase waits on the human for", () => {
  it("says so when a tick does not get through, so nobody thinks the agent was told", async () => {
    const calls = mockApi({ "PATCH /api/v1/todos/t5": { status: 500, json: { error: { code: "internal", message: "Database is locked." } } } });
    renderApp(<WaitsOnYou handle="0x995" planCode="PL1" itemPath="M4" todos={[look]} />);
    await userEvent.setup().click(screen.getByTestId("waits-todo-tick"));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    const toast = await screen.findByTestId("toast");
    expect(toast.textContent).toContain("Not ticked off: Look through the site");
    expect(toast.textContent).toContain("Database is locked.");
  });

  it("offers the reply for the item only, in its plan, and can be closed again", async () => {
    renderApp(<WaitsOnYou handle="0x995" planCode="PL1" itemPath="M4" todos={[]} />);
    const user = userEvent.setup();
    expect(screen.queryByTestId("waits-todos")).toBeNull();
    await user.click(screen.getByTestId("waits-reply"));
    expect(screen.getByTestId("note-text").getAttribute("placeholder")).toContain("Reply about this");
    expect(screen.queryByTestId("note-item")).toBeNull();
    await user.click(screen.getByTestId("waits-reply-cancel"));
    expect(screen.queryByTestId("waits-reply-box")).toBeNull();
  });
});
