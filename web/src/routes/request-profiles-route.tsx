import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import type { RequestProfile } from "../features/requests/api/requests-schemas.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  PageHead,
  clearAnswer,
  useCreateFlow,
} from "../components/create-flow.js";
import type { MetadataKeyProvider } from "../features/requests/api/requests-api.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { RequestProfileForm } from "../features/requests/components/request-profile-form.js";
import { RequestProfilesTable } from "../features/requests/components/request-profiles-table.js";
import {
  Connections,
  MissingTmdbToken,
} from "../features/requests/components/provider-key-section.js";
import {
  useDownloadManagers,
  useMetadataKeyPresence,
  useRemoveMetadataKey,
  useRemoveProfile,
  useRequestProfiles,
  useSaveProfile,
  useSetMetadataKey,
} from "../features/requests/hooks/requests-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function RequestProfilesRoute(): ReactNode {
  usePageTitle(pageTitle("Request settings"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes, so a
  // late answer to one account's action can never show under another's.
  if (accountId === undefined) {
    return null;
  }
  return <RequestProfilesPage key={accountId} accountId={accountId} />;
}

function RequestProfilesPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const profiles = useRequestProfiles(accountId);
  const save = useSaveProfile(accountId);
  const remove = useRemoveProfile(accountId);
  const presence = useMetadataKeyPresence(accountId, "tmdb");
  const setKey = useSetMetadataKey(accountId, "tmdb");
  const removeKey = useRemoveMetadataKey(accountId, "tmdb");
  const omdbPresence = useMetadataKeyPresence(accountId, "omdb");
  const setOmdbKey = useSetMetadataKey(accountId, "omdb");
  const removeOmdbKey = useRemoveMetadataKey(accountId, "omdb");
  const managers = useDownloadManagers(accountId);
  const flow = useCreateFlow<RequestProfile>(save);
  const [connection, setConnection] = useState<MetadataKeyProvider>();
  const denial =
    accessDenial(profiles.error) ??
    accessDenial(save.error) ??
    accessDenial(remove.error) ??
    accessDenial(presence.error) ??
    accessDenial(setKey.error) ??
    accessDenial(removeKey.error) ??
    accessDenial(omdbPresence.error) ??
    accessDenial(setOmdbKey.error) ??
    accessDenial(removeOmdbKey.error) ??
    accessDenial(managers.error);
  // The server denied something the cached session says is allowed: the
  // session is gone, or a permission was taken away. Re-reading the session
  // lets the route guard send the person to sign in or off this page.
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      profiles.errorUpdatedAt,
      presence.errorUpdatedAt,
      managers.errorUpdatedAt,
      save.submittedAt,
      remove.submittedAt,
      setKey.submittedAt,
      removeKey.submittedAt,
      omdbPresence.errorUpdatedAt,
      setOmdbKey.submittedAt,
      removeOmdbKey.submittedAt,
    ),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const isEmpty = profiles.data?.pages[0]?.items.length === 0;
  const button = <CreateButton flow={flow}>New profile</CreateButton>;
  return (
    <>
      <PageHead
        title="Request settings"
        intro={
          <>
            A profile says which{" "}
            <Link to="/admin/download-managers">download manager</Link>,
            quality, and folder an approved request gets.
          </>
        }
        action={isEmpty ? undefined : button}
      />
      {presence.data?.configured === false ? (
        <MissingTmdbToken
          onAdd={() => {
            clearAnswer(setKey);
            setConnection("tmdb");
          }}
        />
      ) : null}
      {flow.draft === undefined ? null : (
        <CreatePanel
          key={flow.draft.key}
          heading={
            flow.draft.subject === undefined
              ? "Create a profile"
              : `Edit ${flow.draft.subject.name}`
          }
        >
          <ProfileForm
            accountId={accountId}
            save={save}
            profile={flow.draft.subject}
            managers={managers}
            onSaved={(name) => {
              flow.finish(`Saved ${name}.`);
            }}
            onCancel={flow.cancel}
          />
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      <section aria-label="Request profiles" className="card">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="profiles" onRetry={profiles.refetch} />
        ) : (
          <RequestProfilesTable
            query={profiles}
            removing={remove.isPending ? remove.variables : undefined}
            removeError={remove.error}
            emptyAction={button}
            onEdit={flow.open}
            onRemove={(id) => {
              remove.mutate(id);
            }}
          />
        )}
      </section>
      <Connections
        tmdb={{ presence, set: setKey, remove: removeKey }}
        omdb={{
          presence: omdbPresence,
          set: setOmdbKey,
          remove: removeOmdbKey,
        }}
        open={connection}
        onOpen={setConnection}
      />
    </>
  );
}

function ProfileForm({
  accountId,
  save,
  profile,
  managers,
  onSaved,
  onCancel,
}: Readonly<{
  accountId: string;
  save: ReturnType<typeof useSaveProfile>;
  profile: RequestProfile | undefined;
  managers: ReturnType<typeof useDownloadManagers>;
  onSaved: (name: string) => void;
  onCancel: () => void;
}>): ReactNode {
  if (managers.status === "pending") {
    return <AsyncStatus>Loading download managers…</AsyncStatus>;
  }
  if (managers.status === "error" && managers.data === undefined) {
    return (
      <>
        <AsyncStatus kind="alert">
          The download managers could not be loaded, so no profile can be filled
          in yet.
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void managers.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  return (
    <RequestProfileForm
      accountId={accountId}
      managers={managers.data.pages.flatMap((page) => page.items)}
      profile={profile}
      pending={save.isPending}
      serverError={save.error}
      onSubmit={(input) => {
        save.mutate(
          { id: profile?.id, input },
          {
            onSuccess: (saved) => {
              onSaved(saved.name);
            },
          },
        );
      }}
      onCancel={onCancel}
    />
  );
}
