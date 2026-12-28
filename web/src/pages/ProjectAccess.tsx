import { Link } from "react-router-dom";
import { errorMessage, type VaultAsk } from "../api/client";
import { useEndAccess, useOverview, useProjectVault } from "../api/queries";
import { askConfirm, Fold, toast } from "../components/kit";
import { Button, buttonClass, Code, Empty, ErrorNote, Loading, Ref, Rows, SectionTitle, Titled } from "../components/ui";
import { accessTitle, AgentReason, ToVault, VaultAsks, vaultTrouble, VaultWaits } from "../components/VaultAsks";
import { fmtDateTime, fmtDuration, span, useNow } from "../lib/time";
import { useProjectContext } from "./ProjectLayout";

const OVER = new Set<VaultAsk["status"]>(["declined", "taken_back", "ended", "failed"]);

const who = (a: VaultAsk) => (!a.answered_by || a.answered_by === "human" ? "you" : a.answered_by === "standing approval" ? "your standing approval" : `the co-admin ${a.answered_by}`);

/** An access that somebody granted, until its account is gone. */
function OpenAccess({ ask: a, handle, name }: { ask: VaultAsk; handle: string; name: string }) {
  const end = useEndAccess(handle);
  const now = useNow();
  const left = a.ends_at ? Math.max(0, (Date.parse(a.ends_at) - now) / 1000) : 0;
  return (
    <div data-testid={`ask-${a.code}`} data-status={a.status} className="space-y-2 py-3 text-sm">
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1 basis-60 space-y-1">
          <p className="font-semibold wrap-anywhere">
            <Titled title={accessTitle(a)} code={a.code} />
          </p>
          <p className="text-xs text-muted">
            {a.status === "active" && `Ends in ${fmtDuration(left)} (${fmtDateTime(a.ends_at)}). `}
            {a.status === "preparing" && "Its account is being made. "}
            Granted by {who(a)}
            {a.account && (
              <>
                , account <Ref>{a.account}</Ref>
              </>
            )}
          </p>
          {a.status === "ending" && <p className="text-bad">The account is not removed yet, the vault keeps trying{a.problem ? `: ${a.problem}` : "."}</p>}
        </div>
        {a.status === "active" && (
          <Button
            className="min-h-11"
            disabled={end.isPending}
            onClick={async () => {
              const yes = await askConfirm({
                title: `End the access of ${name}?`,
                description: `Its account for ${accessTitle(a)} is removed and its connections are cut at once, also in the middle of something.`,
                confirmLabel: "End it now",
                danger: true,
              });
              if (yes)
                end.mutate(a.code, {
                  onSuccess: () => toast.success("Ended", { description: "The agent is told." }),
                  onError: (e) => toast.error("Could not end it", { description: errorMessage(e) }),
                });
            }}
          >
            End now
          </Button>
        )}
      </div>
      <Fold summary="What it is for" testId={`ask-${a.code}-why`} triggerClassName="max-md:min-h-11">
        <div className="space-y-2 pt-1">
          <p>{a.gives.join("; ")}</p>
          <AgentReason text={a.reason} />
        </div>
      </Fold>
    </div>
  );
}

/** What became of an ask that is over. */
function outcome(a: VaultAsk): string {
  if (a.status === "declined") return `Declined by ${who(a)} ${fmtDateTime(a.answered_at)}`;
  if (a.status === "taken_back") return "Taken back before anybody answered";
  if (a.status === "failed") return `Granted by ${who(a)}, but its account could not be made${a.problem ? `: ${a.problem}` : ""}`;
  return `Ended ${fmtDateTime(a.ended_at)}, granted by ${who(a)}`;
}

/** What the project has at the vault, what it asked for, and what it could ask for. */
export function ProjectAccess() {
  const { detail, handle } = useProjectContext();
  const { data, isPending, isError, error } = useProjectVault(handle);
  const shut = useOverview().data?.vault_shut?.filter((s) => s.project_handle === detail.project.handle) ?? [];
  if (isPending) return <Loading />;
  if (isError && !data) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  if (!data.link.connected) {
    return (
      <div data-testid="access-page">
        <Empty title="No vault is connected" doodle="sleep">
          A vault gives projects temporary accounts on your databases and services, each one granted by you.
          <span className="mt-4 block">
            <Link to="/vault" className={buttonClass("primary", false, "min-h-11")}>
              Connect a vault
            </Link>
          </span>
        </Empty>
      </div>
    );
  }
  const waiting = data.asks.filter((a) => a.needs_human);
  const open = data.asks.filter((a) => !a.needs_human && !OVER.has(a.status));
  const over = data.asks.filter((a) => OVER.has(a.status));
  const trouble = vaultTrouble(data.link);
  return (
    <div data-testid="access-page" className="space-y-8">
      {waiting.length + shut.length > 0 ? (
        <section aria-label="Waiting for you" className="space-y-2.5">
          <SectionTitle count={waiting.length + shut.length} tone="warn">
            Waiting for you
          </SectionTitle>
          <VaultWaits shut={shut} inProject />
          <VaultAsks asks={waiting} inProject />
        </section>
      ) : (
        trouble && (
          <p data-testid="vault-state" className="text-sm text-muted wrap-anywhere">
            {trouble}
          </p>
        )
      )}
      <section aria-label="Open now">
        <SectionTitle count={open.length} aside={data.link.address && <ToVault address={data.link.address}>Open the vault</ToVault>}>
          Open now
        </SectionTitle>
        {open.length === 0 ? (
          <p className="text-sm text-muted">Nothing. This project has no login from the vault.</p>
        ) : (
          <Rows>
            {open.map((a) => (
              <OpenAccess key={a.id} ask={a} handle={handle} name={detail.project.name} />
            ))}
          </Rows>
        )}
      </section>
      <section aria-label="What it can ask for">
        <SectionTitle count={data.packages.length}>What it can ask for</SectionTitle>
        {data.packages.length === 0 ? (
          <p className="text-sm text-muted">{data.link.state === "locked" ? "Not known until you open the vault." : trouble ? "Not known while the vault does not answer." : "Nothing yet. Offer something at the vault, under Services."}</p>
        ) : (
          <Rows data-testid="vault-packages">
            {data.packages.map((p) => (
              <div key={p.id} className="space-y-0.5 py-3 text-sm">
                <p className="font-semibold wrap-anywhere">
                  “{p.title}” on {p.service_name}
                </p>
                <p className="text-muted">
                  {p.gives.join("; ")}, for {span(p.max_hours)} at most
                </p>
                {p.offered_by && <p className="text-xs text-muted">Offered by the co-admin {p.offered_by}, an agent</p>}
              </div>
            ))}
          </Rows>
        )}
        <p className="mt-2 text-xs text-muted">
          Its agents ask with their tools, or with <Code>aipm vault ask</Code>. Nothing is given before it is granted at the vault.
        </p>
      </section>
      {over.length > 0 && (
        <Fold summary={`Over: ${over.length}`} testId="asks-over" triggerClassName="max-md:min-h-11 text-sm">
          <Rows className="mt-2">
            {over.map((a) => (
              <div key={a.id} data-testid={`ask-${a.code}`} data-status={a.status} className="space-y-0.5 py-3 text-sm">
                <p className="wrap-anywhere">
                  <Titled title={accessTitle(a)} code={a.code} />
                </p>
                <p className="text-xs text-muted wrap-anywhere">{outcome(a)}</p>
                {a.note && <p className="wrap-anywhere whitespace-pre-wrap">“{a.note}”</p>}
              </div>
            ))}
          </Rows>
        </Fold>
      )}
    </div>
  );
}
