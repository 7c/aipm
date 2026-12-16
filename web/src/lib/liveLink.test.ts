import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AipmEvent } from "../api/client";
import { createLiveLink, type ChannelLike, type LiveLinkDeps, type LockManagerLike, type SourceLike } from "./liveLink";

/** A stand-in for EventSource that tests drive by hand. */
class FakeSource implements SourceLike {
  static all: FakeSource[] = [];
  readyState = 0;
  closed = false;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  private listeners: Array<[type: string, fn: (e: { data: string }) => void]> = [];
  constructor(readonly url: string) {
    FakeSource.all.push(this);
  }
  addEventListener(type: string, fn: (e: { data: string }) => void) {
    this.listeners.push([type, fn]);
  }
  close() {
    this.closed = true;
    this.readyState = 2;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  emit(ev: Partial<AipmEvent>) {
    this.send("aipm", JSON.stringify(ev));
  }
  send(type: string, data: string) {
    for (const [wanted, fn] of this.listeners) if (wanted === type) fn({ data });
  }
  fail(closed: boolean) {
    this.readyState = closed ? 2 : 0;
    this.onerror?.();
  }
  static open() {
    return FakeSource.all.filter((s) => !s.closed);
  }
}

/** Web Locks: one holder at a time, the next waiter gets the lock when it is released. */
function fakeLocks(): LockManagerLike {
  let held = false;
  const waiting: Array<() => void> = [];
  const grant = (cb: () => Promise<void>) => {
    held = true;
    void cb().then(() => {
      held = false;
      waiting.shift()?.();
    });
  };
  return {
    request(_name, cb) {
      if (held) waiting.push(() => grant(cb));
      else grant(cb);
      return Promise.resolve();
    },
  };
}

/** BroadcastChannel: every other member of the same bus receives a posted message. */
function fakeBus() {
  const members: Array<{ onmessage: ((e: { data: unknown }) => void) | null; closed: boolean }> = [];
  return (): ChannelLike => {
    const me = {
      onmessage: null as ((e: { data: unknown }) => void) | null,
      closed: false,
      postMessage(data: unknown) {
        for (const m of members) if (m !== me && !m.closed) m.onmessage?.({ data });
      },
      close() {
        me.closed = true;
      },
    };
    members.push(me);
    return me;
  };
}

function tab(shared: Partial<LiveLinkDeps> = {}) {
  const events: number[] = [];
  const states: string[] = [];
  let resyncs = 0;
  const link = createLiveLink({
    streamUrl: "/stream",
    createSource: (url) => new FakeSource(url),
    onEvent: (ev) => events.push(ev.seq),
    onState: (s) => states.push(s),
    onResync: () => {
      resyncs += 1;
    },
    ...shared,
  });
  return { link, events, states, resyncs: () => resyncs };
}

beforeEach(() => {
  FakeSource.all = [];
  vi.useFakeTimers();
});
afterEach(() => vi.useRealTimers());

describe("one tab", () => {
  it("opens one stream, refetches once it is open and passes events on in order", () => {
    const t = tab();
    t.link.start();
    expect(FakeSource.all).toHaveLength(1);
    expect(FakeSource.all[0].url).toBe("/stream");
    expect(t.resyncs()).toBe(0);

    FakeSource.all[0].open();
    // Data was loaded before the stream opened, so anything in between needs a refetch.
    expect(t.resyncs()).toBe(1);
    expect(t.states.at(-1)).toBe("live");

    FakeSource.all[0].emit({ seq: 5 });
    FakeSource.all[0].emit({ seq: 6 });
    FakeSource.all[0].emit({ seq: 6 }); // a replayed duplicate
    FakeSource.all[0].emit({ seq: 4 }); // older than what we have
    expect(t.events).toEqual([5, 6]);
  });

  it("reconnects after the stream closes, asking for what it missed", () => {
    const t = tab();
    t.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].emit({ seq: 9 });
    FakeSource.all[0].fail(true);
    expect(t.states.at(-1)).toBe("offline");
    vi.advanceTimersByTime(20_000);
    expect(FakeSource.all).toHaveLength(2);
    expect(FakeSource.all[1].url).toBe("/stream?after=9");
    FakeSource.all[1].open();
    expect(t.states.at(-1)).toBe("live");
    expect(t.resyncs()).toBe(2);
  });

  it("says so when the server refuses the stream, so the page can ask whether it is still signed in", () => {
    let refused = 0;
    const t = tab({ onRefused: () => (refused += 1) });
    t.link.start();
    FakeSource.all[0].open();
    // A dropped connection the browser retries by itself is not a refusal.
    FakeSource.all[0].fail(false);
    expect(refused).toBe(0);
    // An answer that is not a stream (401 once the sign-in ended) makes the browser give up.
    FakeSource.all[0].fail(true);
    expect(refused).toBe(1);
    vi.advanceTimersByTime(20_000);
    FakeSource.all[1].fail(true);
    expect(refused).toBe(2);
  });

  it("passes on the nudge that a request to be let in changed, which is not an event of the log", () => {
    let nudges = 0;
    const t = tab({ onPairings: () => (nudges += 1) });
    t.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].emit({ seq: 5 });
    FakeSource.all[0].send("pairings", "{}");
    FakeSource.all[0].send("pairings", "{}");
    expect(nudges).toBe(2);
    expect(t.events).toEqual([5]);
    // It has no number, so a reconnect still asks for what came after the last event.
    FakeSource.all[0].fail(true);
    vi.advanceTimersByTime(20_000);
    expect(FakeSource.all[1].url).toBe("/stream?after=5");
  });

  it("closes its stream when the page goes away and reopens it when the page comes back", () => {
    const t = tab();
    t.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].emit({ seq: 3 });

    t.link.suspend(); // pagehide: a page kept in the back/forward cache must not hold a connection
    expect(FakeSource.open()).toHaveLength(0);

    t.link.resume(); // pageshow
    expect(FakeSource.open()).toHaveLength(1);
    expect(FakeSource.open()[0].url).toBe("/stream?after=3");
    FakeSource.open()[0].open();
    expect(t.resyncs()).toBe(2);

    t.link.stop();
    expect(FakeSource.open()).toHaveLength(0);
  });
});

describe("several tabs", () => {
  it("share one stream: one tab holds it and passes events to the others", () => {
    const shared = { locks: fakeLocks(), createChannel: fakeBus() };
    const a = tab(shared);
    const b = tab(shared);
    const c = tab(shared);
    a.link.start();
    b.link.start();
    c.link.start();
    // Browsers allow about six connections per site; one per tab would freeze the seventh.
    expect(FakeSource.open()).toHaveLength(1);
    expect(a.link.isLeader()).toBe(true);
    expect(b.link.isLeader()).toBe(false);

    FakeSource.all[0].open();
    expect(b.states.at(-1)).toBe("live");
    expect(c.states.at(-1)).toBe("live");
    expect(b.resyncs()).toBe(1);

    FakeSource.all[0].emit({ seq: 1 });
    FakeSource.all[0].emit({ seq: 2 });
    expect(a.events).toEqual([1, 2]);
    expect(b.events).toEqual([1, 2]);
    expect(c.events).toEqual([1, 2]);
  });

  it("tells every tab when the server refuses the stream", () => {
    const refused: string[] = [];
    const shared = { locks: fakeLocks(), createChannel: fakeBus() };
    const a = tab({ ...shared, onRefused: () => refused.push("a") });
    const b = tab({ ...shared, onRefused: () => refused.push("b") });
    a.link.start();
    b.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].fail(true);
    expect(refused.sort()).toEqual(["a", "b"]);
  });

  it("tells every tab that a request to be let in changed", () => {
    const nudged: string[] = [];
    const shared = { locks: fakeLocks(), createChannel: fakeBus() };
    const a = tab({ ...shared, onPairings: () => nudged.push("a") });
    const b = tab({ ...shared, onPairings: () => nudged.push("b") });
    const c = tab({ ...shared, onPairings: () => nudged.push("c") });
    a.link.start();
    b.link.start();
    c.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].send("pairings", "{}");
    expect(nudged.sort()).toEqual(["a", "b", "c"]);
  });

  it("a tab that joins later learns the current state from the tab holding the stream", () => {
    const shared = { locks: fakeLocks(), createChannel: fakeBus() };
    const a = tab(shared);
    a.link.start();
    FakeSource.all[0].open();
    const late = tab(shared);
    late.link.start();
    expect(late.states.at(-1)).toBe("live");
    expect(FakeSource.open()).toHaveLength(1);
  });

  it("another tab takes over when the one holding the stream goes away", async () => {
    const shared = { locks: fakeLocks(), createChannel: fakeBus() };
    const a = tab(shared);
    const b = tab(shared);
    a.link.start();
    b.link.start();
    FakeSource.all[0].open();
    FakeSource.all[0].emit({ seq: 7 });

    a.link.suspend();
    await vi.runAllTimersAsync();
    expect(b.link.isLeader()).toBe(true);
    expect(FakeSource.open()).toHaveLength(1);
    expect(FakeSource.open()[0].url).toBe("/stream?after=7");

    FakeSource.open()[0].open();
    FakeSource.open()[0].emit({ seq: 8 });
    expect(b.events).toEqual([7, 8]);
    expect(a.events).toEqual([7]); // the tab that went away hears nothing more
  });
});
