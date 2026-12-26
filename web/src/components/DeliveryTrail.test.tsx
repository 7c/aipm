import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { QueryClientProvider } from "@tanstack/react-query";
import { newQueryClient } from "../test/harness";
import { DeliveryTrail } from "./DeliveryTrail";

describe("the delivery trail", () => {
  it("shows what the agent said it did with the message, as text", () => {
    render(<DeliveryTrail startLabel="Sent" status="acked" via="pull" session="claude:3f9a1c2e-0000" reply={'Dropped it <img src="x">'} />);
    expect(screen.getByTestId("trail-reply").textContent).toBe('Claude 3f9a1c2e: Dropped it <img src="x">');
    expect(document.querySelector("img")).toBeNull();
  });

  it("says when the agent went on without acknowledging it, and what can be done", () => {
    render(
      <QueryClientProvider client={newQueryClient()}>
        <DeliveryTrail startLabel="Answered" status="delivered" session="claude:3f9a1c2e-0000" message="m1" unheeded={{ minutes: 95, turn_ended: false }} />
      </QueryClientProvider>,
    );
    expect(screen.getByTestId("trail-acked").textContent).toContain("Not acknowledged, though it worked on for 1h 35m");
    expect(screen.getByTestId("unheeded-again")).toBeTruthy();
    expect(screen.getByTestId("unheeded-let-be")).toBeTruthy();
  });

  it("has no line for it when the agent said nothing", () => {
    render(<DeliveryTrail startLabel="Sent" status="acked" />);
    expect(screen.queryByTestId("trail-reply")).toBeNull();
  });
});
