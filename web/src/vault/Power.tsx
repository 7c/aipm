import { createContext, useContext, useRef, useState, type ReactNode } from "react";
import { AlertDialog, AlertDialogBackdrop, AlertDialogContent, AlertDialogDescription, AlertDialogTitle } from "@ui-sdk/react/alert-dialog";
import { errorMessage, unwrap } from "../api/client";
import { copyText } from "../components/ConnectCommand";
import { toast } from "../components/kit";
import { Button, ErrorNote } from "../components/ui";
import { useRefresh, vault, type Confirmation, type Done } from "./api";
import { sign } from "./passkey";

interface Answer {
  data?: Done;
  error?: unknown;
  response: Response;
}
type Call = () => Promise<Answer>;

/** What a call is to say when it has worked, and what a key that comes with it is for. */
interface Words {
  done: string;
  keyFor?: string;
  /** The command that wants the key. */
  run?: string;
}

const Power = createContext<(call: Call, words: Words) => Promise<boolean>>(async () => false);

/**
 * Does something that hands out power. The vault answers with what it is about to do, the owner
 * reads it and confirms with a passkey, and only then it happens. Resolves to whether it did.
 */
export const usePower = () => useContext(Power);

interface Open {
  call: Call;
  words: Words;
  ask: Confirmation;
  settle: (done: boolean) => void;
}

export function PowerHost({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState<Open | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [key, setKey] = useState<{ text: string; what: string; run?: string } | null>(null);
  const refresh = useRefresh();
  // What is shown while the dialog closes.
  const last = useRef<Confirmation | null>(null);
  if (open) last.current = open.ask;
  const shown = open?.ask ?? last.current;

  const run = async (call: Call, words: Words): Promise<boolean> => {
    const answer = await call();
    if (answer.response.status === 428) {
      setError(null);
      return new Promise((settle) => setOpen({ call, words, ask: answer.error as Confirmation, settle }));
    }
    await unwrap(Promise.resolve(answer)); // throws what went wrong
    toast.success(words.done);
    void refresh();
    return true;
  };

  const close = (done: boolean) => {
    open?.settle(done);
    setOpen(null);
  };

  const confirm = async () => {
    if (!open) return;
    setError(null);
    let answer;
    try {
      answer = await sign(open.ask.challenge);
    } catch (err) {
      setError(errorMessage(err)); // nothing was sent, so the same question can be answered again
      return;
    }
    try {
      const done = await unwrap(vault.POST("/api/v1/confirmations/{confirmation}", { params: { path: { confirmation: open.ask.id } }, body: answer }));
      if (done.key) setKey({ text: done.key, what: open.words.keyFor ?? "", run: open.words.run });
      else toast.success(open.words.done);
      close(true);
    } catch (err) {
      setError(errorMessage(err));
      // Each question is answered once. The vault is asked again, and what it says now is shown.
      const again = await open.call().catch(() => null);
      if (again?.response.status === 428) setOpen({ ...open, ask: again.error as Confirmation });
    } finally {
      void refresh();
    }
  };

  return (
    <Power.Provider value={run}>
      {children}
      <AlertDialog open={open !== null} onOpenChange={(next) => !next && close(false)}>
        <AlertDialogBackdrop className="backdrop" />
        <AlertDialogContent data-testid="confirm-power" className="popup popup-center w-[min(30rem,calc(100vw-1.5rem))] p-4">
          <AlertDialogTitle className="text-lg leading-snug font-semibold break-words">{shown?.summary}</AlertDialogTitle>
          <AlertDialogDescription className="sr-only">The vault does exactly this when you confirm it with a passkey.</AlertDialogDescription>
          {shown && shown.details.length > 0 && (
            <dl className="mt-3 space-y-2.5 text-sm">
              {shown.details.map((d) => (
                <div key={d.label} data-testid={d.said_by_agent ? "agent-words" : undefined}>
                  <dt className="text-xs text-muted">{d.said_by_agent ? `${d.label} (not checked by the vault)` : d.label}</dt>
                  <dd className={d.said_by_agent ? "mt-0.5 rounded-lg bg-neutral-fill px-2.5 py-1.5 break-words italic" : "break-words"}>{d.text}</dd>
                </div>
              ))}
            </dl>
          )}
          {error && (
            <div className="mt-3">
              <ErrorNote>{error}</ErrorNote>
            </div>
          )}
          <div className="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
            <Button className="min-h-11" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button kind="primary" className="min-h-11" pendingAnnouncement="Waiting for the passkey" onClick={confirm}>
              Confirm with a passkey
            </Button>
          </div>
        </AlertDialogContent>
      </AlertDialog>
      {key && (
        // No click beside it closes this: the key cannot be shown again.
        <AlertDialog open onOpenChange={(_, details) => details.cancel()}>
          <AlertDialogBackdrop className="backdrop" />
          <AlertDialogContent data-testid="new-key" className="popup popup-center w-[min(30rem,calc(100vw-1.5rem))] p-4">
            <AlertDialogTitle className="text-lg leading-snug font-semibold">Keep this key now</AlertDialogTitle>
            <AlertDialogDescription className="mt-1 text-sm text-muted">The vault shows it this once and keeps only a fingerprint of it. {key.what}</AlertDialogDescription>
            {key.run && (
              <p data-testid="key-command" className="mt-3 font-mono text-sm break-words text-fg select-all">
                {key.run}
              </p>
            )}
            <p className="mt-3 rounded-xl border border-line bg-bg px-2.5 py-2 font-mono text-sm break-all text-fg select-all">{key.text}</p>
            <div className="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
              <Button className="min-h-11" onClick={() => setKey(null)}>
                I have it
              </Button>
              <Button kind="primary" className="min-h-11" onClick={() => copyText(key.text, "Key")}>
                Copy the key
              </Button>
            </div>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </Power.Provider>
  );
}

/** Calls something and keeps what went wrong, for a form that has to show it for longer than a toast does. */
export function useKept(): [string | null, (call: () => Promise<unknown>) => Promise<void>, () => void] {
  const refresh = useRefresh();
  const [error, setError] = useState<string | null>(null);
  const run = async (call: () => Promise<unknown>) => {
    setError(null);
    try {
      await call();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      void refresh();
    }
  };
  return [error, run, () => setError(null)];
}

/** Calls something, shows what went wrong as a toast, and refreshes the page. */
export function useDo() {
  const refresh = useRefresh();
  return async (call: () => Promise<unknown>, done?: string): Promise<boolean> => {
    try {
      await call();
      if (done) toast.success(done);
      return true;
    } catch (err) {
      toast.error("That did not work", { description: errorMessage(err) });
      return false;
    } finally {
      void refresh();
    }
  };
}
