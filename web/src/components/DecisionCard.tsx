import { useEffect, useRef, useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import { Radio, RadioGroup } from "@ui-sdk/react/radio";
import { Textarea } from "@ui-sdk/react/textarea";
import { errorMessage, type Decision, type Message } from "../api/client";
import { useAnswerDecision } from "../api/queries";
import { cx } from "../lib/cx";
import { itemUrl } from "../lib/items";
import { autoAnswerLine, STANDING_EXPLAINED } from "../lib/standing";
import { agentLabel } from "../lib/status";
import { themeScope } from "../lib/themes";
import { fmtDateTime, Since } from "../lib/time";
import { AgentFace, type Mood } from "./Bot";
import { DeliveryTrail } from "./DeliveryTrail";
import { Fold, toast } from "./kit";
import { Markdown } from "./Markdown";
import { Button, ErrorNote, Pill, Ref, TAP, Titled } from "./ui";

/** Options to pick from, an optional note, one explicit send: nothing is sent by a stray tap. */
function AnswerForm({ decision }: { decision: Decision }) {
  const answer = useAnswerDecision();
  const [option, setOption] = useState<string | null>(null);
  const [text, setText] = useState("");
  const hasOptions = decision.options.length > 0;
  const trimmed = text.trim();
  const canSend = !answer.isPending && (option !== null || trimmed.length > 0);

  const send = () => {
    if (!canSend) return;
    answer.mutate(
      { id: decision.id, option: option ?? undefined, text: trimmed || undefined },
      { onSuccess: () => toast.success("Answer sent", { description: "It is on its way to the agent." }) },
    );
  };

  return (
    <div className="space-y-2" data-testid="answer-form">
      {hasOptions && (
        <RadioGroup
          aria-label={`Options for ${decision.code}`}
          value={option}
          onValueChange={(next) => setOption(next)}
          className="flex flex-col gap-2 sm:flex-row sm:flex-wrap"
        >
          {decision.options.map((o) => (
            <Radio
              key={o.key}
              value={o.key}
              data-testid={`option-${o.key}`}
              className="sticker-sm pressable group max-w-full rounded-xl bg-panel px-3 py-1.5 text-left text-sm text-fg data-checked:bg-warn-fill data-checked:text-onfill max-sm:w-full"
            >
              <span className="flex items-center gap-2">
                <span
                  aria-hidden
                  className="grid size-4 shrink-0 place-items-center rounded-full border-2 border-current"
                >
                  <span className="size-1.5 rounded-full bg-current opacity-0 group-data-checked:opacity-100" />
                </span>
                <span className="font-display font-semibold">{o.label}</span>
                {o.recommended && (
                  <span className="rounded-full border-[1.5px] border-current px-1.5 text-[11px] font-medium whitespace-nowrap">
                    agent recommends
                  </span>
                )}
              </span>
              {o.description && <span className="mt-0.5 block pl-6 text-xs opacity-85">{o.description}</span>}
            </Radio>
          ))}
        </RadioGroup>
      )}
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        {decision.allow_text && (
          <Textarea
            value={text}
            onValueChange={(next) => setText(next)}
            submitShortcut="mod+enter"
            onSubmit={send}
            autoResize
            rows={hasOptions ? 1 : 2}
            placeholder={hasOptions ? "Add a note for the agent (optional)" : "Your answer"}
            aria-label={hasOptions ? `Note for ${decision.code}` : `Your answer to ${decision.code}`}
            data-testid="answer-text"
            className="max-h-48 w-full min-w-0 flex-1 md:min-h-[38px] resize-y rounded-xl border-2 border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint"
          />
        )}
        <Button kind="answer" disabled={!canSend} onClick={send} data-testid="answer-submit" className="max-sm:w-full">
          {answer.isPending ? "Sending…" : "Send answer"}
        </Button>
      </div>
      {answer.isError && <ErrorNote>{errorMessage(answer.error)}</ErrorNote>}
    </div>
  );
}

function AnswerSummary({ decision }: { decision: Decision }) {
  const chosen = decision.options.find((o) => o.key === decision.answer_option);
  const choice = chosen?.label ?? decision.answer_option ?? null;
  return (
    <div className="text-sm" data-testid="dc-answer">
      <span className="text-muted">
        {decision.answered_by === "standing_answer" ? "Your standing answer took: " : "You answered: "}
      </span>
      {choice && <span className="font-display font-semibold">{choice}</span>}
      {decision.answer_text && (
        <span className={cx(choice ? "text-muted" : "font-medium")}>
          {choice ? " – " : ""}“{decision.answer_text}”
        </span>
      )}
    </div>
  );
}

/** Who is speaking in the bubble: "Claude asks", from the session id `<agent>:<native id>`. */
function asker(decision: Decision): string {
  const id = decision.asked_by;
  if (!id) return "Agent";
  const i = id.indexOf(":");
  return agentLabel(i < 0 ? id : id.slice(0, i));
}

interface Props {
  decision: Decision;
  /** The inbox message carrying the answer, when the page has it (adds delivery attempts). */
  message?: Message;
  /** Show which project the decision belongs to (home screen). */
  showProject?: boolean;
  /** Code of the plan holding the item the question is about, for a precise roadmap link. */
  planCode?: string;
  /** Drawn inside the roadmap, under the item it is about: that one need not be named again. */
  gate?: boolean;
  focused?: boolean;
  /** Colour theme of the decision's project, so the question is recognised by its colour. */
  theme?: string | null;
}

/** An agent's question as a speech bubble, with the answer form or the answer and its delivery trail. */
export function DecisionCard({ decision, message, showProject, planCode, gate, focused, theme }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const open = decision.status === "open";
  const longContext = decision.context.length > 320;
  const mood: Mood = open ? "asking" : decision.status === "answered" ? "happy" : "offline";
  const who = asker(decision);

  useEffect(() => {
    if (focused) ref.current?.scrollIntoView?.({ block: "center", behavior: "smooth" });
  }, [focused]);

  return (
    <div
      ref={ref}
      id={`decision-${decision.project_handle}-${decision.code}`}
      data-testid={`decision-${decision.code}`}
      data-project={decision.project_handle}
      data-status={decision.status}
      data-focused={focused ? "true" : undefined}
      data-theme-name={theme ?? undefined}
      style={themeScope(theme) as CSSProperties}
      className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-start sm:gap-3"
    >
      <div className="flex shrink-0 items-center gap-2 sm:w-12 sm:flex-col sm:gap-0.5 sm:pt-1.5">
        <AgentFace mood={mood} size={gate ? 30 : 38} title={`${who}, ${open ? "waiting on you" : decision.status}`} />
        <span className="font-display text-[11px] leading-tight font-medium text-muted sm:text-center">
          {who} {open ? "asks" : "asked"}
        </span>
      </div>

      <div
        className={cx(
          "bubble min-w-0 flex-1",
          open ? "sticker-warn" : "sticker-sm",
          focused && "outline-3 outline-offset-2 outline-accent",
        )}
      >
        <div className="space-y-2 px-3 py-2.5 sm:px-3.5">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
            {showProject && (
              <Link
                to={`/p/${decision.project_handle}/decisions?d=${decision.code}`}
                data-testid="dc-project"
                className={cx("inline-flex items-baseline gap-1.5 font-display font-semibold text-fg hover:underline", TAP)}
              >
                {decision.project_name}
                <Ref>{decision.project_handle}</Ref>
              </Link>
            )}
            {!gate && decision.item_path && decision.item_title && (
              <span className="inline-flex min-w-0 items-baseline gap-1">
                <span>{decision.blocking ? "blocks" : "about"}</span>
                <Link
                  to={itemUrl(decision.project_handle, decision.item_path, planCode)}
                  data-testid="dc-item"
                  className={cx("min-w-0 text-fg hover:underline", TAP)}
                >
                  <Titled title={decision.item_title} code={decision.item_path} />
                </Link>
              </span>
            )}
            {gate && (
              <span className={cx("font-display font-semibold", decision.blocking ? "text-warn" : "text-fg")}>
                {decision.blocking ? "Gate: this item waits for your decision" : "A question about this item"}
              </span>
            )}
            {!decision.blocking && <span>not blocking</span>}
            <span className="ml-auto flex flex-wrap items-center justify-end gap-2">
              {open ? (
                <Pill tone="warn" title={`Asked ${fmtDateTime(decision.created_at)}`} data-testid="dc-waiting">
                  waiting <Since iso={decision.created_at} />
                </Pill>
              ) : decision.status === "answered" && decision.answered_by === "standing_answer" ? (
                <Pill tone="info" title={STANDING_EXPLAINED} data-testid="dc-auto-answered">
                  answered by your standing answer
                </Pill>
              ) : decision.status === "answered" ? (
                <Pill tone="ok">answered</Pill>
              ) : (
                <Pill tone="faint">withdrawn</Pill>
              )}
            </span>
          </div>

          <h3 className="text-base leading-snug font-semibold" data-testid="dc-question">
            <Titled title={decision.question} code={decision.code} codeTitle={`Decision ${decision.code}`} />
          </h3>

          {decision.context &&
            (longContext ? (
              <Fold testId="dc-context-toggle" summary="Background from the agent">
                <div className="mt-1 text-sm text-muted">
                  <Markdown>{decision.context}</Markdown>
                </div>
              </Fold>
            ) : (
              <div className="text-sm text-muted">
                <Markdown>{decision.context}</Markdown>
              </div>
            ))}

          {open && autoAnswerLine(decision) && (
            <p className="text-xs font-medium text-info" data-testid="dc-auto-at" title={STANDING_EXPLAINED}>
              {autoAnswerLine(decision)}
            </p>
          )}
          {open && <AnswerForm decision={decision} />}

          {decision.status === "answered" && (
            <div className="space-y-2 border-t-2 border-dashed border-line pt-2">
              <AnswerSummary decision={decision} />
              {decision.delivery && (
                <DeliveryTrail
                  startLabel="Answered"
                  startAt={decision.answered_at}
                  status={decision.delivery.status}
                  via={decision.delivery.via ?? message?.delivered_via}
                  session={decision.delivery.session ?? message?.delivered_to}
                  deliveredAt={message?.delivered_at ?? decision.delivery.at}
                  ackedAt={message?.acked_at ?? (decision.delivery.status === "acked" ? decision.delivery.at : null)}
                  attempts={message?.attempts}
                />
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
