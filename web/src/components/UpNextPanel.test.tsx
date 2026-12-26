import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import type { Queue } from "../api/client";
import { mockApi, renderApp } from "../test/harness";
import { NoteBox } from "./NoteBox";
import { UpNextPanel } from "./UpNextPanel";

const entry = (id: string, body: string, position: number, over: Partial<Queue["entries"][number]> = {}) => ({
  id,
  body,
  position,
  created_at: "2026-11-19T10:00:00Z",
  ...over,
});

const three: Queue = {
  project_handle: "0x995",
  paused: false,
  entries: [
    entry("q1", "Write the tests", 1),
    entry("q2", "Update the docs", 2, { item_path: "M2", item_title: "Refund flow" }),
    entry("q3", "Open a draft pull request", 3),
  ],
};
const empty: Queue = { project_handle: "0x995", paused: false, entries: [] };

function open(queue: Queue) {
  const answer = { json: { ...queue, entries: queue.entries.slice(1) } };
  const calls = mockApi({
    "POST /api/v1/projects/0x995/queue": { status: 201, json: { ...queue, entries: [...queue.entries, entry("q9", "new", 9)] } },
    "PATCH /api/v1/projects/0x995/queue": { json: { ...queue, paused: !queue.paused } },
    "PATCH /api/v1/queue/q1": answer,
    "PATCH /api/v1/queue/q2": answer,
    "DELETE /api/v1/queue/q3": answer,
  });
  renderApp(<UpNextPanel handle="0x995" queue={queue} />);
  return { calls, user: userEvent.setup() };
}

/** A panel whose list can change while it is open, as live updates change it. */
function live(initial: Queue) {
  let set: (queue: Queue) => void = () => {};
  function Live() {
    const [queue, setQueue] = useState(initial);
    set = setQueue;
    return <UpNextPanel handle="0x995" queue={queue} />;
  }
  return { Live, update: (queue: Queue) => act(() => set(queue)) };
}

const rows = () => screen.getAllByTestId("up-next-entry");
const last = (calls: ReturnType<typeof mockApi>, method: string) => calls.filter((c) => c.method === method).at(-1);

describe("the Up next panel", () => {
  it("lists what is lined up, in order, and what each one is about", () => {
    open(three);
    expect(rows().map((r) => r.getAttribute("data-position"))).toEqual(["1", "2", "3"]);
    expect(rows()[0]!.textContent).toContain("Write the tests");
    expect(rows()[1]!.textContent).toContain("Refund flow");
    expect(rows()[1]!.textContent).toContain("M2");
    expect(screen.getByTestId("up-next").textContent).toContain("the moment it finishes");
    expect(screen.queryByTestId("up-next-holding")).toBeNull();
  });

  it("explains itself when nothing is lined up", () => {
    open(empty);
    expect(screen.getByTestId("up-next-empty").textContent).toContain("Nothing is lined up");
    expect(screen.queryByTestId("up-next-pause")).toBeNull();
  });

  it("says why the list is not moving", () => {
    open({ ...three, holding: "A blocking question is open: the agent gets your answer first." });
    expect(screen.getByTestId("up-next-holding").textContent).toContain("blocking question");
  });

  it("lines up a new instruction and clears the field", async () => {
    const { user, calls } = open(three);
    const field = screen.getByTestId("up-next-text") as HTMLTextAreaElement;
    expect((screen.getByTestId("up-next-add") as HTMLButtonElement).disabled).toBe(true);
    await user.type(field, "  Then tag the release ");
    await user.click(screen.getByTestId("up-next-add"));
    await waitFor(() => expect(last(calls, "POST")?.body).toEqual({ body: "Then tag the release" }));
    await waitFor(() => expect(field.value).toBe(""));
  });

  it("says it was handed over only when the new instruction left the list", async () => {
    const one: Queue = { ...empty, entries: [entry("q1", "Write the tests", 1)] };
    // Lined up behind the first one: the answer still has it, so nothing went out.
    mockApi({ "POST /api/v1/projects/0x995/queue": { status: 201, json: { ...one, entries: [...one.entries, entry("q9", "new", 2)] } } });
    const first = renderApp(<UpNextPanel handle="0x995" queue={one} />);
    const user = userEvent.setup();
    await user.type(screen.getByTestId("up-next-text"), "Then tag the release");
    await user.click(screen.getByTestId("up-next-add"));
    await waitFor(() => expect((screen.getByTestId("up-next-text") as HTMLTextAreaElement).value).toBe(""));
    expect(screen.queryByText("Handed to the agent")).toBeNull();
    first.unmount();

    // The agent was idle and took the new one: the answer does not have it.
    mockApi({ "POST /api/v1/projects/0x995/queue": { status: 201, json: empty } });
    const second = renderApp(<UpNextPanel handle="0x995" queue={empty} />);
    await user.type(screen.getByTestId("up-next-text"), "Then tag the release");
    await user.click(screen.getByTestId("up-next-add"));
    expect(await screen.findByText("It was idle, so it gets this now.")).toBeTruthy();
    second.unmount();
  });

  it("names the earlier instruction when that one is what went to the agent", async () => {
    const one: Queue = { ...empty, entries: [entry("q1", "Write the tests", 1)] };
    mockApi({ "POST /api/v1/projects/0x995/queue": { status: 201, json: { ...one, entries: [entry("q9", "Then tag the release", 1)] } } });
    renderApp(<UpNextPanel handle="0x995" queue={one} />);
    const user = userEvent.setup();
    await user.type(screen.getByTestId("up-next-text"), "Then tag the release");
    await user.click(screen.getByTestId("up-next-add"));
    expect(await screen.findByText(/gets “Write the tests” now/)).toBeTruthy();
    expect(screen.queryByText("It was idle, so it gets this now.")).toBeNull();
  });

  it("moves an instruction down and up", async () => {
    const { user, calls } = open(three);
    expect((within(rows()[0]!).getByTestId("up-next-up") as HTMLButtonElement).disabled).toBe(true);
    expect((within(rows()[2]!).getByTestId("up-next-down") as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(rows()[0]!).getByTestId("up-next-down"));
    await waitFor(() => expect(last(calls, "PATCH")).toMatchObject({ path: "/api/v1/queue/q1", body: { position: 2 } }));
    await user.click(within(rows()[1]!).getByTestId("up-next-up"));
    await waitFor(() => expect(last(calls, "PATCH")).toMatchObject({ path: "/api/v1/queue/q2", body: { position: 1 } }));
  });

  it("rewords an instruction", async () => {
    const { user, calls } = open(three);
    await user.click(within(rows()[0]!).getByTestId("up-next-edit"));
    const field = within(rows()[0]!).getByTestId("up-next-edit-text") as HTMLTextAreaElement;
    expect(field.value).toBe("Write the tests");
    await user.clear(field);
    await user.type(field, "Write the tests, unit only");
    await user.click(within(rows()[0]!).getByTestId("up-next-save"));
    await waitFor(() => expect(last(calls, "PATCH")).toMatchObject({ path: "/api/v1/queue/q1", body: { body: "Write the tests, unit only" } }));
  });

  it("starts an edit from the wording on the list now, not from when the panel opened", async () => {
    const { Live, update } = live(three);
    mockApi({});
    renderApp(<Live />);
    update({ ...three, entries: [entry("q1", "Write the tests, unit only", 1), ...three.entries.slice(1)] }); // reworded in another tab
    await userEvent.setup().click(within(rows()[0]!).getByTestId("up-next-edit"));
    expect((within(rows()[0]!).getByTestId("up-next-edit-text") as HTMLTextAreaElement).value).toBe("Write the tests, unit only");
  });

  it("keeps an unsaved rewording when the instruction leaves the list, and can line it up", async () => {
    const { Live, update } = live(three);
    const calls = mockApi({ "POST /api/v1/projects/0x995/queue": { status: 201, json: { ...three, entries: three.entries.slice(1) } } });
    renderApp(<Live />);
    const user = userEvent.setup();
    await user.click(within(rows()[0]!).getByTestId("up-next-edit"));
    const field = within(rows()[0]!).getByTestId("up-next-edit-text") as HTMLTextAreaElement;
    await user.clear(field);
    await user.type(field, "Write the tests, unit only");
    update({ ...three, entries: three.entries.slice(1).map((e, i) => ({ ...e, position: i + 1 })) }); // handed to the agent meanwhile

    const lost = await screen.findByTestId("up-next-lost-edit");
    expect(lost.textContent).toContain("not sent");
    expect(lost.textContent).toContain("Write the tests, unit only");
    await user.click(within(lost).getByTestId("up-next-lost-line-up"));
    await waitFor(() => expect(last(calls, "POST")?.body).toEqual({ body: "Write the tests, unit only" }));
    await waitFor(() => expect(screen.queryByTestId("up-next-lost-edit")).toBeNull());
  });

  it("says nothing when an edit that changed nothing leaves the list", async () => {
    const { Live, update } = live(three);
    mockApi({});
    renderApp(<Live />);
    await userEvent.setup().click(within(rows()[0]!).getByTestId("up-next-edit"));
    update({ ...three, entries: three.entries.slice(1) });
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(screen.queryByTestId("up-next-lost-edit")).toBeNull();
  });

  it("takes an instruction off the list", async () => {
    const { user, calls } = open(three);
    await user.click(within(rows()[2]!).getByTestId("up-next-remove"));
    await waitFor(() => expect(last(calls, "DELETE")?.path).toBe("/api/v1/queue/q3"));
  });

  it("pauses and resumes", async () => {
    const paused = open(three);
    expect(screen.getByTestId("up-next-pause").textContent).toContain("Pause");
    await paused.user.click(screen.getByTestId("up-next-pause"));
    await waitFor(() => expect(last(paused.calls, "PATCH")).toMatchObject({ path: "/api/v1/projects/0x995/queue", body: { paused: true } }));
  });

  it("offers to resume a paused list", async () => {
    const { user, calls } = open({ ...three, paused: true, holding: "Paused. Nothing is handed over until you resume." });
    expect(screen.getByTestId("up-next").getAttribute("data-paused")).toBe("true");
    expect(screen.getByTestId("up-next-pause").textContent).toContain("Resume");
    await user.click(screen.getByTestId("up-next-pause"));
    await waitFor(() => expect(last(calls, "PATCH")?.body).toEqual({ paused: false }));
  });
});

describe("queueing from the note box", () => {
  it("lines the note up for later instead of sending it now", async () => {
    const calls = mockApi({ "POST /api/v1/projects/0x995/queue": { status: 201, json: three } });
    renderApp(<NoteBox handle="0x995" />);
    const user = userEvent.setup();
    expect((screen.getByTestId("note-queue") as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByTestId("note-text"), "After that, update the changelog");
    await user.click(screen.getByTestId("note-queue"));
    await waitFor(() => expect(last(calls, "POST")).toMatchObject({ path: "/api/v1/projects/0x995/queue", body: { body: "After that, update the changelog" } }));
    await waitFor(() => expect((screen.getByTestId("note-text") as HTMLTextAreaElement).value).toBe(""));
    expect(calls.some((c) => c.path.endsWith("/notes"))).toBe(false);
  });
});

describe("the Up next panel in the two looks", () => {
  afterEach(() => {
    delete document.documentElement.dataset.look;
  });
  const paused: Queue = { ...three, paused: true, holding: "Paused. Nothing is handed over until you resume." };

  it("has no amber for a pause: the human chose it", () => {
    open(paused);
    expect(screen.getByTestId("up-next-pause").textContent).toBe("Resume");
    expect(screen.getByTestId("up-next-pause").className).not.toContain("warn");
    expect(screen.getByTestId("up-next-holding").className).toContain("clear:bg-neutral-fill");
  });

  it("keeps the buttons of the classic look", () => {
    document.documentElement.dataset.look = "classic";
    open(paused);
    expect(screen.getByTestId("up-next-pause").className).toContain("bg-warn-fill");
    expect(within(rows()[1]!).getByTestId("up-next-up").className).toContain("sticker-sm");
  });
});
