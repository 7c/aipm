import { useMemo, useState } from "react";
import { errorMessage, type Message, type Session } from "../api/client";
import { useWakeSession } from "../api/queries";
import { AgentFace, moodOfSession } from "../components/Bot";
import { DeliveryTrail } from "../components/DeliveryTrail";
import { UpNextPanel } from "../components/UpNextPanel";
import { confirmWake, Fold, toast } from "../components/kit";
import { Button, Code, Empty, formatTitled, Panel, Pill, quiet, Ref, SectionTitle, Titled } from "../components/ui";
import { copyToClipboard } from "../lib/clipboard";
import { flatten } from "../lib/items";
import { useLook } from "../lib/look";
import { nudgePrompt } from "../lib/projects";
import { agentLabel, SESSION_STATE } from "../lib/status";
import { Ago, fmtDateTime } from "../lib/time";
import { useProjectContext } from "./ProjectLayout";

/** Rows with lines and no box around them, as the other lists of the clear look have. */
const LIST = "divide-rows divide-line clear:rounded-none clear:border-x-0 clear:bg-transparent";

function CopyPrompt({ handle }: { handle: string }) {
  const [copied, setCopied] = useState(false);
  const prompt = nudgePrompt(handle);
  return (
    <Panel
      className="flex flex-col gap-2 px-3.5 py-3 sm:flex-row sm:items-center clear:mt-4 clear:items-start clear:gap-x-5 clear:border-0 clear:bg-transparent clear:p-0 clear:sm:items-center"
      data-testid="copy-prompt-box"
    >
      <div className="min-w-0 flex-1 clear:sm:flex-initial">
        <p className="text-xs text-muted">
          If an agent is not listening, paste this into its session and it checks its inbox:
        </p>
        <p className="mt-1 font-mono text-xs break-words clear:select-all" data-testid="copy-prompt-text">
          {prompt}
        </p>
      </div>
      <Button
        data-testid="copy-prompt"
        data-copied={copied ? "true" : "false"}
        className="max-sm:w-full clear:max-sm:w-auto"
        onClick={async () => {
          const ok = await copyToClipboard(prompt);
          setCopied(ok);
          if (ok) toast.success("Prompt copied");
          else toast.error("Could not copy", { description: "Select the text and copy it by hand." });
        }}
      >
        {copied ? "Copied" : "Copy prompt"}
      </Button>
    </Panel>
  );
}

function SessionRow({ session }: { session: Session }) {
  const wake = useWakeSession();
  const clear = useLook() === "clear";
  const meta = SESSION_STATE[session.state];
  const name = agentLabel(session.agent);

  const onWake = async () => {
    if (!(await confirmWake(name))) return;
    wake.mutate(session.id, {
      onSuccess: () => toast.success(`${name} is waking up`, { description: "It will pick up its pending messages." }),
      onError: (err) => toast.error("Could not wake the agent", { description: errorMessage(err) }),
    });
  };

  const where = (
    <div className="font-mono text-xs break-all text-muted">
      {session.user}@{session.host}:{session.cwd}
    </div>
  );
  const doing = session.activity && (
    <p className="text-sm">
      <span className="text-muted">Doing: </span>
      {session.activity}
    </p>
  );
  const waits = session.attention_reason && (
    <p className="text-sm font-medium text-warn">Waiting in the terminal: {session.attention_reason}</p>
  );
  const times = (
    <p className="text-xs text-muted">
      started {fmtDateTime(session.started_at)} · last seen <Ago iso={session.last_seen} />
      {session.ended_at && <> · ended {fmtDateTime(session.ended_at)}</>}
    </p>
  );

  return (
    <div
      className="flex flex-col gap-2 px-3.5 py-3 sm:flex-row sm:items-start clear:flex-row clear:items-start clear:gap-x-3 clear:px-0"
      data-testid="session-row"
      data-session={session.id}
      data-state={session.state}
    >
      <AgentFace mood={moodOfSession(session.state)} size={36} />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-display font-semibold">{name}</span>
          <Ref title={`Session ${session.native_id}`}>{session.native_id.slice(0, 8)}</Ref>
          <Pill tone={meta.tone} pulse={meta.pulse} className={quiet(meta.tone) ? "clear:px-0" : undefined} data-testid="session-state" data-state={session.state}>
            {meta.label}
          </Pill>
          {session.listening && session.state !== "ended" && (
            <Pill tone="ok" className="clear:px-0" title="An idle waiter is connected: a message wakes this session immediately">
              listening
            </Pill>
          )}
          {session.model && <span className="text-xs text-muted">{session.model}</span>}
        </div>
        {clear ? (
          // What it waits for and does comes first; where and since when is one quiet line.
          <>
            {waits}
            {doing}
            <div className="flex flex-wrap gap-x-4 gap-y-1">
              {where}
              {times}
            </div>
          </>
        ) : (
          <>
            {where}
            {doing}
            {waits}
            {times}
          </>
        )}
        {session.state === "ended" && !session.resumable && session.agent === "antigravity" && (
          <p className="text-xs text-muted" data-testid="not-wakeable">
            AIPM cannot wake an Antigravity conversation yet: open the conversation in Antigravity and write in it.
          </p>
        )}
        {wake.isSuccess && wake.data && (
          <p className="text-xs text-ok" data-testid="wake-result">
            Wake started: <Code>{wake.data.command}</Code>
          </p>
        )}
      </div>
      {session.resumable && (
        <Button
          kind={clear ? "default" : "primary"}
          disabled={wake.isPending}
          onClick={() => void onWake()}
          data-testid="wake-session"
          data-session={session.id}
          className="max-sm:w-full clear:max-sm:w-auto"
        >
          {wake.isPending ? "Waking…" : "Wake"}
        </Button>
      )}
    </div>
  );
}

function MessageRow({ message, question, itemTitle }: { message: Message; question?: string; itemTitle?: string }) {
  const isAnswer = message.kind === "answer";
  const clear = useLook() === "clear";
  return (
    <div className="space-y-1.5 px-3.5 py-3 clear:px-0" data-testid="message-row" data-message={message.id} data-status={message.status}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        <Pill tone={clear || message.kind === "closed" ? "neutral" : isAnswer ? "warn" : "info"} className="clear:px-0">
          {message.kind === "closed" ? "question closed" : message.kind === "todo" ? "about a todo" : message.kind}
        </Pill>
        {message.decision_code && (
          <span className="min-w-0 text-fg">
            {clear ? (
              <Titled title={question ?? "Decision"} code={message.decision_code} />
            ) : (
              formatTitled(question ?? "Decision", message.decision_code)
            )}
          </span>
        )}
        {message.item_path && (
          <span className="inline-flex min-w-0 items-baseline gap-1">
            about{" "}
            {itemTitle ? (
              <Titled title={itemTitle} code={message.item_path} className="text-fg" />
            ) : (
              <>
                item <Ref>{message.item_path}</Ref>
              </>
            )}
          </span>
        )}
        <span className="ml-auto tabular-nums">{fmtDateTime(message.created_at)}</span>
      </div>
      <p className="text-sm whitespace-pre-wrap clear:max-w-[75ch]">{message.body}</p>
      <DeliveryTrail
        startLabel={isAnswer ? "Answered" : "Sent"}
        startAt={message.created_at}
        status={message.status}
        via={message.delivered_via}
        session={message.delivered_to}
        deliveredAt={message.delivered_at}
        ackedAt={message.acked_at}
        attempts={message.attempts}
      />
      {message.text && message.text !== message.body && (
        <Fold summary="Exactly what the agent receives" testId="message-text-toggle">
          <pre className="mt-1 overflow-x-auto rounded-xl edge border-ink bg-panel2 p-2.5 font-mono text-xs whitespace-pre-wrap clear:border-0 clear:bg-neutral-fill">
            {message.text}
          </pre>
        </Fold>
      )}
    </div>
  );
}

/** Who is connected, what they can receive, and every message sent to them. */
export function Sessions() {
  const { detail, handle } = useProjectContext();
  const clear = useLook() === "clear";

  const sessions = useMemo(
    () =>
      [...detail.sessions].sort(
        (a, b) =>
          Number(a.state === "ended") - Number(b.state === "ended") || b.last_seen.localeCompare(a.last_seen),
      ),
    [detail.sessions],
  );
  const messages = useMemo(
    () => [...detail.messages].sort((a, b) => b.created_at.localeCompare(a.created_at)),
    [detail.messages],
  );
  const questions = useMemo(() => new Map(detail.decisions.map((d) => [d.id, d.question])), [detail.decisions]);
  const itemTitles = useMemo(() => {
    // The active plan wins when two plans use the same path.
    const activeId = detail.project.active_plan?.id;
    const plans = [...detail.plans].sort((a, b) => Number(a.id === activeId) - Number(b.id === activeId));
    return new Map(plans.flatMap((p) => flatten(p.items).map((it) => [it.path, it.title] as const)));
  }, [detail.plans, detail.project.active_plan]);

  return (
    <div className="space-y-7 clear:space-y-10" data-testid="sessions-page">
      <section aria-label="Agent sessions">
        <SectionTitle count={sessions.length}>Agent sessions</SectionTitle>
        {sessions.length === 0 ? (
          <Empty title="No agent session has reported here yet" doodle="sleep">
            Sessions appear on their own once the agent integration is installed (<Code>aipm install claude</Code>,{" "}
            <Code>aipm install codex</Code> or <Code>aipm install antigravity</Code>) and an agent is started in this project's directory.
          </Empty>
        ) : (
          <Panel className={LIST}>
            {sessions.map((s) => (
              <SessionRow key={s.id} session={s} />
            ))}
          </Panel>
        )}
        {clear && <CopyPrompt handle={handle} />}
      </section>

      <UpNextPanel handle={handle} queue={detail.queue ?? { project_handle: handle, paused: false, entries: [] }} />

      {!clear && <CopyPrompt handle={handle} />}

      <section aria-label="Messages to the agent" data-testid="messages">
        <SectionTitle count={messages.length}>Messages to the agent</SectionTitle>
        {messages.length === 0 ? (
          <p className="text-sm text-muted">
            Nothing sent yet. Decision answers and notes from “Tell the agent” are listed here with their delivery.
          </p>
        ) : (
          <Panel className={LIST}>
            {messages.map((m) => (
              <MessageRow
                key={m.id}
                message={m}
                question={m.decision_id ? questions.get(m.decision_id) : undefined}
                itemTitle={m.item_path ? itemTitles.get(m.item_path) : undefined}
              />
            ))}
          </Panel>
        )}
      </section>
    </div>
  );
}
