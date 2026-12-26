import type { Session } from "../api/client";
import { cx } from "../lib/cx";
import { agentLabel, SESSION_STATE } from "../lib/status";
import { Ago } from "../lib/time";
import { AgentFace, moodOfSession } from "./Bot";

/** Compact session state: the agent's face, what it is doing, whether a message would wake it. */
export function SessionChip({ session, className }: { session: Session; className?: string }) {
  const meta = SESSION_STATE[session.state];
  const title = [
    `${agentLabel(session.agent)} session ${session.native_id}`,
    session.cwd,
    session.activity ? `Doing: ${session.activity}` : null,
    session.attention_reason ? `Waiting: ${session.attention_reason}` : null,
    session.listening ? "Listening: a message wakes this session immediately" : null,
  ]
    .filter(Boolean)
    .join("\n");
  const attention = session.state === "attention";
  return (
    <span
      title={title}
      data-testid="session-chip"
      data-session={session.id}
      data-state={session.state}
      data-listening={session.listening ? "true" : "false"}
      className={cx(
        "inline-flex max-w-full flex-wrap items-center gap-x-1.5 rounded-pill py-px text-xs whitespace-nowrap",
        attention ? "bg-warn-fill pr-2 pl-1 text-onfill" : "text-muted",
        className,
      )}
    >
      <AgentFace mood={moodOfSession(session.state)} size={18} still={session.state !== "working"} />
      <span className="font-semibold">{agentLabel(session.agent)}</span>
      <span>{meta.label}</span>
      {session.listening && session.state !== "ended" && (
        <span className={cx("font-medium", attention ? "" : "text-ok")}>· listening</span>
      )}
      <span className={attention ? "" : "text-muted"}>
        · <Ago iso={session.last_seen} />
      </span>
    </span>
  );
}
