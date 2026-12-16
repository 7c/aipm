import type { AipmEvent } from "../api/client";

export type LiveState = "connecting" | "live" | "offline";

/** The part of EventSource this module uses. */
export interface SourceLike {
  readyState: number;
  onopen: (() => void) | null;
  onerror: (() => void) | null;
  addEventListener(type: string, fn: (e: { data: string }) => void): void;
  close(): void;
}

/** The part of BroadcastChannel this module uses. */
export interface ChannelLike {
  onmessage: ((e: { data: unknown }) => void) | null;
  postMessage(data: unknown): void;
  close(): void;
}

/** The part of the Web Locks API this module uses. */
export interface LockManagerLike {
  request(name: string, cb: () => Promise<void>): Promise<unknown>;
}

export interface LiveLinkDeps {
  streamUrl: string;
  createSource(url: string): SourceLike;
  /** When both are given, tabs elect one holder of the stream and share its events. */
  locks?: LockManagerLike;
  createChannel?: (name: string) => ChannelLike | undefined;
  onEvent(ev: AipmEvent): void;
  onState(state: LiveState): void;
  /** Called when cached data may be stale and everything should be refetched. */
  onResync(): void;
  /**
   * Called when a request to be let in appeared or changed. The stream only says that much;
   * these requests are not in the event log, which agents can read.
   */
  onPairings?: () => void;
  /**
   * Called when the server answered but refused the stream, so the browser gave up on it.
   * Most often the sign-in ended (401): the page should ask again who it is.
   */
  onRefused?: () => void;
}

export interface LiveLink {
  start(): void;
  /** The page is going away (pagehide): let go of the stream so it does not leak. */
  suspend(): void;
  /** The page is back (pageshow from the back/forward cache). */
  resume(): void;
  stop(): void;
  isLeader(): boolean;
}

const NAME = "aipm-live";
const CLOSED = 2;

type Message =
  | { t: "event"; ev: AipmEvent }
  | { t: "state"; state: LiveState }
  | { t: "resync" }
  | { t: "pairings" }
  | { t: "refused" }
  | { t: "hello" };

/**
 * Connects a page to the server's event stream.
 *
 * Browsers allow only about six connections per site over HTTP/1.1, and an event stream
 * holds one for as long as it is open. One stream per tab (or per page kept in the
 * back/forward cache) would freeze the app after a few tabs or reloads. So tabs elect one
 * holder of the stream with a Web Lock and pass its events to the others over a
 * BroadcastChannel, and a page that goes away lets go of the stream.
 *
 * The stream only carries events from the moment it opens, while pages load their data
 * before that, so every (re)connect triggers a refetch.
 */
export function createLiveLink(deps: LiveLinkDeps): LiveLink {
  let source: SourceLike | null = null;
  let channel: ChannelLike | undefined;
  let release: (() => void) | null = null;
  let leader = false;
  let active = false;
  let generation = 0; // invalidates callbacks from before a suspend
  let lastSeq = 0;
  let state: LiveState = "connecting";
  let everOpened = false;
  let attempt = 0;
  let reconnectTimer: ReturnType<typeof setTimeout> | undefined;

  const post = (msg: Message) => {
    try {
      channel?.postMessage(msg);
    } catch {
      /* the channel may already be closed */
    }
  };

  const setState = (next: LiveState) => {
    state = next;
    deps.onState(next);
    if (leader) post({ t: "state", state: next });
  };

  const handle = (ev: AipmEvent) => {
    if (typeof ev.seq !== "number" || ev.seq <= lastSeq) return false;
    lastSeq = ev.seq;
    deps.onEvent(ev);
    return true;
  };

  const connect = () => {
    if (!active || !leader) return;
    const gen = generation;
    const src = deps.createSource(lastSeq > 0 ? `${deps.streamUrl}?after=${lastSeq}` : deps.streamUrl);
    source = src;
    src.addEventListener("aipm", (raw) => {
      if (gen !== generation) return;
      let ev: AipmEvent;
      try {
        ev = JSON.parse(raw.data) as AipmEvent;
      } catch {
        return;
      }
      if (handle(ev)) post({ t: "event", ev });
    });
    src.addEventListener("pairings", () => {
      if (gen !== generation) return;
      deps.onPairings?.();
      post({ t: "pairings" });
    });
    src.onopen = () => {
      if (gen !== generation) return;
      attempt = 0;
      everOpened = true;
      setState("live");
      deps.onResync();
      post({ t: "resync" });
    };
    src.onerror = () => {
      if (gen !== generation) return;
      setState(everOpened ? "offline" : "connecting");
      // The browser retries on its own unless it gave up and closed the stream. It gives up
      // when the server answers with something other than a stream, such as 401 once the
      // sign-in ended; retrying alone would then show "offline" for ever.
      if (src.readyState === CLOSED) {
        src.close();
        attempt += 1;
        if (attempt >= 2) setState("offline");
        deps.onRefused?.();
        post({ t: "refused" });
        reconnectTimer = setTimeout(connect, Math.min(15_000, 500 * 2 ** Math.min(attempt, 5)));
      }
    };
  };

  const becomeLeader = () => {
    leader = true;
    connect();
  };

  const start = () => {
    if (active) return;
    active = true;
    const gen = ++generation;
    channel = deps.locks ? deps.createChannel?.(NAME) : undefined;
    if (channel) {
      channel.onmessage = (e) => {
        if (gen !== generation) return;
        const msg = e.data as Message;
        if (msg.t === "hello") {
          if (leader) post({ t: "state", state });
        } else if (leader) {
          return; // the holder of the stream is the source of truth
        } else if (msg.t === "event") {
          handle(msg.ev);
        } else if (msg.t === "state") {
          state = msg.state;
          deps.onState(msg.state);
        } else if (msg.t === "resync") {
          deps.onResync();
        } else if (msg.t === "pairings") {
          deps.onPairings?.();
        } else if (msg.t === "refused") {
          deps.onRefused?.();
        }
      };
    }
    if (deps.locks && channel) {
      void deps.locks.request(NAME, () => {
        if (gen !== generation) return Promise.resolve(); // suspended while waiting
        return new Promise<void>((resolve) => {
          release = resolve;
          becomeLeader();
        });
      });
      if (!leader) post({ t: "hello" });
    } else {
      becomeLeader();
    }
  };

  const suspend = () => {
    if (!active) return;
    active = false;
    generation += 1;
    if (reconnectTimer !== undefined) clearTimeout(reconnectTimer);
    reconnectTimer = undefined;
    source?.close();
    source = null;
    leader = false;
    try {
      channel?.close();
    } catch {
      /* already closed */
    }
    channel = undefined;
    release?.();
    release = null;
  };

  return {
    start,
    suspend,
    resume: start,
    stop: suspend,
    isLeader: () => leader,
  };
}
