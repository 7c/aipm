import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "../test/harness";
import { NoteBox } from "./NoteBox";
import { UpNextPanel } from "./UpNextPanel";

const SAID = [
  { body: "Run the tests.\nThen commit.", times: 4, projects: 2, here: 3, last_at: "2026-12-20T10:00:00Z" },
  { body: "Write the release notes", times: 1, projects: 1, here: 0, last_at: "2026-12-19T10:00:00Z" },
];
const EMPTY = { project_handle: "0x995", paused: false, entries: [] };

const field = (id: string) => screen.getByTestId(id) as HTMLTextAreaElement;

describe("You said before, where the human writes to one project", () => {
  it.each([
    ["the note box", "note-text", () => <NoteBox handle="0x995" />],
    ["the Up next panel", "up-next-text", () => <UpNextPanel handle="0x995" queue={EMPTY} />],
  ])("puts an earlier instruction into the field of %s and sends nothing", async (_, id, box) => {
    const calls = mockApi({ "GET /api/v1/said-before": { json: SAID } });
    const user = userEvent.setup();
    renderApp(box());

    await user.click(await screen.findByRole("button", { name: "You said before" }));
    const first = await screen.findByRole("menuitem", { name: /Run the tests/ });
    expect(first.textContent).toContain("4 times, 3 here");
    await user.click(first);

    await waitFor(() => expect(field(id).value).toBe("Run the tests.\nThen commit."));
    await waitFor(() => expect(document.activeElement).toBe(field(id)));
    expect(calls.find((c) => c.path === "/api/v1/said-before")!.search.get("project")).toBe("0x995");
    expect(calls.filter((c) => c.method !== "GET")).toEqual([]);
  });

  it("keeps what is written already and adds to it", async () => {
    mockApi({ "GET /api/v1/said-before": { json: SAID } });
    const user = userEvent.setup();
    renderApp(<NoteBox handle="0x995" />);

    await user.type(field("note-text"), "After the fix:");
    await user.click(await screen.findByRole("button", { name: "You said before" }));
    await user.click(await screen.findByRole("menuitem", { name: /release notes/ }));
    await waitFor(() => expect(field("note-text").value).toBe("After the fix:\nWrite the release notes"));
  });

  it("is not there when nothing was said yet, nor for a reply about one thing", async () => {
    const calls = mockApi({ "GET /api/v1/said-before": { json: [] } });
    const { unmount } = renderApp(<NoteBox handle="0x995" />);
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/said-before")).toBe(true));
    expect(screen.queryByRole("button", { name: "You said before" })).toBeNull();
    unmount();

    const more = mockApi({ "GET /api/v1/said-before": { json: SAID } });
    renderApp(<NoteBox handle="0x995" fixedItem="M2" planCode="PL1" />);
    expect(screen.queryByRole("button", { name: "You said before" })).toBeNull();
    expect(more.some((c) => c.path === "/api/v1/said-before")).toBe(false);
  });
});
