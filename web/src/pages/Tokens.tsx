import { useState } from "react";
import { errorMessage, type AgentToken, type SignedInBrowser } from "../api/client";
import { useBrowsers, useMe, useSignOut, useSignOutBrowser, useTokenActions, useTokens } from "../api/queries";
import { ConnectCommand, copyText } from "../components/ConnectCommand";
import { askConfirm } from "../components/kit";
import { Button, Command, Empty, ErrorNote, Loading, Panel, Pill, Ref, SectionTitle } from "../components/ui";
import { Ago } from "../lib/time";

/** The value of a new token, shown once with the command to use on the other machine. */
function Made({ token, onClose }: { token: AgentToken; onClose: () => void }) {
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const command = `aipm connect ${origin} --token ${token.token ?? ""}`;
  return (
    <Panel className="sticker-warn space-y-2.5 px-4 py-3.5" data-testid="token-made">
      <h2 className="text-base font-semibold">
        Token for “{token.name}” <span className="text-sm font-normal text-warn">· shown only now</span>
      </h2>
      <p className="rounded-xl border-2 border-ink bg-bg px-2.5 py-2 font-mono text-xs break-all" data-testid="token-value">
        {token.token}
      </p>
      <p className="text-sm text-muted">On the agent's machine, run this once. Every aipm command, hook and tool there then reports to this server:</p>
      <p className="rounded-xl border-2 border-ink bg-bg px-2.5 py-2 font-mono text-xs break-all" data-testid="token-command">
        {command}
      </p>
      <p className="text-xs text-muted">Use the address that machine reaches this server by, if it differs from the one in your browser.</p>
      <div className="flex flex-wrap gap-2">
        <Button small className="max-md:min-h-11 max-md:px-3.5" onClick={() => void copyText(command, "Command")}>
          Copy the command
        </Button>
        <Button small className="max-md:min-h-11 max-md:px-3.5" onClick={() => void copyText(token.token ?? "", "Token")}>
          Copy the token
        </Button>
        <Button small kind="primary" data-testid="token-made-close" className="ml-auto max-md:min-h-11 max-md:px-3.5" onClick={onClose}>
          I have it
        </Button>
      </div>
    </Panel>
  );
}

/** The short way to let a machine in: it asks, and the human compares a code and approves. */
function ConnectMachine() {
  return (
    <section aria-label="Connect a machine">
      <SectionTitle>Connect a machine</SectionTitle>
      <Panel className="space-y-2.5 px-4 py-3.5">
        <p className="text-sm">On the machine your agents run on, run:</p>
        <ConnectCommand />
        <p className="text-sm text-muted">
          It shows a code and waits, and the request appears here, on whichever page of AIPM is open. Approve it if the code is the same: the machine
          gets a token of its own, and the command offers to set up Claude Code, Codex and Antigravity there.
        </p>
      </Panel>
    </section>
  );
}

/** Every browser that is the human to this server. One that should not be can be signed out. */
function Browsers() {
  const browsers = useBrowsers(true);
  const signOutOther = useSignOutBrowser();
  const signOutHere = useSignOut();
  const signOut = async (b: SignedInBrowser) => {
    const yes = await askConfirm({
      title: b.current ? "Sign out of this browser?" : `Sign out “${b.name}”?`,
      description: b.current
        ? "To come back you need another browser that is signed in, the command aipm login on the server, or the admin token."
        : "It is signed out at once, and has to be let in again before it sees anything.",
      confirmLabel: "Sign out",
      danger: true,
    });
    if (!yes) return;
    if (b.current) signOutHere.mutate();
    else signOutOther.mutate(b.id);
  };
  const failed = signOutOther.error ?? signOutHere.error;
  return (
    <section aria-label="Signed-in browsers">
      <SectionTitle count={browsers.data?.length}>Signed-in browsers</SectionTitle>
      <p className="mb-2.5 text-sm text-muted">
        Each of them can do everything you can. To add one, open AIPM there and press “Ask a browser that is signed in”.
      </p>
      {failed && <ErrorNote>{errorMessage(failed)}</ErrorNote>}
      {browsers.isPending ? (
        <Loading />
      ) : browsers.isError ? (
        <ErrorNote>{errorMessage(browsers.error)}</ErrorNote>
      ) : (
        <Panel className="divide-y-2 divide-dashed divide-line">
          {browsers.data.map((b) => (
            <div key={b.id} data-testid="browser-row" data-id={b.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3.5 py-2.5">
              <span className="font-display text-sm font-semibold">{b.name}</span>
              {b.current && <Pill tone="ok">This browser</Pill>}
              <span className="text-xs text-muted">
                signed in <Ago iso={b.created_at} />
                {b.address && ` from ${b.address}`}
              </span>
              <Button small data-testid="browser-sign-out" className="ml-auto max-md:min-h-11 max-md:px-3.5" onClick={() => void signOut(b)}>
                Sign out
              </Button>
            </div>
          ))}
        </Panel>
      )}
    </section>
  );
}

/** Who has access: tokens for agents on other machines, and browsers. Only the human sees and changes them. */
export function Tokens() {
  const me = useMe();
  const remote = me.data?.auth_required === true;
  const tokens = useTokens();
  const actions = useTokenActions();
  const [name, setName] = useState("");
  const [made, setMade] = useState<AgentToken | null>(null);
  const trimmed = name.trim();

  const create = () => {
    if (!trimmed || actions.create.isPending) return;
    actions.create.mutate(trimmed, {
      onSuccess: (token) => {
        setMade(token);
        setName("");
      },
    });
  };
  const revoke = async (token: AgentToken) => {
    const yes = await askConfirm({
      title: `Revoke the token “${token.name}”?`,
      description: "Whoever holds it is refused from now on. Agents using it stop reporting until they get a new one.",
      confirmLabel: "Revoke",
      danger: true,
    });
    if (yes) actions.revoke.mutate(token.id);
  };

  return (
    <div className="mx-auto max-w-3xl space-y-5" data-testid="tokens-page">
      <header>
        <h1 className="text-2xl leading-tight font-bold tracking-tight">Agent tokens</h1>
        <p className="mt-0.5 text-sm text-muted">
          {remote
            ? "This server asks every caller for credentials. You signed in; each agent machine needs a token of its own."
            : "This server only answers on this machine and asks nobody for credentials. Tokens matter once you let other machines reach it (aipm serve --addr …)."}
        </p>
      </header>

      {remote && <ConnectMachine />}

      <section aria-label="Tokens">
        <SectionTitle count={tokens.data?.length}>Tokens</SectionTitle>
        {actions.revoke.isError && <ErrorNote>{errorMessage(actions.revoke.error)}</ErrorNote>}
        {tokens.isPending ? (
          <Loading />
        ) : tokens.isError ? (
          <ErrorNote>{errorMessage(tokens.error)}</ErrorNote>
        ) : tokens.data.length === 0 ? (
          <Empty title="No agent tokens yet" doodle="sleep">
            {remote ? "A machine that is connected gets one." : "Make one for each machine an agent runs on."} On the server's own machine agents
            need none.
          </Empty>
        ) : (
          <Panel className="divide-y-2 divide-dashed divide-line">
            {tokens.data.map((t) => (
              <div key={t.id} data-testid="token-row" data-id={t.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3.5 py-2.5">
                <span className="font-display text-sm font-semibold">{t.name}</span>
                <Ref>{t.id}</Ref>
                <span className="text-xs text-muted">
                  {t.address ? `paired from ${t.address}, ` : "made "}
                  <Ago iso={t.created_at} />
                  {" · "}
                  {t.last_used_at ? (
                    <>
                      last used <Ago iso={t.last_used_at} />
                    </>
                  ) : (
                    "never used"
                  )}
                </span>
                <Button small kind="danger" data-testid="token-revoke" className="ml-auto max-md:min-h-11 max-md:px-3.5" onClick={() => void revoke(t)}>
                  Revoke
                </Button>
              </div>
            ))}
          </Panel>
        )}
      </section>

      <section aria-label="Make a token by hand">
        <SectionTitle>Make a token by hand</SectionTitle>
        {made && (
          <div className="mb-4">
            <Made token={made} onClose={() => setMade(null)} />
          </div>
        )}
        <Panel className="flex flex-col gap-2 p-3 sm:flex-row sm:items-center">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                create();
              }
            }}
            placeholder="What is it for? For example: build server claude"
            aria-label="Name of the new token"
            data-testid="token-name"
            className="min-w-0 flex-1 rounded-xl border-2 border-ink bg-bg px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:min-h-11"
          />
          <Button kind="primary" data-testid="token-create" className="max-md:min-h-11" disabled={!trimmed || actions.create.isPending} onClick={create}>
            {actions.create.isPending ? "Making…" : "Make a token"}
          </Button>
        </Panel>
        {actions.create.isError && <ErrorNote>{errorMessage(actions.create.error)}</ErrorNote>}
        <p className="mt-2.5 text-xs text-muted">
          Token values are stored as hashes and cannot be shown again. On the server, the same is done with <Command>aipm token add</Command>,{" "}
          <Command>aipm token list</Command> and <Command>aipm token revoke</Command>.
        </p>
      </section>

      {remote && <Browsers />}
    </div>
  );
}
