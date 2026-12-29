import { useEffect, useRef, useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import { Radio, RadioGroup } from "@ui-sdk/react/radio";
import { Textarea } from "@ui-sdk/react/textarea";
import { errorMessage, type Decision, type Message } from "../api/client";
import { useAnswerDecision, useAskRevision, useDismissDecisions } from "../api/queries";
import { cx } from "../lib/cx";
import { DISMISS, type DismissReason } from "../lib/dismiss";
import { itemUrl } from "../lib/items";
import { usePictures, wordsFor } from "../lib/pictures";
import { autoAnswerLine, STANDING_EXPLAINED } from "../lib/standing";
import { agentLabel } from "../lib/status";
import { themeScope } from "../lib/themes";
import { Ago, fmtDateTime, Since } from "../lib/time";
import { AgentFace, type Mood } from "./Bot";
import { AskedBefore } from "./AskedBefore";
import { DeliveryTrail } from "./DeliveryTrail";
import { MakeRule } from "./MakeRule";
import { withSaidBefore } from "./SaidBeforeMenu";
import { DismissMenu } from "./DismissMenu";
import { Fold, toast } from "./kit";
import { Markdown } from "./Markdown";
import { OffFormat } from "./OffFormat";
import { PictureTray, SentPictures } from "./Pictures";
import { Button, ErrorNote, Pill, Ref, TAP, Titled } from "./ui";

/** Options to pick from, an optional note, one explicit send: nothing is sent by a stray tap. */
function AnswerForm({ decision, openInProject }: { decision: Decision; openInProject?: string[] }) {
  const answer = useAnswerDecision();
  const dismiss = useDismissDecisions();
  const [option, setOption] = useState<string | null>(null);
  const [text, setText] = useState("");
  const revise = useAskRevision();
  const [asking, setAsking] = useState(false);
  const [wish, setWish] = useState("");
  // Screenshots that go with the answer, and those that go with a request for a revision.
  const shown = usePictures(decision.project_handle);
  const proof = usePictures(decision.project_handle);
  const hasOptions = decision.options.length > 0;
  const trimmed = text.trim();
  // A picture can be the whole answer where the agent takes words: then it goes with a word that says so.
  const pictureOnly = option === null && trimmed.length === 0 && decision.allow_text && shown.ids.length > 0;
  const canSend = !answer.isPending && !dismiss.isPending && !shown.busy && (option !== null || trimmed.length > 0 || pictureOnly);

  const send = () => {
    if (!canSend) return;
    answer.mutate(
      { id: decision.id, option: option ?? undefined, text: pictureOnly ? wordsFor(shown.ids.length) : trimmed || undefined, version: decision.version, pictures: shown.ids },
      {
        onSuccess: () => {
          shown.clear();
          toast.success("Answer sent", { description: "It is on its way to the agent." });
        },
      },
    );
  };

  const sendBack = () => {
    const words = wish.trim() || (proof.ids.length > 0 ? wordsFor(proof.ids.length) : "");
    if (!words || revise.isPending || proof.busy) return;
    revise.mutate(
      { id: decision.id, text: words, pictures: proof.ids },
      {
        onSuccess: () => {
          setAsking(false);
          setWish("");
          proof.clear();
          toast.success("Revision asked for", { description: "The agent comes back with the question in a new version, under the same code." });
        },
      },
    );
  };

  const close = (ids: string[], reason: DismissReason) => {
    const several = ids.length > 1;
    dismiss.mutate(
      // What is written here is about this question, so it does not go along with the others.
      { ids, reason, note: several ? undefined : trimmed || undefined },
      {
        onSuccess: () =>
          toast.success(several ? `${ids.length} questions closed` : "Question closed", { description: DISMISS[reason].hint }),
      },
    );
  };

  return (
    <div className="space-y-2" data-testid="answer-form" onPaste={asking ? undefined : shown.onPaste} onDrop={asking ? undefined : shown.onDrop}>
      <AskedBefore
        decision={decision}
        label="Use it again"
        onSame={(same) => {
          setOption(same.option ?? null);
          // What is written already stays: the words of then come after it, once.
          setText((prev) => (same.text === "" || prev.includes(same.text) ? prev : withSaidBefore(prev, same.text)));
        }}
      />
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
              className="control pressable group max-w-full rounded-xl bg-panel px-3 py-1.5 text-left text-sm text-fg max-sm:w-full data-checked:border-accent data-checked:bg-accent-soft"
            >
              <span className="flex items-center gap-2">
                <span
                  aria-hidden
                  className="grid size-4 shrink-0 place-items-center rounded-full border border-current"
                >
                  <span className="size-1.5 rounded-full bg-current opacity-0 group-data-checked:opacity-100" />
                </span>
                <span className="font-semibold">{o.label}</span>
                {o.recommended && (
                  <span className="text-xs font-normal whitespace-nowrap opacity-80">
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
            className="max-h-48 w-full min-w-0 flex-1 md:min-h-[38px] resize-y rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]"
          />
        )}
        <Button kind="primary" disabled={!canSend} onClick={send} data-testid="answer-submit" className="max-sm:w-full">
          {answer.isPending ? "Sending…" : "Send answer"}
        </Button>
        {decision.status === "open" && (
          <Button
            data-testid="dc-revise"
            aria-expanded={asking}
            title="Not to be answered as it stands: ask the agent for a revised version"
            disabled={answer.isPending || dismiss.isPending}
            onClick={() => {
              // What is written as a note is most likely what is missing: it goes along, once.
              if (!asking && !wish && trimmed) setWish(trimmed);
              setAsking((on) => !on);
            }}
            className="max-sm:w-full"
          >
            Ask for a revision
          </Button>
        )}
        {decision.status === "open" && (
          <DismissMenu
            decision={decision}
            openInProject={openInProject ?? [decision.id]}
            disabled={answer.isPending || dismiss.isPending}
            onDismiss={close}
          />
        )}
      </div>
      <PictureTray pictures={shown} hint />
      {asking && (
        <div className="space-y-2 border-t border-line pt-2" data-testid="revision-form" onPaste={proof.onPaste} onDrop={proof.onDrop}>
          <p className="text-xs text-muted">
            The agent gets your words and comes back with this question in a new version. It keeps its code, <Ref strong>{decision.code}</Ref>, and waits on the agent until then.
          </p>
          <Textarea
            value={wish}
            onValueChange={(next) => setWish(next)}
            submitShortcut="mod+enter"
            onSubmit={sendBack}
            autoFocus
            autoResize
            rows={2}
            maxLength={4000}
            placeholder="What do you want to know first, or what should be different?"
            aria-label={`What to revise in ${decision.code}`}
            data-testid="revision-text"
            className="max-h-48 w-full min-w-0 resize-y rounded-xl border border-ink bg-panel px-2.5 py-1.5 text-sm text-fg placeholder:text-faint max-md:text-[1rem]"
          />
          <PictureTray pictures={proof} hint />
          <div className="flex flex-wrap gap-2">
            <Button small kind="primary" data-testid="revision-send" className="max-md:min-h-11 max-md:px-3.5" disabled={(!wish.trim() && proof.ids.length === 0) || revise.isPending || proof.busy} onClick={sendBack}>
              {revise.isPending ? "Sending…" : "Send it back"}
            </Button>
            <Button small kind="ghost" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAsking(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {answer.isError && <ErrorNote>{errorMessage(answer.error)}</ErrorNote>}
      {dismiss.isError && <ErrorNote>{errorMessage(dismiss.error)}</ErrorNote>}
      {revise.isError && <ErrorNote>{errorMessage(revise.error)}</ErrorNote>}
    </div>
  );
}

/** What a revised question says of itself: what the human asked for, what changed, and the versions before. */
function Revised({ decision }: { decision: Decision }) {
  const answers = decision.revision && decision.revision.answered_in === decision.version ? decision.revision : null;
  return (
    <div className="space-y-1.5 text-sm" data-testid="dc-changed">
      {answers && (
        <>
          <p className="break-words">
            <span className="font-semibold">You asked:</span> {answers.text}
          </p>
          <SentPictures pictures={answers.pictures} />
        </>
      )}
      {decision.what_changed && (
        // An agent's words: shown as text, never as markup.
        <p className="break-words">
          <span className="font-semibold">What changed:</span> {decision.what_changed}
        </p>
      )}
      {decision.earlier.length > 0 && (
        <Fold testId="dc-earlier-toggle" summary={decision.earlier.length === 1 ? "The version before" : `The ${decision.earlier.length} versions before`}>
          <ol className="mt-1.5 space-y-3" data-testid="dc-earlier">
            {[...decision.earlier].reverse().map((v) => (
              <li key={v.version} className="space-y-1 text-muted">
                <p className="text-xs">
                  <span className="font-semibold text-fg">Version {v.version}</span> · asked <Ago iso={v.at} />
                  {v.what_changed ? ` · ${v.what_changed}` : ""}
                </p>
                <p className="font-medium break-words text-fg">{v.question}</p>
                {v.context && (
                  <div className="text-sm">
                    <Markdown>{v.context}</Markdown>
                  </div>
                )}
                {v.options.length > 0 && (
                  <ul className="list-disc pl-5 text-sm">
                    {v.options.map((o) => (
                      <li key={o.key}>
                        {o.label}
                        {o.recommended ? " (recommended then)" : ""}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            ))}
          </ol>
        </Fold>
      )}
    </div>
  );
}

/** The human sent the question back and the agent has it: what they asked, what became of it, and the way to answer all the same. */
function SentBack({ decision, openInProject }: { decision: Decision; openInProject?: string[] }) {
  const [anyway, setAnyway] = useState(false);
  const asked = decision.revision!;
  return (
    <div className="space-y-2 border-t border-line pt-2" data-testid="dc-revision">
      <p className="text-sm break-words">
        <span className="font-semibold">You asked for a revision</span> <Ago iso={asked.asked_at} />: {asked.text}
      </p>
      <SentPictures pictures={asked.pictures} />
      {asked.delivery && (
        <DeliveryTrail
          startLabel="Sent back"
          startAt={asked.asked_at}
          status={asked.delivery.status}
          via={asked.delivery.via}
          session={asked.delivery.session}
          deliveredAt={asked.delivery.status === "queued" ? null : asked.delivery.at}
          ackedAt={asked.delivery.status === "acked" ? asked.delivery.at : null}
          reply={asked.delivery.reply}
        />
      )}
      {anyway ? (
        <AnswerForm decision={decision} openInProject={openInProject} />
      ) : (
        <Button small kind="ghost" data-testid="dc-answer-anyway" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setAnyway(true)}>
          Answer it as it is
        </Button>
      )}
    </div>
  );
}

const WHO_ANSWERED = {
  human: "You answered: ",
  standing_answer: "Your standing answer took: ",
  chat: "What the agent noted from the chat: ",
};

/**
 * The form for a question that is closed although the human never answered it here: one they
 * dismissed, or one whose answer an agent wrote down for them.
 */
function AnswerAfterAll({ decision, label }: { decision: Decision; label: string }) {
  const [open, setOpen] = useState(false);
  if (open) return <AnswerForm decision={decision} />;
  return (
    <Button small data-testid="dc-answer-after-all" className="max-md:min-h-11 max-md:px-3.5" onClick={() => setOpen(true)}>
      {label}
    </Button>
  );
}

/** What was answered, as plain text. */
function answerWords(decision: Decision): string {
  const choice = decision.options.find((o) => o.key === decision.answer_option)?.label ?? decision.answer_option;
  return [choice, decision.answer_text].filter(Boolean).join(": ");
}

function AnswerSummary({ decision }: { decision: Decision }) {
  const chosen = decision.options.find((o) => o.key === decision.answer_option);
  const choice = chosen?.label ?? decision.answer_option ?? null;
  return (
    <div className="text-sm" data-testid="dc-answer">
      <span className="text-muted">
        {WHO_ANSWERED[decision.answered_by ?? "human"]}
      </span>
      {choice && <span className="font-semibold">{choice}</span>}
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
  /** Ids of all open questions of the project, to close them together. */
  openInProject?: string[];
  /** Colour theme of the decision's project, so the question is recognised by its colour. */
  theme?: string | null;
}

/** Whether an open question was sent back for a revision and the agent has it: then it does not wait on the human. */
export function sentBackForRevision(d: Pick<Decision, "status" | "revision">): boolean {
  return d.status === "open" && !!d.revision && d.revision.answered_in == null;
}

/** An agent's question as a speech bubble, with the answer form or the answer and its delivery trail. */
export function DecisionCard({ decision, message, showProject, planCode, gate, focused, openInProject, theme }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const open = decision.status === "open";
  // Sent back for a revision: it is open, and the agent has it. Amber and "waiting" are for what the human has.
  const sentBack = sentBackForRevision(decision);
  const dismissed = decision.status === "dismissed";
  const inChat = decision.status === "answered" && decision.answered_by === "chat";
  const longContext = decision.context.length > 320;
  const mood: Mood = sentBack ? "working" : open ? "asking" : decision.status === "answered" ? "happy" : dismissed ? "idle" : "offline";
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
      data-waits={!open ? undefined : sentBack ? "agent" : "human"}
      data-focused={focused ? "true" : undefined}
      data-theme-name={theme ?? undefined}
      style={themeScope(theme) as CSSProperties}
      className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-start sm:gap-3"
    >
      <div className="flex shrink-0 items-center gap-2 sm:w-12 sm:flex-col sm:gap-0.5 sm:pt-1.5">
        <AgentFace mood={mood} size={gate ? 30 : 38} title={`${who}, ${sentBack ? "revising its question" : open ? "waiting on you" : decision.status}`} />
        <span className="text-2xs leading-tight font-medium text-muted sm:text-center">
          {who} {open ? "asks" : "asked"}
        </span>
      </div>

      <div
        className={cx(
          "bubble min-w-0 flex-1",
          open && !sentBack ? "card-warn" : "control",
          focused && "outline-3 outline-offset-2 outline-accent",
        )}
      >
        <div className="space-y-2 px-3 py-2.5 sm:px-3.5">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
            {showProject && (
              <Link
                to={`/p/${decision.project_handle}/decisions?d=${decision.code}`}
                data-testid="dc-project"
                className={cx("inline-flex items-baseline gap-1.5 font-semibold text-fg hover:underline", TAP)}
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
              <span className={cx("font-semibold", decision.blocking && !sentBack ? "text-warn" : "text-fg")}>
                {decision.blocking ? "Gate: this item waits for your decision" : "A question about this item"}
              </span>
            )}
            {!decision.blocking && <span>not blocking</span>}
            <span className="ml-auto flex flex-wrap items-center justify-end gap-2">
              {decision.version > 1 && (
                <Pill tone="faint" data-testid="dc-version" title={decision.revised_at ? `Revised ${fmtDateTime(decision.revised_at)}; it kept its code` : undefined}>
                  Version {decision.version}
                </Pill>
              )}
              {sentBack ? (
                <Pill tone="info" title="You sent it back; the agent comes back with a new version under the same code" data-testid="dc-revision-asked">
                  revision asked, with the agent
                </Pill>
              ) : open ? (
                <Pill tone="warn" title={`Asked ${fmtDateTime(decision.created_at)}`} data-testid="dc-waiting">
                  waiting <Since iso={decision.revised_at ?? decision.created_at} />
                </Pill>
              ) : decision.status === "answered" && decision.answered_by === "standing_answer" ? (
                <Pill tone="info" title={STANDING_EXPLAINED} data-testid="dc-auto-answered">
                  answered by your standing answer
                </Pill>
              ) : inChat ? (
                <Pill tone="ok" title="You answered in the conversation; the agent wrote down what you said" data-testid="dc-chat-answered">
                  answered in the chat
                </Pill>
              ) : decision.status === "answered" ? (
                <Pill tone="ok">answered</Pill>
              ) : dismissed ? (
                <Pill tone="faint">dismissed</Pill>
              ) : (
                <Pill tone="faint" title="The agent took the question back">
                  withdrawn
                </Pill>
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

          <OffFormat kind="question" problems={decision.not_in_format} testId="dc-off-format" />

          {decision.version > 1 && <Revised decision={decision} />}

          {open && autoAnswerLine(decision) && (
            <p className="text-xs font-medium text-info" data-testid="dc-auto-at" title={STANDING_EXPLAINED}>
              {autoAnswerLine(decision)}
            </p>
          )}
          {open && !sentBack && <AnswerForm decision={decision} openInProject={openInProject} />}
          {sentBack && <SentBack decision={decision} openInProject={openInProject} />}

          {(decision.status === "answered" || dismissed) && (
            <div className="space-y-2 border-t border-line pt-2">
              {dismissed ? (
                <p className="text-sm text-muted" data-testid="dc-dismissed">
                  {DISMISS[decision.dismissed_as === "in_chat" ? "in_chat" : "not_needed"].done}
                </p>
              ) : (
                <>
                  <AnswerSummary decision={decision} />
                  <SentPictures pictures={decision.answer_pictures} />
                </>
              )}
              {decision.delivery && !inChat && (
                <DeliveryTrail
                  startLabel={dismissed ? "Dismissed" : "Answered"}
                  startAt={dismissed ? decision.dismissed_at : decision.answered_at}
                  status={decision.delivery.status}
                  via={decision.delivery.via ?? message?.delivered_via}
                  session={decision.delivery.session ?? message?.delivered_to}
                  deliveredAt={message?.delivered_at ?? decision.delivery.at}
                  ackedAt={message?.acked_at ?? (decision.delivery.status === "acked" ? decision.delivery.at : null)}
                  reply={decision.delivery.reply ?? message?.reply}
                  attempts={message?.attempts}
                  message={message?.id}
                  unheeded={message?.unheeded}
                />
              )}
              {decision.status === "answered" && (decision.answered_by ?? "human") === "human" && <MakeRule title={decision.question} text={answerWords(decision)} />}
              {dismissed && <AnswerAfterAll decision={decision} label="Answer here after all" />}
              {inChat && <AnswerAfterAll decision={decision} label="Not what you said? Answer here" />}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
