import { Link } from "react-router-dom";
import { errorMessage, type Message, type Project } from "../api/client";
import { useSettleUnheeded, useUnheeded } from "../api/queries";
import { cx } from "../lib/cx";
import { sessionIdLabel } from "../lib/status";
import { messageName, wentOn } from "../lib/unheeded";
import { toast } from "./kit";
import { Button, ErrorNote, Panel, SectionTitle, TAP, Titled } from "./ui";

/** Send an unacknowledged message once more, or let it be. */
export function UnheededActions({ id, className }: { id: string; className?: string }) {
  const settle = useSettleUnheeded();
  const tap = "max-md:min-h-11 max-md:px-3.5";
  return (
    <div className={cx("space-y-1.5", className)} data-testid="unheeded-actions">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          small
          data-testid="unheeded-again"
          className={tap}
          disabled={settle.isPending}
          onClick={() =>
            settle.mutate({ id, action: "send_again" }, { onSuccess: () => toast.success("Sent again", { description: "The agent gets your words once more at its next checkpoint." }) })
          }
        >
          Send again
        </Button>
        <Button small kind="ghost" data-testid="unheeded-let-be" className={tap} disabled={settle.isPending} onClick={() => settle.mutate({ id, action: "let_be" })}>
          Let it be
        </Button>
      </div>
      {settle.isError && <ErrorNote>{errorMessage(settle.error)}</ErrorNote>}
    </div>
  );
}

function Row({ message, project }: { message: Message; project?: Project }) {
  const name = messageName(message);
  const to = message.decision_code ? `/p/${message.project_handle}/decisions?d=${message.decision_code}` : `/p/${message.project_handle}/sessions`;
  return (
    <li className="flex flex-col gap-2 px-3.5 py-3 sm:flex-row sm:items-center sm:gap-4" data-testid="unheeded-row" data-message={message.id}>
      <div className="min-w-0 flex-1 text-sm break-words">
        <p className="text-muted">
          {project?.name ?? message.project_handle}: {sessionIdLabel(message.delivered_to)} {message.unheeded && wentOn(message.unheeded)} without acknowledging {name.lead}
        </p>
        <Link to={to} className={cx("text-fg hover:underline", TAP)}>
          {name.code ? <Titled title={name.title} code={name.code} /> : `“${name.title}”`}
        </Link>
      </div>
      <UnheededActions id={message.id} className="shrink-0" />
    </li>
  );
}

/** On Home: what the human said that got no sign of arriving. Rare, so there is nothing when there is nothing. */
export function UnheededList({ projects }: { projects: Project[] }) {
  const { data } = useUnheeded();
  if (!data || data.length === 0) return null;
  return (
    <section aria-label="Not acknowledged" data-testid="unheeded" data-count={data.length}>
      <SectionTitle count={data.length}>Not acknowledged</SectionTitle>
      <Panel className="overflow-hidden">
        <ul className="divide-rows divide-line">
          {data.map((m) => (
            <Row key={m.id} message={m} project={projects.find((p) => p.handle === m.project_handle)} />
          ))}
        </ul>
      </Panel>
    </section>
  );
}
