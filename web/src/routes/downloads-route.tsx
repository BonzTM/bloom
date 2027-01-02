import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { KEEP_PLACE } from "../app/keep-place.js";
import { AsyncStatus } from "../components/async-status.js";
import { EmptyState, PageHead } from "../components/create-flow.js";
import { When } from "../components/when.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import {
  DOWNLOAD_VIEWS,
  type Download,
  type DownloadView,
} from "../features/downloads/api/download-schemas.js";
import {
  afterBlockText,
  BlockQuestion,
} from "../features/downloads/components/block-question.js";
import { BlockedReleases } from "../features/downloads/components/blocked-releases.js";
import {
  describeActionError,
  nameOf,
  viewOf,
} from "../features/downloads/components/download-format.js";
import { DownloadsTable } from "../features/downloads/components/downloads-table.js";
import { RemoveQuestion } from "../features/downloads/components/remove-question.js";
import { UncertainQuestion } from "../features/downloads/components/uncertain-question.js";
import {
  useDownloadAction,
  useDownloads,
  type DownloadAction,
} from "../features/downloads/hooks/downloads-queries.js";
import {
  isModuleOff,
  useModuleOn,
} from "../features/modules/hooks/modules-queries.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// The fourth one lists releases, and not downloads.
const PAGE_VIEWS = [...DOWNLOAD_VIEWS, "blocked"] as const;

type PageView = (typeof PAGE_VIEWS)[number];

const VIEWS: Readonly<
  Record<DownloadView, Readonly<{ label: string; empty: string }>>
> = {
  attention: {
    label: "Needs you",
    empty: "Nothing needs you. What fails or is uncertain comes here.",
  },
  running: {
    label: "Running",
    empty: "No download is running.",
  },
  ended: {
    label: "Ended",
    empty: "No download has ended yet.",
  },
};

export default function DownloadsRoute(): ReactNode {
  usePageTitle(pageTitle("Downloads"));
  const session = useSession().data;
  return session === undefined || session === null ? null : (
    <DownloadsPage
      key={session.account.id}
      accountId={session.account.id}
      maySend={hasPermission(session.permissions, permissions.releasesSearch)}
      mayChangeModules={hasPermission(
        session.permissions,
        permissions.adminSettings,
      )}
    />
  );
}

type PageProps = Readonly<{
  accountId: string;
  maySend: boolean;
  mayChangeModules: boolean;
}>;

function DownloadsPage({
  accountId,
  maySend,
  mayChangeModules,
}: PageProps): ReactNode {
  const [parameters] = useSearchParams();
  const view =
    PAGE_VIEWS.find((one) => one === parameters.get("view")) ?? "running";
  const listed = view === "blocked" ? "attention" : view;
  const moduleOn = useModuleOn(accountId, "downloaders");
  const downloads = useDownloads(accountId, listed, moduleOn);
  // So nobody misses a failed one while they look at another view.
  const attention = useDownloads(accountId, "attention", moduleOn);
  const act = useDownloadAction(accountId);
  // Only the list decides about the page. An action can need one permission more.
  const denial = accessDenial(downloads.error);
  useSessionRecheck(
    denial !== undefined || accessDenial(act.error) !== undefined,
    Math.max(downloads.errorUpdatedAt, act.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (!moduleOn || isModuleOff(downloads.error)) {
    return <DownloadsAreOff mayChange={mayChangeModules} />;
  }
  return (
    <>
      <PageHead
        title="Downloads"
        intro="What Bloom sent to your download clients. Bloom does not move the files: each finished one says where the client put them."
      />
      <Views view={view} attention={countOf(attention.data?.pages[0])} />
      <section className="card" aria-labelledby="downloads-view">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="downloads" onRetry={downloads.refetch} />
        ) : view === "blocked" ? (
          <BlockedReleases accountId={accountId} />
        ) : (
          <View
            key={view}
            accountId={accountId}
            view={view}
            maySend={maySend}
            downloads={downloads}
            act={act}
          />
        )}
      </section>
    </>
  );
}

function countOf(
  page:
    Readonly<{ items: readonly unknown[]; next_cursor: string }> | undefined,
): string {
  const count = page?.items.length ?? 0;
  return count === 0
    ? ""
    : ` (${String(count)}${page?.next_cursor === "" ? "" : "+"})`;
}

function Views({
  view,
  attention,
}: Readonly<{ view: PageView; attention: string }>): ReactNode {
  return (
    <nav className="section-tabs" aria-label="Views">
      <ul>
        {PAGE_VIEWS.map((one) => (
          <li key={one}>
            <Link
              {...KEEP_PLACE}
              to={`?view=${one}`}
              className={one === view ? "active" : undefined}
              aria-current={one === view ? "true" : undefined}
            >
              {one === "blocked" ? "Blocked" : VIEWS[one].label}
              {one === "attention" ? attention : ""}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}

function View({
  accountId,
  view,
  maySend,
  downloads,
  act,
}: Readonly<{
  accountId: string;
  view: DownloadView;
  maySend: boolean;
  downloads: ReturnType<typeof useDownloads>;
  act: ReturnType<typeof useDownloadAction>;
}>): ReactNode {
  const heading = useRef<HTMLHeadingElement>(null);
  const [question, setQuestion] = useState<DownloadAction>();
  const [removing, setRemoving] = useState<Download>();
  const [note, setNote] = useState("");
  // The button of a download goes away with what it did, so the heading gets the focus.
  // That comes after the question has closed and given it back.
  useEffect(() => {
    if (note !== "") {
      heading.current?.focus();
    }
  }, [note]);
  const run = (action: DownloadAction): void => {
    setNote("");
    act.mutate(action, {
      onSuccess: (now) => {
        setNote(doneText(action, now));
      },
      onSettled: () => {
        setQuestion(undefined);
        setRemoving(undefined);
      },
    });
  };
  const choose = (action: DownloadAction): void => {
    if (action.kind === "block" || action.download.phase === "uncertain") {
      act.reset();
      setNote("");
      setQuestion(action);
    } else {
      run(action);
    }
  };
  const items = downloads.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <>
      <h2 id="downloads-view" tabIndex={-1} ref={heading}>
        {VIEWS[view].label}
      </h2>
      <p role="status" className="create-note download-look">
        {note}
      </p>
      {act.isError && question === undefined && removing === undefined ? (
        <ActionFailed
          summary={describeActionError(act.error, act.variables.download)}
        />
      ) : null}
      {question === undefined ? null : question.kind === "block" ? (
        <BlockQuestion
          name={question.download.release.name}
          more={afterBlockText(question.download)}
          pending={act.isPending}
          onConfirm={() => {
            run(question);
          }}
          onCancel={() => {
            setQuestion(undefined);
          }}
        />
      ) : (
        <UncertainQuestion
          action={question}
          pending={act.isPending}
          onConfirm={() => {
            run(question);
          }}
          onCancel={() => {
            setQuestion(undefined);
          }}
        />
      )}
      {removing === undefined ? null : (
        <RemoveQuestion
          accountId={accountId}
          download={removing}
          pending={act.isPending}
          onConfirm={(choice) => {
            run({ kind: "remove", download: removing, choice });
          }}
          onCancel={() => {
            setRemoving(undefined);
          }}
        />
      )}
      {downloads.data === undefined ? (
        downloads.isError ? (
          <LoadFailed noun="downloads" onRetry={downloads.refetch} />
        ) : (
          <AsyncStatus>Loading the downloads…</AsyncStatus>
        )
      ) : (
        <>
          {downloads.isError && !downloads.isFetchNextPageError ? (
            <>
              <RefreshFailed
                noun="downloads"
                retrying={downloads.isRefetching}
                onRetry={downloads.refetch}
              />
              <p>
                This is from{" "}
                <When
                  at={new Date(downloads.dataUpdatedAt).toISOString()}
                  past
                />
                .
              </p>
            </>
          ) : null}
          {items.length === 0 ? (
            <p>{VIEWS[view].empty}</p>
          ) : (
            <DownloadsTable
              downloads={items}
              maySend={maySend}
              busy={act.isPending}
              onChoose={choose}
              onRemove={(download) => {
                act.reset();
                setNote("");
                setRemoving(download);
              }}
            />
          )}
          <Pager
            noun="downloads"
            hasMore={downloads.hasNextPage}
            loading={downloads.isFetchingNextPage}
            failed={downloads.isFetchNextPageError}
            refreshing={act.isPending}
            onMore={downloads.fetchNextPage}
          />
        </>
      )}
    </>
  );
}

function doneText({ kind, download }: DownloadAction, now: Download): string {
  const name = nameOf(download);
  if (kind === "remove") {
    return removedText(name, now);
  }
  if (kind === "send-again" || kind === "retry") {
    return `Bloom sends ${name} again. See Running.`;
  }
  if (kind === "block") {
    return `${download.release.name} is blocked. Bloom does not send it again.`;
  }
  if (kind === "handled") {
    return `${name} is handled. You find it under Ended.`;
  }
  // It can have been sent between the last read and the click.
  return download.phase === "waiting"
    ? `Gave up ${name}. If ${download.client.name} got it at this moment, Bloom follows it again.`
    : `Gave up ${name}.`;
}

function removedText(name: string, now: Download): string {
  const {
    client,
    removed_at: removed,
    handled_how: how,
    files_unclear: unclear,
  } = now;
  const place = `You find it under ${VIEWS[viewOf(now)].label}.`;
  if (removed !== undefined && how === "files_deleted") {
    return `Bloom removed ${name} at ${client.name}, with its files. ${place}`;
  }
  if (removed !== undefined && unclear === true) {
    return `Bloom removed ${name} at ${client.name}, and has not seen that its files are gone. ${place}`;
  }
  if (removed !== undefined && how === "files_trashed") {
    return `Bloom removed ${name} at ${client.name}, and its files are in the trash there. ${place}`;
  }
  if (removed !== undefined) {
    return `Bloom removed ${name} at ${client.name}, and its files are still there. ${place}`;
  }
  return how === "paused"
    ? `Bloom paused ${name} at ${client.name}. ${place}`
    : `${client.name} gave no clear answer about ${name}. The list says soon how it went.`;
}

function DownloadsAreOff({
  mayChange,
}: Readonly<{ mayChange: boolean }>): ReactNode {
  return (
    <>
      <PageHead title="Downloads" />
      <EmptyState
        action={
          mayChange ? (
            <Link to="/admin/modules" className="btn btn-primary">
              Open Modules
            </Link>
          ) : undefined
        }
      >
        Downloaders is off. Bloom calls no client, and the clients go on with
        what they have.
      </EmptyState>
    </>
  );
}
