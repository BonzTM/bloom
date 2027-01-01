import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ConfirmPanel } from "../../../components/confirm-panel.js";
import { When } from "../../../components/when.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { accessDenial, ApiError } from "../../../lib/api/errors.js";
import { useNow } from "../../../lib/react/use-now.js";
import { formatSecond } from "../../../lib/when.js";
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
      value={
        created === undefined ? null : (
          <OneTimeLink
            heading={`Key for ${created.api_key.name}`}
            what="key"
            link={created.key}
            onDismiss={() => {
              setCreated(undefined);
            }}
          >
            <p>
              Copy the key now. Bloom keeps no copy and cannot show it again.
            </p>
            <p>
              <code>{created.key}</code>
            </p>
          </OneTimeLink>
        )
      }
      onRevoked={(id) => {
        setCreated((shown) => (shown?.api_key.id === id ? undefined : shown));
      }}
    >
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
  // The value of a new key. It stays when the list is denied, because nothing can show
  // it again.
  value?: ReactNode;
  onRevoked?: (id: string) => void;
  children?: ReactNode;
}>;

function ApiKeySection({
  viewerId,
  accountId,
  intro,
  empty,
  value = null,
  onRevoked,
  children,
}: ApiKeySectionProps): ReactNode {
  const id = useId();
  const keys = useApiKeys(viewerId, accountId);
  const denied = describeDenied(keys.error);
  return (
    <section aria-labelledby={`${id}-heading`} className="card">
      <h2 id={`${id}-heading`}>API keys</h2>
      <p className="section-intro">{intro}</p>
      {keys.status === "pending" ? (
        <AsyncStatus>Loading the API keys…</AsyncStatus>
      ) : null}
      {denied === undefined ? null : <p role="alert">{denied}</p>}
      {keys.status === "error" && denied === undefined ? (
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
      {denied === undefined ? (
        <>
          {keys.data?.length === 0 ? <p>{empty}</p> : null}
          <KeyList
            keys={keys.data ?? []}
            accountId={accountId}
            onRevoked={onRevoked}
          />
        </>
      ) : null}
      {value}
      {denied === undefined ? children : null}
    </section>
  );
}

// Somebody with fewer permissions than the owner of the keys cannot see them. What was
// read before must go then, also when the access is lost while the page is open.
function describeDenied(error: unknown): string | undefined {
  if (error instanceof ApiError && error.code === "permission_not_held") {
    return "This account has permissions that you do not have, so you cannot see or revoke its keys.";
  }
  return accessDenial(error) === undefined
    ? undefined
    : "You may not see these keys any more.";
}

function KeyList({
  keys,
  accountId,
  onRevoked,
}: Readonly<{
  keys: readonly ApiKey[];
  accountId: string | undefined;
  onRevoked: ((id: string) => void) | undefined;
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
          revoke.mutate(
            async (api) => {
              await api.revokeApiKey(accountId, asking.id);
              onRevoked?.(asking.id);
            },
            {
              onSuccess: () => {
                setAsking(undefined);
              },
            },
          );
        }}
      >
        It was created {formatSecond(asking.created_at)}. Each script with this
        key stops at its next call. This cannot be undone.
      </ConfirmPanel>
    );
  }
  return (
    <ul className="entry-list">
      {keys.map((key) => (
        <li key={key.id}>
          <span>
            {key.name}
            <KeyTimes apiKey={key} />
          </span>
          <button
            type="button"
            onClick={() => {
              setAsking(key);
            }}
          >
            Revoke
            <span className="visually-hidden">
              {` ${key.name}, created ${formatSecond(key.created_at)}`}
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}

// A key can end while the page is open. The clock of this computer can also be behind, and
// then the server knows it first.
function KeyTimes({ apiKey }: Readonly<{ apiKey: ApiKey }>): ReactNode {
  const end =
    apiKey.expires_at === null ? undefined : Date.parse(apiKey.expires_at);
  const now = useNow(end);
  const ended = apiKey.expired || (end !== undefined && end <= now);
  return (
    <>
      {ended ? (
        <>
          {" "}
          <span className="badge badge-danger">Expired</span>
        </>
      ) : null}
      <span className="row-detail">
        created <When at={apiKey.created_at} />,{" "}
        {apiKey.expires_at === null ? (
          "never ends"
        ) : (
          <>
            {ended ? "ended" : "ends"}{" "}
            <When at={apiKey.expires_at} past={ended} />
          </>
        )}
      </span>
    </>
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
    // The value goes on at once. Nothing can show it again, so it must not wait for the
    // list, and not get lost with this form.
    create.mutate(async (api) => {
      const key = await api.createApiKey(text, lifetime);
      onDone(key);
      return key;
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
          disabled={create.isPending}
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
