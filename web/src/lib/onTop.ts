import { useEffect, useRef, useState, type MouseEvent } from "react";

/*
 * What lies on top of the page without being a dialog: the card of somebody who asks to be let
 * in, and the notice of an update. They come and go by themselves, so they take care that a press
 * meant for something else does nothing, and that the focus is never left nowhere.
 */

/** How long the buttons sleep, and how long clicks and keys are caught after they are gone. */
export const MOMENT = 1_000;

/** For onMouseDown: a click here leaves the focus where the human writes, so that typing goes on there. */
export function keepFocus(e: MouseEvent) {
  e.preventDefault();
}

/** Where the focus goes when what had it is taken away: the page itself. */
export function focusPage() {
  const main = document.querySelector("main");
  if (!main) return;
  main.tabIndex = -1;
  main.addEventListener("blur", () => main.removeAttribute("tabindex"), { once: true });
  main.focus({ preventScroll: true });
}

/** Gives the focus back to where it was, or to the page when that is gone or takes none now. */
export function focusBack(to: HTMLElement | null) {
  to?.focus({ preventScroll: true });
  if (!to || document.activeElement !== to) focusPage();
}

/**
 * False for a moment after the card appears and after the human comes back to the window: a
 * click may have been meant for what was there before. `awake` answers for this very instant,
 * as the click that brings a window forward arrives before the page is drawn again.
 */
export function useAwake() {
  const [shown, setShown] = useState(false);
  const now = useRef(false);
  useEffect(() => {
    let timer: number | undefined;
    const set = (next: boolean) => {
      now.current = next;
      setShown(next);
    };
    const doze = () => {
      set(false);
      window.clearTimeout(timer);
      timer = window.setTimeout(() => set(true), MOMENT);
    };
    const onVisible = () => {
      if (document.visibilityState === "visible") doze();
    };
    doze();
    window.addEventListener("focus", doze);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("focus", doze);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, []);
  return { shown, awake: () => now.current };
}
