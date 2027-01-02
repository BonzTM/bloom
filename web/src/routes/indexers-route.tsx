import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  EmptyState,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import type {
  IndexerSite,
  SiteFormFields,
} from "../features/indexers/api/indexer-schemas.js";
import { AddSite } from "../features/indexers/components/add-site.js";
import { DefinitionSiteForm } from "../features/indexers/components/definition-site-form.js";
import { DefinitionsSection } from "../features/indexers/components/definitions-section.js";
import { HelperSection } from "../features/indexers/components/helper-section.js";
import {
  asksToConfirmLogin,
  describeSiteError,
} from "../features/indexers/components/indexer-errors.js";
import {
  PICTURE_ANSWER,
  pictureOf,
  PictureQuestion,
  wantsNewPicture,
} from "../features/indexers/components/picture-question.js";
import { SiteForm } from "../features/indexers/components/site-form.js";
import { SitesTable } from "../features/indexers/components/sites-table.js";
import { useSiteForm } from "../features/indexers/hooks/available-sites-queries.js";
import {
  useIndexerSites,
  useRemoveIndexerSite,
  useRetrySiteUpdate,
  useSaveIndexerSite,
  useSwitchIndexerSite,
  useTestIndexerSite,
} from "../features/indexers/hooks/indexers-queries.js";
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
import {
  accessDenial,
  ApiError,
  type PictureToRead,
} from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function IndexersRoute(): ReactNode {
  usePageTitle(pageTitle("Indexers"));
  const accountId = useSession().data?.account.id;
  return accountId === undefined ? null : (
    <IndexersPage key={accountId} accountId={accountId} />
  );
}

// The site to change, and whether its newer definition is under review.
type Subject = Readonly<{ site: IndexerSite; newer: boolean }>;

function IndexersPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const test = useTestIndexerSite(accountId);
  const remove = useRemoveIndexerSite(accountId);
  const change = useSwitchIndexerSite(accountId);
  const again = useRetrySiteUpdate(accountId);
  const moduleOn = useModuleOn(accountId, "indexers");
  const sites = useIndexerSites(accountId, moduleOn);
  const flow = useCreateFlow<Subject>(NOTHING_SENT);
  const denial = [sites, test, remove, change, again]
    .map(({ error }) => accessDenial(error))
    .find((found) => found !== undefined);
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      sites.errorUpdatedAt,
      test.submittedAt,
      remove.submittedAt,
      change.submittedAt,
      again.submittedAt,
    ),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (!moduleOn || isModuleOff(sites.error)) {
    return <IndexersAreOff />;
  }
  const items = sites.data?.pages.flatMap((page) => page.items) ?? [];
  const isEmpty = sites.data !== undefined && items.length === 0;
  const button = <CreateButton flow={flow}>Add site</CreateButton>;
  const { site: subject, newer = false } = flow.draft?.subject ?? {};
  // A test says nothing about a site that was changed or removed after it.
  const tested = test.variables?.site;
  const isCurrent = items.some(
    ({ id, revision }) => id === tested?.id && revision === tested.revision,
  );
  // Somebody else removed it while a person read its picture, or before their answer arrived.
  const isGone =
    sites.data !== undefined &&
    tested !== undefined &&
    tested.id !== remove.variables?.id &&
    !items.some(({ id }) => id === tested.id) &&
    (pictureOf(test.error) !== undefined ||
      (test.error instanceof ApiError && test.error.code === "not_found"));
  return (
    <>
      <PageHead
        title="Indexers"
        intro="The sites that Bloom can search for releases."
        action={items.length === 0 ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel
          key={flow.draft.key}
          heading={
            subject === undefined
              ? "Add a site"
              : newer
                ? `Review the newer definition of ${subject.name}`
                : `Change ${subject.name}`
          }
        >
          {subject === undefined ? (
            <AddSite
              accountId={accountId}
              onCancel={flow.cancel}
              withAPI={
                <SiteEditor
                  accountId={accountId}
                  site={undefined}
                  onSaved={flow.finish}
                  onCancel={flow.cancel}
                />
              }
              fromList={({ id }) => (
                <DefinitionSiteEditor
                  accountId={accountId}
                  definitionId={id}
                  site={undefined}
                  onSaved={flow.finish}
                  onCancel={flow.cancel}
                />
              )}
            />
          ) : subject.definition === undefined ? (
            <SiteEditor
              accountId={accountId}
              site={subject}
              onSaved={flow.finish}
              onCancel={flow.cancel}
            />
          ) : (
            <DefinitionSiteEditor
              accountId={accountId}
              definitionId={subject.definition.id}
              site={subject}
              newer={newer}
              onSaved={flow.finish}
              onCancel={flow.cancel}
            />
          )}
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      {/* The form is the one thing to do while there is no site. */}
      <section
        aria-label="Sites"
        className="card"
        hidden={isEmpty && flow.draft !== undefined}
      >
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="sites" onRetry={sites.refetch} />
        ) : sites.data === undefined ? (
          sites.isError ? (
            <LoadFailed noun="sites" onRetry={sites.refetch} />
          ) : (
            <AsyncStatus>Loading sites…</AsyncStatus>
          )
        ) : (
          <>
            {sites.isError && !sites.isFetchNextPageError ? (
              <RefreshFailed
                noun="sites"
                retrying={sites.isRefetching}
                onRetry={sites.refetch}
              />
            ) : null}
            <TestResult test={test} isCurrent={isCurrent} isGone={isGone} />
            <ActionFailed
              summary={describeSiteError(
                change.error ?? remove.error ?? again.error,
              )}
            />
            {isEmpty ? (
              <EmptyState action={button}>
                No site yet. Add one that you have an account with, and Bloom
                checks that it works.
              </EmptyState>
            ) : (
              <SitesTable
                sites={items}
                testing={test.isPending ? test.variables.site.id : undefined}
                removing={remove.isPending ? remove.variables.id : undefined}
                switching={change.isPending ? change.variables.id : undefined}
                onEdit={(site) => {
                  flow.open({ site, newer: false });
                }}
                onReview={(site) => {
                  flow.open({ site, newer: true });
                }}
                onTryAgain={(site) => {
                  if (!again.isPending) {
                    again.mutate(site);
                  }
                }}
                onSwitch={(site) => {
                  change.mutate(site);
                }}
                onTest={(site) => {
                  test.mutate({ site });
                }}
                onRemove={(site) => {
                  remove.mutate(site);
                }}
              />
            )}
            <Pager
              noun="sites"
              hasMore={sites.hasNextPage}
              loading={sites.isFetchingNextPage}
              failed={sites.isFetchNextPageError}
              onMore={sites.fetchNextPage}
            />
          </>
        )}
      </section>
      <HelperSection accountId={accountId} />
      <DefinitionsSection accountId={accountId} />
    </>
  );
}

// What the page itself sends: nothing. Each form sends for itself.
const NOTHING_SENT = { isPending: false, reset: () => undefined };

// A form with what it sent. Closing it drops its error and its waiting, so that the
// answer to one form never shows in the next one.
type EditorProps = Readonly<{
  accountId: string;
  site: IndexerSite | undefined;
  onSaved: (note: string) => void;
  onCancel: () => void;
}>;

function useSiteSave({ accountId, site, onSaved }: EditorProps) {
  const saved = useCallback(
    ({ name }: IndexerSite) => {
      onSaved(`Saved ${name}.`);
    },
    [onSaved],
  );
  const save = useSaveIndexerSite(accountId, site, saved);
  useSessionRecheck(accessDenial(save.error) !== undefined, save.submittedAt);
  return save;
}

function SiteEditor(props: EditorProps): ReactNode {
  const { site, onCancel } = props;
  const save = useSiteSave(props);
  return (
    <SiteForm
      site={site}
      pending={save.isPending}
      serverError={save.error}
      onSubmit={save.save}
      onCancel={onCancel}
    />
  );
}

function DefinitionSiteEditor({
  definitionId,
  newer = false,
  ...props
}: EditorProps &
  Readonly<{ definitionId: string; newer?: boolean }>): ReactNode {
  const { accountId, site, onCancel } = props;
  const [outdated, setOutdated] = useState<string>();
  const form = useSiteForm(
    accountId,
    site === undefined ? { definitionId } : { siteId: site.id, newer },
  );
  useSessionRecheck(
    accessDenial(form.error) !== undefined,
    form.errorUpdatedAt,
  );
  const { data } = form;
  if (data === undefined || data.problem !== undefined || form.isError) {
    return (
      <>
        {form.isError ? (
          <LoadFailed noun="fields of the site" onRetry={form.refetch} />
        ) : data !== undefined ? (
          <p role="alert">{data.problem}.</p>
        ) : (
          <AsyncStatus>Loading the fields of the site…</AsyncStatus>
        )}
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </>
    );
  }
  // Another definition is another form. What was entered for the one before goes away with it,
  // because a password of that one can be an ordinary text here.
  return (
    <div key={data.definition_checksum}>
      {outdated === undefined ||
      outdated === data.definition_checksum ? null : (
        <ReopenedNote />
      )}
      <DefinitionSiteSaver
        {...props}
        form={data}
        newer={newer}
        onReopen={() => {
          setOutdated(data.definition_checksum);
          void form.refetch();
        }}
      />
    </div>
  );
}

function ReopenedNote(): ReactNode {
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return (
    <p tabIndex={-1} ref={ref}>
      These are the fields of the definition of now. Enter your settings anew.
    </p>
  );
}

function DefinitionSiteSaver({
  form,
  newer,
  onReopen,
  ...props
}: EditorProps &
  Readonly<{
    form: SiteFormFields;
    newer: boolean;
    onReopen: () => void;
  }>): ReactNode {
  const save = useSiteSave(props);
  return (
    <DefinitionSiteForm
      form={form}
      site={props.site}
      newer={newer}
      pending={save.isPending}
      serverError={save.error}
      onSubmit={save.save}
      onCancel={props.onCancel}
      onReopen={onReopen}
    />
  );
}

function IndexersAreOff(): ReactNode {
  return (
    <>
      <PageHead title="Indexers" />
      <EmptyState
        action={
          <Link to="/admin/modules" className="btn btn-primary">
            Open Modules
          </Link>
        }
      >
        Indexers is off. Bloom calls no site, and keeps what you set up.
      </EmptyState>
    </>
  );
}

// What the last test said about its site. It stays until the next one, or until the
// site is changed or removed.
function TestResult({
  test,
  isCurrent,
  isGone,
}: Readonly<{
  test: ReturnType<typeof useTestIndexerSite>;
  isCurrent: boolean;
  isGone: boolean;
}>): ReactNode {
  const site = test.variables?.site;
  const confirmed = test.variables?.confirmed ?? false;
  const picture = pictureOf(test.error);
  const name = site?.name ?? "";
  const time = site?.definition === undefined ? "30 seconds" : "two minutes";
  return (
    <>
      <p role="status" className="create-note">
        {!isCurrent
          ? ""
          : test.isPending
            ? `Testing ${name}. This can take ${time}.`
            : test.isSuccess
              ? `${test.data.name} works.`
              : ""}
      </p>
      {isGone ? <p role="alert">{name}: It no longer exists.</p> : null}
      {isCurrent && site !== undefined && picture !== undefined ? (
        <TestPicture
          name={name}
          picture={picture}
          onAnswer={(answer) => {
            test.mutate({
              site,
              confirmed,
              picture: { ticket: picture.ticket, answer },
            });
          }}
          onNewPicture={() => {
            test.mutate({ site, confirmed });
          }}
        />
      ) : null}
      {isCurrent && test.isError && picture === undefined ? (
        <div role="alert">
          <p>
            {name}: {describeSiteError(test.error)}
          </p>
          {site !== undefined && asksToConfirmLogin(test.error) ? (
            <button
              type="button"
              onClick={() => {
                test.mutate({ site, confirmed: true });
              }}
            >
              Send this login again
            </button>
          ) : null}
          {site !== undefined && wantsNewPicture(test.error) ? (
            <button
              type="button"
              onClick={() => {
                test.mutate({ site, confirmed });
              }}
            >
              Show a new picture
            </button>
          ) : null}
        </div>
      ) : null}
    </>
  );
}

// The picture of a saved site. The test goes on with what somebody reads in it.
function TestPicture({
  name,
  picture,
  onAnswer,
  onNewPicture,
}: Readonly<{
  name: string;
  picture: PictureToRead;
  onAnswer: (answer: string) => void;
  onNewPicture: () => void;
}>): ReactNode {
  const [isMissing, setMissing] = useState(false);
  return (
    <form
      aria-label={`Picture of ${name}`}
      className="picture-of-site"
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        const entered = new FormData(event.currentTarget).get(PICTURE_ANSWER);
        if (entered === null) {
          onNewPicture(); // The browser could not show this one.
          return;
        }
        const answer = typeof entered === "string" ? entered.trim() : "";
        setMissing(answer === "");
        if (answer !== "") {
          onAnswer(answer);
        }
      }}
    >
      <h2>{name}</h2>
      <PictureQuestion
        picture={picture}
        error={isMissing ? "Enter what the picture shows." : undefined}
        onNewPicture={onNewPicture}
      />
      <button type="submit" className="btn-primary">
        Send the answer
      </button>
    </form>
  );
}
