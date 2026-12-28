import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { copyText } from "../components/ConnectCommand";
import { errorMessage, unwrap } from "../api/client";
import { askConfirm, Picker } from "../components/kit";
import { TextField } from "../components/TextField";
import { Button, Empty, ErrorNote, Loading, Panel, Rows, SectionTitle } from "../components/ui";
import { fmtDateTime, span } from "../lib/time";
import { useDrivers, usePackages, useServices, vault, type Ceiling, type Driver, type Package, type Service, type PasswordState, type ServiceCheck, type Values } from "./api";
import { Choice, DriverFields, filled, HoursPicker, kindOf, Labelled, missing } from "./fields";
import { useDo, useKept, usePower } from "./Power";

const YEAR = 8760;

function Buttons({ save, onCancel, disabled }: { save: string; onCancel: () => void; disabled?: boolean }) {
  return (
    <div className="flex justify-end gap-2">
      <Button className="min-h-11" onClick={onCancel}>
        Cancel
      </Button>
      <Button type="submit" kind="primary" className="min-h-11" disabled={disabled}>
        {save}
      </Button>
    </div>
  );
}

/** What a value was half a second after it last changed. */
function useSettled(value: string) {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), 500);
    return () => clearTimeout(timer);
  }, [value]);
  return settled;
}

/** Some services take no admin login: the vault has a key of its own there, which the owner lets in first. */
function OwnKey({ driver, address }: { driver: Driver; address: string }) {
  const at = useSettled(address.trim());
  const key = useQuery({
    queryKey: ["own-key", driver.kind, at],
    queryFn: () => unwrap(vault.GET("/api/v1/drivers/{driver}/key", { params: { path: { driver: driver.kind }, query: { address: at } } })),
    enabled: at !== "",
    retry: false,
    staleTime: Infinity,
  });
  const line = at !== "" && at === address.trim() ? key.data : undefined;
  return (
    <div data-testid="own-key" className="space-y-2 rounded-xl border border-line px-3 py-3 text-sm">
      <p className="font-medium">Let the vault in</p>
      {line ? (
        <>
          <p>
            The vault signs in with a key of its own, another one for each server. Put this line into the file <span className="font-mono break-all">~/.ssh/authorized_keys</span> of the admin user on <span className="font-mono break-all">{line.address}</span>:
          </p>
          <p className="rounded-xl border border-line bg-bg px-2.5 py-2 font-mono break-all text-fg select-all">{line.let_in}</p>
          <Button className="min-h-11" onClick={() => copyText(line.let_in, "Line")}>
            Copy the line
          </Button>
        </>
      ) : key.error && at === address.trim() ? (
        <p className="text-bad">{errorMessage(key.error)}</p>
      ) : (
        <p className="text-muted">{address.trim() === "" ? "Type the address first. Then the line that lets the vault in there is shown here." : "The line for this server comes in a moment…"}</p>
      )}
    </div>
  );
}

/** Who uses a service at this moment. */
function Connected({ check }: { check: ServiceCheck }) {
  if (check.connected.length === 0) return null;
  return (
    <div className="mt-1">
      <p>Connected right now:</p>
      <ul>
        {check.connected.map((c) => (
          <li key={c.account} className="break-words">
            {c.project ?? "Nobody the vault knows"}, as <span className="font-mono break-all">{c.account}</span>, with {c.connections === 1 ? "1 connection" : `${c.connections} connections`}
          </li>
        ))}
      </ul>
    </div>
  );
}

function AddService({ drivers, onDone }: { drivers: Driver[]; onDone: () => void }) {
  const power = usePower();
  const [error, act, forget] = useKept();
  const [kind, setKind] = useState(drivers.find((d) => d.kind !== "by_hand")?.kind ?? drivers[0]?.kind ?? "");
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [login, setLogin] = useState<Values>({});
  const driver = kindOf(drivers, kind);
  if (!driver) return null;
  return (
    <Panel className="p-4">
      <form
        data-testid="add-service"
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          let added = false;
          await act(async () => {
            added = await power(() => vault.POST("/api/v1/services", { body: { name: name.trim(), driver: kind, address: address.trim(), login: filled(login) } }), { done: "The service is added" });
          });
          if (added) onDone();
        }}
      >
        <h3 className="text-base font-semibold">Add a service</h3>
        <Labelled label="Kind">
          <Picker label="Kind" testId="kind" value={kind} onChange={(k) => (setKind(k), setLogin({}), forget())} options={drivers.map((d) => ({ value: d.kind, label: d.title }))} className="min-h-11 w-full justify-between" />
        </Labelled>
        {driver.program && (
          <p data-testid="program" className="text-xs text-muted">
            Your own program <span className="font-mono break-all text-fg">{driver.program}</span> does this kind of service. It gets the admin login.
          </p>
        )}
        <TextField label="Name" hint="As you speak of it, such as: Main database" maxLength={80} value={name} onChange={(e) => setName(e.target.value)} required />
        <TextField label="Address" mono autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={driver.example} value={address} onChange={(e) => setAddress(e.target.value)} required />
        {driver.own_key && <OwnKey driver={driver} address={address} />}
        <DriverFields fields={driver.login} values={login} onChange={setLogin} testId="login" />
        {driver.login.length > 0 && !driver.own_key && <p className="text-xs text-muted">The vault tries this login before it keeps it. No agent and no page ever shows it again.</p>}
        {error && <ErrorNote>{error}</ErrorNote>}
        <Buttons save="Add the service…" onCancel={onDone} disabled={missing(driver.login, login)} />
      </form>
    </Panel>
  );
}

function CeilingForm({ service: s, driver, onDone }: { service: Service; driver: Driver; onDone: () => void }) {
  const power = usePower();
  const act = useDo();
  const [rights, setRights] = useState<Values>(s.ceiling?.rights ?? {});
  const [hours, setHours] = useState(s.ceiling?.max_hours ?? 24);
  return (
    <form
      data-testid="ceiling-form"
      className="space-y-4"
      onSubmit={async (e) => {
        e.preventDefault();
        let done = false;
        const ceiling: Ceiling = { rights: filled(rights), max_hours: hours };
        await act(async () => {
          done = await power(() => vault.PATCH("/api/v1/services/{service}", { params: { path: { service: s.id } }, body: { ceiling } }), { done: "The ceiling is set" });
        });
        if (done) onDone();
      }}
    >
      <p className="text-sm">The ceiling is the most that anybody can be given here, also by a co-admin. Only you can change it.</p>
      <DriverFields fields={driver.ceiling} values={rights} onChange={setRights} testId="ceiling" />
      <HoursPicker label="At most for" testId="ceiling-hours" value={hours} most={YEAR} onChange={setHours} />
      <Buttons save="Set the ceiling…" onCancel={onDone} />
    </form>
  );
}

function LoginForm({ service: s, driver, onDone }: { service: Service; driver: Driver; onDone: () => void }) {
  const power = usePower();
  const [error, act] = useKept();
  const [name, setName] = useState(s.name);
  const [address, setAddress] = useState(s.address);
  const [login, setLogin] = useState<Values>({});
  const typed = Object.keys(filled(login)).length > 0;
  return (
    <form
      data-testid="change-service"
      className="space-y-4"
      onSubmit={async (e) => {
        e.preventDefault();
        let done = false;
        const body = { ...(name.trim() !== s.name && { name: name.trim() }), ...(address.trim() !== s.address && { address: address.trim() }), ...(typed && { login: filled(login) }) };
        await act(async () => {
          done = await power(() => vault.PATCH("/api/v1/services/{service}", { params: { path: { service: s.id } }, body }), { done: "The service is changed" });
        });
        if (done) onDone();
      }}
    >
      <TextField label="Name" maxLength={80} value={name} onChange={(e) => setName(e.target.value)} required />
      <TextField label="Address" hint="The admin login goes to this address." mono autoComplete="off" autoCapitalize="none" spellCheck={false} value={address} onChange={(e) => setAddress(e.target.value)} required />
      {driver.own_key && <OwnKey driver={driver} address={address} />}
      {driver.login.length > 0 && (
        <>
          <p className="text-sm">Leave the login empty to keep the one that is there. A new one replaces all of it.</p>
          <DriverFields fields={typed ? driver.login : driver.login.map((f) => ({ ...f, required: false }))} values={login} onChange={setLogin} testId="new-login" />
        </>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
      <Buttons save="Change the service…" onCancel={onDone} disabled={(typed && missing(driver.login, login)) || (!typed && name.trim() === s.name && address.trim() === s.address)} />
    </form>
  );
}

const days = (n: number) => (n === 1 ? "every day" : `every ${n} days`);

/** The vault can give its own account a new password, so that nobody else knows it. */
function PasswordForm({ service: s, password, onDone }: { service: Service; password: PasswordState; onDone: () => void }) {
  const power = usePower();
  const [error, act] = useKept();
  const [now, setNow] = useState(true);
  const [every, setEvery] = useState(password.every_days);
  const choices = [...new Set([0, 7, 30, 90, 180, 365, password.every_days])].sort((a, b) => a - b);
  return (
    <form
      data-testid="password-form"
      className="space-y-4"
      onSubmit={async (e) => {
        e.preventDefault();
        let done = false;
        await act(async () => {
          done = await power(() => vault.PUT("/api/v1/services/{service}/password", { params: { path: { service: s.id } }, body: { now, every_days: every } }), {
            done: now ? "The vault has a new password there" : every > 0 ? `The vault changes its password there ${days(every)}` : "The password stays as it is",
          });
        });
        if (done) onDone();
      }}
    >
      <p className="text-sm">The vault makes a new password for its own account there, and only the vault knows it. Whatever else signs in with this account stops working.</p>
      <Choice label="Change it now" checked={now} onChange={setNow} />
      <Labelled label="And again">
        <Picker
          label="And again"
          testId="password-every"
          value={String(every)}
          onChange={(v) => setEvery(Number(v))}
          options={choices.map((n) => ({ value: String(n), label: n === 0 ? "Never by itself" : `E${days(n).slice(1)}` }))}
          className="min-h-11 w-full justify-between"
        />
      </Labelled>
      {!now && every > 0 && every !== password.every_days && <p className="text-sm text-muted">The first time in {every === 1 ? "a day" : `${every} days`}.</p>}
      {error && <ErrorNote>{error}</ErrorNote>}
      <Buttons save={now ? "Change the password…" : "Keep it like this…"} onCancel={onDone} disabled={!now && every === password.every_days} />
    </form>
  );
}

/** Who knows the password of the vault's account, and what is to become of it. */
function PasswordLine({ password: p }: { password: PasswordState }) {
  return (
    <div data-testid="password" className="mt-2 text-xs text-muted">
      <p>
        {p.changed_at ? `Its admin password is known only to the vault, since ${fmtDateTime(p.changed_at)}` : "Its admin password is the one that was typed in"}
        {p.every_days > 0 && `. The vault changes it ${days(p.every_days)}${p.next_at && Date.parse(p.next_at) > Date.now() ? `, next on ${fmtDateTime(p.next_at)}` : ""}`}.
      </p>
      {p.problem && <p className="mt-1 text-sm break-words text-bad">It could not be changed: {p.problem}. The vault tries again.</p>}
    </div>
  );
}

function PackageForm({ service: s, driver, pack, onDone }: { service: Service; driver: Driver; pack?: Package; onDone: () => void }) {
  const power = usePower();
  const act = useDo();
  const most = s.ceiling?.max_hours ?? YEAR;
  const [title, setTitle] = useState(pack?.title ?? "");
  const [rights, setRights] = useState<Values>(pack?.rights ?? {});
  const [hours, setHours] = useState(Math.min(pack?.max_hours ?? 24, most));
  return (
    <form
      data-testid="package-form"
      className="space-y-4 py-3"
      onSubmit={async (e) => {
        e.preventDefault();
        let done = false;
        const body = { service_id: s.id, title: title.trim(), rights: filled(rights), max_hours: hours };
        await act(async () => {
          done = await power(() => (pack ? vault.PUT("/api/v1/packages/{package}", { params: { path: { package: pack.id } }, body }) : vault.POST("/api/v1/packages", { body })), {
            done: pack ? "The package is changed" : "The package is offered",
          });
        });
        if (done) onDone();
      }}
    >
      <TextField label="Title" hint="What a project asks for, such as: Read the orders" maxLength={80} value={title} onChange={(e) => setTitle(e.target.value)} required />
      <DriverFields fields={driver.rights} values={rights} onChange={setRights} testId="rights" />
      <HoursPicker label="At most for" testId="package-hours" value={hours} most={most} onChange={setHours} />
      <Buttons save={pack ? "Change the package…" : "Offer it…"} onCancel={onDone} disabled={missing(driver.rights, rights)} />
    </form>
  );
}

function PackageRow({ pack: p, service, driver }: { pack: Package; service: Service; driver?: Driver }) {
  const act = useDo();
  const [changing, setChanging] = useState(false);
  if (changing && driver) return <PackageForm service={service} driver={driver} pack={p} onDone={() => setChanging(false)} />;
  return (
    <div data-testid="package" className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5">
      <div className="min-w-0 flex-1 basis-56">
        <p className="font-medium break-words">{p.title}</p>
        <p className="text-xs text-muted">
          {p.gives.join("; ")}, for {span(p.max_hours)} at most{p.created_by !== "owner" && `. Written by ${p.created_by}`}
        </p>
      </div>
      <div className="flex">
        <Button kind="ghost" className="min-h-11" aria-label={`Change ${p.title}`} onClick={() => setChanging(true)}>
          Change
        </Button>
        <Button
          kind="remove"
          className="min-h-11"
          aria-label={`Remove ${p.title}`}
          onClick={async () => {
            if (await askConfirm({ title: `No longer offer “${p.title}”?`, description: "Projects can no longer ask for it. Accesses that are open stay until their time is up.", confirmLabel: "Remove it", danger: true }))
              await act(() => unwrap(vault.DELETE("/api/v1/packages/{package}", { params: { path: { package: p.id } } })), "Removed");
          }}
        >
          Remove
        </Button>
      </div>
    </div>
  );
}

/** Removes a service. Where the vault cannot remove what it made there, the owner is asked whether to let it go. */
async function remove(service: string) {
  const ask = (leave: boolean) => vault.DELETE("/api/v1/services/{service}", { params: { path: { service }, query: leave ? { leave_accounts: true } : {} } });
  const answer = await ask(false);
  return (answer.error as { error?: { code?: string } } | undefined)?.error?.code === "accounts_left" ? ask(true) : answer;
}

function ServiceCard({ service: s, packages, driver }: { service: Service; packages: Package[]; driver?: Driver }) {
  const power = usePower();
  const act = useDo();
  const [form, setForm] = useState<"ceiling" | "login" | "password" | "package" | null>(null);
  const [check, setCheck] = useState<ServiceCheck | null>(null);
  const close = () => setForm(null);
  return (
    <Panel data-testid="service" className={s.ceiling ? "p-4" : "card-warn p-4"}>
      <div className="flex flex-wrap items-baseline gap-x-2">
        <h3 className="text-base font-semibold break-words">{s.name}</h3>
        <p className="text-xs break-all text-muted">
          {driver?.title ?? s.driver}, <span className="font-mono">{s.address}</span>
        </p>
      </div>
      {s.ceiling ? (
        <div className="mt-2 text-sm">
          <p className="text-xs text-muted">Ceiling: the most that anybody can be given here</p>
          {s.allows.map((line) => (
            <p key={line}>{line}</p>
          ))}
        </div>
      ) : (
        <p className="mt-2 text-sm">
          <strong>No ceiling yet.</strong> {s.created_by !== "owner" && `${s.created_by} added this service. `}Nothing can be offered here before you say what the most is.
        </p>
      )}
      {s.password && <PasswordLine password={s.password} />}
      {form === "ceiling" && driver && (
        <div className="mt-3 border-t border-line pt-3">
          <CeilingForm service={s} driver={driver} onDone={close} />
        </div>
      )}
      {form === "login" && driver && (
        <div className="mt-3 border-t border-line pt-3">
          <LoginForm service={s} driver={driver} onDone={close} />
        </div>
      )}
      {form === "password" && s.password && (
        <div className="mt-3 border-t border-line pt-3">
          <PasswordForm service={s} password={s.password} onDone={close} />
        </div>
      )}
      {packages.length > 0 && (
        <Rows className="mt-3">
          {packages.map((p) => (
            <PackageRow key={p.id} pack={p} service={s} driver={driver} />
          ))}
        </Rows>
      )}
      {form === "package" && driver && <PackageForm service={s} driver={driver} onDone={close} />}
      {check && (
        <div role="status" data-testid="check" className={`mt-3 rounded-xl px-3 py-2 text-sm ${check.ok ? "bg-ok-soft text-ok" : "bg-bad-soft text-bad"}`}>
          {check.message}
          {check.leftovers.length > 0 && ` These accounts look like the vault's but it does not know them: ${check.leftovers.join(", ")}.`}
          <Connected check={check} />
        </div>
      )}
      {form === null && (
        <div className="mt-3 flex flex-wrap gap-2">
          {s.ceiling ? (
            <Button className="min-h-11" onClick={() => setForm("package")}>
              Offer a package
            </Button>
          ) : null}
          <Button kind={s.ceiling ? "ghost" : "primary"} className="min-h-11" onClick={() => setForm("ceiling")}>
            {s.ceiling ? "Change the ceiling" : "Set the ceiling"}
          </Button>
          <Button kind="ghost" className="min-h-11" onClick={() => setForm("login")}>
            Change login
          </Button>
          {s.password && (
            <Button kind="ghost" className="min-h-11" onClick={() => setForm("password")}>
              New password
            </Button>
          )}
          {s.driver !== "by_hand" && (
            <Button kind="ghost" className="min-h-11" pendingAnnouncement="Trying the login" onClick={() => act(async () => setCheck(await unwrap(vault.POST("/api/v1/services/{service}/check", { params: { path: { service: s.id } } }))))}>
              Try the login
            </Button>
          )}
          <Button kind="remove" className="min-h-11" onClick={() => act(() => power(() => remove(s.id), { done: "The service is removed" }))}>
            Remove…
          </Button>
        </div>
      )}
    </Panel>
  );
}

export function Services() {
  const services = useServices();
  const packages = usePackages();
  const drivers = useDrivers();
  const [adding, setAdding] = useState(false);
  const error = services.error ?? packages.error ?? drivers.error;
  if (error && !(services.data && packages.data && drivers.data)) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  if (!services.data || !packages.data || !drivers.data) return <Loading />;
  // What needs the owner first.
  const list = [...services.data].sort((a, b) => Number(!!a.ceiling) - Number(!!b.ceiling) || a.name.localeCompare(b.name));
  return (
    <section>
      <SectionTitle
        count={list.length}
        aside={
          !adding && (
            <Button kind={list.length === 0 ? "primary" : "default"} className="min-h-11" onClick={() => setAdding(true)}>
              Add a service
            </Button>
          )
        }
      >
        Databases and servers
      </SectionTitle>
      <div className="space-y-4">
        {adding && <AddService drivers={drivers.data} onDone={() => setAdding(false)} />}
        {list.map((s) => (
          <ServiceCard key={s.id} service={s} packages={packages.data.filter((p) => p.service_id === s.id)} driver={kindOf(drivers.data, s.driver)} />
        ))}
        {list.length === 0 && !adding && (
          <Empty title="No service yet">Add a database or a server, set the most that may be given there, and offer packages that projects can ask for.</Empty>
        )}
      </div>
    </section>
  );
}
