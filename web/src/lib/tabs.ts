/*
 * The tabs of a browser share its sign-in. When one of them is let in, as a link opens in a new
 * tab, another may still show the sign-in page with a request of its own, and the app would open
 * with a card about this very browser. So a tab that is signed in says so; the others then open
 * the app too, and say so in turn once they have taken their requests back.
 */

const CHANNEL = "aipm-sign-in";
/** How long the others have to say that they are there, and to be done. */
const ANYBODY = 400;
const AT_MOST = 3_000;

interface Message {
  tab: string;
  /** "in": signed in, and nobody is asked about this tab any more. "wait": soon. */
  t: "in" | "wait";
}

const tab = Math.random().toString(36).slice(2);

function join(onMessage: (m: Message, say: (t: Message["t"]) => void) => void) {
  if (typeof BroadcastChannel === "undefined") return undefined;
  try {
    const channel = new BroadcastChannel(CHANNEL);
    const say = (t: Message["t"]) => channel.postMessage({ tab, t } satisfies Message);
    channel.onmessage = (e: MessageEvent<Message>) => onMessage(e.data, say);
    return { say, close: () => channel.close() };
  } catch {
    return undefined; // the browser keeps its tabs apart
  }
}

/** Tells the other tabs that this browser is signed in. Resolves when none of them asks for it any more. */
export function openOtherTabs(): Promise<void> {
  return new Promise((resolve) => {
    const asking = new Set<string>();
    let allSaid = false;
    const others = join((m) => {
      if (m.t === "wait") asking.add(m.tab);
      else asking.delete(m.tab);
      if (allSaid && asking.size === 0) done();
    });
    const done = () => {
      others?.close();
      resolve();
    };
    if (!others) return done();
    others.say("in");
    setTimeout(() => {
      allSaid = true;
      if (asking.size === 0) done();
    }, ANYBODY);
    setTimeout(done, AT_MOST);
  });
}

/** Calls back when another tab of this browser is signed in. Returns the way to stop. */
export function onSignedInElsewhere(then: () => void): () => void {
  const others = join((m, say) => {
    if (m.t !== "in") return;
    say("wait");
    then();
  });
  return () => others?.close();
}
