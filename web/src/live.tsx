import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { AipmEvent } from "./api/client";
import { isLockedOut, keys, useMe } from "./api/queries";
import { affectedKeys, isFreshDecision, isFreshTodoAnswer, isFreshVaultAsk, pushToFeeds } from "./lib/liveCache";
import { createLiveLink, type ChannelLike, type LiveState, type LockManagerLike, type SourceLike } from "./lib/liveLink";
import { notify } from "./lib/notify";

export type { LiveState };

const LiveContext = createContext<LiveState>("connecting");

export function useLiveState(): LiveState {
  return useContext(LiveContext);
}

const STREAM_URL = "/api/v1/events/stream";
export const NAVIGATE_EVENT = "aipm:navigate";

function notifyHuman(ev: AipmEvent) {
  const now = Date.now();
  const [title, tab] = isFreshDecision(ev, now)
    ? ["AIPM: a decision needs you", "decisions"]
    : isFreshTodoAnswer(ev, now)
      ? ["AIPM: an agent answered you", "todos"]
      : isFreshVaultAsk(ev, now)
        ? ["AIPM: a project asks for access", "access"]
        : [];
  if (!title) return;
  notify(title, {
    body: ev.summary,
    tag: ev.decision_id ?? `aipm-${ev.seq}`,
    onPress: () => {
      const url = ev.project_handle ? `/p/${ev.project_handle}/${tab}` : "/";
      window.dispatchEvent(new CustomEvent(NAVIGATE_EVENT, { detail: url }));
    },
  });
}

/**
 * Keeps the app live. Each event invalidates the queries it can affect (batched, so a burst
 * of agent updates costs one refetch) and feeds the activity lists. The connection itself,
 * shared between tabs, lives in lib/liveLink.
 */
export function LiveProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient();
  const [state, setState] = useState<LiveState>("connecting");
  // A server that asks for credentials refuses the stream until the human has signed in.
  const me = useMe();
  const waiting = me.isPending || isLockedOut(me.data);

  useEffect(() => {
    if (waiting) return;
    if (typeof EventSource === "undefined") {
      setState("offline");
      return;
    }
    let flushTimer: number | undefined;
    const dirty = new Map<string, readonly unknown[]>();
    const flush = () => {
      flushTimer = undefined;
      for (const key of dirty.values()) void qc.invalidateQueries({ queryKey: key });
      dirty.clear();
    };
    const refetchSoon = (touched: Array<readonly unknown[]>) => {
      for (const key of touched) dirty.set(JSON.stringify(key), key);
      if (flushTimer === undefined) flushTimer = window.setTimeout(flush, 120);
    };

    const link = createLiveLink({
      streamUrl: STREAM_URL,
      createSource: (url) => new EventSource(url) as unknown as SourceLike,
      locks: typeof navigator !== "undefined" && "locks" in navigator ? (navigator.locks as unknown as LockManagerLike) : undefined,
      createChannel: (name) =>
        typeof BroadcastChannel === "undefined" ? undefined : (new BroadcastChannel(name) as unknown as ChannelLike),
      onState: setState,
      onResync: () => void qc.invalidateQueries(),
      onPairings: () => refetchSoon([keys.pairings]),
      // A refused stream usually means the sign-in ended; asking who we are brings the
      // sign-in page instead of "offline" for ever.
      onRefused: () => void qc.invalidateQueries({ queryKey: keys.me }),
      onEvent: (ev) => {
        refetchSoon(affectedKeys(ev));
        pushToFeeds(qc, ev);
        notifyHuman(ev);
      },
    });

    // A page that is hidden for good, or parked in the back/forward cache, must not keep
    // holding the stream.
    const onHide = () => link.suspend();
    const onShow = (e: PageTransitionEvent) => {
      if (e.persisted) link.resume();
    };
    window.addEventListener("pagehide", onHide);
    window.addEventListener("pageshow", onShow);
    link.start();
    return () => {
      window.removeEventListener("pagehide", onHide);
      window.removeEventListener("pageshow", onShow);
      link.stop();
      if (flushTimer !== undefined) window.clearTimeout(flushTimer);
    };
  }, [qc, waiting]);

  return <LiveContext.Provider value={state}>{children}</LiveContext.Provider>;
}
