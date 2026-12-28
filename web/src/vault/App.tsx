import { useEffect } from "react";
import { NavLink, Route, Routes } from "react-router-dom";
import { errorMessage, unwrap } from "../api/client";
import { ConfirmHost } from "../components/kit";
import { Button, Loading, Pill } from "../components/ui";
import { cx } from "../lib/cx";
import { Accesses } from "./Accesses";
import { useMe, useOpenAccesses, useVaultState, useWaiting, vault, type Me } from "./api";
import { Door, FirstPasskey, Locked, Unsaved } from "./Door";
import { Keys } from "./Keys";
import { Log } from "./Log";
import { PowerHost, useDo } from "./Power";
import { Services } from "./Services";

const PAGES = [
  { to: "/", label: "Access" },
  { to: "/services", label: "Services" },
  { to: "/keys", label: "Keys" },
  { to: "/log", label: "Log" },
];

/** The vault's page: a door, and behind it four short pages of which the first one is what the owner comes for. */
export function VaultApp() {
  const state = useVaultState();
  const me = useMe();
  if (state.isError && !state.data)
    return (
      <main className="mx-auto max-w-md px-4 py-16 text-center">
        <h1 className="text-xl font-semibold">The vault does not answer</h1>
        <p role="alert" className="mt-2 text-sm text-muted">
          {errorMessage(state.error)} This page tries again by itself.
        </p>
      </main>
    );
  if (!state.data || !me.data) return <Loading />;
  if (me.data.role !== "owner") return <Door state={state.data} />;
  if (!state.data.passkeys) return <FirstPasskey />;
  return (
    <PowerHost>
      <Inside locked={state.data.state === "locked"} knows={state.data.opened} me={me.data} lost={state.isError} />
      <ConfirmHost />
    </PowerHost>
  );
}

/** knows is false until the vault is opened for the first time after its start: then only its door is there. */
function Inside({ locked, knows, me, lost }: { locked: boolean; knows: boolean; me: Me; lost: boolean }) {
  const waiting = useWaiting(knows);
  const open = useOpenAccesses(knows);
  const act = useDo();
  const needed = (waiting.data?.length ?? 0) + (open.data ?? []).filter((a) => a.needs_owner).length + (locked ? 1 : 0);
  useEffect(() => {
    document.title = needed > 0 ? `(${needed}) AIPM Vault` : "AIPM Vault";
  }, [needed]);
  const link = ({ isActive }: { isActive: boolean }) =>
    cx(
      "relative inline-flex min-h-11 flex-1 items-center justify-center gap-1.5 px-2 text-sm whitespace-nowrap md:flex-none md:px-3",
      isActive ? "font-semibold text-fg after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:bg-accent md:after:inset-x-3" : "text-muted hover:text-fg",
    );
  return (
    // Room below the last button: a notice lies at the bottom of the screen, and the page scrolls free of it.
    <div className="mx-auto w-full max-w-3xl px-4 pb-28">
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1 pt-4">
        <h1 className="text-xl font-bold tracking-tight">AIPM Vault</h1>
        <Pill tone={locked ? "warn" : "ok"} data-testid="vault-state">
          {locked ? "Locked" : "Open"}
        </Pill>
        {lost && (
          <span role="status" className="text-xs text-muted">
            Reconnecting…
          </span>
        )}
        <div className="ml-auto flex">
          {!locked && (
            <Button kind="ghost" className="min-h-11" onClick={() => act(() => unwrap(vault.POST("/api/v1/lock")))}>
              Lock
            </Button>
          )}
          <Button kind="ghost" className="min-h-11" onClick={() => act(() => unwrap(vault.DELETE("/api/v1/signin")))}>
            Sign out
          </Button>
        </div>
      </header>
      {knows && (
        <nav aria-label="Pages" className="sticky top-0 z-10 -mx-4 mb-5 flex border-b border-line bg-bg px-1 md:px-1">
          {PAGES.map((p) => (
            <NavLink key={p.to} to={p.to} end={p.to === "/"} className={link}>
              {p.label}
              {p.to === "/" && needed > 0 && <span className="rounded-full bg-warn-fill px-1.5 text-xs leading-5 font-semibold text-onfill tabular-nums">{needed}</span>}
            </NavLink>
          ))}
        </nav>
      )}
      <main className={cx("space-y-8", !knows && "pt-5")}>
        {locked && <Locked lastWritten={knows ? undefined : (me.saved_at ?? "")} />}
        {me.problem && <Unsaved why={me.problem} />}
        {knows && (
          <Routes>
            <Route path="/" element={<Accesses />} />
            <Route path="/services" element={<Services />} />
            <Route path="/keys" element={<Keys />} />
            <Route path="/log" element={<Log />} />
            <Route path="*" element={<Accesses />} />
          </Routes>
        )}
      </main>
    </div>
  );
}
