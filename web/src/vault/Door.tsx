import { useState, type ReactNode } from "react";
import { errorMessage, unwrap } from "../api/client";
import { TextField } from "../components/TextField";
import { Button, ErrorNote } from "../components/ui";
import { fmtDateTime } from "../lib/time";
import { useRefresh, vault, type State } from "./api";
import { make, sign, thisDevice } from "./passkey";

function Frame({ says, children }: { says: string; children: ReactNode }) {
  return (
    <main className="mx-auto flex min-h-screen w-full max-w-md flex-col justify-center px-4 py-8" data-testid="door">
      <div className="card space-y-5 rounded-3xl bg-panel p-5">
        <div>
          <h1 className="text-2xl leading-tight font-bold tracking-tight">AIPM Vault</h1>
          <p className="mt-0.5 text-sm text-muted">{says}</p>
        </div>
        {children}
      </div>
    </main>
  );
}

/** Runs what a form does, and keeps what went wrong for showing it there. */
function useTry() {
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const refresh = useRefresh();
  const run = async (what: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await what();
      await refresh();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return { error, busy, run, setError };
}

function SetUp() {
  const [code, setCode] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [again, setAgain] = useState("");
  const { error, busy, run, setError } = useTry();
  return (
    <Frame says="This vault is new. It keeps the admin logins of your databases and servers, sealed with a passphrase that only you know.">
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (passphrase !== again) return setError("The two passphrases are not the same.");
          void run(() => unwrap(vault.POST("/api/v1/setup", { body: { code: code.trim(), passphrase } })));
        }}
      >
        <TextField label="Code from the terminal" hint="It is in the terminal in which the vault was started." mono autoComplete="off" autoCapitalize="none" spellCheck={false} value={code} onChange={(e) => setCode(e.target.value)} required />
        <TextField label="Passphrase" hint="At least 12 characters. A few words that nobody would guess are best. Without it nobody can open the vault, you included: keep it somewhere safe." type="password" autoComplete="new-password" minLength={12} value={passphrase} onChange={(e) => setPassphrase(e.target.value)} required />
        <TextField label="The same again" type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} required />
        {error && <ErrorNote>{error}</ErrorNote>}
        <Button type="submit" kind="primary" className="min-h-12 w-full" disabled={busy}>
          {busy ? "Setting it up…" : "Set up the vault"}
        </Button>
      </form>
    </Frame>
  );
}

/** Right after the setup: without a passkey nothing can be approved. */
export function FirstPasskey() {
  const [name, setName] = useState(thisDevice);
  const { error, busy, run } = useTry();
  return (
    <Frame says="One more thing: a passkey. With it you sign in, and you confirm everything that gives somebody access.">
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            const challenge = await unwrap(vault.POST("/api/v1/passkeys/challenge"));
            await unwrap(vault.POST("/api/v1/passkeys", { body: await make(challenge, name.trim()) }));
          });
        }}
      >
        <TextField label="Name of this passkey" hint="So that you can tell it from others. Your device asks for your finger, your face or a PIN." value={name} onChange={(e) => setName(e.target.value)} required />
        {error && <ErrorNote>{error}</ErrorNote>}
        <Button type="submit" kind="primary" className="min-h-12 w-full" disabled={busy}>
          {busy ? "Waiting for your device…" : "Add a passkey"}
        </Button>
      </form>
    </Frame>
  );
}

function SignIn() {
  const { error, busy, run } = useTry();
  return (
    <Frame says="Sign in to see what waits for you.">
      {error && <ErrorNote>{error}</ErrorNote>}
      <Button
        kind="primary"
        className="min-h-12 w-full"
        disabled={busy}
        onClick={() =>
          void run(async () => {
            const challenge = await unwrap(vault.POST("/api/v1/signin/challenge"));
            await unwrap(vault.POST("/api/v1/signin", { body: await sign(challenge) }));
          })
        }
      >
        {busy ? "Waiting for your device…" : "Sign in with a passkey"}
      </Button>
    </Frame>
  );
}

/** What somebody who is not signed in sees. */
export function Door({ state }: { state: State }) {
  if (state.state === "new") return <SetUp />;
  if (!state.passkeys)
    return (
      <Frame says="This vault has a passphrase but no passkey yet, and the browser that set it up is no longer signed in.">
        <p className="text-sm">
          Stop the vault, delete its folder and start again: it is empty, since nothing can be put in without a passkey.
        </p>
      </Frame>
    );
  return <SignIn />;
}

/** The vault goes on without its file, but then a stop loses what changed. */
export function Unsaved({ why }: { why: string }) {
  return (
    <section data-testid="unsaved" className="card-warn rounded-2xl bg-warn-soft p-4">
      <h2 className="text-lg leading-tight font-semibold">The vault cannot write its file</h2>
      <p className="mt-1 text-sm break-words">
        {why}. It goes on working and keeps trying, but what was changed since then would be lost if it stopped now: what you took away would be back.
      </p>
    </section>
  );
}

/** lastWritten is given when the vault was started and not opened since: it knows nothing then, not even whether its file is the last one. */
export function Locked({ lastWritten }: { lastWritten?: string }) {
  const [passphrase, setPassphrase] = useState("");
  const { error, busy, run } = useTry();
  return (
    <section data-testid="locked" className="card-warn rounded-2xl bg-warn-soft p-4">
      <h2 className="text-lg leading-tight font-semibold">The vault is locked</h2>
      {lastWritten === undefined ? (
        <p className="mt-1 text-sm">Until you open it nothing can be approved, and accounts whose time is up stay where they are.</p>
      ) : (
        <>
          <p className="mt-1 text-sm">It was started, and knows nothing until you open it. Nobody can ask for anything until then, and accounts whose time is up stay where they are.</p>
          {lastWritten && (
            <p className="mt-1 text-sm">
              Last change in its file: {fmtDateTime(lastWritten)}. If you did something here after that, somebody has put back an older file: find out who can write there.
            </p>
          )}
        </>
      )}
      <form
        className="mt-3 flex flex-col gap-3 sm:flex-row sm:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            await unwrap(vault.POST("/api/v1/unlock", { body: { passphrase } }));
            setPassphrase("");
          });
        }}
      >
        <TextField label="Passphrase" type="password" autoComplete="current-password" className="flex-1" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} required />
        <Button type="submit" kind="primary" className="min-h-11" disabled={busy}>
          {busy ? "Opening…" : "Open the vault"}
        </Button>
      </form>
      {error && (
        <div className="mt-3">
          <ErrorNote>{error}</ErrorNote>
        </div>
      )}
    </section>
  );
}
