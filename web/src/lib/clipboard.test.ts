import { afterEach, describe, expect, it, vi } from "vitest";
import { copyToClipboard } from "./clipboard";

describe("copying when the browser refuses its clipboard", () => {
  afterEach(() => {
    Reflect.deleteProperty(document, "execCommand");
    Reflect.deleteProperty(navigator, "clipboard");
    document.body.replaceChildren();
  });

  // Over plain http there is no clipboard at all; elsewhere it may refuse. Chrome moves the focus
  // into a field whose text is selected, as select() does here.
  function refusedClipboard(copied: () => boolean, clipboard: "missing" | "refusing") {
    const writeText = () => Promise.reject(new Error("not allowed"));
    Object.defineProperty(navigator, "clipboard", { value: clipboard === "missing" ? undefined : { writeText }, configurable: true });
    vi.spyOn(HTMLTextAreaElement.prototype, "select").mockImplementation(function (this: HTMLTextAreaElement) {
      this.focus();
    });
    const execCommand = vi.fn(copied);
    Object.defineProperty(document, "execCommand", { value: execCommand, configurable: true });
    const button = document.createElement("button");
    document.body.appendChild(button);
    button.focus();
    return { button, execCommand };
  }

  it("copies a selection the old way and gives the focus back to where it was", async () => {
    const { button, execCommand } = refusedClipboard(() => true, "refusing");
    expect(await copyToClipboard("Retry logic (P2), AIPM 0x995/PL1/M6/P2")).toBe(true);
    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(document.activeElement).toBe(button);
    expect(document.querySelector("textarea")).toBeNull();
  });

  it("says when that fails too, and leaves nothing behind", async () => {
    const { button } = refusedClipboard(() => {
      throw new Error("not supported");
    }, "missing");
    expect(await copyToClipboard("x")).toBe(false);
    expect(document.activeElement).toBe(button);
    expect(document.querySelector("textarea")).toBeNull();
  });
});
