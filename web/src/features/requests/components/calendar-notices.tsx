import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import { When } from "../../../components/when.js";
import { useNow } from "../../../lib/react/use-now.js";
import type { Calendar } from "../api/calendar-schemas.js";

// Bloom reads every title within a day. The hour more is for the read itself.
const OLD_AFTER_MS = 25 * 60 * 60 * 1000;

const FAILURES: Readonly<Record<NonNullable<Calendar["failure"]>, string>> = {
  not_configured:
    "Bloom has no TMDB token, so it cannot read new release dates.",
  unauthorized: "TMDB refuses the token, so Bloom cannot read release dates.",
  unavailable:
    "TMDB does not answer. Bloom tries again within about 15 minutes.",
};

type NoticesProps = Readonly<{ calendar: Calendar; canSetToken: boolean }>;

// How far the calendar can be trusted: its age, and what is missing in it.
export function CalendarNotices({
  calendar,
  canSetToken,
}: NoticesProps): ReactNode {
  return (
    <div className="calendar-notices">
      <CalendarProblem calendar={calendar} canSetToken={canSetToken} />
      <CalendarAge readAt={calendar.read_at} />
      {calendar.left_out > 0 ? (
        <p>
          {count(calendar.left_out)} left out, because Bloom reads the dates of
          at most 1,000 titles.
        </p>
      ) : null}
      {calendar.skipped > 0 ? (
        <p>
          {count(calendar.skipped)} skipped, because TMDB had no usable answer.
          Dates from before stay.
        </p>
      ) : null}
      {calendar.truncated ? (
        <p>This month has more than 5,000 dates. The last ones are missing.</p>
      ) : null}
    </div>
  );
}

function CalendarProblem({ calendar, canSetToken }: NoticesProps): ReactNode {
  const now = useNow();
  const old =
    calendar.read_at !== null &&
    now - Date.parse(calendar.read_at) > OLD_AFTER_MS;
  if (calendar.failure === null && !old) {
    return null;
  }
  const tokenFails =
    calendar.failure === "not_configured" ||
    calendar.failure === "unauthorized";
  return (
    <div className="stale-warning">
      <AsyncStatus kind="alert">
        {calendar.failure === null
          ? "These dates are older than a day."
          : FAILURES[calendar.failure]}
        {calendar.read_at === null ? "" : " The last known dates stay."}
      </AsyncStatus>
      {canSetToken && tokenFails ? (
        <Link to="/admin/request-profiles">Check the TMDB token</Link>
      ) : null}
    </div>
  );
}

function CalendarAge({
  readAt,
}: Readonly<{ readAt: string | null }>): ReactNode {
  if (readAt === null) {
    return <p>Bloom has not read any release dates yet.</p>;
  }
  return (
    <p>
      Dates from TMDB, read <When at={readAt} />.
    </p>
  );
}

function count(titles: number): string {
  return titles === 1 ? "1 title is" : `${titles.toLocaleString()} titles are`;
}
