import { describe, expect, it } from "vitest";
import { makeDecision } from "../test/fixtures";
import { sameAnswer } from "./askedBefore";

const before = { id: "d1", code: "D1", question: "Keep Stripe v1 webhooks?", answer: "Drop v1 — after May", answered_at: "2026-11-19T09:00:00Z" };

describe("the same answer again", () => {
  it("is the option of that name, with the words", () => {
    expect(sameAnswer(makeDecision({ asked_before: { ...before, answer_option: "drop", answer_text: "after May" } }))).toEqual({ option: "drop", text: "after May" });
  });
  it("leaves the words out where the question takes none", () => {
    expect(sameAnswer(makeDecision({ allow_text: false, asked_before: { ...before, answer_option: "drop", answer_text: "after May" } }))).toEqual({ option: "drop", text: "" });
  });
  it("is said in words when the option is gone, and not at all when words are not taken", () => {
    expect(sameAnswer(makeDecision({ asked_before: before }))).toEqual({ text: "Drop v1 — after May" });
    expect(sameAnswer(makeDecision({ allow_text: false, asked_before: before }))).toBeNull();
    expect(sameAnswer(makeDecision())).toBeNull();
  });
});
