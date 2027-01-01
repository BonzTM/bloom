import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { When } from "../../../components/when.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import { OneTimeLink } from "../../people/components/one-time-link.js";
import {
  API_KEY_LIFETIMES,
  apiKeyLifetimeSchema,
  type ApiKey,
  type CreatedApiKey,
} from "../api/accounts-schemas.js";
import { useAccountChange, useApiKeys } from "../hooks/accounts-queries.js";

// The keys of the signed-in person, and the form for a new one.
export function OwnApiKeys({
  viewerId,
}: Readonly<{ viewerId: string }>): ReactNode {
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<CreatedApiKey>();
  return (
    <ApiKeySection
      viewerId={viewerId}
      accountId={undefined}
      empty="You have no API keys."
      intro={
        <>
          A script signs in with an API key and can do everything that you can,
          except end sessions, or change how or whether anybody signs in. Your
          keys stop while your account is disabled, and work again when it is
          enabled. A new password does not end them: revoke a key that you do
          not know.
        </>
      }
    >
      {created === undefined ? null : (
        <OneTimeLink
          heading={`Key for ${created.api_key.name}`}
          what="key"
          link={created.key}
          onDismiss={() => {
            setCreated(undefined);
          }}
        >
          <p>Copy the key now. Bloom keeps no copy and cannot show it again.</p>
          <p>
            <code>{created.key}</code>
          </p>
        </OneTimeLink>
      )}
      {open ? (
        <NewKeyForm
          onDone={(key) => {
            setOpen(false);
            setCreated(key);
          }}
        />
      ) : (
        <button
          type="button"
          onClick={() => {
            setCreated(undefined);
            setOpen(true);
          }}
        >
          Create API key
        </button>
      )}
    </ApiKeySection>
  );
}

// The keys of somebody else, for a person who manages accounts.
export function AccountApiKeys({
  viewerId,
  account,
}: Readonly<{
  viewerId: string;
  account: Readonly<{ id: string; username: string }>;
}>): ReactNode {
  return (
    <ApiKeySection
      viewerId={viewerId}
      accountId={account.id}
      empty={`${account.username} has no API keys.`}
      intro={
        <>
          Each key acts as {account.username}. All of them stop while the
          account is disabled, and work again when it is enabled. To end a key
          for good, revoke it.
        </>
      }
    />
  );
}

type ApiKeySectionProps = Readonly<{
  viewerId: string;
  // Undefined for the signed-in person.
  accountId: string | undefined;
  intro: ReactNode;
  empty: string;
  children?: ReactNode;
}>;

function ApiKeySection({
  viewerId,
  accountId,
  intro,
  empty,
  children,
}: ApiKeySectionProps): ReactNode {
  const id = useId();
  const keys = useApiKeys(viewerId, accountId);
  const forbidden = describeForbidden(keys.error);
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>API keys</h2>
      <p className="section-intro">{intro}</p>
      {keys.status === "pending" ? (
        <AsyncStatus>Loading the API keys…</AsyncStatus>
      ) : null}
      {forbidden === undefined ? null : <p role="alert">{forbidden}</p>}
      {keys.status === "error" && forbidden === undefined ? (
        <>
          <AsyncStatus kind="alert">
            The API keys could not be loaded.
          </AsyncStatus>
          <button
            type="button"
            onClick={() => {
              void keys.refetch();
            }}
          >
            Retry
          </button>
        </>
      ) : null}
      {keys.data?.length === 0 ? <p>{empty}</p> : null}
      <KeyList keys={keys.data ?? []} accountId={accountId} />
      {children}
    </section>
  );
}

// Somebody with fewer permissions than the owner of the keys cannot see them.
function describeForbidden(error: unknown): string | undefined {
  return error instanceof ApiError && error.code === "permission_not_held"
    ? "This account has permissions that you do not have, so you cannot see or revoke its keys."
    : undefined;
}

function KeyList({
  keys,
  accountId,
}: Readonly<{
  keys: readonly ApiKey[];
  accountId: string | undefined;
}>): ReactNode {
  const revoke = useAccountChange();
  const [asking, setAsking] = useState<ApiKey>();
  const error = describeAuthorityError(
    revoke.error,
    "The key could not be revoked. Please try again.",
  );
  if (asking !== undefined) {
    return (
      <ConfirmPanel
        title={`Revoke ${asking.name}?`}
        confirmLabel="Revoke"
        pending={revoke.isPending}
        error={error}
        onCancel={() => {
          revoke.reset();
          setAsking(undefined);
        }}
        onConfirm={() => {
          revoke.mutate((api) => api.revokeApiKey(accountId, asking.id), {
            onSuccess: () => {
              setAsking(undefined);
            },
          });
        }}
      >
        Each script with this key stops at its next call. This cannot be undone.
      </ConfirmPanel>
    );
  }
  return (
    <ul className="entry-list">
      {keys.map((key) => (
        <li key={key.id}>
          <span>
            {key.name}
            {key.expired ? (
              <>
                {" "}
                <span className="badge badge-danger">Expired</span>
              </>
            ) : null}
            <span className="row-detail">
              created <When at={key.created_at} />,{" "}
              {key.expires_at === null ? (
                "never ends"
              ) : (
                <>
                  {key.expired ? "ended" : "ends"} <When at={key.expires_at} />
                </>
              )}
            </span>
          </span>
          <button
            type="button"
            onClick={() => {
              setAsking(key);
            }}
          >
            Revoke<span className="visually-hidden"> {key.name}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

function NewKeyForm({
  onDone,
}: Readonly<{
  onDone: (created: CreatedApiKey | undefined) => void;
}>): ReactNode {
  const id = useId();
  const create = useAccountChange<CreatedApiKey>();
  const [missing, setMissing] = useState(false);
  const refused =
    create.error instanceof ApiError
      ? create.error.fields.find((item) => item.field === "name")?.message
      : undefined;
  const nameError = missing ? "Enter a name." : refused;
  const summary =
    refused === undefined
      ? describeAuthorityError(
          create.error,
          "The key could not be created. Please try again.",
        )
      : undefined;

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (create.isPending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const name = data.get("name");
    const text = typeof name === "string" ? name.trim() : "";
    setMissing(text === "");
    if (text === "") {
      return;
    }
    const lifetime = apiKeyLifetimeSchema.parse(data.get("lifetime"));
    create.mutate((api) => api.createApiKey(text, lifetime), {
      onSuccess: onDone,
    });
  }

  return (
    <form
      aria-label="Create API key"
      aria-busy={create.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      {summary === undefined ? null : <p role="alert">{summary}</p>}
      <label htmlFor={`${id}-name`}>Name</label>
      <input
        id={`${id}-name`}
        name="name"
        type="text"
        maxLength={100}
        autoComplete="off"
        aria-invalid={nameError !== undefined}
        aria-describedby={fieldErrorId(id, "name")}
      />
      <FieldError formId={id} field="name" message={nameError} />
      <label htmlFor={`${id}-lifetime`}>Ends</label>
      <select id={`${id}-lifetime`} name="lifetime" defaultValue="1y">
        {Object.entries(API_KEY_LIFETIMES).map(([value, label]) => (
          <option key={value} value={value}>
            {label}
          </option>
        ))}
      </select>
      <span className="row-actions">
        <button
          type="submit"
          className="btn-primary"
          disabled={create.isPending}
        >
          {create.isPending ? "Creating…" : "Create"}
        </button>
        <button
          type="button"
          className="btn-ghost"
          onClick={() => {
            onDone(undefined);
          }}
        >
          Cancel
        </button>
      </span>
    </form>
  );
}
