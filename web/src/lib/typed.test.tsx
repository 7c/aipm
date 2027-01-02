import { act, fireEvent, render, screen } from "@testing-library/react";
import { StrictMode, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useTyped } from "./typed";

/** A field whose text is kept elsewhere and comes back late, as the address of a page does. */
function Late() {
  const [kept, setKept] = useState("");
  const [typed, type] = useTyped(kept, (next) => void setTimeout(() => setKept(next), 50));
  return (
    <>
      <input data-testid="field" value={typed} onChange={(e) => type(e.target.value)} />
      <output data-testid="kept">{kept}</output>
      <button onClick={() => setKept("")}>Clear</button>
      <button onClick={() => setKept("from the address")}>Back</button>
    </>
  );
}

/** The same where the address takes only the last of what was sent in a row, as a router may. */
function LateAndLast() {
  const [kept, setKept] = useState("");
  const [typed, type] = useTyped(kept, (() => {
    let waiting: ReturnType<typeof setTimeout> | undefined;
    return (next: string) => {
      clearTimeout(waiting);
      waiting = setTimeout(() => setKept(next), 50);
    };
  })());
  return (
    <>
      <input data-testid="field" value={typed} onChange={(e) => type(e.target.value)} />
      <output data-testid="kept">{kept}</output>
      <button onClick={() => setKept("ab")}>Back</button>
    </>
  );
}

const field = () => screen.getByTestId("field") as HTMLInputElement;
const key = (letter: string) => fireEvent.change(field(), { target: { value: field().value + letter } });

describe("a field whose text is kept in the address", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each([["as the page runs", false], ["as it runs while it is developed", true]])("keeps every letter that is typed faster than the address follows, %s", (_, strict) => {
    render(strict ? <StrictMode><Late /></StrictMode> : <Late />);
    for (const letter of "bank") {
      key(letter);
      act(() => void vi.advanceTimersByTime(20)); // the next key comes before the address has the one before
    }
    expect(field().value).toBe("bank");
    // What was typed first comes back while more was typed: it is not written over it.
    act(() => void vi.advanceTimersByTime(35));
    expect(field().value).toBe("bank");
    act(() => void vi.advanceTimersByTime(500));
    expect(field().value).toBe("bank");
    expect(screen.getByTestId("kept").textContent).toBe("bank");
  });

  it("takes what was changed elsewhere: cleared, or another page of the history", () => {
    render(<Late />);
    for (const letter of "bank") key(letter);
    act(() => void vi.advanceTimersByTime(500));
    fireEvent.click(screen.getByText("Clear"));
    expect(field().value).toBe("");
    fireEvent.click(screen.getByText("Back"));
    expect(field().value).toBe("from the address");
    // Also while something typed is still on its way: what came from elsewhere is the newer.
    key("!");
    fireEvent.click(screen.getByText("Clear"));
    expect(field().value).toBe("");
    act(() => void vi.advanceTimersByTime(500));
    expect(screen.getByTestId("kept").textContent).toBe("from the address!");
    expect(field().value).toBe("from the address!");
  });

  it("keeps a letter taken back that comes back after it was typed again", () => {
    render(<Late />);
    const set = (value: string) => fireEvent.change(field(), { target: { value } });
    set("a");
    act(() => void vi.advanceTimersByTime(10));
    set("ab");
    act(() => void vi.advanceTimersByTime(10));
    set("a"); // the b is taken back, while the first a is still on its way
    act(() => void vi.advanceTimersByTime(32)); // the first a came back: the same as what stands there
    expect(field().value).toBe("a");
    act(() => void vi.advanceTimersByTime(10)); // "ab" came back: it is the field's own, and older
    expect(field().value).toBe("a");
    key("c");
    act(() => void vi.advanceTimersByTime(500));
    expect(field().value).toBe("ac");
    expect(screen.getByTestId("kept").textContent).toBe("ac");
  });

  it("forgets after a moment what never came back, and takes it when it comes from elsewhere", () => {
    render(<LateAndLast />);
    const set = (value: string) => fireEvent.change(field(), { target: { value } });
    set("a");
    set("ab");
    set("a");
    act(() => void vi.advanceTimersByTime(500)); // only the last came back
    expect(screen.getByTestId("kept").textContent).toBe("a");
    act(() => void vi.advanceTimersByTime(5000));
    fireEvent.click(screen.getByText("Back")); // another page of the history, which says "ab"
    expect(field().value).toBe("ab");
  });

  it("can be emptied and typed into again", () => {
    render(<Late />);
    key("a");
    fireEvent.change(field(), { target: { value: "" } });
    key("b");
    act(() => void vi.advanceTimersByTime(500));
    expect(field().value).toBe("b");
    expect(screen.getByTestId("kept").textContent).toBe("b");
  });
});
