import { Button } from "./ui";
import { toast } from "./kit";

export async function copyText(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(`${what} copied`);
  } catch {
    // Browsers only allow it on https and on this machine.
    toast.error("Could not copy", { description: "Select the text and copy it by hand." });
  }
}

/** Whether an address means the machine it is used on, as that of a tunnel to the server does. */
export function meansThisMachine(host: string): boolean {
  return /^((.+\.)?localhost|127(\.\d+){3}|\[::1\])$/.test(host);
}

/** What to run on another machine so that it asks this server to be let in. */
export function ConnectCommand() {
  const { origin, hostname } = window.location;
  const command = `aipm connect ${origin}`;
  return (
    <div className="flex flex-wrap items-center gap-2 text-left">
      <p
        data-testid="connect-command"
        className="min-w-0 flex-1 basis-64 rounded-xl edge border-ink bg-bg px-2.5 py-2 font-mono text-[13px] break-words text-fg select-all clear:border-line"
      >
        {command}
      </p>
      <Button small className="max-md:min-h-11 max-md:px-3.5" onClick={() => void copyText(command, "Command")}>
        Copy the command
      </Button>
      {meansThisMachine(hostname) && (
        <p data-testid="connect-elsewhere" className="basis-full text-xs text-muted">
          {hostname} always means the machine it is used on. On another machine, put the address it reaches this server by in its place.
        </p>
      )}
    </div>
  );
}
