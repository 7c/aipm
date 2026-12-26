import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type Ref as ReactRef } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { errorMessage, inTime, isLate, isOver } from "../api/client";
import { collectSignIn, openIfLetIn, useSignIn } from "../api/queries";
import { AgentFace, type Mood } from "../components/Bot";
import { Button, Code, Command, ErrorNote, PairCode } from "../components/ui";
import { LINK_NO_COOKIE, sleep, useAskIn, type Asked } from "../lib/askIn";
import { takeLoginLink } from "../lib/loginLink";
import { onSignedInElsewhere } from "../lib/tabs";
import { fmtCountdown, useNow } from "../lib/time";

/** Why a sign-in link was not taken. */
function whyNot(err: unknown): string {
  if (isOver(err)) return "This link no longer works. A link works once and for ten minutes.";
  const again = `${errorMessage(err).replace(/\.$/, "")}. Open the link again in a moment.`;
  // The request may still arrive and use the link up, with nobody there to get the sign-in.
  return isLate(err) ? `${again} If it no longer works, you need a new one.` : again;
}

/** Uses a one-time sign-in link. Returns why that did not work, or null once the app is open. */
async function openLink(qc: QueryClient, secret: string): Promise<string | null> {
  try {
    await collectSignIn(secret, 0, inTime());
  } catch (err) {
    // An answer can get lost on the way while the sign-in did not.
    return (await openIfLetIn(qc).catch(() => false)) ? null : whyNot(err);
  }
  // The sign-in came with the answer. That the next question fails says nothing about it.
  const limit = inTime();
  for (const pause of [0, 1_000, 1_000]) {
    await sleep(pause, limit);
    try {
      return (await openIfLetIn(qc, limit)) ? null : LINK_NO_COOKIE;
    } catch {
      /* once more */
    }
  }
  return "You were let in, but the AIPM server cannot be reached. Reload this page.";
}

/** The link the page was opened with, or that is followed while the page is open. */
function useLoginLink() {
  const qc = useQueryClient();
  const [link, setLink] = useState<{ opening: boolean; error: string | null }>({ opening: false, error: null });
  useLayoutEffect(() => {
    const follow = async () => {
      const secret = takeLoginLink();
      if (!secret) return;
      setLink({ opening: true, error: null });
      const error = await openLink(qc, secret);
      // Without one the app takes the place of this page in a moment.
      if (error) setLink({ opening: false, error });
    };
    const onHash = () => void follow();
    onHash();
    // Following a link in a tab that shows this page only changes the part after the #.
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [qc]);
  return { ...link, forget: () => setLink({ opening: false, error: null }) };
}

function Frame({ mood, says, children }: { mood: Mood; says: string; children?: ReactNode }) {
  return (
    <main className="mx-auto flex min-h-screen w-full max-w-md flex-col justify-center px-4 py-8" data-testid="sign-in">
      <div className="sticker space-y-5 rounded-3xl bg-panel p-5">
        <div className="flex items-center gap-3">
          <AgentFace mood={mood} size={48} title="AIPM" />
          <div className="min-w-0">
            <h1 className="text-2xl leading-tight font-bold tracking-tight">AIPM</h1>
            <p className="text-sm text-muted">{says}</p>
          </div>
        </div>
        {children}
      </div>
    </main>
  );
}

/** The code this browser shows while somebody compares it with the one in their own browser. */
function Waiting({
  asked,
  reconnecting,
  onCancel,
  ref,
}: {
  asked: Asked;
  reconnecting: boolean;
  onCancel: () => void;
  ref: ReactRef<HTMLDivElement>;
}) {
  const now = useNow();
  return (
    <div ref={ref} tabIndex={-1} data-testid="pair-waiting" className="space-y-4">
      <div className="rounded-2xl edge border-ink bg-warn-soft px-3 py-4 text-center clear:border-0 clear:bg-neutral-fill">
        <p className="font-display text-sm font-semibold">Your code</p>
        <PairCode code={asked.code} testId="pair-code" className="mt-1 text-[clamp(1.9rem,11vw,2.75rem)]" />
        <p className="mt-2 text-xs text-muted">
          Works for another{" "}
          <span data-testid="pair-left" className="font-display font-semibold tabular-nums text-fg">
            {fmtCountdown((asked.until - now) / 1000)}
          </span>
        </p>
        <p role="status" className="font-display text-xs font-semibold text-warn clear:text-muted">
          {reconnecting && "Reconnecting…"}
        </p>
      </div>
      <div className="space-y-2 text-sm">
        <p>
          <span className="font-display font-semibold">Open AIPM in a browser that is signed in.</span> It asks about this one. Approve it there if
          it shows the same code, and this page opens by itself.
        </p>
        <p className="text-muted">
          No browser signed in yet? On the server run <Command>aipm login</Command> and open the link it prints here.
        </p>
      </div>
      <Button data-testid="pair-cancel" className="min-h-11 w-full" onClick={onCancel}>
        Cancel
      </Button>
    </div>
  );
}

function TokenForm() {
  const signIn = useSignIn();
  const [token, setToken] = useState("");
  const trimmed = token.trim();
  return (
    <form
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (trimmed && !signIn.isPending) signIn.mutate(trimmed);
      }}
    >
      <div className="space-y-1.5">
        <label htmlFor="sign-in-token" className="font-display text-sm font-semibold">
          Admin token
        </label>
        <input
          id="sign-in-token"
          type="password"
          autoComplete="current-password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          data-testid="sign-in-token"
          className="min-h-11 w-full rounded-xl edge border-ink bg-bg px-3 py-2 font-mono text-sm text-fg clear:max-md:text-[1rem]"
        />
        <p className="text-xs text-muted">
          It is in the file <Code>token</Code> in the server's data directory. On the server, <Command>aipm token</Command> says where.
        </p>
      </div>
      {signIn.isError && (
        <div data-testid="sign-in-error">
          <ErrorNote>{errorMessage(signIn.error)}</ErrorNote>
        </div>
      )}
      <Button type="submit" data-testid="sign-in-submit" className="min-h-11 w-full" disabled={!trimmed || signIn.isPending}>
        {signIn.isPending ? "Signing in…" : "Sign in"}
      </Button>
    </form>
  );
}

/**
 * Shown instead of the app when the server asks who you are (it can be reached from other
 * machines). There are three ways in: somebody who is signed in approves this browser, a
 * one-time link made on the server, or the admin token. The browser then holds a session
 * cookie, never the token itself.
 */
export function SignIn() {
  const qc = useQueryClient();
  const link = useLoginLink();
  const { asked, ended, reconnecting, start, cancel } = useAskIn();

  // The number of things that need the human is not for whoever looks at this page.
  useEffect(() => {
    document.title = "AIPM";
  }, []);

  useEffect(
    () =>
      onSignedInElsewhere(() => {
        openIfLetIn(qc).catch(() => {
          /* then this page goes on as before */
        });
      }),
    [qc],
  );

  // What was pressed is gone when the page changes; the keyboard goes on at what came instead.
  const next = useRef<HTMLElement | null>(null);
  const setNext = (el: HTMLElement | null) => {
    next.current = el;
  };
  const waiting = asked !== null;
  const was = useRef(waiting);
  useEffect(() => {
    if (was.current !== waiting && document.activeElement === document.body) next.current?.focus();
    was.current = waiting;
  }, [waiting]);

  if (link.opening) {
    return (
      <Frame mood="working" says="This server asks who you are.">
        <p role="status" className="font-display font-semibold">
          Signing you in…
        </p>
      </Frame>
    );
  }
  const linkError = link.error && (
    <div data-testid="login-link-error">
      <ErrorNote>{link.error}</ErrorNote>
    </div>
  );
  if (asked) {
    return (
      <Frame mood="asking" says="Waiting to be let in.">
        {linkError}
        <Waiting asked={asked} reconnecting={reconnecting} onCancel={cancel} ref={setNext} />
      </Frame>
    );
  }
  return (
    <Frame mood="asking" says="This browser is not signed in yet.">
      {linkError}
      <div className="space-y-3">
        {ended && (
          <div data-testid="pair-ended">
            <ErrorNote>{ended}</ErrorNote>
          </div>
        )}
        <Button
          ref={setNext}
          kind="primary"
          data-testid={ended ? "pair-again" : "pair-start"}
          className="min-h-12 w-full"
          pendingAnnouncement="Asking for a code"
          onClick={() => {
            link.forget();
            return start();
          }}
        >
          {ended ? "Get a new code" : "Ask a browser that is signed in"}
        </Button>
        <p className="text-sm text-muted">
          First browser? On the server run <Command>aipm login</Command> and open the link it prints.
        </p>
      </div>
      <div className="rule-t border-line pt-4">
        <TokenForm />
      </div>
      <p className="text-xs text-muted">Came to approve a machine? Sign in first, its request waits inside.</p>
    </Frame>
  );
}
