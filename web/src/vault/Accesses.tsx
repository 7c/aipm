import { useState } from "react";
import { errorMessage, unwrap } from "../api/client";
import { askConfirm, Fold } from "../components/kit";
import { TextField } from "../components/TextField";
import { Button, Empty, ErrorNote, Loading, Ref, Rows, SectionTitle } from "../components/ui";
import { Ago, fmtDateTime, fmtDuration, span, useNow } from "../lib/time";
import { useAllAccesses, useOpenAccesses, useWaiting, vault, type Access, type VaultRequest } from "./api";
import { HoursPicker } from "./fields";
import { useDo, usePower } from "./Power";

function RequestCard({ request: r }: { request: VaultRequest }) {
  const power = usePower();
  const act = useDo();
  const [hours, setHours] = useState(r.hours);
  const [declining, setDeclining] = useState(false);
  const [note, setNote] = useState("");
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
      {declining ? (
        <form
          className="mt-3 space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            void act(() => unwrap(vault.POST("/api/v1/requests/{request_id}/decline", { params: { path }, body: note.trim() ? { note: note.trim() } : {} })), "Declined");
          }}
        >
          <TextField label="Why not (optional)" hint="The agent reads it." autoFocus maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />
          <div className="flex justify-end gap-2">
            <Button className="min-h-11" onClick={() => setDeclining(false)}>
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
          <Button className="min-h-11 max-sm:flex-1" onClick={() => setDeclining(true)}>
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
            Granted by {a.granted_by === "owner" ? "you" : a.granted_by}, account <Ref>{a.account}</Ref>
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
          <Button kind="primary" className="mt-3 min-h-11" onClick={() => act(() => unwrap(vault.POST("/api/v1/accesses/{access}/removed", { params: { path: { access: a.id } } })), "Ended")}>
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

export function Accesses() {
  const waiting = useWaiting();
  const open = useOpenAccesses();
  const act = useDo();
  const error = waiting.error ?? open.error;
  if (error && !(waiting.data && open.data)) return <ErrorNote>{errorMessage(error)}</ErrorNote>;
  if (!waiting.data || !open.data) return <Loading />;
  const byHand = (a: Access) => (a.needs_owner ? 0 : 1);
  const accesses = [...open.data].sort((a, b) => byHand(a) - byHand(b) || a.ends_at.localeCompare(b.ends_at));
  const running = accesses.filter((a) => a.state !== "ending").length;
  return (
    <>
      <section>
        <SectionTitle count={waiting.data.length} tone={waiting.data.length > 0 ? "warn" : undefined}>
          Waiting for you
        </SectionTitle>
        {waiting.data.length === 0 ? (
          <p className="text-sm text-muted">Nothing. Projects ask through their AIPM server, and what they ask for appears here.</p>
        ) : (
          <div className="space-y-3">
            {waiting.data.map((r) => (
              <RequestCard key={r.id} request={r} />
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
    </>
  );
}
