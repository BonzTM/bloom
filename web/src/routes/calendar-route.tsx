import type { ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { KEEP_PLACE } from "../app/keep-place.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type { Calendar } from "../features/requests/api/calendar-schemas.js";
import { CalendarDays } from "../features/requests/components/calendar-days.js";
import {
  localDay,
  readMonth,
  shiftMonth,
} from "../features/requests/components/calendar-month.js";
import { CalendarNotices } from "../features/requests/components/calendar-notices.js";
import {
  LoadFailed,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { useCalendar } from "../features/requests/hooks/browse-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { useNow } from "../lib/react/use-now.js";
import { formatMonth } from "../lib/when.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// When the titles that people want come out, a month at a time.
export default function CalendarRoute(): ReactNode {
  usePageTitle(pageTitle("Calendar"));
  const session = useSession();
  const accountId = session.data?.account.id;
  if (accountId === undefined) {
    return null;
  }
  return (
    <CalendarPage
      key={accountId}
      accountId={accountId}
      canSetToken={hasPermission(
        session.data?.permissions ?? [],
        permissions.adminSettings,
      )}
      linkTitles={hasPermission(
        session.data?.permissions ?? [],
        permissions.requestsCreate,
      )}
    />
  );
}

type PageProps = Readonly<{
  accountId: string;
  canSetToken: boolean;
  linkTitles: boolean;
}>;

function CalendarPage({
  accountId,
  canSetToken,
  linkTitles,
}: PageProps): ReactNode {
  const [params] = useSearchParams();
  const today = localDay(useNow());
  const month = readMonth(params.get("month"), today);
  const query = useCalendar(accountId, month);
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <h1>Calendar</h1>
      <p className="page-intro">
        When your titles and the series in the library come out.
      </p>
      <MonthControls month={month} current={today.slice(0, 7)} />
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed noun="calendar" onRetry={query.refetch} />
      ) : (
        <Month
          query={query}
          month={month}
          today={today}
          canSetToken={canSetToken}
          linkTitles={linkTitles}
        />
      )}
    </>
  );
}

// The links keep their place, so the keyboard stays on them from month to month.
function MonthControls({
  month,
  current,
}: Readonly<{ month: string; current: string }>): ReactNode {
  const previous = shiftMonth(month, -1);
  const next = shiftMonth(month, 1);
  return (
    <div className="calendar-head">
      <h2 aria-live="polite">{formatMonth(month)}</h2>
      <nav aria-label="Months">
        <Link className="btn" {...KEEP_PLACE} to={`?month=${previous}`}>
          <span aria-hidden="true">‹</span> Previous
          <span className="visually-hidden">, {formatMonth(previous)}</span>
        </Link>
        <Link
          className="btn"
          {...KEEP_PLACE}
          to="/calendar"
          aria-current={month === current ? "true" : undefined}
        >
          This month
        </Link>
        <Link className="btn" {...KEEP_PLACE} to={`?month=${next}`}>
          Next <span aria-hidden="true">›</span>
          <span className="visually-hidden">, {formatMonth(next)}</span>
        </Link>
      </nav>
    </div>
  );
}

type MonthProps = Readonly<{
  query: ReturnType<typeof useCalendar>;
  month: string;
  today: string;
  canSetToken: boolean;
  linkTitles: boolean;
}>;

function Month({
  query,
  month,
  today,
  canSetToken,
  linkTitles,
}: MonthProps): ReactNode {
  if (query.status === "pending") {
    return <AsyncStatus>Loading the calendar…</AsyncStatus>;
  }
  if (query.data === undefined) {
    return <LoadFailed noun="calendar" onRetry={query.refetch} />;
  }
  return (
    <>
      {query.isError ? (
        <RefreshFailed
          noun="calendar"
          retrying={query.isRefetching}
          onRetry={query.refetch}
        />
      ) : null}
      <CalendarNotices calendar={query.data} canSetToken={canSetToken} />
      <Releases
        calendar={query.data}
        month={month}
        today={today}
        linkTitles={linkTitles}
      />
    </>
  );
}

function Releases({
  calendar,
  month,
  today,
  linkTitles,
}: Readonly<{
  calendar: Calendar;
  month: string;
  today: string;
  linkTitles: boolean;
}>): ReactNode {
  if (calendar.items.length === 0) {
    return (
      <p>
        {month < today.slice(0, 7)
          ? `Bloom has no release dates for ${formatMonth(month)}. It keeps past dates for about two months.`
          : `Nothing that you can see comes out in ${formatMonth(month)} so far.`}
      </p>
    );
  }
  return (
    <CalendarDays
      key={month}
      month={month}
      today={today}
      entries={calendar.items}
      linkTitles={linkTitles}
    />
  );
}
