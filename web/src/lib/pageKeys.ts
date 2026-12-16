import { useCallback, useEffect, useRef } from "react";

/*
 * A page can have keys of its own: on the rounds one press of Enter sends an answer to an agent.
 * What lies on top of it has keys as well, a dialog or the card of somebody who asks to be let
 * in, and a key that was meant for one of those must not reach the page.
 */

export function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));
}

/** A dialog is open, one that asks a question included. */
export function dialogIsOpen(): boolean {
  return document.querySelector('[data-slot$="dialog-backdrop"][data-open]') !== null;
}

/** A menu or the list of a select is open: letters and numbers look for an entry in it, Enter takes one. */
function inMenu(target: EventTarget | null): boolean {
  return (
    (target instanceof Element && target.closest("[role=menu], [role=listbox]") !== null) ||
    document.querySelector(":is([role=menu], [role=listbox])[data-open]") !== null
  );
}

/** The key was pressed in something that lies on top of the page without being a dialog. */
export function inOverlay(target: EventTarget | null): boolean {
  return inMenu(target) || inPairingCard(target) || (target instanceof Element && target.closest("[data-testid=update-notice]") !== null);
}

/** The key was pressed in the card of a request to be let in. */
export function inPairingCard(target: EventTarget | null): boolean {
  return target instanceof Element && target.closest("[data-testid=pairing-card]") !== null;
}

/**
 * The function that comes back keeps keys from the page for a moment, as the card has gone or
 * changed under a hand that may press twice. The focus can be on a button of the page by then,
 * or in what the human was writing, so Enter is stopped there too; typing goes on.
 */
export function useKeyShield(ms: number): () => void {
  const lower = useRef<(() => void) | null>(null);
  useEffect(() => () => lower.current?.(), []);
  return useCallback(() => {
    lower.current?.();
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || inPairingCard(e.target)) return;
      if (isTyping(e.target) && e.key !== "Enter") return;
      if (e.repeat) wait(); // still held down: every repeat would press again
      e.stopImmediatePropagation();
      if (e.key === "Enter" || e.key === " ") e.preventDefault(); // it would press a button
    };
    let timer: number | undefined;
    const wait = () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => lower.current?.(), ms);
    };
    window.addEventListener("keydown", onKey, true);
    wait();
    lower.current = () => {
      window.clearTimeout(timer);
      window.removeEventListener("keydown", onKey, true);
      lower.current = null;
    };
  }, [ms]);
}
