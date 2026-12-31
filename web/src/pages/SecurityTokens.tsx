import { useState } from "react";
import { Link } from "react-router-dom";
import { errorMessage } from "../api/client";
import { useSecurityTokenActions, useSecurityTokens } from "../api/queries";
import { askConfirm, Picker, toast } from "../components/kit";
import { Button, Empty, ErrorNote, Loading, Pill } from "../components/ui";
import { copyToClipboard } from "../lib/clipboard";
import { cx } from "../lib/cx";
import { addressesOf, endOf, ENDS, masked, scopeWords, STATE, type Token } from "../lib/securityTokens";
import { Ago } from "../lib/time";

// On a phone 16 px, or iOS zooms into the page when the field gets the focus.
const FIELD = "w-full rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:min-h-11 max-md:text-[1rem]";
const SMALL = "max-md:min-h-11 max-md:px-3.5";
const KEEP = "keep";

type Actions = ReturnType<typeof useSecurityTokenActions>;

interface Draft {
  name: string;
  read: boolean;
  write: boolean;
  end: string;
  addresses: string;
}

/** The fields of a token: its name, what it may do, when it ends and where it works from. */
function Fields({ draft, set, ends, idPrefix }: { draft: Draft; set: (next: Partial<Draft>) => void; ends: { value: string; label: string }[]; idPrefix: string }) {
  return (
    <div className="grid gap-3 md:grid-cols-2">
      <label className="block space-y-1 text-sm md:col-span-2">
        <span className="font-medium">Name</span>
        <input
          value={draft.name}
          onChange={(e) => set({ name: e.target.value })}
          maxLength={80}
          placeholder="What it is for, or who gets it"
          data-testid={`${idPrefix}-name`}
          className={FIELD}
        />
      </label>
      <fieldset className="space-y-1 text-sm">
        <legend className="font-medium">What it may do</legend>
        <label className="flex items-start gap-2 max-md:min-h-11 max-md:items-center">
          <input type="checkbox" checked={draft.read} onChange={(e) => set({ read: e.target.checked })} data-testid={`${idPrefix}-read`} className="mt-1 size-4 max-md:mt-0" />
          <span>
            Read <span className="text-muted">the findings, and what was asked and answered about them</span>
          </span>
        </label>
        <label className="flex items-start gap-2 max-md:min-h-11 max-md:items-center">
          <input type="checkbox" checked={draft.write} onChange={(e) => set({ write: e.target.checked })} data-testid={`${idPrefix}-write`} className="mt-1 size-4 max-md:mt-0" />
          <span>
            Write <span className="text-muted">report findings, change, tag and remove them, and write on them what it found out</span>
          </span>
        </label>
      </fieldset>
      <div className="space-y-3 text-sm">
        <div className="space-y-1">
          <span className="block font-medium">How long</span>
          <Picker label="When the token ends" testId={`${idPrefix}-end`} value={draft.end} onChange={(end) => set({ end })} options={ends} />
        </div>
        <label className="block space-y-1">
          <span className="font-medium">From which addresses</span>
          <input
            value={draft.addresses}
            onChange={(e) => set({ addresses: e.target.value })}
            placeholder="Any, or 203.0.113.7, 203.0.113.0/24"
            aria-describedby={`${idPrefix}-addresses-help`}
            spellCheck={false}
            autoCapitalize="none"
            autoCorrect="off"
            data-testid={`${idPrefix}-addresses`}
            className={cx(FIELD, "font-mono")}
          />
          <span id={`${idPrefix}-addresses-help`} className="block text-xs text-muted">
            Empty: from anywhere. Else IP addresses or ranges, with commas between them.
          </span>
        </label>
      </div>
    </div>
  );
}

const scopesOf = (d: Draft) => [...(d.read ? (["read"] as const) : []), ...(d.write ? (["write"] as const) : [])];

/** A new token. It is made at once, and shown with the others, where its value can be copied. */
function NewToken({ actions, onMade }: { actions: Actions; onMade: (id: string) => void }) {
  const empty: Draft = { name: "", read: true, write: false, end: "never", addresses: "" };
  const [draft, setDraft] = useState(empty);
  const ready = draft.name.trim() !== "" && (draft.read || draft.write) && !actions.create.isPending;
  const make = () => {
    if (!ready) return;
    const end = endOf(draft.end);
    const addresses = addressesOf(draft.addresses);
    actions.create.mutate(
      { name: draft.name.trim(), scopes: scopesOf(draft), ...(end ? { expires_at: end } : {}), ...(addresses.length > 0 ? { addresses } : {}) },
      {
        onSuccess: (made) => {
          setDraft(empty);
          onMade(made.id);
        },
      },
    );
  };
  return (
    <form
      data-testid="token-new"
      aria-label="A new token for the Security list"
      className="card space-y-3 rounded-2xl bg-panel p-4"
      onSubmit={(e) => {
        e.preventDefault();
        make();
      }}
    >
      <h2 className="text-lg leading-none font-semibold">A new token</h2>
      <Fields draft={draft} set={(next) => setDraft({ ...draft, ...next })} ends={ENDS} idPrefix="token-new" />
      {!(draft.read || draft.write) && <p className="text-sm text-muted">A token needs something it may do: read, write or both.</p>}
      {actions.create.isError && <ErrorNote>{errorMessage(actions.create.error)}</ErrorNote>}
      <Button kind="primary" type="submit" data-testid="token-new-make" className="max-md:min-h-11" disabled={!ready}>
        Make token
      </Button>
    </form>
  );
}

/** Changing a token: all of it but its value, which stays. */
function Change({ token, actions, onClose }: { token: Token; actions: Actions; onClose: () => void }) {
  const [draft, setDraft] = useState<Draft>({ name: token.name, read: token.scopes.includes("read"), write: token.scopes.includes("write"), end: KEEP, addresses: token.addresses.join(", ") });
  const ends = [{ value: KEEP, label: token.expires_at ? "As it is" : "As it is: no end" }, ...ENDS.filter((e) => token.expires_at || e.value !== "never")];
  const ready = draft.name.trim() !== "" && (draft.read || draft.write) && !actions.change.isPending;
  const save = () => {
    if (!ready) return;
    const end = draft.end === KEEP ? {} : draft.end === "never" ? { no_end: true } : { expires_at: endOf(draft.end)! };
    actions.change.mutate({ id: token.id, name: draft.name.trim(), scopes: scopesOf(draft), addresses: addressesOf(draft.addresses), ...end }, { onSuccess: onClose });
  };
  return (
    <form
      data-testid="token-change"
      aria-label={`Change the token ${token.name}`}
      className="space-y-3 pt-2"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <Fields draft={draft} set={(next) => setDraft({ ...draft, ...next })} ends={ends} idPrefix="token-change" />
      {actions.change.isError && <ErrorNote>{errorMessage(actions.change.error)}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        <Button small kind="primary" type="submit" data-testid="token-change-save" className={SMALL} disabled={!ready}>
          Save
        </Button>
        <Button small kind="ghost" className={SMALL} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function TokenRow({ token, actions, fresh }: { token: Token; actions: Actions; /** Made just now: its value is shown, for it is what the human came for. */ fresh: boolean }) {
  const [shown, setShown] = useState(fresh);
  const [changing, setChanging] = useState(false);
  const state = STATE[token.state];
  const copy = async (text: string, done: string, about: string) => {
    if (await copyToClipboard(text)) toast.success(done, { description: about });
    else toast.error("Could not copy", { description: "The browser refused the clipboard. Show the token and copy it by hand." });
  };
  const remove = async () => {
    if (!(await askConfirm({ title: `Remove the token ${token.name}?`, description: "It stops working at once, and whoever holds it is refused. What it wrote on findings stays.", confirmLabel: "Remove" }))) return;
    actions.remove.mutate(token.id, { onError: (err) => toast.error("The token was not removed", { description: errorMessage(err) }) });
  };
  const failed = (what: string) => (err: unknown) => toast.error(what, { description: errorMessage(err) });
  return (
    <li data-testid="token-row" data-state={token.state} data-name={token.name} className="space-y-1.5 py-3">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className={cx("min-w-0 text-sm font-medium break-words", token.state !== "usable" && "text-muted")} data-testid="token-name">
          {token.name}
        </span>
        <Pill tone={state.tone} data-testid="token-state">
          {state.label}
        </Pill>
        <span className="text-xs text-muted" data-testid="token-scopes">
          {scopeWords(token)}
        </span>
      </div>
      <p className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-muted" data-testid="token-about">
        <span>
          {token.expires_at ? (
            <>
              {token.state === "ended" ? "ended" : "ends"} <Ago iso={token.expires_at} />
            </>
          ) : (
            "no end"
          )}
        </span>
        <span className="break-all">{token.addresses.length > 0 ? `only from ${token.addresses.join(", ")}` : "from any address"}</span>
        <span>
          {token.last_used_at ? (
            <>
              used {token.uses} {token.uses === 1 ? "time" : "times"}, last <Ago iso={token.last_used_at} />
              {token.last_used_from && ` from ${token.last_used_from}`}
            </>
          ) : (
            "not used yet"
          )}
        </span>
        <span>
          made <Ago iso={token.created_at} />
        </span>
      </p>
      {/* The value: hidden until asked for, so that it is not read over a shoulder. */}
      <p className="font-mono text-[0.92em] break-all" data-testid="token-value" data-shown={shown ? "true" : "false"}>
        {shown ? token.token : masked(token.token)}
      </p>
      {changing ? (
        <Change token={token} actions={actions} onClose={() => setChanging(false)} />
      ) : (
        <div className="-ml-3 flex flex-wrap">
          <Button
            small
            kind="ghost"
            data-testid="token-copy-prompt"
            className={SMALL}
            title="What to hand to the agent that gets this token: the board's address, the token, where the API is described, what it may do and the rules"
            onClick={() => void copy(token.prompt, "Prompt copied", "It has the token in it: hand it to the agent that checks findings, and to nobody else.")}
          >
            Copy prompt
          </Button>
          <Button small kind="ghost" data-testid="token-copy" className={SMALL} onClick={() => void copy(token.token, "Token copied", `The value of ${token.name}.`)}>
            Copy token
          </Button>
          <Button small kind="ghost" data-testid="token-show" className={SMALL} aria-pressed={shown} onClick={() => setShown(!shown)}>
            {shown ? "Hide" : "Show"}
          </Button>
          <Button
            small
            kind="ghost"
            data-testid="token-switch"
            className={SMALL}
            disabled={actions.change.isPending}
            onClick={() => actions.change.mutate({ id: token.id, enabled: !token.enabled }, { onError: failed("The token was not switched") })}
          >
            {token.enabled ? "Switch off" : "Switch on"}
          </Button>
          <Button small kind="ghost" data-testid="token-edit" className={SMALL} onClick={() => setChanging(true)}>
            Change
          </Button>
          <Button small kind="ghost" data-testid="token-remove" className={SMALL} disabled={actions.remove.isPending} onClick={() => void remove()}>
            Remove
          </Button>
        </div>
      )}
    </li>
  );
}

/**
 * The tokens for the Security list. The list is the human's, and no agent of a project reads it.
 * An agent that checks findings is handed a token for that: it reaches the list as its scopes
 * allow and nothing else on the board. The human makes a token here, sees it again, and copies
 * what its holder needs.
 *
 * Nothing here waits on the human: no amber.
 */
export function SecurityTokens() {
  const { data, isPending, isError, error } = useSecurityTokens();
  const actions = useSecurityTokenActions();
  const [fresh, setFresh] = useState("");
  return (
    <div className="mx-auto max-w-4xl space-y-5" data-testid="security-tokens-page">
      <header className="space-y-1.5">
        <Link to="/security" data-testid="security-tokens-back" className="inline-flex items-center text-sm text-muted hover:text-fg hover:underline max-md:min-h-11">
          ‹ Security
        </Link>
        <h1 className="text-2xl font-bold">Tokens for the Security list</h1>
        <p className="max-w-prose text-sm text-muted">
          For agents that check findings. A token reaches the Security list and nothing else on the board. With read it gets the findings and what was asked and answered about them, never
          your notes, and not which project met a finding. With write it reports findings, changes them and how they stand, tags them, removes them and writes on them, all under its name.
          What it changes waits for you, and what it removes you can put back.
        </p>
      </header>
      <NewToken actions={actions} onMade={setFresh} />
      {isPending ? (
        <Loading />
      ) : isError ? (
        <ErrorNote>{errorMessage(error)}</ErrorNote>
      ) : data.length === 0 ? (
        <div data-testid="tokens-empty">
          <Empty title="No token yet">Make one above, then copy its prompt and hand it to the agent that checks findings.</Empty>
        </div>
      ) : (
        <section aria-label="The tokens" data-testid="tokens-list">
          <h2 className="mb-1.5 flex items-baseline gap-2 text-lg leading-none font-semibold">
            Tokens <span className="text-xs font-normal text-muted tabular-nums">{data.length}</span>
          </h2>
          <ul className="divide-y divide-line border-y border-line">
            {data.map((t) => (
              <TokenRow key={t.id} token={t} actions={actions} fresh={t.id === fresh} />
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
