import { useState } from "react";
import { errorMessage, unwrap } from "../api/client";
import { askConfirm } from "../components/kit";
import { TextField } from "../components/TextField";
import { Tick } from "../components/Tick";
import { Button, ErrorNote, Loading, Panel, Rows, SectionTitle } from "../components/ui";
import { Ago } from "../lib/time";
import { useClients, useCoadmins, usePasskeys, useServices, vault, type ClientInfo, type Coadmin, type CoadminWrite, type Service } from "./api";
import { HoursPicker } from "./fields";
import { make, thisDevice } from "./passkey";
import { useDo, usePower } from "./Power";

/** A checkbox with its words beside it, all of which can be pressed. */
function Choice({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (on: boolean) => void }) {
  return (
    <label className="-ml-2 flex min-h-11 cursor-pointer items-start gap-1 text-sm">
      <Tick label={label} checked={checked} onChange={onChange} />
      <span className="pt-3">
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
    </label>
  );
}

const list = (text: string) => [...new Set(text.split(/[\s,]+/).filter(Boolean))];

/** Everything there is, also what comes later, or some of it. */
function Which({ all, each, hint, there, chosen, onChange }: { all: string; each: string; hint: string; there: { id: string; name: string }[]; chosen: string[]; onChange: (ids: string[]) => void }) {
  const every = chosen.includes("*");
  return (
    <div>
      <Choice label={all} hint={hint} checked={every} onChange={(on) => onChange(on ? ["*"] : [])} />
      {!every && there.map((one) => <Choice key={one.id} label={`${each} ${one.name}`} checked={chosen.includes(one.id)} onChange={(on) => onChange(on ? [...chosen, one.id] : chosen.filter((id) => id !== one.id))} />)}
    </div>
  );
}

/** What was chosen before, without what is not there any more. */
const still = (chosen: string[] | undefined, there: { id: string }[]) => chosen?.filter((id) => id === "*" || there.some((one) => one.id === id));

function CoadminForm({ coadmin, services, clients, onDone }: { coadmin?: Coadmin; services: Service[]; clients: ClientInfo[]; onDone: () => void }) {
  const power = usePower();
  const act = useDo();
  const was = coadmin?.rights;
  const [name, setName] = useState(coadmin?.name ?? "");
  const [offer, setOffer] = useState(was?.offer ?? false);
  const [adds, setAdds] = useState(was?.add_services ?? false);
  const [grants, setGrants] = useState(!!was?.grant);
  const [projects, setProjects] = useState(was?.grant && !was.grant.projects.includes("*") ? was.grant.projects.join(", ") : "");
  const [where, setWhere] = useState(still(was?.grant?.services, services) ?? ["*"]);
  // A handle names a project only within one AIPM server. With one server there is nothing to choose, and it stays with that one.
  const [from, setFrom] = useState(still(was?.grant?.clients, clients) ?? (clients.length === 1 ? [clients[0]!.id] : ["*"]));
  const [hours, setHours] = useState(was?.grant?.max_hours ?? 8);
  const [perDay, setPerDay] = useState(String(was?.grant?.per_day ?? 10));
  return (
    <Panel className="p-4">
      <form
        data-testid="coadmin-form"
        className="space-y-3"
        onSubmit={async (e) => {
          e.preventDefault();
          const named = list(projects);
          const body: CoadminWrite = {
            name: name.trim(),
            rights: { offer, add_services: adds, ...(grants && { grant: { clients: from, projects: named.length > 0 ? named : ["*"], services: where, max_hours: hours, per_day: Number(perDay) } }) },
          };
          let done = false;
          await act(async () => {
            done = await power(() => (coadmin ? vault.PUT("/api/v1/coadmins/{coadmin}", { params: { path: { coadmin: coadmin.id } }, body }) : vault.POST("/api/v1/coadmins", { body })), {
              done: "Its rights are changed",
              keyFor: `“${body.name}” runs this on its machine and gives the key when it is asked for. Then it reads what the job is: aipm vault admin guide.`,
              run: `aipm vault admin connect ${window.location.origin}`,
            });
          });
          if (done) onDone();
        }}
      >
        <h3 className="text-base font-semibold">{coadmin ? `What ${coadmin.name} may do` : "Let in a co-admin"}</h3>
        <TextField label="Name" hint="Shown beside everything it does." maxLength={60} value={name} onChange={(e) => setName(e.target.value)} required />
        <div>
          <Choice label="Offer packages" hint="Up to the ceiling of each service." checked={offer} onChange={setOffer} />
          <Choice label="Add services" hint="With an admin login that it has. You set the ceiling before anything can be offered there." checked={adds} onChange={setAdds} />
          <Choice label="Approve requests without you" hint="Only within the limits below." checked={grants} onChange={setGrants} />
        </div>
        {grants && (
          <fieldset className="space-y-3 border-l border-line pl-4">
            <legend className="sr-only">Limits for approving</legend>
            <TextField label="Projects" hint="Their handles in AIPM, with commas in between. Leave it empty for every project." mono autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="0x995, 0x111" value={projects} onChange={(e) => setProjects(e.target.value)} />
            {(clients.length > 1 || from.length === 0) && <Which all="From every AIPM server" each="From" hint="Also from those that are let in later." there={clients} chosen={from} onChange={setFrom} />}
            <Which all="On every service" each="On" hint="Also on those that are added later." there={services} chosen={where} onChange={setWhere} />
            <HoursPicker label="Each for at most" testId="grant-hours" value={hours} most={8760} onChange={setHours} />
            <TextField label="How many a day" type="number" inputMode="numeric" min={1} max={1000} value={perDay} onChange={(e) => setPerDay(e.target.value)} required />
          </fieldset>
        )}
        <div className="flex justify-end gap-2">
          <Button className="min-h-11" onClick={onDone}>
            Cancel
          </Button>
          <Button type="submit" kind="primary" className="min-h-11" disabled={!(offer || adds || grants) || (grants && (where.length === 0 || from.length === 0))}>
            {coadmin ? "Change its rights…" : "Let it in…"}
          </Button>
        </div>
      </form>
    </Panel>
  );
}

/** Taking a key away needs no passkey: it only takes power away. */
function TakeAway({ also, onCancel, onTake }: { also: string; onCancel: () => void; onTake: (end: boolean) => Promise<unknown> }) {
  const [end, setEnd] = useState(false);
  return (
    <div className="mt-2 basis-full space-y-2">
      <p className="text-sm">Its key stops working at once.</p>
      <Choice label={also} checked={end} onChange={setEnd} />
      <div className="flex justify-end gap-2">
        <Button className="min-h-11" onClick={onCancel}>
          Cancel
        </Button>
        <Button kind="danger" className="min-h-11" onClick={() => onTake(end)}>
          Take it away now
        </Button>
      </div>
    </div>
  );
}

/** A key that is not as the vault wrote it. What it may do, and when it called, says whoever changed it. */
const Changed = () => <p className="text-sm text-bad">Somebody changed this key in the vault's file. It does not work. Take it away, let it in again, and find out who could write there.</p>;

function CoadminRow({ coadmin: c, services, clients }: { coadmin: Coadmin; services: Service[]; clients: ClientInfo[] }) {
  const act = useDo();
  const [doing, setDoing] = useState<"change" | "remove" | null>(null);
  if (doing === "change") return <div className="py-3"><CoadminForm coadmin={c} services={services} clients={clients} onDone={() => setDoing(null)} /></div>;
  return (
    <div data-testid={c.foreign ? "foreign-coadmin" : "coadmin"} className="flex flex-wrap items-start gap-x-3 gap-y-1 py-3">
      <div className="min-w-0 flex-1 basis-60">
        <p className="font-semibold break-words">{c.name}</p>
        {c.foreign ? (
          <Changed />
        ) : (
          <>
            {c.may.map((line) => (
              <p key={line} className="text-sm">
                {line}
              </p>
            ))}
            <p className="text-xs text-muted">
              {c.used_at ? <>Last seen <Ago iso={c.used_at} /></> : "Has not called yet"}
              {c.rights.grant && `, approved ${c.granted_today} in the last 24 hours`}
            </p>
          </>
        )}
      </div>
      {doing === null && (
        <div className="flex">
          {!c.foreign && (
            <Button kind="ghost" className="min-h-11" onClick={() => setDoing("change")}>
              Change
            </Button>
          )}
          <Button kind="remove" className="min-h-11" onClick={() => setDoing("remove")}>
            Take its key away
          </Button>
        </div>
      )}
      {doing === "remove" && (
        <TakeAway
          also="End what it has granted too"
          onCancel={() => setDoing(null)}
          onTake={(end) => act(() => unwrap(vault.DELETE("/api/v1/coadmins/{coadmin}", { params: { path: { coadmin: c.id }, query: { end_accesses: end } } })), "Its key no longer works")}
        />
      )}
    </div>
  );
}

function Coadmins() {
  const coadmins = useCoadmins();
  const services = useServices();
  const clients = useClients().data?.filter((c) => !c.foreign);
  const [adding, setAdding] = useState(false);
  return (
    <section>
      <SectionTitle
        count={coadmins.data?.length ?? 0}
        aside={
          !adding && (
            <Button className="min-h-11" onClick={() => setAdding(true)}>
              Let in a co-admin
            </Button>
          )
        }
      >
        Co-admins
      </SectionTitle>
      <p className="mb-3 text-sm text-muted">Agents that offer services or approve requests without you, each within limits that you set. None can read an admin login, change a ceiling or let anybody in.</p>
      {coadmins.error && <ErrorNote>{errorMessage(coadmins.error)}</ErrorNote>}
      {adding && services.data && clients && <CoadminForm services={services.data} clients={clients} onDone={() => setAdding(false)} />}
      {coadmins.data && coadmins.data.length > 0 && (
        <Rows>
          {coadmins.data.map((c) => (
            <CoadminRow key={c.id} coadmin={c} services={services.data ?? []} clients={clients ?? []} />
          ))}
        </Rows>
      )}
    </section>
  );
}

function Clients() {
  const clients = useClients();
  const power = usePower();
  const act = useDo();
  const [name, setName] = useState<string | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  return (
    <section>
      <SectionTitle
        count={clients.data?.length ?? 0}
        aside={
          name === null && (
            <Button className="min-h-11" onClick={() => setName("AIPM")}>
              Let in an AIPM server
            </Button>
          )
        }
      >
        AIPM servers
      </SectionTitle>
      <p className="mb-3 text-sm text-muted">They pass on what their projects ask for. They cannot approve anything.</p>
      {clients.error && <ErrorNote>{errorMessage(clients.error)}</ErrorNote>}
      {name !== null && (
        <Panel className="mb-3 p-4">
          <form
            className="space-y-3"
            onSubmit={async (e) => {
              e.preventDefault();
              let done = false;
              await act(async () => {
                done = await power(() => vault.POST("/api/v1/clients", { body: { name: name.trim() } }), { done: "Let in", keyFor: "Run this on the machine of the AIPM server and paste the key when it asks for it.", run: `aipm vault connect ${window.location.origin}` });
              });
              if (done) setName(null);
            }}
          >
            <TextField label="Name of the AIPM server" maxLength={60} value={name} onChange={(e) => setName(e.target.value)} required />
            <div className="flex justify-end gap-2">
              <Button className="min-h-11" onClick={() => setName(null)}>
                Cancel
              </Button>
              <Button type="submit" kind="primary" className="min-h-11">
                Let it in…
              </Button>
            </div>
          </form>
        </Panel>
      )}
      {clients.data && clients.data.length > 0 && (
        <Rows>
          {clients.data.map((c) => (
            <div key={c.id} data-testid={c.foreign ? "foreign-client" : "client"} className="flex flex-wrap items-center gap-x-3 py-3">
              <div className="min-w-0 flex-1">
                <p className="font-semibold break-words">{c.name}</p>
                {c.foreign ? <Changed /> : <p className="text-xs text-muted">{c.used_at ? <>Last seen <Ago iso={c.used_at} /></> : "Has not called yet"}</p>}
              </div>
              {removing === c.id ? (
                <TakeAway
                  also="End everything its projects have too"
                  onCancel={() => setRemoving(null)}
                  onTake={(end) => act(() => unwrap(vault.DELETE("/api/v1/clients/{client}", { params: { path: { client: c.id }, query: { end_accesses: end } } })), "Its key no longer works")}
                />
              ) : (
                <Button kind="remove" className="min-h-11" onClick={() => setRemoving(c.id)}>
                  Take its key away
                </Button>
              )}
            </div>
          ))}
        </Rows>
      )}
    </section>
  );
}

function Passkeys() {
  const passkeys = usePasskeys();
  const power = usePower();
  const act = useDo();
  const [name, setName] = useState<string | null>(null);
  const only = passkeys.data?.filter((p) => !p.foreign).length === 1;
  return (
    <section>
      <SectionTitle
        count={passkeys.data?.length ?? 0}
        aside={
          name === null && (
            <Button className="min-h-11" onClick={() => setName(thisDevice())}>
              Add a passkey
            </Button>
          )
        }
      >
        Your passkeys
      </SectionTitle>
      {only && <p className="mb-3 text-sm text-muted">This is the only one. If you lose the device it is on, you cannot get in any more: add a second one on another device or a security key.</p>}
      {passkeys.error && <ErrorNote>{errorMessage(passkeys.error)}</ErrorNote>}
      {name !== null && (
        <Panel className="mb-3 p-4">
          <form
            className="space-y-3"
            onSubmit={async (e) => {
              e.preventDefault();
              let done = false;
              await act(async () => {
                const made = await make(await unwrap(vault.POST("/api/v1/passkeys/challenge")), name.trim());
                done = await power(() => vault.POST("/api/v1/passkeys", { body: made }), { done: "The passkey is added" });
              });
              if (done) setName(null);
            }}
          >
            <TextField label="Name of the new passkey" hint="First the new device answers, then you confirm it with a passkey that is there already." maxLength={60} value={name} onChange={(e) => setName(e.target.value)} required />
            <div className="flex justify-end gap-2">
              <Button className="min-h-11" onClick={() => setName(null)}>
                Cancel
              </Button>
              <Button type="submit" kind="primary" className="min-h-11">
                Add it…
              </Button>
            </div>
          </form>
        </Panel>
      )}
      {passkeys.data && (
        <Rows>
          {passkeys.data.map((p) => (
            <div key={p.id} data-testid={p.foreign ? "foreign-passkey" : "passkey"} className="flex items-center gap-3 py-3">
              <div className="min-w-0 flex-1">
                <p className="font-semibold break-words">{p.name}</p>
                {p.foreign ? (
                  <p className="text-sm text-bad">Nobody added it here: somebody wrote it into the vault's file. It does not work. Remove it, and find out who could write there.</p>
                ) : (
                  <p className="text-xs text-muted">{p.used_at ? <>Last used <Ago iso={p.used_at} /></> : "Not used yet"}</p>
                )}
              </div>
              {(!only || p.foreign) && (
                <Button
                  kind="remove"
                  className="min-h-11"
                  aria-label={`Remove ${p.name}`}
                  onClick={async () => {
                    if (await askConfirm({ title: `Remove the passkey “${p.name}”?`, description: "It can no longer sign in or confirm anything.", confirmLabel: "Remove it…", danger: true }))
                      await act(() => power(() => vault.DELETE("/api/v1/passkeys/{passkey}", { params: { path: { passkey: p.id } } }), { done: "The passkey is removed" }));
                  }}
                >
                  Remove
                </Button>
              )}
            </div>
          ))}
        </Rows>
      )}
    </section>
  );
}

export function Keys() {
  const services = useServices();
  if (!services.data && !services.error) return <Loading />;
  return (
    <>
      <Coadmins />
      <Clients />
      <Passkeys />
    </>
  );
}
