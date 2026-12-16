import { useCallback, useEffect, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { ApiError, errorMessage, isOver } from "../api/client";
import { askToSignIn, collectSignIn, giveUpSignIn, openIfLetIn } from "../api/queries";

/*
 * This browser asks to be signed in: it shows a code and waits until somebody who is signed
 * in has compared and approved it. A phone sleeps and changes networks meanwhile, and its
 * browser may throw the page away, so the request is kept for this tab and waiting starts
 * again wherever it was left.
 */

export interface Asked {
  /** Whoever has this collects the sign-in. It is never shown. */
  secret: string;
  code: string;
  /** When the code runs out by this browser's clock, counted from when the answer came. */
  until: number;
}

const KEY = "aipm.asked";

/** How long the server may hold an answer, and when one that did not come is given up. */
const HOLD_SECONDS = 25;
const OVERDUE = 35_000;
const RETRY = 2_000;
const AT_MOST_EVERY = 1_000;

const KEPT_NO_COOKIE = "You were let in, but this browser did not keep the sign-in. Allow cookies for this site, then ";
const ASK_NO_COOKIE = `${KEPT_NO_COOKIE}try again.`;
export const LINK_NO_COOKIE = `${KEPT_NO_COOKIE}open a new link: this one is used up.`;
const RAN_OUT = "The code ran out, or the server was restarted.";
const REFUSED = "Somebody who is signed in refused this request.";
const TOO_MANY = "Too many requests to be let in. Answer the ones that wait in AIPM, or try again in a few minutes.";

function readAsked(): Asked | null {
  try {
    const v = JSON.parse(sessionStorage.getItem(KEY) ?? "null") as Partial<Asked> | null;
    return v && typeof v.secret === "string" && typeof v.code === "string" && typeof v.until === "number" ? (v as Asked) : null;
  } catch {
    return null;
  }
}

function keepAsked(asked: Asked | null) {
  try {
    if (asked) sessionStorage.setItem(KEY, JSON.stringify(asked));
    else sessionStorage.removeItem(KEY);
  } catch {
    /* without storage the request lives as long as the page */
  }
}

/** Takes a request back that is no longer needed, so that nobody is asked about it. */
export async function dropAsked(asked = readAsked()): Promise<void> {
  if (!asked) return;
  keepAsked(null);
  await giveUpSignIn(asked.secret).catch(() => {
    /* it runs out by itself */
  });
}

/** Opens the app if this browser is signed in by now, whatever else went wrong. */
async function unlessLetIn(qc: QueryClient, why: string): Promise<string | undefined> {
  if (!(await openIfLetIn(qc).catch(() => false))) return why;
  keepAsked(null);
  return undefined;
}

/** Aborts when the page is looked at again or the network is back, and when stop does. */
function untilWoken(stop: AbortSignal) {
  const woken = new AbortController();
  const wake = () => woken.abort();
  const onVisible = () => {
    if (document.visibilityState === "visible") wake();
  };
  stop.addEventListener("abort", wake);
  window.addEventListener("online", wake);
  document.addEventListener("visibilitychange", onVisible);
  return {
    signal: woken.signal,
    close() {
      stop.removeEventListener("abort", wake);
      window.removeEventListener("online", wake);
      document.removeEventListener("visibilitychange", onVisible);
    },
  };
}

export function sleep(ms: number, unless: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (unless.aborted || ms <= 0) return resolve();
    const timer = setTimeout(resolve, ms);
    unless.addEventListener("abort", () => {
      clearTimeout(timer);
      resolve();
    });
  });
}

/** What ended the request for good, or undefined for trouble on the way that will pass. */
function lastWord(err: unknown): string | undefined {
  if (isOver(err)) return RAN_OUT;
  // A 404 that is not AIPM's comes from something in between, such as a proxy being set up.
  const passes = !(err instanceof ApiError) || err.status >= 500 || err.status === 429 || err.status === 404;
  return passes ? undefined : errorMessage(err);
}

/**
 * Asks the server for the answer until there is one. Returns why this browser was not let in,
 * or undefined when it was (the app is then open) or the waiting was stopped.
 */
async function waitForAnswer(
  qc: QueryClient,
  asked: Asked,
  stop: AbortSignal,
  onReconnecting: (now: boolean) => void,
): Promise<string | undefined> {
  // After trouble the server is asked for an answer at once: one that it holds would leave
  // "Reconnecting…" on the page long after the connection is back.
  let trouble = false;
  const tell = (now: boolean) => {
    trouble = now;
    onReconnecting(now);
  };
  while (!stop.aborted) {
    const started = Date.now();
    const left = asked.until - started;
    if (left <= 0) return unlessLetIn(qc, RAN_OUT);

    const woken = untilWoken(stop);
    const request = new AbortController();
    const giveUp = () => request.abort();
    woken.signal.addEventListener("abort", giveUp);
    const overdue = setTimeout(giveUp, Math.min(OVERDUE, left));
    try {
      const answer = await collectSignIn(asked.secret, trouble ? 0 : HOLD_SECONDS, request.signal);
      tell(false);
      if (answer.state === "refused") return await unlessLetIn(qc, REFUSED);
      if (answer.state === "approved") {
        // The sign-in came with this answer. If asking who we are fails now, the next round
        // gets the same sign-in again.
        if (!(await openIfLetIn(qc))) return ASK_NO_COOKIE;
        keepAsked(null);
        return undefined;
      }
      // A copy of this tab waits for the same answer and the two send each other away.
      await sleep(AT_MOST_EVERY - (Date.now() - started), woken.signal);
    } catch (err) {
      if (woken.signal.aborted) continue; // ask again at once
      const why = lastWord(err);
      if (why) return await unlessLetIn(qc, why);
      tell(true);
      await sleep(Math.min(RETRY, asked.until - Date.now()), woken.signal);
    } finally {
      clearTimeout(overdue);
      woken.close();
    }
  }
  return undefined;
}

export function useAskIn() {
  const qc = useQueryClient();
  const [asked, setAsked] = useState(readAsked);
  const [ended, setEnded] = useState<string | null>(null);
  const [reconnecting, setReconnecting] = useState(false);

  useEffect(() => {
    if (!asked) return;
    const stop = new AbortController();
    void waitForAnswer(qc, asked, stop.signal, setReconnecting).then((why) => {
      if (stop.signal.aborted || why === undefined) return;
      keepAsked(null);
      setAsked(null);
      setEnded(why);
    });
    return () => stop.abort();
  }, [qc, asked]);

  const start = useCallback(async () => {
    try {
      const { secret, code, expires_in } = await askToSignIn();
      const next = { secret, code, until: Date.now() + expires_in * 1000 };
      keepAsked(next);
      setReconnecting(false);
      setEnded(null);
      setAsked(next);
    } catch (err) {
      const why = await unlessLetIn(qc, err instanceof ApiError && err.status === 429 ? TOO_MANY : errorMessage(err));
      if (why) setEnded(why);
    }
  }, [qc]);

  const cancel = useCallback(() => {
    void dropAsked(asked); // not from the storage, which a browser may refuse
    setAsked(null);
    setEnded(null);
  }, [asked]);

  return { asked, ended, reconnecting, start, cancel };
}
