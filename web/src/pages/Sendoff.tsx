import { useMemo, useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import { Button as SdkButton } from "@ui-sdk/react/button";
import { Textarea } from "@ui-sdk/react/textarea";
import { errorMessage, type SaidBefore, type SendoffProject, type SendoffResult } from "../api/client";
import { useSendOff, useSendoff } from "../api/queries";
import { AgentFace } from "../components/Bot";
import { SendoffRow, Tick } from "../components/SendoffRow";
import { Button, buttonClass, Empty, ErrorNote, Loading, Ref } from "../components/ui";
import { cx } from "../lib/cx";
import { buttonLabel, handoverWords, saidBeforeWords, stopsWithoutYou, wouldStop } from "../lib/sendoff";
import { themeScope } from "../lib/themes";
import { fmtClock } from "../lib/time";

const FIELD = "w-full resize-y rounded-xl edge border-ink bg-panel px-3 py-2 text-base text-fg placeholder:text-faint";
const PROMPT = "What should they do while you are away?";

function Summary({ rows }: { rows: readonly SendoffProject[] }) {
  const stopping = rows.filter((r) => stopsWithoutYou(r.outlook)).length;
  const keeps = rows.filter((r) => r.outlook === "keeps").length;
  const finished = rows.filter((r) => r.outlook === "finished").length;
  const rest = [keeps > 0 && `${keeps} ${keeps === 1 ? "keeps" : "keep"} working`, finished > 0 && `${finished} finished`].filter(Boolean);
  return (
    <div data-testid="sendoff-summary">
      <p className={cx("font-display text-3xl leading-tight font-bold sm:text-4xl", stopping > 0 ? "text-warn" : "text-ok")}>
        {stopping > 0 ? `${stopping} would stop while you are away` : "Nothing would stop while you are away"}
      </p>
      {rest.length > 0 && <p className="mt-1 font-display text-sm font-semibold text-muted">{rest.join(", ")}</p>}
    </div>
  );
}

function Chips({ said, onPick }: { said: readonly SaidBefore[]; onPick: (body: string) => void }) {
  if (said.length === 0) return null;
  return (
    <div>
      <p className="mb-1.5 font-display text-xs font-semibold text-muted">You said before</p>
      <ul className="flex flex-wrap gap-2">
        {said.map((s) => (
          <li key={s.body} className="max-w-full min-w-0">
            <SdkButton
              data-testid="sendoff-chip"
              title={s.body}
              aria-label={`Use “${s.body}”, said ${saidBeforeWords(s)}`}
              onClick={() => onPick(s.body)}
              className="sticker-sm pressable flex max-w-full min-w-0 flex-col items-start rounded-xl bg-panel2 px-3 py-1.5 text-left max-md:min-h-11"
            >
              <span className="line-clamp-2 text-sm font-medium break-words">{s.body}</span>
              <span className="font-display text-2xs font-semibold text-muted">{saidBeforeWords(s)}</span>
            </SdkButton>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Result({ result, body, onAgain }: { result: SendoffResult; body: string; onAgain: () => void }) {
  return (
    <section data-testid="sendoff-result" role="status" aria-label="What happened" className="sticker rounded-3xl bg-bg p-4 sm:p-5">
      <div className="flex items-start gap-3">
        <AgentFace mood="happy" size={44} />
        <div className="min-w-0 flex-1">
          <h2 className="text-xl leading-tight font-semibold">
            Lined up in {result.lines.length} {result.lines.length === 1 ? "project" : "projects"}
          </h2>
          <p className="mt-1 text-sm break-words text-muted">“{body}”</p>
        </div>
      </div>
      <ul className="mt-3 space-y-2">
        {result.lines.map((l) => (
          <li
            key={l.handle}
            data-testid="sendoff-result-line"
            data-project={l.handle}
            data-delivery={l.handover.delivery}
            data-theme-name={l.theme ?? undefined}
            style={themeScope(l.theme) as CSSProperties}
            className="sticker-sm flex flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-xl bg-panel px-3 py-2 text-sm"
          >
            <span className="font-display font-semibold">{l.name}</span>
            <Ref>{l.handle}</Ref>
            <span className={cx("min-w-0 break-words", l.handover.delivery === "held" ? "text-warn" : "text-fg")}>{handoverWords(l.handover)}</span>
          </li>
        ))}
      </ul>
      {result.caught_up && (
        <p className="mt-3 text-sm text-muted">The catch-up starts from now: when you are back, it covers exactly the time you were away.</p>
      )}
      <div className="mt-4 flex flex-col gap-2 sm:flex-row">
        <Link to="/" data-testid="sendoff-done" className={buttonClass("primary", false, "max-md:min-h-11")}>
          Done, see you later
        </Link>
        <Button data-testid="sendoff-again" className="max-md:min-h-11" onClick={onAgain}>
          Send another
        </Button>
      </div>
    </section>
  );
}

/**
 * Send-off: one pass before the human leaves. Every project says what happens to its agent
 * as of now and offers its one fix; one instruction goes to the projects they tick, as
 * ordinary Up next entries. Only what is in the box when they press the button is sent.
 */
export function SendoffPage() {
  const sendoff = useSendoff();
  const send = useSendOff();
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set());
  const [text, setText] = useState("");
  const [catchUp, setCatchUp] = useState(false);
  const [done, setDone] = useState<{ result: SendoffResult; body: string } | null>(null);
  const rows = useMemo(() => sendoff.data?.projects ?? [], [sendoff.data]);

  if (sendoff.isPending) return <Loading label="Looking at every project…" />;
  if (sendoff.isError) return <ErrorNote>{errorMessage(sendoff.error)}</ErrorNote>;

  const tick = (handle: string, on: boolean) =>
    setTicked((all) => (on ? new Set([...all, handle]) : new Set([...all].filter((h) => h !== handle))));
  const chosen = rows.filter((r) => ticked.has(r.handle)).map((r) => r.handle);
  const stopping = wouldStop(rows).filter((h) => !ticked.has(h));
  const body = text.trim();
  const canSend = body !== "" && chosen.length > 0 && !send.isPending;
  const submit = () => {
    if (!canSend) return;
    send.mutate(
      { body, projects: chosen, catch_up_from_now: catchUp },
      { onSuccess: (result) => setDone({ result, body }) },
    );
  };
  const again = () => {
    setDone(null);
    setText("");
    setTicked(new Set());
    setCatchUp(false);
    send.reset();
  };

  return (
    <div className="mx-auto max-w-3xl space-y-6" data-testid="sendoff">
      <header className="space-y-3">
        <div>
          <p className="font-display text-xs font-semibold text-muted classic:tracking-wide classic:uppercase">Send-off</p>
          <h1 className="text-2xl leading-tight font-bold tracking-tight">Heading out?</h1>
          <p className="mt-1 max-w-xl text-sm text-muted">
            What each agent does once you leave, as of {fmtClock(sendoff.data.as_of)}. Fix what would stop one, then give the others
            something to do.
          </p>
        </div>
        {rows.length > 0 && <Summary rows={rows} />}
      </header>

      {rows.length === 0 ? (
        <div data-testid="sendoff-empty">
          <Empty title="No projects yet">Projects appear here once an agent registers one.</Empty>
        </div>
      ) : (
        <section aria-label="Projects" className="space-y-2.5">
          {stopping.length > 0 && (
            <div className="flex justify-end">
              <Button
                small
                data-testid="sendoff-tick-stopping"
                className="max-md:min-h-11 max-md:px-3.5 max-sm:w-full"
                onClick={() => setTicked((all) => new Set([...all, ...stopping]))}
              >
                Tick the {stopping.length} that would stop for lack of work
              </Button>
            </div>
          )}
          <ul className="space-y-3">
            {rows.map((r) => (
              <SendoffRow key={r.handle} row={r} ticked={ticked.has(r.handle)} onTick={(on) => tick(r.handle, on)} />
            ))}
          </ul>
        </section>
      )}

      {done ? (
        <Result result={done.result} body={done.body} onAgain={again} />
      ) : (
        rows.length > 0 && (
          <section data-testid="sendoff-composer" aria-labelledby="sendoff-compose" className="sticker space-y-3 rounded-3xl bg-bg p-4 sm:p-5">
            <h2 id="sendoff-compose" className="text-lg leading-tight font-semibold">
              One instruction for the ticked projects
            </h2>
            <Textarea
              value={text}
              onValueChange={(next) => setText(next)}
              submitShortcut="mod+enter"
              onSubmit={submit}
              autoResize
              rows={2}
              placeholder={PROMPT}
              aria-label={PROMPT}
              data-testid="sendoff-text"
              className={`${FIELD} max-h-60 min-h-20`}
            />
            <Chips said={sendoff.data.said_before} onPick={setText} />
            <label className="flex cursor-pointer items-center gap-1.5 text-sm">
              <Tick checked={catchUp} onChange={setCatchUp} label="Start the catch-up from now" testId="sendoff-catchup" />
              <span>Start the catch-up from now, so when you are back it covers exactly the time you were away</span>
            </label>
            <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
              <Button kind="primary" data-testid="sendoff-send" className="max-md:min-h-11" disabled={!canSend} onClick={submit}>
                {send.isPending ? "Lining it up…" : buttonLabel(rows, ticked)}
              </Button>
              {chosen.length === 0 && <p className="text-xs text-muted">Tick the projects that should get it.</p>}
            </div>
            {send.isError && <ErrorNote>{errorMessage(send.error)}</ErrorNote>}
          </section>
        )
      )}
    </div>
  );
}
