import { useCallback, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import {
  CreateNote,
  CreatePanel,
  useCreateFlow,
} from "../../../components/create-flow.js";
import { accessDenial } from "../../../lib/api/errors.js";
import { useSessionRecheck } from "../../auth/hooks/auth-queries.js";
import {
  ActionFailed,
  LoadFailed,
  RefreshFailed,
} from "../../requests/components/list-states.js";
import type { DefinitionState } from "../api/indexer-schemas.js";
import {
  useDefinitionChange,
  useDefinitions,
} from "../hooks/definitions-queries.js";
import { DefinitionFacts, DefinitionProgress } from "./definition-facts.js";
import { SourceForm, UploadForm } from "./definition-forms.js";
import { describeDefinitionError } from "./definition-input.js";

// The section itself sends nothing. Each form sends for itself.
const NOTHING_SENT = { isPending: false, reset: () => undefined };

type Change = "source" | "upload";

// The definitions of sites without an API: where they come from, and what is there.
export function DefinitionsSection({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const definitions = useDefinitions(accountId);
  const again = useDefinitionChange(accountId);
  const flow = useCreateFlow<Change>(NOTHING_SENT);
  useSessionRecheck(
    [definitions, again].some(({ error }) => accessDenial(error) !== undefined),
    Math.max(definitions.errorUpdatedAt, again.submittedAt),
  );
  const state = definitions.data;
  const change = flow.draft?.subject;
  return (
    <>
      {state === undefined || change === undefined ? null : (
        <CreatePanel
          key={flow.draft?.key}
          heading={
            change === "source" ? "Change the source" : "Upload definitions"
          }
        >
          {change === "source" ? (
            <SourceEditor
              accountId={accountId}
              source={state.source}
              onSaved={flow.finish}
              onCancel={flow.cancel}
            />
          ) : (
            <UploadEditor
              accountId={accountId}
              onSaved={flow.finish}
              onCancel={flow.cancel}
            />
          )}
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      <section aria-label="Definitions" className="card definitions">
        <h2>Definitions</h2>
        <p>
          A definition tells Bloom how to read a site without an API. You cannot
          add such a site yet.
        </p>
        {state === undefined ? (
          definitions.isError ? (
            <LoadFailed noun="definitions" onRetry={definitions.refetch} />
          ) : (
            <AsyncStatus>Loading definitions…</AsyncStatus>
          )
        ) : (
          <>
            {definitions.isError ? (
              <RefreshFailed
                noun="definitions"
                retrying={definitions.isRefetching}
                onRetry={definitions.refetch}
              />
            ) : null}
            <ActionFailed summary={describeDefinitionError(again.error)} />
            <DefinitionProgress state={state} />
            {state.set === undefined ? null : (
              <DefinitionFacts set={state.set} />
            )}
            <div className="form-actions">
              {state.failure === undefined ? null : (
                <button
                  type="button"
                  aria-disabled={again.isPending}
                  onClick={() => {
                    if (!again.isPending) {
                      const source = sameSource(state.source);
                      again.mutate((api) => api.setDefinitionSource(source));
                    }
                  }}
                >
                  Try again now
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  flow.open("source");
                }}
              >
                Change source
              </button>
              <button
                type="button"
                onClick={() => {
                  flow.open("upload");
                }}
              >
                Upload a file
              </button>
            </div>
          </>
        )}
      </section>
    </>
  );
}

// Saving the source again makes Bloom get its definitions at once.
function sameSource({
  address,
  allowed_hosts,
  is_default,
}: DefinitionState["source"]) {
  return is_default
    ? { address: null, allowed_hosts: [] }
    : { address, allowed_hosts };
}

type EditorProps = Readonly<{
  accountId: string;
  onSaved: (note: string) => void;
  onCancel: () => void;
}>;

// A form with what it sent, so that closing it drops its error.
function SourceEditor({
  accountId,
  source,
  onSaved,
  onCancel,
}: EditorProps & Readonly<{ source: DefinitionState["source"] }>): ReactNode {
  const save = useDefinitionChange(accountId);
  useSessionRecheck(accessDenial(save.error) !== undefined, save.submittedAt);
  return (
    <SourceForm
      source={source}
      pending={save.isPending}
      serverError={save.error}
      onSubmit={(input) => {
        save.mutate(
          (api) => api.setDefinitionSource(input),
          () => {
            onSaved("Saved the source.");
          },
        );
      }}
      onCancel={onCancel}
    />
  );
}

function UploadEditor({
  accountId,
  onSaved,
  onCancel,
}: EditorProps): ReactNode {
  const upload = useDefinitionChange(accountId);
  useSessionRecheck(
    accessDenial(upload.error) !== undefined,
    upload.submittedAt,
  );
  const uploaded = useCallback(
    ({ set }: DefinitionState) => {
      onSaved(
        set?.definitions === 1
          ? "Uploaded 1 definition."
          : `Uploaded ${(set?.definitions ?? 0).toLocaleString("en")} definitions.`,
      );
    },
    [onSaved],
  );
  return (
    <UploadForm
      pending={upload.isPending}
      serverError={upload.error}
      onSubmit={(file) => {
        upload.mutate((api) => api.uploadDefinitions(file), uploaded);
      }}
      onCancel={onCancel}
    />
  );
}
