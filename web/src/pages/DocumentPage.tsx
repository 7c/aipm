import { useSearchParams } from "react-router-dom";
import { ApiError, errorMessage } from "../api/client";
import { usePlanDocument } from "../api/queries";
import { Picker } from "../components/kit";
import { Markdown } from "../components/Markdown";
import { Code, Empty, ErrorNote, Loading, Panel, Titled } from "../components/ui";
import { fmtDateTime } from "../lib/time";
import { AllPlansArchived, PlanSwitcher, useProjectContext, useSelectedPlan } from "./ProjectLayout";

/** The plan as the agent wrote it, with every uploaded version kept. */
export function DocumentPage() {
  const { detail } = useProjectContext();
  const [params, setParams] = useSearchParams();
  const plan = useSelectedPlan(detail);
  const wanted = Number(params.get("v"));
  const version = Number.isInteger(wanted) && wanted > 0 ? wanted : undefined;
  const hasDocument = !!plan && plan.doc_version > 0;
  const doc = usePlanDocument(hasDocument ? plan.id : undefined, version);

  if (!plan) {
    if (detail.plans.length > 0) return <AllPlansArchived detail={detail} />;
    return (
      <Empty title="No plan yet" doodle="plan">
        The plan document appears once an agent uploads a plan for this project.
      </Empty>
    );
  }

  const setVersion = (v: string) => {
    const next = new URLSearchParams(params);
    if (Number(v) === plan.doc_version) next.delete("v");
    else next.set("v", v);
    setParams(next, { replace: true });
  };

  return (
    <div data-testid="document-page" data-plan={plan.code}>
      <PlanSwitcher detail={detail} selected={plan} />
      {!hasDocument ? (
        <Empty title="No document uploaded for this plan" doodle="plan">
          The agent can attach its full plan as markdown when it calls <Code>plan_submit</Code>, or later with{" "}
          <Code>PUT /api/v1/plans/&#123;id&#125;/document</Code>. Each upload is kept as a version.
        </Empty>
      ) : doc.isPending ? (
        <Loading />
      ) : doc.isError ? (
        doc.error instanceof ApiError && doc.error.status === 404 ? (
          <Empty title="That version does not exist" doodle="lost">
            Pick another version of the document.
          </Empty>
        ) : (
          <ErrorNote>{errorMessage(doc.error)}</ErrorNote>
        )
      ) : (
        // In the clear look the document stands on the page itself, in a column that can be read.
        <Panel className="overflow-hidden clear:max-w-3xl clear:overflow-visible clear:rounded-none clear:border-0 clear:bg-transparent">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2 edge-b border-ink bg-neutral-fill px-3.5 py-2 clear:justify-between clear:border-line clear:bg-transparent clear:px-0 clear:pt-0 clear:pb-3">
            <h2 className="min-w-0 text-base font-semibold clear:text-sm">
              <Titled title={plan.title} code={plan.code} />
            </h2>
            <div className="flex items-center gap-2 text-xs sm:ml-auto">
              <span className="text-muted clear:hidden">Version</span>
              <Picker
                small
                label="Document version"
                testId="doc-version"
                value={String(doc.data.version)}
                onChange={setVersion}
                options={[...doc.data.versions]
                  .sort((a, b) => b.version - a.version)
                  .map((v) => ({
                    value: String(v.version),
                    label: `Version ${v.version}${v.version === plan.doc_version ? " (latest)" : ""}`,
                    hint: `uploaded ${fmtDateTime(v.created_at)}`,
                  }))}
              />
            </div>
          </div>
          <div className="px-4 py-4 text-[15px] sm:px-5 clear:px-0 clear:py-6" data-testid="doc-body" data-version={doc.data.version}>
            {doc.data.document.trim() ? (
              <Markdown className="reading">{doc.data.document}</Markdown>
            ) : (
              <p className="text-sm text-muted">This version is empty.</p>
            )}
          </div>
        </Panel>
      )}
    </div>
  );
}
