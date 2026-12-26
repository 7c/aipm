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
        "inline-flex max-w-full items-center gap-1.5 rounded-pill edge border-ink py-px pr-2 pl-1 text-xs clear:flex-wrap clear:gap-y-0 clear:border-0 clear:whitespace-nowrap",
        attention ? "bg-warn-fill text-onfill" : "bg-panel2 text-fg clear:bg-transparent clear:px-0 clear:text-muted",
        className,
      )}
    >
      <AgentFace mood={moodOfSession(session.state)} size={18} still={session.state !== "working"} />
      <span className="font-display font-semibold">{agentLabel(session.agent)}</span>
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
