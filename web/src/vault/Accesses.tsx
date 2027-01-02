import { useState } from "react";
import { errorMessage, unwrap } from "../api/client";
import { askConfirm, Fold, Picker } from "../components/kit";
import { TextField } from "../components/TextField";
import { Button, Empty, ErrorNote, Loading, Ref, Rows, SectionTitle } from "../components/ui";
import { Ago, byTime, fmtDateTime, fmtDuration, span, useNow } from "../lib/time";
import { useAllAccesses, useOpenAccesses, usePackages, useServices, useStanding, useWaiting, vault, type Access, type Standing, type StandingAdd, type VaultRequest } from "./api";
import { Choice, HoursPicker, Labelled, TakeAway } from "./fields";
import { useDo, usePower } from "./Power";

/** For how many days a standing approval may hold. */
const DAYS = [7, 30, 90, 180, 366];

/** The owner says yes beforehand: to what this project asks for in this package, within limits. */
function Always({ request: r, mostHours, onDone }: { request: VaultRequest; mostHours: number; onDone: () => void }) {
  const power = usePower();
  const act = useDo();
  const [hours, setHours] = useState(r.hours);
  const [perDay, setPerDay] = useState("3");
  const [days, setDays] = useState(30);
  const [here, setHere] = useState(true);
  return (
    <form
      data-testid="always"
      className="mt-3 space-y-3 border-t border-line pt-3"
      onSubmit={async (e) => {
        e.preventDefault();
        const body: StandingAdd = {
          client_id: r.client_id, project: r.project, package_id: r.package_id, max_hours: hours, per_day: Number(perDay), days, ...(here && r.asked_from && { asked_from: r.asked_from }),
        };
        let done = false;
        await act(async () => {
          done = await power(() => vault.POST("/api/v1/standing", { body }), { done: "Allowed from now on" });
        });
        if (done) onDone();
      }}
    >
      <p className="text-sm">
        {r.project.name} gets “{r.package_title}” on {r.service_name} without asking you, this time and from now on. What goes beyond these limits still waits for you.
      </p>
      <div className="grid gap-3 sm:grid-cols-3">
        <HoursPicker label="Each for at most" testId="stand-hours" value={hours} most={mostHours} onChange={setHours} />
        <TextField label="How many a day" type="number" inputMode="numeric" min={1} max={100} value={perDay} onChange={(e) => setPerDay(e.target.value)} required />
        <Labelled label="This holds for">
          <Picker label="This holds for" testId="stand-days" value={String(days)} onChange={(v) => setDays(Number(v))} options={DAYS.map((d) => ({ value: String(d), label: d === 366 ? "a year" : `${d} days` }))} className="min-h-11 w-full justify-between" />
        </Labelled>
      </div>
      {r.asked_from && <Choice label={`Only when it is asked from ${r.asked_from}`} hint={`That is what ${r.client_name} says; the vault cannot check it.`} checked={here} onChange={setHere} />}
      <div className="flex flex-wrap justify-end gap-2">
        <Button className="min-h-11" onClick={onDone}>
          Back
        </Button>
        <Button type="submit" kind="primary" className="min-h-11">
          Allow it from now on…
        </Button>
      </div>
    </form>
  );
}

/** What a package gives at most, or nothing if its accounts are made by hand: then the owner is needed each time. */
function useMostHours(r: VaultRequest): number | undefined {
  const packages = usePackages().data;
  const services = useServices().data;
  const pack = packages?.find((p) => p.id === r.package_id);
  const service = services?.find((s) => s.id === pack?.service_id);
  return service && service.driver !== "by_hand" ? pack?.max_hours : undefined;
}

function RequestCard({ request: r }: { request: VaultRequest }) {
  const power = usePower();
  const act = useDo();
  const [hours, setHours] = useState(r.hours);
  const [doing, setDoing] = useState<"decline" | "always" | null>(null);
  const [note, setNote] = useState("");
  const mostHours = useMostHours(r);
  const path = { request_id: r.id };
  return (
    <article data-testid="request" className="card-warn rounded-2xl bg-panel p-4">
      <h3 className="text-base leading-snug font-semibold break-words">
        {r.project.name} wants “{r.package_title}” on {r.service_name}
      </h3>
      <p className="mt-0.5 text-xs text-muted">
        <Ref>{r.project.handle}</Ref> of {r.client_name}, <Ago iso={r.asked_at} />
        {r.asked_from && <>, asked from {r.asked_from}</>}
      </p>
      {r.gives_said_by ? (
        <div data-testid="gives-said" className="mt-2 text-sm">
          <p className="text-xs text-muted">What you are to make by hand. In the words of {r.gives_said_by}</p>
          <p className="mt-0.5 rounded-lg bg-neutral-fill px-2.5 py-1.5 break-words italic">{r.gives.join("; ")}</p>
        </div>
      ) : (
        <ul className="mt-2 text-sm">
          {r.gives.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      )}
      <div className="mt-2.5 text-sm">
        <p className="text-xs text-muted">Its agent says</p>
        <p className="mt-0.5 rounded-lg bg-neutral-fill px-2.5 py-1.5 break-words whitespace-pre-wrap italic">{r.reason}</p>
      </div>
      {r.beyond_standing && <p className="mt-2.5 text-sm">Your standing approval does not cover this: {r.beyond_standing}.</p>}
      {doing === "always" && mostHours ? (
        <Always request={r} mostHours={mostHours} onDone={() => setDoing(null)} />
      ) : doing === "decline" ? (
        <form
          className="mt-3 space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            void act(() => unwrap(vault.POST("/api/v1/requests/{request_id}/decline", { params: { path }, body: note.trim() ? { note: note.trim() } : {} })), "Declined");
          }}
        >
          <TextField label="Why not (optional)" hint="The agent reads it." autoFocus maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />
          <div className="flex justify-end gap-2">
            <Button className="min-h-11" onClick={() => setDoing(null)}>
              Back
            </Button>
            <Button type="submit" kind="danger" className="min-h-11">
              Decline it
            </Button>
          </div>
        </form>
      ) : (
        <div className="mt-3 flex flex-wrap items-end gap-2">
          <div className="min-w-40 flex-1 max-sm:basis-full">
            <HoursPicker label={`For how long (it asked for ${span(r.hours)})`} testId="hours" value={hours} most={r.hours} onChange={setHours} />
          </div>
          {mostHours && (
            <Button className="min-h-11 max-sm:basis-full" onClick={() => setDoing("always")}>
              Always allow…
            </Button>
          )}
          <Button className="min-h-11 max-sm:flex-1" onClick={() => setDoing("decline")}>
            Decline
          </Button>
          <Button
            kind="primary"
            className="min-h-11 max-sm:flex-1"
            onClick={() => act(() => power(() => vault.POST("/api/v1/requests/{request_id}/approve", { params: { path }, body: { hours } }), { done: "Approved" }))}
          >
            Approve…
          </Button>
        </div>
      )}
    </article>
  );
}

/** Who granted something, as its owner reads it. */
const who = (by: string) => (by === "owner" ? "you" : by === "standing approval" ? "your standing approval" : by);

const seenTo = (id: string) => () => unwrap(vault.POST("/api/v1/accesses/{access}/removed", { params: { path: { access: id } } }));

/** The account is gone, and yet something is left at the service that the vault cannot put right. */
function Stays({ access: a }: { access: Access }) {
  const act = useDo();
  return (
    <article data-testid="stays" className="card-warn rounded-2xl bg-panel p-4">
      <h3 className="text-base leading-snug font-semibold break-words">Something stays on {a.service_name}</h3>
      <p className="mt-0.5 text-xs text-muted">
        From the access of {a.project.name} to “{a.package_title}”, which ended <Ago iso={a.ended_at ?? a.ends_at} />. Its account was <Ref>{a.account}</Ref>
      </p>
      <p className="mt-2 text-sm break-words">{a.problem}</p>
      <div className="mt-3 flex justify-end">
        <Button kind="primary" className="min-h-11 max-sm:flex-1" onClick={() => act(seenTo(a.id), "Seen to")}>
          I have seen to it
        </Button>
      </div>
    </article>
  );
}

const endOne = (id: string) => () => unwrap(vault.POST("/api/v1/accesses/{access}/end", { params: { path: { access: id } } }));

function AccessRow({ access: a }: { access: Access }) {
  const act = useDo();
  const now = useNow();
  const what = `“${a.package_title}” on ${a.service_name}`;
  const removeByHand = a.state === "ending" && a.needs_owner;
  const left = (new Date(a.ends_at).getTime() - now) / 1000;
  return (
    <div data-testid="access" className={a.needs_owner ? "card-warn my-3 rounded-2xl bg-panel p-4" : "py-3"}>
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1 basis-60">
          <p className="font-semibold break-words">
            {a.project.name} <span className="font-normal">
              {a.state === "active" ? "has" : a.state === "ending" ? "had" : "waits for"} {what}
            </span>
          </p>
          <p className="text-xs text-muted">
            {a.state === "active" && (
              <>
                Ends in {fmtDuration(Math.max(0, left))} ({fmtDateTime(a.ends_at)}).{" "}
              </>
            )}
            {a.state === "making" && "Its account is being made. "}
            Granted by {who(a.granted_by)}, account <Ref>{a.account}</Ref>
          </p>
          {a.state === "ending" && !removeByHand && (
            <p className="mt-1 text-sm text-bad">
              The account is not removed yet, the vault keeps trying{a.problem ? `: ${a.problem}` : "."}
            </p>
          )}
        </div>
        {a.state === "active" && (
          <Button
            className="min-h-11"
            onClick={async () => {
              if (await askConfirm({ title: `End the access of ${a.project.name}?`, description: `Its account for ${what} is removed and its connections are cut at once, also in the middle of something.`, confirmLabel: "End it now", danger: true }))
                await act(endOne(a.id), "Ended");
            }}
          >
            End now
          </Button>
        )}
      </div>
      {a.state === "by_hand" && <MadeByHand access={a} />}
      {removeByHand && (
        <div className="mt-3">
          <p className="text-sm">
            Its time is up. Remove the account you made for it on {a.service_name}, then say so here.
          </p>
          <Button kind="primary" className="mt-3 min-h-11" onClick={() => act(seenTo(a.id), "Ended")}>
            I removed it
          </Button>
        </div>
      )}
    </div>
  );
}

/** For a service without a driver: the owner makes the account and hands over its login here. */
function MadeByHand({ access: a }: { access: Access }) {
  const act = useDo();
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  return (
    <form
      className="mt-3 space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        void act(() => unwrap(vault.PUT("/api/v1/accesses/{access}/login", { params: { path: { access: a.id } }, body: { login: { user: user.trim(), password } } })), `${a.project.name} has its login`);
      }}
    >
      <p className="text-sm">
        Make this account yourself{a.gives_said_by && `, in the words of ${a.gives_said_by}`}: “{a.gives.join("; ")}”. It is needed until {fmtDateTime(a.ends_at)}. The login goes to the program that asked, and the vault does not keep it.
      </p>
      <div className="grid gap-3 sm:grid-cols-2">
        <TextField label="User" mono autoComplete="off" autoCapitalize="none" spellCheck={false} value={user} onChange={(e) => setUser(e.target.value)} required />
        <TextField label="Password" type="password" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} required />
      </div>
      <div className="flex flex-wrap justify-end gap-2">
        <Button className="min-h-11" onClick={() => act(endOne(a.id), "Ended")}>
          Give nothing after all
        </Button>
        <Button type="submit" kind="primary" className="min-h-11">
          The account is made
        </Button>
      </div>
    </form>
  );
}

function Ended() {
  const all = useAllAccesses();
  const over = (all.data ?? []).filter((a) => a.state === "ended" || a.state === "failed").slice(0, 30);
  if (!all.data) return <Loading />;
  if (over.length === 0) return <p className="py-2 text-sm text-muted">None yet.</p>;
  return (
    <Rows className="mt-2">
      {over.map((a) => (
        <div key={a.id} className="py-2 text-sm">
          {a.project.name}, “{a.package_title}” on {a.service_name}
          <p className="text-xs text-muted">
            {a.state === "failed" ? `Could not be made${a.problem ? `: ${a.problem}` : ""}` : `Ended ${fmtDateTime(a.ended_at)}, ${a.ended_by === "time" ? "its time was up" : `by ${a.ended_by}`}${a.problem ? `. ${a.problem} Account ${a.account}.` : ""}`}
          </p>
        </div>
      ))}
    </Rows>
  );
}

function StandingRow({ standing: s }: { standing: Standing }) {
  const act = useDo();
  const [ending, setEnding] = useState(false);
  return (
    <div data-testid="standing" className="flex flex-wrap items-start gap-x-3 gap-y-1 py-3">
      <div className="min-w-0 flex-1 basis-60">
        <p className="font-semibold break-words">
          {s.project.name} <span className="font-normal">gets “{s.package_title}” on {s.service_name}</span>
        </p>
        <p className="text-sm">
          For {span(s.max_hours)} at most, {s.per_day === 1 ? "once" : `${s.per_day} times`} a day{s.asked_from && `, only from ${s.asked_from}`}
        </p>
        <p className="text-xs text-muted">
          <Ref>{s.project.handle}</Ref> of {s.client_name}. Granted {s.granted_today} in the last 24 hours. Holds until {fmtDateTime(s.ends_at)}
        </p>
        {s.problem && <p className="mt-1 text-sm text-bad">Grants nothing now: {s.problem}</p>}
      </div>
      {ending ? (
        <TakeAway
          says="From now on it waits for you again."
          also="End what it has granted too"
          confirm="Take it back now"
          onCancel={() => setEnding(false)}
          onTake={(end) => act(() => unwrap(vault.DELETE("/api/v1/standing/{standing}", { params: { path: { standing: s.id }, query: { end_accesses: end } } })), "You are asked again")}
        />
      ) : (
        <Button kind="remove" className="min-h-11" onClick={() => setEnding(true)}>
          Ask me again
        </Button>
      )}
    </div>
  );
}

/** What is granted without asking. There is room for it only when there is any. */
function StandingApprovals() {
  const standing = useStanding();
  if (standing.error && !standing.data) return <ErrorNote>{errorMessage(standing.error)}</ErrorNote>;
  if (!standing.data?.length) return null;
  return (
    <section>
      <SectionTitle count={standing.data.length}>Standing approvals</SectionTitle>
      <p className="mb-3 text-sm text-muted">What you have allowed beforehand. It is granted without asking you, up to these limits.</p>
      <Rows>
        {standing.data.map((s) => (
          <StandingRow key={s.id} standing={s} />
        ))}
      </Rows>
    </section>
  );
}

export function Accesses() {
  const waiting = useWaiting();
  const open = useOpenAccesses();
  const act = useDo();
  const error = waiting.error ?? open.error;
  if (error && !(waiting.data && open.data)) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  if (!waiting.data || !open.data) return <Loading />;
  const byHand = (a: Access) => (a.needs_owner ? 0 : 1);
  const stays = open.data.filter((a) => a.state === "ended");
  const needed = waiting.data.length + stays.length;
  const accesses = open.data.filter((a) => a.state !== "ended").sort((a, b) => byHand(a) - byHand(b) || byTime(a.ends_at, b.ends_at));
  const running = accesses.filter((a) => a.state !== "ending").length;
  return (
    <>
      <section>
        <SectionTitle count={needed} tone={needed > 0 ? "warn" : undefined}>
          Waiting for you
        </SectionTitle>
        {needed === 0 ? (
          <p className="text-sm text-muted">Nothing. Projects ask through their AIPM server, and what they ask for appears here.</p>
        ) : (
          <div className="space-y-3">
            {waiting.data.map((r) => (
              <RequestCard key={r.id} request={r} />
            ))}
            {stays.map((a) => (
              <Stays key={a.id} access={a} />
            ))}
          </div>
        )}
      </section>
      <section>
        <SectionTitle
          count={accesses.length}
          aside={
            running > 1 && (
              <Button
                kind="remove"
                className="min-h-11"
                onClick={async () => {
                  if (await askConfirm({ title: `End all ${running} accesses?`, description: "Every account that the vault made is removed and its connections are cut at once.", confirmLabel: "End them all", danger: true }))
                    await act(() => unwrap(vault.POST("/api/v1/accesses/end", { body: { all: true } })), "All are ended");
                }}
              >
                End all
              </Button>
            )
          }
        >
          Open now
        </SectionTitle>
        {accesses.length === 0 ? (
          <Empty title="No project has access to anything" />
        ) : (
          <Rows>
            {accesses.map((a) => (
              <AccessRow key={a.id} access={a} />
            ))}
          </Rows>
        )}
        <Fold summary="Ended lately" className="mt-3" triggerClassName="min-h-11">
          <Ended />
        </Fold>
      </section>
      <StandingApprovals />
    </>
  );
}
