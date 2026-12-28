import { useState } from "react";
import { errorMessage, type VaultLink } from "../api/client";
import { useVaultActions, useVaultLink } from "../api/queries";
import { askConfirm, toast } from "../components/kit";
import { TextField } from "../components/TextField";
import { Button, Command, ErrorNote, Loading, Panel, Pill, SectionTitle } from "../components/ui";
import type { Tone } from "../lib/status";
import { ToVault } from "../components/VaultAsks";

const STATE: Record<NonNullable<VaultLink["state"]>, { label: string; tone: Tone; about: string }> = {
  open: { label: "open", tone: "ok", about: "What projects ask for waits there for you." },
  locked: { label: "locked", tone: "neutral", about: "Until you open it there with your passphrase nothing can be granted, and accounts whose time is up stay where they are." },
  unreachable: { label: "cannot be reached", tone: "bad", about: "" },
  refused: { label: "refuses this server", tone: "bad", about: "" },
};

/** What to do on the other machine before there is anything to connect. */
function Steps() {
  return (
    <ol data-testid="vault-steps" className="list-decimal space-y-3 pl-5 text-sm marker:text-muted">
      <li>
        Choose a machine on which <strong>no agent runs</strong>: whoever is on it could take what the vault holds. Install aipm there and run:
        <p className="mt-1.5">
          <Command>aipm vault serve</Command>
        </p>
      </li>
      <li>Open its page, set it up with a passphrase and your passkey, and add a service.</li>
      <li>On that page, under “Keys”, let in this AIPM server. It shows a key once: paste it here.</li>
    </ol>
  );
}

function Connect() {
  const { connect } = useVaultActions();
  const [address, setAddress] = useState("");
  const [key, setKey] = useState("");
  return (
    <section aria-label="Connect a vault" className="space-y-4">
      <SectionTitle>Connect a vault</SectionTitle>
      <Steps />
      <Panel className="p-4">
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (!connect.isPending) connect.mutate({ address: address.trim(), key: key.trim() }, { onSuccess: () => toast.success("The vault is connected") });
          }}
        >
          <TextField label="Address of the vault" placeholder="https://vault.example.com" inputMode="url" autoComplete="off" autoCapitalize="none" spellCheck={false} mono required value={address} onChange={(e) => setAddress(e.target.value)} />
          <TextField label="Key of this server" type="password" autoComplete="off" hint="It is kept on this server, and neither shown nor logged." required value={key} onChange={(e) => setKey(e.target.value)} />
          {connect.isError && <ErrorNote>{errorMessage(connect.error)}</ErrorNote>}
          <div className="flex justify-end">
            <Button type="submit" kind="primary" className="min-h-11 max-sm:w-full" disabled={connect.isPending}>
              {connect.isPending ? "Connecting…" : "Connect"}
            </Button>
          </div>
        </form>
      </Panel>
    </section>
  );
}

function Connected({ link }: { link: VaultLink }) {
  const { disconnect } = useVaultActions();
  const state = STATE[link.state ?? "unreachable"];
  return (
    <section aria-label="The vault" data-testid="vault-link" data-state={link.state}>
      <Panel className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="min-w-0 font-mono text-sm font-semibold break-all">{link.address}</span>
          <Pill tone={state.tone}>{state.label}</Pill>
        </div>
        {(link.problem || state.about) && <p className="text-sm text-muted wrap-anywhere">{link.problem || state.about}</p>}
        {disconnect.isError && <ErrorNote>{errorMessage(disconnect.error)}</ErrorNote>}
        <div className="flex flex-col-reverse justify-end gap-2 sm:flex-row">
          <Button
            className="min-h-11 max-sm:w-full"
            disabled={disconnect.isPending}
            onClick={async () => {
              const yes = await askConfirm({
                title: "Disconnect the vault?",
                description: "Projects can ask for nothing any more, and AIPM no longer shows what they have. What is open stays open until its time is up: end it at the vault first if it should not.",
                confirmLabel: "Disconnect",
                danger: true,
              });
              if (yes) disconnect.mutate();
            }}
          >
            Disconnect
          </Button>
          <ToVault address={link.address!} kind="primary">
            Open the vault
          </ToVault>
        </div>
      </Panel>
    </section>
  );
}

/** Which vault this AIPM server passes requests on to. */
export function VaultPage() {
  // Who is on this page looks at how the vault is, after unlocking it for example.
  const { data: link, isPending, isError, error } = useVaultLink(true, 10_000);
  return (
    <div className="mx-auto max-w-3xl space-y-6" data-testid="vault-page">
      <header>
        <h1 className="text-2xl leading-tight font-bold tracking-tight">Vault</h1>
        <p className="mt-0.5 max-w-[65ch] text-sm text-muted">
          Gives projects temporary accounts on your databases and services. It is a program of its own on another machine, and holds the admin logins so that no agent ever sees them. Projects ask through AIPM; you grant it there.
        </p>
      </header>
      {isPending ? (
        <Loading />
      ) : isError && !link ? (
        <ErrorNote>{errorMessage(error)}</ErrorNote>
      ) : link.connected ? (
        <Connected link={link} />
      ) : (
        <>
          {link.problem && <ErrorNote>{link.problem}</ErrorNote>}
          <Connect />
        </>
      )}
    </div>
  );
}
