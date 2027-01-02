import { useState, type ReactNode } from "react";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type { NotificationChannel } from "../features/notifications/api/notification-schemas.js";
import { ChannelForm } from "../features/notifications/components/channel-form.js";
import { ChannelsTable } from "../features/notifications/components/channels-table.js";
import { DeliveriesPanel } from "../features/notifications/components/deliveries-panel.js";
import {
  useChannels,
  useRemoveChannel,
  useSaveChannel,
  useTestChannel,
} from "../features/notifications/hooks/notifications-queries.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function NotificationChannelsRoute(): ReactNode {
  usePageTitle(pageTitle("Notifications"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes.
  if (accountId === undefined) {
    return null;
  }
  return (
    <ChannelsPage
      key={accountId}
      accountId={accountId}
      canSubscribePlayback={hasPermission(
        session.data?.permissions ?? [],
        permissions.statsReadAll,
      )}
    />
  );
}

function ChannelsPage({
  accountId,
  canSubscribePlayback,
}: Readonly<{ accountId: string; canSubscribePlayback: boolean }>): ReactNode {
  const channels = useChannels(accountId);
  const save = useSaveChannel(accountId);
  const remove = useRemoveChannel(accountId);
  const test = useTestChannel(accountId);
  const flow = useCreateFlow<NotificationChannel>(save);
  const [shown, setShown] = useState<string | undefined>(undefined);
  const denial =
    accessDenial(channels.error) ??
    accessDenial(save.error) ??
    accessDenial(remove.error) ??
    accessDenial(test.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      channels.errorUpdatedAt,
      save.submittedAt,
      remove.submittedAt,
      test.submittedAt,
    ),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const items = channels.data?.pages.flatMap((page) => page.items) ?? [];
  const subject = flow.draft?.subject;
  const isEmpty = channels.data !== undefined && items.length === 0;
  const button = <CreateButton flow={flow}>Add channel</CreateButton>;
  const shownChannel = items.find((channel) => channel.id === shown);
  const tested = items.find((channel) => channel.id === test.variables);
  return (
    <>
      <PageHead
        title="Notifications"
        intro="Places Bloom tells about requests and playback: a webhook, a Discord server, or an email address."
        action={isEmpty ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel
          key={flow.draft.key}
          heading={
            subject === undefined
              ? "Register a channel"
              : `Edit ${subject.name}`
          }
        >
          <ChannelForm
            channel={subject}
            canSubscribePlayback={canSubscribePlayback}
            pending={save.isPending}
            serverError={save.error}
            onSubmit={(input) => {
              save.save(
                { id: subject?.id, input },
                {
                  onSuccess: (channel) => {
                    // A test says nothing about a channel that was changed after it.
                    if (test.variables === channel.id) {
                      test.reset();
                    }
                    flow.finish(`Saved ${channel.name}.`);
                  },
                },
              );
            }}
            onCancel={flow.cancel}
          />
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      <section aria-label="Channels" className="card">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="channels" onRetry={channels.refetch} />
        ) : (
          <>
            {test.isSuccess && tested !== undefined ? (
              <AsyncStatus>
                Test message sent through {tested.name}.
              </AsyncStatus>
            ) : null}
            <ChannelsTable
              query={channels}
              removing={remove.isPending ? remove.variables : undefined}
              testing={test.isPending ? test.variables : undefined}
              actionError={
                remove.error ?? (tested === undefined ? null : test.error)
              }
              shown={shown}
              emptyAction={button}
              onEdit={flow.open}
              onTest={(id) => {
                test.mutate(id);
              }}
              onShowDeliveries={setShown}
              onRemove={(id) => {
                if (shown === id) {
                  setShown(undefined);
                }
                remove.mutate(id);
              }}
            />
          </>
        )}
      </section>
      {shownChannel === undefined ? null : (
        <section aria-labelledby="deliveries-heading" className="card">
          <h2 id="deliveries-heading">Deliveries of {shownChannel.name}</h2>
          <DeliveriesPanel
            accountId={accountId}
            channelId={shownChannel.id}
            channelName={shownChannel.name}
          />
        </section>
      )}
    </>
  );
}
