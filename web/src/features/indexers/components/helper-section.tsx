import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import {
  CreateNote,
  CreatePanel,
  useCreateFlow,
} from "../../../components/create-flow.js";
import { FormFields, useSavingForm } from "../../../components/form-fields.js";
import { accessDenial } from "../../../lib/api/errors.js";
import { useSessionRecheck } from "../../auth/hooks/auth-queries.js";
import {
  LoadFailed,
  RefreshFailed,
} from "../../requests/components/list-states.js";
import {
  ConnectionsNotice,
  ConnectionStatus,
} from "../../system/components/connection-status.js";
import type { Helper } from "../api/indexer-schemas.js";
import { useHelper, useHelperChange } from "../hooks/helper-queries.js";
import { useAnswer } from "./definition-forms.js";
import { describeHelperError, helperAddressProblem } from "./helper-errors.js";
import { siteFields } from "./site-fields.js";
import { isWebAddress } from "./site-input.js";

// The section itself sends nothing. Each form sends for itself.
const NOTHING_SENT = { isPending: false, reset: () => undefined };

// The helper that passes the bot checks of sites: a service that the operator runs.
export function HelperSection({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const state = useHelper(accountId);
  const flow = useCreateFlow<"address" | "remove">(NOTHING_SENT);
  useSessionRecheck(
    accessDenial(state.error) !== undefined,
    state.errorUpdatedAt,
  );
  const helper = state.data?.helper;
  const change = flow.draft?.subject;
  const editor = {
    accountId,
    helper,
    onSaved: flow.finish,
    onCancel: flow.cancel,
  };
  return (
    <>
      {change === "remove" ? (
        <RemoveHelper key={flow.draft?.key} {...editor} />
      ) : change === "address" ? (
        <CreatePanel
          key={flow.draft?.key}
          heading={
            helper === undefined ? "Set up the helper" : "Change the helper"
          }
        >
          <HelperForm {...editor} />
        </CreatePanel>
      ) : null}
      <CreateNote flow={flow} />
      <section aria-label="Bot-check helper" className="card definitions">
        <h2>Bot-check helper</h2>
        <p>
          Some sites check that a person with a browser is there. A helper that
          you run yourself can open such a site in a real browser for Bloom. A
          site uses it only when you choose that in its form.
        </p>
        {state.data === undefined ? (
          state.isError ? (
            <LoadFailed noun="helper" onRetry={state.refetch} />
          ) : (
            <AsyncStatus>Loading the helper…</AsyncStatus>
          )
        ) : (
          <>
            {state.isError ? (
              <RefreshFailed
                noun="helper"
                retrying={state.isRefetching}
                onRetry={state.refetch}
              />
            ) : null}
            {helper === undefined ? (
              <p>No helper is set up.</p>
            ) : (
              <>
                <ConnectionsNotice accountId={accountId} />
                <dl className="facts">
                  <div>
                    <dt>Address</dt>
                    <dd>{helper.address}</dd>
                  </div>
                  <div>
                    <dt>State</dt>
                    <dd>
                      <ConnectionStatus accountId={accountId} id={helper.id} />
                    </dd>
                  </div>
                </dl>
              </>
            )}
            <div className="form-actions">
              <button
                type="button"
                onClick={() => {
                  flow.open("address");
                }}
              >
                {helper === undefined ? "Set up a helper" : "Change the helper"}
              </button>
              {helper === undefined ? null : (
                <button
                  type="button"
                  onClick={() => {
                    flow.open("remove");
                  }}
                >
                  Remove the helper
                </button>
              )}
            </div>
          </>
        )}
      </section>
    </>
  );
}

type EditorProps = Readonly<{
  accountId: string;
  helper: Helper | undefined;
  onSaved: (note: string) => void;
  onCancel: () => void;
}>;

function useHelperSave(accountId: string) {
  const change = useHelperChange(accountId);
  useSessionRecheck(
    accessDenial(change.error) !== undefined,
    change.submittedAt,
  );
  return change;
}

function RemoveHelper({
  accountId,
  onSaved,
  onCancel,
}: EditorProps): ReactNode {
  const change = useHelperSave(accountId);
  return (
    <ConfirmPanel
      title="Remove the helper?"
      confirmLabel="Remove"
      pending={change.isPending}
      error={describeHelperError(change.error)}
      onConfirm={() => {
        change.mutate(
          (api) => api.removeHelper(),
          () => {
            onSaved("Removed the helper.");
          },
        );
      }}
      onCancel={onCancel}
    >
      Bloom forgets its address and what it got from it. A site with a bot check
      does not work then. The form of each site keeps your choice.
    </ConfirmPanel>
  );
}

function HelperForm({
  accountId,
  helper,
  onSaved,
  onCancel,
}: EditorProps): ReactNode {
  const formId = useId();
  const save = useHelperSave(accountId);
  const pending = save.isPending;
  const saving = useSavingForm(pending);
  const answer = useAnswer(save.error);
  const summaryRef = useRef<HTMLDivElement>(null);
  const [problem, setProblem] = useState<string>();
  const summary = describeHelperError(answer.error);
  const shown = problem ?? helperAddressProblem(answer.error);
  const { field, after } = siteFields(
    formId,
    shown === undefined ? {} : { address: shown },
  );
  useEffect(() => {
    if (save.error !== null) {
      summaryRef.current?.focus();
    }
  }, [save.error]);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const entered = new FormData(event.currentTarget).get("address");
    const address = typeof entered === "string" ? entered.trim() : "";
    if (!isWebAddress(address)) {
      setProblem("Enter an address that starts with http:// or https://.");
      const input = event.currentTarget.elements.namedItem("address");
      if (input instanceof HTMLElement) {
        input.focus();
      }
      return;
    }
    let version = "";
    saving.hold();
    save.mutate(
      async (api) => {
        version = (await api.saveHelper(address)).version ?? "";
      },
      () => {
        onSaved(
          version === ""
            ? "Saved the helper. It works."
            : `Saved the helper. It works, and has version ${version}.`,
        );
      },
    );
  }

  return (
    <form
      aria-label="Bot-check helper"
      onSubmit={handleSubmit}
      onChange={() => {
        answer.forget();
        setProblem(undefined);
      }}
      noValidate
      aria-busy={pending}
    >
      {summary === undefined ? null : (
        <div role="alert" tabIndex={-1} ref={summaryRef}>
          <p>{summary}</p>
        </div>
      )}
      <FormFields locked={saving.isSaving}>
        <div>
          <label htmlFor={`${formId}-address`}>Address of the helper</label>
          <input
            {...field("address")}
            type="url"
            autoComplete="off"
            spellCheck={false}
            placeholder="http://192.168.1.20:8191"
            defaultValue={helper?.address}
          />
          {after(
            "address",
            "The address of a FlareSolverr that you run. It must reach the sites from the same public address as Bloom.",
          )}
        </div>
      </FormFields>
      <div className="form-actions">
        <button {...saving.submit} type="submit" className="btn-primary">
          {pending ? "Checking the helper…" : "Check and save"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}
