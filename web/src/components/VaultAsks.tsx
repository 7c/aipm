import { Link } from "react-router-dom";
import { errorMessage, type VaultAsk, type VaultLink, type VaultShut } from "../api/client";
import { useEndAccess, useVaultLink } from "../api/queries";
import { Since, span } from "../lib/time";
import { AgentFace } from "./Bot";
import { askConfirm, toast } from "./kit";
import { Button, buttonClass, Pill, Ref, Titled } from "./ui";

/** “Read the orders” on Main database. */
export const accessTitle = (a: VaultAsk) => `“${a.package_title}” on ${a.service_name}`;

/** The way to the vault's own page, where the human decides. It opens beside AIPM. */
export function ToVault({ address, children, kind }: { address: string; children: string; kind?: "primary" }) {
  return (
    <a href={address} target="_blank" rel="noopener noreferrer" className={buttonClass(kind, false, "min-h-11 max-sm:w-full")}>
      {children}
      <span aria-hidden>↗</span>
      <span className="sr-only">(opens in a new tab)</span>
    </a>
  );
}

/** Why nothing can be answered at the vault right now, or nothing when it can. */
export function vaultTrouble(link: VaultLink): string {
  if (link.state === "locked") return "The vault is locked. Open it there with your passphrase first.";
  return link.problem ?? "";
}

/** What an agent wrote why it needs something: its own words, as plain text. */
export function AgentReason({ text }: { text: string }) {
  return (
    <div>
      <p className="text-xs text-muted">Its agent says</p>
      <p className="mt-0.5 max-w-[75ch] rounded-lg bg-neutral-fill px-2.5 py-1.5 wrap-anywhere whitespace-pre-wrap italic">{text}</p>
    </div>
  );
}

/** What the human has to do at the vault, and since when. */
function todo(a: VaultAsk): { words: string; since?: string } {
  if (a.problem) return { words: a.problem, since: a.ends_at ?? a.answered_at };
  if (a.status === "preparing") return { words: `Make its account yourself, with this and nothing else: “${a.gives.join("; ")}”. Then enter its login at the vault.`, since: a.answered_at };
  if (a.status === "ending") return { words: `Its time is up. Remove the account ${a.account ?? "you made for it"} yourself, then say so at the vault.`, since: a.ends_at };
  if (a.status === "active") return { words: "Look at it in the vault.", since: a.ends_at };
  return { words: "", since: a.asked_at };
}

/** For an access that the vault does not know any more, or does not end: the human looks there and says that it is over. */
function MarkEnded({ ask: a }: { ask: VaultAsk }) {
  const end = useEndAccess(a.project_handle);
  return (
    <Button
      className="min-h-11 max-sm:w-full"
      disabled={end.isPending}
      onClick={async () => {
        const yes = await askConfirm({
          title: `Mark the access ${a.code} of ${a.project_name} as ended?`,
          description: "Look at the vault first. AIPM ends it there if it can. If the vault does not know it any more under the key of this server, it stays open there until you end it there.",
          confirmLabel: "Mark as ended",
        });
        if (yes) end.mutate(a.code, { onSuccess: () => toast.success("Marked as ended"), onError: (e) => toast.error("Could not end it", { description: errorMessage(e) }) });
      }}
    >
      Mark as ended
    </Button>
  );
}

/** That a card is about a project, when that is not clear from where it stands. */
function InProject({ handle, name }: { handle: string; name: string }) {
  return (
    <Link to={`/p/${handle}/access`} className="inline-flex items-baseline gap-1.5 hover:underline max-md:min-h-11 max-md:items-center">
      <span className="text-muted">in</span> {name} <Ref>{handle}</Ref>
    </Link>
  );
}

/** Agents were refused because nobody has opened the vault since it was started: it knows nothing until then. */
export function VaultWaits({ shut, inProject }: { shut: VaultShut[]; inProject?: boolean }) {
  if (shut.length === 0) return null;
  return (
    <ul className="space-y-2.5">
      {shut.map((s) => (
        <li key={s.project_id} data-testid="vault-shut" data-project={s.project_handle} className="card-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="flex min-w-0 items-center gap-2">
              <AgentFace mood="asking" size={26} />
              <span className="min-w-0 font-semibold wrap-anywhere">The vault waits to be opened</span>
            </span>
            <Pill tone="warn">waiting on you</Pill>
            {!inProject && <InProject handle={s.project_handle} name={s.project_name} />}
            <span className="ml-auto text-xs font-semibold text-warn">
              for <Since iso={s.since} />
            </span>
          </div>
          <p>
            An agent asked for access and was refused: nobody has opened the vault since it was started. Accounts whose time is up stay where they are until then. The agent is told when it is open.
          </p>
          <div className="flex flex-wrap justify-end gap-2">
            <ToVault address={s.vault} kind="primary">
              Open the vault
            </ToVault>
          </div>
        </li>
      ))}
    </ul>
  );
}

/** What waits for the human at the vault. It is answered there and not here: only there is the passkey. */
export function VaultAsks({ asks, inProject }: { asks: VaultAsk[]; inProject?: boolean }) {
  const link = useVaultLink(asks.length > 0).data;
  if (asks.length === 0) return null;
  const trouble = link && vaultTrouble(link);
  return (
    <div className="space-y-2.5">
      {trouble && (
        <p data-testid="vault-state" className="text-sm font-semibold text-warn wrap-anywhere">
          {trouble}
        </p>
      )}
      <ul className="space-y-2.5">
        {asks.map((a) => {
          const { words, since } = todo(a);
          return (
            <li key={a.id} data-testid="vault-ask" data-ask={a.code} data-project={a.project_handle} className="card-warn space-y-2 rounded-2xl bg-panel px-3.5 py-3 text-sm">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                {/* Together, so that a long title breaks beside the face and not below it. */}
                <span className="flex min-w-0 items-center gap-2">
                  <AgentFace mood="asking" size={26} />
                  <span className="min-w-0 font-semibold wrap-anywhere">
                    <Titled title={`Access: ${accessTitle(a)}`} code={a.code} />
                  </span>
                </span>
                <Pill tone="warn">waiting on you</Pill>
                {!inProject && <InProject handle={a.project_handle} name={a.project_name} />}
                {since && (
                  <span className="ml-auto text-xs font-semibold text-warn">
                    for <Since iso={since} />
                  </span>
                )}
              </div>
              {words ? (
                <p>{words}</p>
              ) : (
                <>
                  <p>
                    {a.gives.join("; ")}, for {span(a.hours)}
                  </p>
                  {a.asked_from && <p className="text-xs text-muted">Asked from {a.asked_from}</p>}
                  <AgentReason text={a.reason} />
                </>
              )}
              <div className="flex flex-wrap justify-end gap-2">
                {a.problem && <MarkEnded ask={a} />}
                <ToVault address={a.vault} kind="primary">
                  {words ? "Go to the vault" : "Answer at the vault"}
                </ToVault>
              </div>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
