import { useEffect, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { ApiError, errorMessage, isOver, type Pairing } from "../api/client";
import { useAnswerPairing, useTokens } from "../api/queries";
import { cx } from "../lib/cx";
import { notify } from "../lib/notify";
import { focusBack, keepFocus, MOMENT, useAwake } from "../lib/onTop";
import { useKeyShield } from "../lib/pageKeys";
import { Ago } from "../lib/time";
import { AgentFace } from "./Bot";
import { askConfirm } from "./kit";
import { Button, ErrorNote, PairCode, Pill, spellCode, TAP } from "./ui";

/*
 * Somebody asks to be let in: a machine for its agents, or a browser that would then be the
 * human. Letting in is one press, so the card takes care that nobody is let in by accident:
 * the buttons sleep for a moment whenever something new may be under the finger, and a card
 * never turns into that of another request.
 */

/** Who asks, as it calls itself. A name in another script keeps to its own place. */
function Who({ name }: { name: string }) {
  return (
    <>
      “<bdi>{name}</bdi>”
    </>
  );
}

const WANTS: Record<Pairing["kind"], string> = { agent: "wants to connect", browser: "wants to sign in as you" };

/**
 * A request that is no longer in the list: its time is over, or the server was restarted.
 * "unseen" when this page was not looking at the end, so that it cannot know what happened.
 */
type Gone = "seen" | "unseen";

/**
 * Without a look at the list for this long the end of a request went unseen: the computer
 * slept, or had no network. The list is read every 30 seconds, in a hidden tab every minute.
 */
const LOST_SIGHT = 90_000;

interface Outcome {
  mood: "offline" | "working" | "happy";
  /** The sentence before and after the name. */
  before?: string;
  after: string;
  /** Who has access is worth a look. */
  look?: boolean;
}

/** How a request ended, or undefined while it waits for an answer. */
function outcomeOf(p: Pairing, gone?: Gone): Outcome | undefined {
  if (gone === "unseen" && (p.state === "waiting" || p.state === "approved")) {
    return { mood: "offline", before: "The request of ", after: " ended while this page was not looking. It may have been let in.", look: true };
  }
  switch (p.state) {
    case "waiting":
      return gone && { mood: "offline", before: "The code of ", after: " ran out, or the server was restarted. Nothing was let in." };
    case "approved":
      return gone
        ? { mood: "offline", after: " never picked it up. Nothing was let in." }
        : { mood: "working", before: "Approved. Waiting for ", after: " to pick it up…" };
    case "collected":
      return { mood: "happy", after: p.kind === "agent" ? " is connected" : " is signed in", look: true };
    case "refused":
      return { mood: "offline", after: " was refused. Nothing was let in." };
    case "cancelled":
      return { mood: "offline", after: " gave up. Nothing was let in." };
  }
}

/** The card of a request that ended has a colour of its own, so it stands out from the page it covers. */
const OUTCOME_FILL: Record<Outcome["mood"], string> = { offline: "bg-neutral-fill", working: "bg-info-soft", happy: "bg-ok-soft" };

function confirmBrowser(p: Pairing): Promise<boolean> {
  return askConfirm({
    title: "Let this browser act as you?",
    description: (
      <>
        Approve only if you opened AIPM on that device yourself and see the code{" "}
        <span className="font-mono font-bold whitespace-nowrap text-fg">{p.code}</span> on its screen now. No agent ever needs this: if an agent, a
        message or a web page asked you to approve it, refuse.
      </>
    ),
    confirmLabel: "Yes, this is my browser",
    danger: true,
    careful: true,
  });
}

/** What makes a name doubtful: somebody else uses it as well. */
function NameNotes({ request, sameName }: { request: Pairing; sameName: number }) {
  const tokens = useTokens(request.kind === "agent");
  const taken = request.kind === "agent" && tokens.data?.some((t) => t.name === request.name);
  if (sameName < 2 && !taken) return null;
  return (
    <div className="space-y-1 rounded-xl edge border-ink bg-warn-soft px-2.5 py-1.5 text-sm clear:border-0">
      {sameName > 1 && <p className="font-semibold">{sameName} requests use this name. Approve only the one with your code.</p>}
      {taken && (
        <p>
          There is already a token called <Who name={request.name} />. This one gets a number behind its name.
        </p>
      )}
    </div>
  );
}

const ABOUT: Record<Pairing["kind"], { question: string; means: string }> = {
  agent: {
    question: "Does its terminal show this code?",
    means: "It can read every project and report work. It can never answer for you. You can revoke it any time.",
  },
  browser: {
    question: "Does that browser show this code?",
    means: "It can do everything you can: answer agents, delete projects, let others in.",
  },
};

function Card({
  request,
  gone,
  waiting,
  takeFocus,
  onSend,
  onAnswered,
  onClose,
}: {
  request: Pairing;
  gone?: Gone;
  /** Every request that waits for an answer, this one included if it does. */
  waiting: Pairing[];
  /** The card before this one was closed and had the focus. */
  takeFocus: boolean;
  onSend: () => void;
  onAnswered: () => void;
  onClose: () => void;
}) {
  const answer = useAnswerPairing();
  const { shown, awake } = useAwake();
  const outcome = outcomeOf(request, gone);
  const ended = outcome !== undefined;
  const browser = request.kind === "browser";

  const card = useRef<HTMLElement>(null);
  const shield = useRef<HTMLDivElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const result = useRef<HTMLParagraphElement>(null);
  const height = useRef(0);

  // The page scrolls what gets the focus clear of the card.
  useLayoutEffect(() => {
    const root = document.documentElement;
    const measure = () => {
      height.current = card.current?.offsetHeight ?? 0;
      root.style.setProperty("--pairing-card", `${height.current}px`);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(card.current!);
    return () => {
      observer.disconnect();
      root.style.removeProperty("--pairing-card");
    };
  }, []);

  useLayoutEffect(() => {
    if (takeFocus) title.current?.focus({ preventScroll: true });
    // Only for the request that follows a closed one, never when a card appears by itself.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // What has the focus in this card, also while the human is in another window.
  const holder = useRef<HTMLElement | null>(null);
  const onFocus = (e: FocusEvent<HTMLElement>) => {
    holder.current = e.target;
  };
  const onBlur = (e: FocusEvent<HTMLElement>) => {
    const stays = !e.relatedTarget && document.activeElement === e.target;
    if (!stays) holder.current = null;
  };
  const asleep = !shown || answer.isPending;

  // Whoever answered, or had the focus in here when the request ended, goes on at the result.
  const answered = useRef(false);
  useLayoutEffect(() => {
    if (!ended) return;
    if (answered.current || holder.current) result.current?.focus({ preventScroll: true });
    // The card gets smaller now. For a moment its old place still catches clicks: the second one
    // of a double click, or one meant for a button that is gone, must not hit the page below.
    const el = shield.current!;
    el.style.minHeight = `${height.current}px`;
    const timer = window.setTimeout(() => {
      el.style.minHeight = "";
    }, MOMENT);
    return () => window.clearTimeout(timer);
  }, [ended]);

  const send = async (approve: boolean) => {
    if (!awake() || answer.isPending) return;
    if (approve && browser && !(await confirmBrowser(request))) return;
    onSend();
    answer.mutate(
      { id: request.id, approve },
      {
        onSuccess: () => {
          answered.current = true;
          onAnswered();
        },
      },
    );
  };

  // How a request ended says more than why it could not be answered, once the list is read again:
  // it was over already, or the answer arrived and only the way back failed. A refusal that came
  // too late is the exception, as there is something left to do.
  const failed = answer.isError && (ended ? answer.error instanceof ApiError && answer.error.status === 409 : !isOver(answer.error));
  const others = waiting.filter((p) => p.id !== request.id).length;
  const count = ended ? (others > 0 ? `${others} more waiting` : "") : others > 0 ? `1 of ${others + 1}` : "";
  const counter = count && (
    <span data-testid="pairing-count" className="font-display text-xs font-semibold whitespace-nowrap text-muted tabular-nums">
      {count}
    </span>
  );
  const { question, means } = ABOUT[request.kind];

  return (
    <div ref={shield} data-testid="pairing-shield" className="pointer-events-auto w-full max-w-md">
      <section
        ref={card}
        aria-label="Somebody asks to be let in"
        data-testid="pairing-card"
        data-id={request.id}
        data-kind={request.kind}
        data-state={request.state}
        onFocus={onFocus}
        onBlur={onBlur}
        className={cx(
          "hanging pop-in space-y-3 rounded-2xl p-3.5",
          outcome ? cx("sticker", OUTCOME_FILL[outcome.mood]) : cx("bg-panel", browser ? "sticker-bad" : "sticker-warn"),
        )}
      >
        {outcome ? (
          <div className="flex items-start gap-3">
            <AgentFace mood={outcome.mood} size={36} title="" />
            <div className="min-w-0 flex-1 space-y-1 self-center">
              <p ref={result} tabIndex={-1} data-testid="pairing-result" className="font-display text-base leading-snug font-semibold">
                {outcome.before}
                <Who name={request.name} />
                {outcome.after}
              </p>
              {outcome.look && (
                <p className="text-sm">
                  <Link to="/tokens" onClick={onClose} className={cx(TAP, "font-semibold text-accent underline underline-offset-2")}>
                    {browser ? "See the signed-in browsers" : "See the agent tokens"}
                  </Link>
                </p>
              )}
              {counter}
            </div>
            <Button small data-testid="pairing-close" className="max-md:min-h-11 max-md:px-3.5" onClick={onClose}>
              Close
            </Button>
          </div>
        ) : (
          <>
            <div className="flex items-start gap-3">
              <AgentFace mood="asking" size={36} title="" />
              <div className="min-w-0 flex-1">
                <h2 ref={title} tabIndex={-1} className="text-base leading-snug font-semibold">
                  <Who name={request.name} /> {WANTS[request.kind]}
                </h2>
                <p className="text-sm">{question}</p>
              </div>
              <div className="flex flex-col items-end gap-1">
                {browser && <Pill tone="bad">Full access</Pill>}
                {counter}
              </div>
            </div>
            <div className="rounded-xl edge border-ink bg-warn-soft px-2 py-2.5 text-center clear:border-0 clear:bg-neutral-fill">
              <PairCode code={request.code} testId="pairing-code" className="text-[clamp(1.6rem,9vw,2.1rem)]" />
            </div>
            <p className="text-xs text-muted">
              Asked <Ago iso={request.created_at} /> from <span className="whitespace-nowrap">{request.address}</span>. {means}
            </p>
            <NameNotes request={request} sameName={waiting.filter((p) => p.name === request.name).length} />
          </>
        )}
        {failed && <ErrorNote>{errorMessage(answer.error)}</ErrorNote>}
        {/* A sleeping button keeps the focus: without it the next Enter would go to the page. */}
        {!ended && (
          <div className="grid grid-cols-2 gap-2.5">
            <Button
              data-testid="pairing-refuse"
              className="min-h-11"
              disabled={asleep}
              focusableWhenDisabled
              onClick={() => void send(false)}
            >
              Refuse
            </Button>
            <Button
              kind={browser ? "danger" : "primary"}
              data-testid="pairing-approve"
              className="min-h-11"
              disabled={asleep}
              focusableWhenDisabled
              onClick={() => void send(true)}
            >
              Approve
            </Button>
          </div>
        )}
      </section>
    </div>
  );
}

/**
 * A notification for every request that arrives while the page is open, without the code: it
 * is compared on the card, next to what the request would be allowed to do.
 */
function useAlerts(pairings: Pairing[] | undefined) {
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!pairings) return;
    const before = known.current;
    known.current = new Set(pairings.map((p) => p.id));
    if (!before) return;
    for (const p of pairings) {
      if (p.state !== "waiting" || before.has(p.id)) continue;
      notify(`AIPM: “${p.name}” ${WANTS[p.kind]}`, { body: "Open AIPM and compare the code.", tag: p.id });
    }
  }, [pairings]);
}

/** The sentence a screen reader says. It has nothing in it that changes as time passes. */
function spoken(p: Pairing, gone?: Gone): string {
  const outcome = outcomeOf(p, gone);
  if (!outcome) return `“${p.name}” ${WANTS[p.kind]}. Its code: ${spellCode(p.code)}.`;
  const said = `${outcome.before ?? ""}“${p.name}”${outcome.after}`;
  return /[.…]$/.test(said) ? said : `${said}.`;
}

/** What it says of those who have no card yet, as that of a request that ended is still open. */
function spokenOthers(n: number): string {
  if (n === 0) return "";
  return n === 1 ? "1 more request is waiting. Close this one to see it." : `${n} more requests are waiting. Close this one to see the next.`;
}

interface Shown {
  request: Pairing;
  /** When the list last held it, by this browser's clock. */
  seen: number;
  gone?: Gone;
}

/** What the card shows after a look at the list: the same request for as long as it is open. */
function follow(shown: Shown | null, pairings: Pairing[] | undefined): Shown | null {
  if (!pairings) return shown;
  const request = pairings.find((p) => (shown ? p.id === shown.request.id : p.state === "waiting"));
  if (request) return request === shown?.request ? shown : { request, seen: Date.now() };
  // The server forgets a request when its time is over; what was last known of it stays here.
  if (!shown || shown.gone) return shown;
  return { ...shown, gone: Date.now() - shown.seen > LOST_SIGHT ? "unseen" : "seen" };
}

/** Where the card hangs. Only the card itself takes clicks, not the room beside it. */
const PLACE = "pointer-events-none absolute inset-x-0 top-full mx-auto flex max-w-[1320px] justify-end px-3 pt-2 sm:px-5";

/**
 * Shows who asks to be let in, one request at a time, on top of any page. It hangs under the
 * sticky header, so the page does not move when it comes or goes. The request on the card
 * stays until it is closed, however it ended.
 */
export function PairingCard({ pairings }: { pairings: Pairing[] | undefined }): ReactNode {
  useAlerts(pairings);
  const [shown, setShown] = useState<Shown | null>(null);
  const [answered, setAnswered] = useState<string | null>(null);
  // Set while the request that was closed had the focus, so that the next one takes it over.
  const [handOn, setHandOn] = useState(false);
  const cameFrom = useRef<HTMLElement | null>(null);
  const place = useRef<HTMLDivElement>(null);
  // The room that the closed card took. For a moment it still catches clicks, as the card does
  // after an answer: the second one of a double click on Close must not hit the page below.
  const [closed, setClosed] = useState<{ height: number } | null>(null);
  useEffect(() => {
    if (!closed) return;
    const timer = window.setTimeout(() => setClosed(null), MOMENT);
    return () => window.clearTimeout(timer);
  }, [closed]);
  const shieldKeys = useKeyShield(MOMENT);

  const waiting = pairings?.filter((p) => p.state === "waiting") ?? [];
  const now = follow(shown, pairings);
  if (now !== shown) setShown(now);
  const current = now?.request ?? null;
  const gone = now?.gone;
  const others = waiting.filter((p) => p.id !== current?.id).length;

  const close = () => {
    const next = others > 0;
    setHandOn(next);
    setShown(null);
    setClosed({ height: place.current?.offsetHeight ?? 0 });
    shieldKeys();
    if (next) return;
    const back = cameFrom.current;
    cameFrom.current = null;
    focusBack(back);
  };

  // After an answer the focus is on the result and reads it; only what follows is said.
  const heard = current !== null && answered === current.id && !gone && (current.state === "approved" || current.state === "refused");
  const says = current && [heard ? "" : spoken(current, gone), outcomeOf(current, gone) ? spokenOthers(others) : ""].filter(Boolean).join(" ");
  return (
    <>
      <p role="status" data-testid="pairing-status" className="sr-only">
        {says}
      </p>
      {!current && closed && (
        <div data-testid="pairing-place" className={PLACE} style={{ height: closed.height }}>
          <div data-testid="pairing-shield" onMouseDown={keepFocus} className="pointer-events-auto w-full max-w-md" />
        </div>
      )}
      {current && (
        <div
          ref={place}
          data-testid="pairing-place"
          className={PLACE}
          onFocus={(e) => {
            const from = e.relatedTarget;
            // Coming back from the second question is not coming from the page.
            if (!(from instanceof HTMLElement) || e.currentTarget.contains(from) || from.closest("[role=alertdialog]")) return;
            cameFrom.current = from;
          }}
        >
          <Card
            key={current.id}
            request={current}
            gone={gone}
            waiting={waiting}
            takeFocus={handOn}
            onSend={shieldKeys}
            onAnswered={() => {
              setAnswered(current.id);
              shieldKeys();
            }}
            onClose={close}
          />
        </div>
      )}
    </>
  );
}
