import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeDecision, makeMessage } from "../test/fixtures";
import { amberIn, mockApi, renderApp } from "../test/harness";
import { DecisionCard } from "./DecisionCard";

const ANSWER = "POST /api/v1/decisions/d4/answer";

function setup(decision = makeDecision(), reply: Parameters<typeof mockApi>[0][string] = { json: makeDecision({ status: "answered" }) }) {
  const calls = mockApi({ [ANSWER]: reply });
  renderApp(<DecisionCard decision={decision} showProject />);
  const posts = () => calls.filter((c) => c.method === "POST");
  return { calls, posts, user: userEvent.setup() };
}

describe("an open decision", () => {
  it("shows the question with its code, the project and the agent's options", () => {
    setup();
    const card = screen.getByTestId("decision-D4");
    expect(card.getAttribute("data-status")).toBe("open");
    expect(card.getAttribute("data-project")).toBe("0x995");
    expect(within(card).getByTestId("dc-question").textContent).toBe("Keep Stripe v1 webhooks? D4");
    expect(within(card).getByTestId("dc-project").textContent).toContain("payments-api");
    expect(within(card).getByText("Claude asks")).toBeTruthy();
    const options = within(card).getAllByRole("radio");
    expect(options.map((o) => o.getAttribute("data-testid"))).toEqual(["option-drop", "option-keep"]);
    expect(options.every((o) => o.getAttribute("aria-checked") === "false")).toBe(true);
    expect(within(card).getByText("agent recommends")).toBeTruthy();
  });

  it("keeps amber for the waiting itself: what is chosen and what sends it have the colour of the theme", async () => {
    const { user } = setup();
    await user.click(screen.getByTestId("option-keep"));
    expect(amberIn(screen.getByTestId("dc-waiting"))).toContain("bg-warn-fill");
    expect(amberIn(screen.getByTestId("answer-form"))).toEqual([]);
    expect(amberIn(screen.getByTestId("answer-form"), "classic")).toEqual(expect.arrayContaining(["classic:data-checked:bg-warn-fill", "bg-warn-fill"]));
  });

  it("says what the human answered before, and fills it in without sending it", async () => {
    const { user, posts } = setup(
      makeDecision({ asked_before: { id: "d1", code: "D1", question: "Keep the Stripe v1 webhooks?", answer: "Drop v1 — after May", answer_option: "drop", answer_text: "after May", answered_at: "2026-11-18T09:00:00Z" } }),
    );
    const line = screen.getByTestId("asked-before");
    expect(line.textContent).toContain("You answered this before (D1, ");
    expect(line.textContent).toContain("Drop v1 — after May");
    expect(within(line).getByRole("link").getAttribute("href")).toBe("/p/0x995/decisions?d=D1");
    expect(amberIn(line)).toEqual([]);
    await user.click(screen.getByTestId("same-answer"));
    expect(screen.getByTestId("option-drop").getAttribute("aria-checked")).toBe("true");
    expect((screen.getByTestId("answer-text") as HTMLTextAreaElement).value).toBe("after May");
    expect(posts()).toHaveLength(0);
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ option: "drop", text: "after May" });
  });

  it("keeps what is written when the answer of then is used again", async () => {
    const { user } = setup(
      makeDecision({ asked_before: { id: "d1", code: "D1", question: "Keep the Stripe v1 webhooks?", answer: "Drop v1 — after May", answer_option: "drop", answer_text: "after May", answered_at: "2026-11-18T09:00:00Z" } }),
    );
    const field = () => (screen.getByTestId("answer-text") as HTMLTextAreaElement).value;
    await user.type(screen.getByTestId("answer-text"), "Tell the partners");
    await user.click(screen.getByTestId("same-answer"));
    expect(field()).toBe("Tell the partners\nafter May");
    await user.click(screen.getByTestId("same-answer")); // once more adds nothing
    expect(field()).toBe("Tell the partners\nafter May");
  });

  it("cannot be sent until an option is chosen or something is typed", async () => {
    const { user, posts } = setup();
    const submit = screen.getByTestId("answer-submit") as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    await user.click(submit);
    expect(posts()).toHaveLength(0);

    await user.type(screen.getByTestId("answer-text"), "   ");
    expect(submit.disabled).toBe(true);
  });

  it("sends the chosen option and nothing else", async () => {
    const { user, posts } = setup();
    await user.click(screen.getByTestId("option-drop"));
    expect(screen.getByTestId("option-drop").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("option-keep").getAttribute("aria-checked")).toBe("false");
    expect(posts()).toHaveLength(0);

    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ option: "drop" });
  });

  it("lets a later choice replace an earlier one", async () => {
    const { user, posts } = setup();
    await user.click(screen.getByTestId("option-drop"));
    await user.click(screen.getByTestId("option-keep"));
    expect(screen.getByTestId("option-drop").getAttribute("aria-checked")).toBe("false");
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ option: "keep" });
  });

  it("moves between options with the arrow keys", async () => {
    const { user } = setup();
    await user.click(screen.getByTestId("option-drop"));
    await user.keyboard("{ArrowDown}");
    expect(screen.getByTestId("option-keep").getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(screen.getByTestId("option-keep"));
  });

  it("sends an option together with a trimmed note", async () => {
    const { user, posts } = setup();
    await user.click(screen.getByTestId("option-keep"));
    await user.type(screen.getByTestId("answer-text"), "  until January  ");
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ option: "keep", text: "until January" });
  });

  it("accepts free text alone when the agent gave no options", async () => {
    const { user, posts } = setup(makeDecision({ options: [] }));
    expect(screen.queryByRole("radiogroup")).toBeNull();
    const submit = screen.getByTestId("answer-submit") as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    await user.type(screen.getByTestId("answer-text"), "Use Postgres 17");
    expect(submit.disabled).toBe(false);
    await user.click(submit);
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ text: "Use Postgres 17" });
  });

  it("sends with Ctrl+Enter from the note field", async () => {
    const { user, posts } = setup(makeDecision({ options: [] }));
    await user.type(screen.getByTestId("answer-text"), "Go ahead{Control>}{Enter}{/Control}");
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ text: "Go ahead" });
  });

  it("has no text field when the agent only allows its options", () => {
    setup(makeDecision({ allow_text: false }));
    expect(screen.queryByTestId("answer-text")).toBeNull();
    expect(screen.getByTestId("answer-submit")).toBeTruthy();
  });

  it("shows the server's refusal and keeps the form", async () => {
    const { user } = setup(makeDecision(), {
      status: 409,
      json: { error: { code: "conflict", message: "This decision was already answered." } },
    });
    await user.click(screen.getByTestId("option-drop"));
    await user.click(screen.getByTestId("answer-submit"));
    expect((await screen.findByTestId("error-note")).textContent).toBe("This decision was already answered.");
    expect(screen.getByTestId("answer-form")).toBeTruthy();
  });

  it("links to the item it blocks, title first", () => {
    setup(makeDecision({ item_id: "i7", item_path: "M7", item_title: "Refund flow" }));
    const link = screen.getByTestId("dc-item");
    expect(link.textContent).toBe("Refund flow M7");
    expect(link.getAttribute("href")).toBe("/p/0x995?item=M7");
    expect(link.parentElement!.textContent).toBe("blocksRefund flow M7");
    expect(screen.queryByText("not blocking")).toBeNull();
  });

  it("says what a question that does not block is about, not that it blocks it", () => {
    setup(makeDecision({ blocking: false, item_id: "i7", item_path: "M7", item_title: "Refund flow" }));
    expect(screen.getByTestId("dc-item").parentElement!.textContent).toBe("aboutRefund flow M7");
    expect(screen.getByText("not blocking")).toBeTruthy();
    expect(screen.queryByText("blocks")).toBeNull();
  });
});

describe("dismissing a question", () => {
  const DISMISS = "POST /api/v1/decisions/dismiss";
  function open(card = <DecisionCard decision={makeDecision()} />, reply: Parameters<typeof mockApi>[0][string] = { json: [] }) {
    const calls = mockApi({ [DISMISS]: reply });
    renderApp(card);
    const user = userEvent.setup();
    return { user, posts: () => calls.filter((c) => c.method === "POST") };
  }

  it("says that it was answered in the chat, in two presses", async () => {
    const { user, posts } = open();
    // Heard without the card around it, the button still says which question it is about.
    expect(screen.getByTestId("dismiss-menu").getAttribute("aria-label")).toMatch(/^Dismiss: .{5,} \(D4\)$/);
    await user.click(screen.getByTestId("dismiss-menu"));
    expect(posts()).toHaveLength(0);
    const entry = await screen.findByTestId("dismiss-in_chat");
    expect(entry.textContent).toContain("I answered in the chat");
    expect(screen.queryByTestId("dismiss-all")).toBeNull();
    await user.click(entry);
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ decisions: ["d4"], reason: "in_chat" });
    expect(await screen.findByText("Question closed")).toBeTruthy();
  });

  it("takes what was typed along when the question is not needed any more", async () => {
    const { user, posts } = open();
    await user.type(screen.getByTestId("answer-text"), " we drop the feature ");
    await user.click(screen.getByTestId("dismiss-menu"));
    await user.click(await screen.findByTestId("dismiss-not_needed"));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ decisions: ["d4"], reason: "not_needed", note: "we drop the feature" });
  });

  it("closes all open questions of the project at once", async () => {
    const { user, posts } = open(<DecisionCard decision={makeDecision()} openInProject={["d4", "d5", "d6"]} />);
    await user.type(screen.getByTestId("answer-text"), "only about this one");
    await user.click(screen.getByTestId("dismiss-menu"));
    const all = await screen.findByTestId("dismiss-all");
    expect(all.textContent).toContain("I answered all 3 in the chat");
    expect(all.textContent).toContain("payments-api");
    await user.click(all);
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.body).toEqual({ decisions: ["d4", "d5", "d6"], reason: "in_chat" });
    expect(await screen.findByText("3 questions closed")).toBeTruthy();
  });

  it("shows why it did not work and keeps the form", async () => {
    const { user } = open(undefined, { status: 409, json: { error: { code: "conflict", message: "decision D4 is already answered" } } });
    await user.click(screen.getByTestId("dismiss-menu"));
    await user.click(await screen.findByTestId("dismiss-in_chat"));
    expect((await screen.findByTestId("error-note")).textContent).toBe("decision D4 is already answered");
    expect(screen.getByTestId("answer-form")).toBeTruthy();
  });

  it("says afterwards why it was closed, and still takes an answer", async () => {
    const calls = mockApi({ [ANSWER]: { json: makeDecision({ status: "answered" }) } });
    renderApp(
      <DecisionCard
        decision={makeDecision({
          status: "dismissed",
          dismissed_as: "not_needed",
          dismissed_at: "2026-11-19T10:05:00Z",
          delivery: { message_id: "m1", status: "queued", via: null, session: null, at: null },
        })}
      />,
    );
    const user = userEvent.setup();
    const card = screen.getByTestId("decision-D4");
    expect(card.getAttribute("data-status")).toBe("dismissed");
    expect(within(card).getByTestId("dc-dismissed").textContent).toBe("You said that this needs no answer any more.");
    expect(within(card).getByTestId("delivery-trail").textContent).toContain("Dismissed");
    expect(screen.queryByTestId("answer-form")).toBeNull();
    await user.click(screen.getByTestId("dc-answer-after-all"));
    expect(screen.queryByTestId("dismiss-menu")).toBeNull();
    await user.click(screen.getByTestId("option-keep"));
    await user.click(screen.getByTestId("answer-submit"));
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ option: "keep" });
  });

  it("marks an answer that the agent wrote down, and lets the human correct it", async () => {
    mockApi({});
    renderApp(
      <DecisionCard decision={makeDecision({ status: "answered", answer_option: "drop", answered_by: "chat", answered_at: "2026-11-19T10:05:00Z" })} />,
    );
    expect(screen.getByTestId("dc-chat-answered").textContent).toBe("answered in the chat");
    expect(screen.getByTestId("dc-answer").textContent).toBe("What the agent noted from the chat: Drop v1");
    expect(screen.queryByTestId("delivery-trail")).toBeNull();
    const correct = screen.getByTestId("dc-answer-after-all");
    expect(correct.textContent).toBe("Not what you said? Answer here");
    await userEvent.setup().click(correct);
    expect(screen.getByTestId("answer-form")).toBeTruthy();
  });
});

describe("an answered decision", () => {
  const answered = makeDecision({
    status: "answered",
    answer_option: "drop",
    answer_text: "no v1 customers left",
    answered_at: "2026-11-19T10:05:00Z",
    delivery: { message_id: "m1", status: "queued", via: null, session: null, at: null },
  });

  it("shows what was answered instead of the form", () => {
    mockApi({});
    renderApp(<DecisionCard decision={answered} />);
    expect(screen.queryByTestId("answer-form")).toBeNull();
    expect(screen.getByTestId("dc-answer").textContent).toBe("You answered: Drop v1 – “no v1 customers left”");
  });

  it("lets the human make a house rule of what they answered, and only of that", async () => {
    mockApi({});
    const { unmount } = renderApp(<DecisionCard decision={answered} />);
    await userEvent.setup().click(screen.getByTestId("make-rule"));
    expect(screen.getByTestId("where").textContent).toBe("/rules");
    expect(JSON.parse(screen.getByTestId("where").dataset.state!)).toEqual({ rule: { title: "Keep Stripe v1 webhooks?", text: "Drop v1: no v1 customers left" } });
    unmount();
    // What a rule of the project or the agent's notes answered is not in the human's words.
    for (const by of ["standing_answer", "chat"] as const) {
      const other = renderApp(<DecisionCard decision={{ ...answered, answered_by: by }} />);
      expect(screen.queryByTestId("make-rule")).toBeNull();
      other.unmount();
    }
  });

  it("does not call for the human while an answer is on its way to the agent", () => {
    mockApi({});
    renderApp(<DecisionCard decision={answered} />);
    expect(amberIn(screen.getByTestId("delivery-trail"))).toEqual([]);
    expect(amberIn(screen.getByTestId("delivery-trail"), "classic")).toEqual(["bg-warn-fill", "text-warn"]);
  });

  it("says the answer is queued until an agent picks it up", () => {
    mockApi({});
    renderApp(<DecisionCard decision={answered} />);
    const trail = screen.getByTestId("delivery-trail");
    expect(trail.getAttribute("data-status")).toBe("queued");
    expect(within(trail).getByTestId("trail-delivered").getAttribute("data-state")).toBe("current");
    expect(within(trail).getByTestId("trail-acked").getAttribute("data-state")).toBe("pending");
  });

  it("names the mechanism and session once delivered, and the acknowledgement", () => {
    mockApi({});
    const decision = {
      ...answered,
      delivery: { message_id: "m1", status: "acked" as const, via: "waiter", session: "claude:3f9a1c2e-0000", at: "2026-11-19T10:06:00Z" },
    };
    const message = makeMessage({
      status: "acked",
      delivered_via: "waiter",
      delivered_to: "claude:3f9a1c2e-0000",
      delivered_at: "2026-11-19T10:05:30Z",
      acked_at: "2026-11-19T10:06:00Z",
      attempts: [{ at: "2026-11-19T10:05:30Z", mechanism: "waiter", session: "claude:3f9a1c2e-0000", ok: true, detail: null }],
    });
    renderApp(<DecisionCard decision={decision} message={message} />);
    const trail = screen.getByTestId("delivery-trail");
    expect(within(trail).getByTestId("trail-delivered").textContent).toContain("Delivered via idle wake to Claude 3f9a1c2e");
    expect(within(trail).getByTestId("trail-acked").getAttribute("data-state")).toBe("done");
    expect(within(trail).getByTestId("trail-attempts").textContent).toBe("1 delivery attempt");
  });
});

describe("a decision and the project's standing answer", () => {
  it("tells the human which option the rule will take, and when, while the question is open", () => {
    setup(makeDecision({ blocking: false, auto_answer_at: "2026-11-21T14:20:00Z" }));
    const line = screen.getByTestId("dc-auto-at");
    expect(line.textContent).toContain("“Drop v1”");
    expect(line.textContent).toContain("unless you answer first");
    expect(screen.getByTestId("answer-form")).toBeTruthy();
  });

  it("says plainly that the rule answered, not the human", () => {
    mockApi({});
    renderApp(
      <DecisionCard
        decision={makeDecision({ status: "answered", answer_option: "drop", answered_by: "standing_answer", answered_at: "2026-11-21T14:20:00Z" })}
      />,
    );
    expect(screen.getByTestId("dc-auto-answered").textContent).toBe("answered by your standing answer");
    expect(screen.getByTestId("dc-answer").textContent).toBe("Your standing answer took: Drop v1");
  });

  it("keeps the human's own answer as theirs", () => {
    mockApi({});
    renderApp(<DecisionCard decision={makeDecision({ status: "answered", answer_option: "drop", answered_by: "human" })} />);
    expect(screen.queryByTestId("dc-auto-answered")).toBeNull();
    expect(screen.getByTestId("dc-answer").textContent).toBe("You answered: Drop v1");
  });
});
