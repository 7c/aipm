import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { amberIn } from "../test/harness";
import { ScopeCourse } from "./ScopeCourse";

const days = [
  { at: "2026-11-16T10:00:00Z", planned: 3, done: 0 },
  { at: "2026-11-17T10:00:00Z", planned: 3, done: 1 },
  { at: "2026-11-18T10:00:00Z", planned: 5, done: 1 },
  { at: "2026-11-19T10:00:00Z", planned: 5, done: 4 },
];

describe("what was planned against what is done", () => {
  it("says the week in one line and draws the course when that is opened", async () => {
    const user = userEvent.setup();
    render(<ScopeCourse week={{ added: 5, done: 4 }} days={days} />);
    expect(screen.queryByTestId("scope-course")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Last 7 days in this project: 5 modules added, 4 done" }));
    const readout = await screen.findByTestId("scope-readout");
    expect(readout.textContent?.replace(/\s+/g, " ").trim()).toBe("Now 5 planned 4 done1 to do");
    expect(amberIn(screen.getByTestId("scope-course"))).toEqual([]);
  });

  it("reads off a day with the arrow keys, and goes back to today when left", async () => {
    const user = userEvent.setup();
    render(<ScopeCourse week={{ added: 5, done: 4 }} days={days} />);
    await user.click(screen.getByTestId("scope-week"));
    const slider = await screen.findByRole("slider", { name: "Modules planned and done, by day" });
    slider.focus();
    expect(slider.getAttribute("aria-valuetext")).toBe("Now: 5 planned, 4 done, 1 to do");
    await user.keyboard("{ArrowLeft}");
    expect(slider.getAttribute("aria-valuetext")).toMatch(/18.*: 5 planned, 1 done, 4 to do/);
    await user.keyboard("{Home}{ArrowLeft}");
    expect(slider.getAttribute("aria-valuetext")).toMatch(/16.*: 3 planned, 0 done, 3 to do/);
    fireEvent.blur(slider);
    expect(slider.getAttribute("aria-valuetext")).toContain("Now");
  });

  it("is one line without a course while there is nothing to compare, and nothing when nothing happened", () => {
    const { rerender } = render(<ScopeCourse week={{ added: 3, done: 0 }} days={days.slice(0, 1)} />);
    expect(screen.getByTestId("scope-week").textContent).toBe("Last 7 days in this project: 3 modules added, none done");
    expect(screen.queryByRole("button")).toBeNull();
    rerender(<ScopeCourse week={{ added: 0, done: 0 }} days={[]} />);
    expect(screen.queryByTestId("scope-week")).toBeNull();
  });
});
