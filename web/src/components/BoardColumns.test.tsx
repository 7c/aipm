import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { makeDecision, makeItem, makePlan } from "../test/fixtures";
import { BoardColumns, cardsForPlan } from "./BoardColumns";

const SHOP = { handle: "0x995", name: "payments-api", theme: "berry" };
const plan = makePlan({
  items: [
    makeItem({ id: "m1", ref: "M1", path: "M1", title: "Schema changes", status: "done", active_seconds: 4 }),
    makeItem({ id: "m2", ref: "M2", path: "M2", title: "Refund flow", status: "in_progress", active_seconds: 60 }),
    makeItem({ id: "m3", ref: "M3", path: "M3", title: "Webhook handlers", summary: "Events from both versions", status: "waiting_decision", active_seconds: 7 }),
    makeItem({ id: "m4", ref: "M4", path: "M4", title: "Cleanup", status: "todo", active_seconds: 0 }),
  ],
});
const asked = [makeDecision({ code: "D1", item_id: "m3" })];

function board(project?: typeof SHOP) {
  render(
    <MemoryRouter>
      <BoardColumns cards={cardsForPlan(plan, asked, project)} />
    </MemoryRouter>,
  );
  return within(screen.getByTestId("board"));
}
const columns = () => [...screen.getByTestId("board").children].map((c) => c.getAttribute("aria-label"));
const card = (ref: string) => screen.getAllByTestId("board-card").find((c) => c.dataset.ref === ref)!;
/** What comes first in the document: that is the order for the keyboard and for a screen reader. */
const before = (a: Element, b: Element) => Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);

afterEach(() => {
  delete document.documentElement.dataset.look;
});

describe("the board in the clear look", () => {
  it("starts with what needs the human, for the eye and for the keyboard alike", () => {
    board();
    expect(columns()).toEqual(["Needs you", "Working", "Review", "Planned", "Done"]);
  });

  it("has a heading over every column, and says how many cards it has", () => {
    const b = board();
    expect(b.getAllByRole("heading").map((h) => h.textContent)).toEqual(["Needs you", "Working", "Review", "Planned", "Done"]);
    expect(screen.getByTestId("board-column-working").querySelector("header")!.textContent).toBe("Working1");
    expect(screen.getByTestId("board-column-review").textContent).toContain("Nothing here.");
  });

  it("keeps amber for the column that needs the human, and only while something is in it", () => {
    board();
    const count = (id: string) => screen.getByTestId(`board-column-${id}`).querySelector("header")!.lastElementChild!;
    expect(count("needs").className).toContain("bg-warn-fill");
    for (const id of ["working", "review", "planned", "done"]) expect(count(id).className).not.toContain("warn");
  });

  it("does not colour an empty Needs you", () => {
    render(
      <MemoryRouter>
        <BoardColumns cards={[]} />
      </MemoryRouter>,
    );
    expect(screen.getByTestId("board-column-needs").querySelector("header")!.innerHTML).not.toContain("bg-warn-fill");
  });

  it("asks the question before it describes the module", () => {
    board();
    const question = within(card("M3")).getByTestId("card-decision");
    expect(question.textContent).toBe("Decision: Keep Stripe v1 webhooks? D1");
    expect(before(question, within(card("M3")).getByText("Events from both versions"))).toBe(true);
  });

  it("leaves out the time of a module nobody worked on yet", () => {
    board();
    expect(within(card("M4")).getByTestId("card-time").hidden).toBe(true);
    expect(within(card("M1")).getByTestId("card-time").hidden).toBe(false);
    expect(within(card("M1")).getByTestId("card-time").textContent).toBe("4s");
  });

  it("names the project of a card, with the mark of its own theme", () => {
    board(SHOP);
    expect(card("M2").textContent).toContain("payments-api0x995");
    expect(card("M2").querySelector(".bg-mark")).not.toBeNull();
  });
});

describe("the board in the classic look", () => {
  beforeEach(() => {
    document.documentElement.dataset.look = "classic";
  });

  it("is as it was: from planned to done, and a dash for no time", () => {
    const b = board(SHOP);
    expect(columns()).toEqual(["Planned", "Working", "Needs you", "Review", "Done"]);
    expect(b.queryByRole("heading")).toBeNull();
    expect(within(card("M4")).getByTestId("card-time").textContent).toBe("–");
    expect(card("M2").querySelector(".bg-mark")).toBeNull();
  });
});
