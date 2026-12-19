import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderApp } from "../test/harness";
import { CopyRef } from "./CopyRef";
import { toast } from "./kit";

describe("the button that copies a reference", () => {
  afterEach(() => Reflect.deleteProperty(document, "execCommand"));

  it("keeps the text to copy by hand in view long enough to select it on a phone", async () => {
    const user = userEvent.setup();
    renderApp(<CopyRef text="Retry logic (P2), AIPM 0x995/PL1/M6/P2" name="Retry logic (P2)" />);
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("not allowed"));
    Object.defineProperty(document, "execCommand", { value: () => false, configurable: true });
    const failed = vi.spyOn(toast, "error");
    await user.click(screen.getByTestId("copy-ref"));
    expect(failed).toHaveBeenCalledWith(
      "Could not copy",
      expect.objectContaining({ description: expect.stringContaining("AIPM 0x995/PL1/M6/P2") }),
    );
    expect(failed.mock.calls[0][1]?.duration).toBeGreaterThanOrEqual(30_000);
  });
});
