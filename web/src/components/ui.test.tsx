import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { ItemStatus } from "../api/client";
import { makeDecision, makeItem } from "../test/fixtures";
import { columnOf } from "./BoardColumns";
import { deliveryPhrase } from "./DeliveryTrail";
import { formatTitled, Pill, ProgressBar, Ref, Titled } from "./ui";

describe("title with ref", () => {
  it("writes the title first and the ref after it", () => {
    expect(formatTitled("Webhook handlers", "M6")).toBe("Webhook handlers · M6");
  });

  it("renders the title before the ref and never the ref alone", () => {
    render(<Titled title="Webhook handlers" code="M6" />);
    const title = screen.getByText("Webhook handlers");
    const code = screen.getByText("M6");
    expect(title.compareDocumentPosition(code) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(title.parentElement).toBe(code.parentElement);
    expect(title.parentElement?.getAttribute("data-titled")).toBe("Webhook handlers · M6");
  });

  it("sets refs in a monospace face", () => {
    render(<Titled title="Retry logic" code="M20/P8" />);
    expect(screen.getByText("M20/P8").className).toContain("font-mono");
  });

  it("makes what a person says to an agent stand out, and keeps handles quiet", () => {
    render(
      <>
        <Titled title="Order the labels" code="T4" />
        <Titled title="Web shop" code="0x78f" />
        <Ref>7d3f1c52</Ref>
      </>,
    );
    const quiet = (code: string) => screen.getByText(code).className.includes("clear:text-muted");
    expect(["T4", "0x78f", "7d3f1c52"].map(quiet)).toEqual([false, true, true]);
  });
});

describe("ProgressBar", () => {
  it("exposes done and total to assistive tech and to tests", () => {
    render(<ProgressBar done={5} total={12} />);
    const bar = screen.getByRole("progressbar");
    expect(bar.getAttribute("aria-valuenow")).toBe("5");
    expect(bar.getAttribute("aria-valuemax")).toBe("12");
    expect(bar.getAttribute("aria-label")).toBe("5 of 12 done");
    expect(bar.getAttribute("data-testid")).toBe("progress-bar");
    expect((bar.firstElementChild as HTMLElement).style.width).toBe("42%");
  });

  it("is empty for a plan without modules and never overflows", () => {
    const { rerender } = render(<ProgressBar done={0} total={0} />);
    expect((screen.getByRole("progressbar").firstElementChild as HTMLElement).style.width).toBe("0%");
    rerender(<ProgressBar done={9} total={4} />);
    expect((screen.getByRole("progressbar").firstElementChild as HTMLElement).style.width).toBe("100%");
  });
});

describe("Pill", () => {
  it("passes test ids and state attributes through", () => {
    render(
      <Pill tone="warn" data-testid="status-pill" data-status="waiting_decision">
        waiting on you
      </Pill>,
    );
    const pill = screen.getByTestId("status-pill");
    expect(pill.textContent).toBe("waiting on you");
    expect(pill.getAttribute("data-status")).toBe("waiting_decision");
    expect(pill.className).toContain("bg-warn-fill");
  });
});

describe("board columns", () => {
  const card = (status: ItemStatus, decisions = 0) => ({
    item: makeItem({ status }),
    decisions: Array.from({ length: decisions }, (_, i) => makeDecision({ id: `d${i}` })),
  });

  it("maps each status to its column", () => {
    expect(columnOf(card("todo"))).toBe("planned");
    expect(columnOf(card("in_progress"))).toBe("working");
    expect(columnOf(card("waiting_decision"))).toBe("needs");
    expect(columnOf(card("blocked"))).toBe("needs");
    expect(columnOf(card("review"))).toBe("review");
    expect(columnOf(card("done"))).toBe("done");
    expect(columnOf(card("skipped"))).toBe("done");
  });

  it("moves a module with an open decision to Needs you, unless it is finished", () => {
    expect(columnOf(card("in_progress", 1))).toBe("needs");
    expect(columnOf(card("todo", 2))).toBe("needs");
    expect(columnOf(card("done", 1))).toBe("done");
  });
});

describe("deliveryPhrase", () => {
  it("says how and to whom a message was delivered", () => {
    expect(deliveryPhrase("waiter", "claude:3f9a1c2e-0000")).toBe("via idle wake to Claude 3f9a1c2e");
    expect(deliveryPhrase("pull", null)).toBe("via inbox check");
    expect(deliveryPhrase(null, null)).toBe("");
  });
});
