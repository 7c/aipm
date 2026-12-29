import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeDecision } from "../test/fixtures";
import { mockApi, renderApp } from "../test/harness";
import { DecisionCard } from "./DecisionCard";
import { NoteBox } from "./NoteBox";

const KEEP = "POST /api/v1/projects/0x995/pictures";
const screenshot = (name = "shot.png", type = "image/png") => new File([new Uint8Array([137, 80, 78, 71, 1, 2, 3])], name, { type });
const kept = (id: string) => ({ status: 201, json: { id, type: "image/png", bytes: 7, width: 1280, height: 720, created_at: "2026-11-19T09:00:00Z" } });
/** What a browser hands over when a screenshot is pasted. */
const paste = (into: Element, ...files: File[]) => fireEvent.paste(into, { clipboardData: { files, items: [] } });

describe("pictures with what the human writes", () => {
  it("keeps a pasted screenshot and sends it with the answer", async () => {
    const calls = mockApi({ [KEEP]: kept("pic_one"), "POST /api/v1/decisions/d4/answer": { json: makeDecision({ status: "answered" }) } });
    renderApp(<DecisionCard decision={makeDecision()} showProject />);
    const user = userEvent.setup();
    paste(screen.getByTestId("answer-text"), screenshot());
    // Kept on the server at once, as it is: the picture and nothing around it.
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/projects/0x995/pictures")?.body).toEqual({ bytes: 7 }));
    const pasted = await screen.findByTestId("pasted-picture");
    await waitFor(() => expect(pasted.getAttribute("data-state")).toBe("kept"));
    expect(pasted.textContent).toContain("1280×720");
    // Words that are pasted are pasted as ever, and are no picture.
    fireEvent.paste(screen.getByTestId("answer-text"), { clipboardData: { files: [], items: [], getData: () => "some words" } });
    expect(screen.getAllByTestId("pasted-picture")).toHaveLength(1);
    await user.click(screen.getByTestId("option-keep"));
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/decisions/d4/answer")?.body).toEqual({ option: "keep", version: 1, pictures: ["pic_one"] }));
  });

  it("takes a picture out again before it is sent, and says when something is no picture", async () => {
    const calls = mockApi({ [KEEP]: kept("pic_one"), "POST /api/v1/decisions/d4/answer": { json: makeDecision({ status: "answered" }) } });
    renderApp(<DecisionCard decision={makeDecision()} showProject />);
    const user = userEvent.setup({ applyAccept: false }); // as when a file is dropped that the dialog would not have offered
    paste(screen.getByTestId("answer-text"), screenshot());
    await waitFor(() => expect(screen.getByTestId("pasted-picture").getAttribute("data-state")).toBe("kept"));
    await user.click(screen.getByRole("button", { name: "Take this picture out" }));
    expect(screen.queryByTestId("pasted-picture")).toBeNull();
    // Chosen from the files, where pasting is no way: a drawing in SVG is none of the pictures that are taken.
    await user.upload(screen.getAllByTestId("picture-file")[0]!, new File(["<svg/>"], "drawing.svg", { type: "image/svg+xml" }));
    const refused = await screen.findByTestId("pasted-picture");
    expect(refused.getAttribute("data-state")).toBe("failed");
    expect(refused.textContent).toContain("Only PNG, JPEG, WebP or GIF");
    expect(calls.filter((c) => c.path === "/api/v1/projects/0x995/pictures")).toHaveLength(1);
    await user.click(screen.getByTestId("option-keep"));
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/decisions/d4/answer")?.body).toEqual({ option: "keep", version: 1 }));
  });

  it("lets a picture be the whole request for a revision", async () => {
    const calls = mockApi({ [KEEP]: kept("pic_two"), "POST /api/v1/decisions/d4/revision": { json: makeDecision() } });
    renderApp(<DecisionCard decision={makeDecision()} showProject />);
    const user = userEvent.setup();
    await user.click(screen.getByTestId("dc-revise"));
    const send = screen.getByTestId("revision-send") as HTMLButtonElement;
    expect(send.disabled).toBe(true);
    paste(screen.getByTestId("revision-text"), screenshot());
    await waitFor(() => expect(send.disabled).toBe(false));
    // It belongs to the request, not to the answer above it.
    expect(within(screen.getByTestId("revision-form")).getAllByTestId("pasted-picture")).toHaveLength(1);
    expect(within(screen.getByTestId("answer-form")).getAllByTestId("pasted-picture")).toHaveLength(1);
    await user.click(send);
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/decisions/d4/revision")?.body).toEqual({ text: "See the picture.", pictures: ["pic_two"] }));
  });

  it("sends pictures with a note, and waits until each is kept", async () => {
    let release: () => void = () => {};
    const slow = new Promise<void>((done) => (release = done));
    const calls = mockApi({
      [KEEP]: async () => {
        await slow;
        return kept("pic_three");
      },
      "POST /api/v1/projects/0x995/notes": { status: 201, json: {} },
    });
    renderApp(<NoteBox handle="0x995" />);
    const user = userEvent.setup();
    await user.type(screen.getByTestId("note-text"), "The page looks like this");
    paste(screen.getByTestId("note-text"), screenshot("a.png"), screenshot("b.jpg", "image/jpeg"));
    expect(await screen.findAllByTestId("pasted-picture")).toHaveLength(2);
    expect((screen.getByTestId("note-send") as HTMLButtonElement).disabled).toBe(true); // not while one is on its way
    expect((screen.getByTestId("note-queue") as HTMLButtonElement).disabled).toBe(true); // what waits for later has words only
    release();
    await waitFor(() => expect((screen.getByTestId("note-send") as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByTestId("note-send"));
    await waitFor(() =>
      expect(calls.find((c) => c.path === "/api/v1/projects/0x995/notes")?.body).toEqual({ body: "The page looks like this", pictures: ["pic_three", "pic_three"] }),
    );
    await waitFor(() => expect(screen.queryByTestId("pasted-picture")).toBeNull());
  });

  it("shows the pictures that went with an answer, small and whole behind a click", () => {
    mockApi({});
    renderApp(
      <DecisionCard
        showProject
        decision={makeDecision({
          status: "answered", answer_option: "keep", answered_at: "2026-11-19T09:10:00Z", answered_by: "human",
          answer_pictures: [
            { id: "pic_a", type: "image/png", bytes: 2048, width: 800, height: 600, created_at: "2026-11-19T09:10:00Z" },
            { id: "pic_b", type: "image/jpeg", bytes: 4096, created_at: "2026-11-19T09:10:00Z" },
          ],
        })}
      />,
    );
    const shown = screen.getAllByTestId("sent-picture") as HTMLImageElement[];
    expect(shown.map((i) => i.getAttribute("src"))).toEqual(["/api/v1/pictures/pic_a", "/api/v1/pictures/pic_b"]);
    expect(shown[0]!.alt).toBe("Picture 1 of 2 that came with it");
    expect(shown[0]!.closest("a")!.getAttribute("href")).toBe("/api/v1/pictures/pic_a");
    expect(shown[0]!.closest("a")!.getAttribute("target")).toBe("_blank");
  });
});
