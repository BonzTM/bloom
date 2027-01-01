import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { Link, useParams } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import { When } from "../components/when.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import {
  MAX_REPORT_TEXT,
  reportIdSchema,
  type ProblemReportDetail,
} from "../features/reports/api/reports-schemas.js";
import {
  changeFailure,
  PROBLEM_LABELS,
  REPORT_FULL,
  subjectLabel,
} from "../features/reports/components/report-format.js";
import {
  useReport,
  useReportChange,
  type ReportReader,
} from "../features/reports/hooks/reports-queries.js";
import { LoadFailed } from "../features/requests/components/list-states.js";
import { accessDenial, ApiError } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { NotFoundRoute } from "./not-found-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// One report with its comments. Somebody else's report looks like none.
export default function ProblemReportRoute(): ReactNode {
  const { reportId } = useParams();
  const session = useSession().data;
  const id = reportIdSchema.safeParse(reportId);
  if (!id.success) {
    return <NotFoundRoute />;
  }
  return session == null ? null : (
    <ReportPage
      key={`${session.account.id}:${id.data}`}
      accountId={session.account.id}
      reportId={id.data}
      handles={hasPermission(session.permissions, permissions.reportsManage)}
    />
  );
}

type ReportPageProps = Readonly<{
  accountId: string;
  reportId: string;
  handles: boolean;
}>;

function ReportPage({
  accountId,
  reportId,
  handles,
}: ReportPageProps): ReactNode {
  const reader = { accountId, handles };
  const query = useReport(reader, reportId);
  usePageTitle(pageTitle(query.data?.title ?? "Problem report"));
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (query.error instanceof ApiError && query.error.status === 404) {
    return <NotFoundRoute />;
  }
  if (query.status === "pending") {
    return <AsyncStatus>Loading the report…</AsyncStatus>;
  }
  if (query.data === undefined) {
    return (
      <>
        <h1>Problem report</h1>
        <LoadFailed noun="report" onRetry={query.refetch} />
      </>
    );
  }
  return (
    <>
      <p>
        <Link to="/problem-reports">All problem reports</Link>
      </p>
      <h1>{subjectLabel(query.data)}</h1>
      <ReportFacts report={query.data} />
      <section aria-labelledby="description-heading" className="card">
        <h2 id="description-heading">Description</h2>
        <p className="report-text">{query.data.text}</p>
      </section>
      <Comments report={query.data} />
      <Answer reader={reader} report={query.data} />
    </>
  );
}

function ReportFacts({
  report,
}: Readonly<{ report: ProblemReportDetail }>): ReactNode {
  return (
    <dl className="facts">
      <div>
        <dt>Problem</dt>
        <dd>{PROBLEM_LABELS[report.problem]}</dd>
      </div>
      <div>
        <dt>State</dt>
        <dd>
          {report.resolved_at === undefined ? (
            "Open"
          ) : (
            <>
              Resolved <When at={report.resolved_at} />
            </>
          )}
        </dd>
      </div>
      <div>
        <dt>Reported by</dt>
        <dd>{report.is_own ? "You" : report.reporter_username}</dd>
      </div>
      <div>
        <dt>Reported</dt>
        <dd>
          <When at={report.created_at} />
        </dd>
      </div>
    </dl>
  );
}

function Comments({
  report,
}: Readonly<{ report: ProblemReportDetail }>): ReactNode {
  return (
    <section aria-labelledby="comments-heading" className="card">
      <h2 id="comments-heading">Comments</h2>
      {report.comment_count > report.comments.length ? (
        <p>
          The newest {report.comments.length} of {report.comment_count}{" "}
          comments.
        </p>
      ) : null}
      {report.comments.length === 0 ? (
        <p>No comments yet.</p>
      ) : (
        <ul className="report-comments">
          {report.comments.map((comment) => (
            <li key={comment.id}>
              <p>
                <strong>
                  {comment.is_own
                    ? "You"
                    : comment.author_username === ""
                      ? "Deleted account"
                      : comment.author_username}
                </strong>{" "}
                <When at={comment.created_at} />
              </p>
              <p className="report-text">{comment.text}</p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

const DONE = {
  comment: "Your comment is sent.",
  resolve: "The report is resolved.",
  reopen: "The report is open again.",
} as const;

// Comments, and the change of state for a handler. It stays mounted through each
// answer of the server, so that a draft and the focus survive.
function Answer({
  reader,
  report,
}: Readonly<{
  reader: ReportReader;
  report: ProblemReportDetail;
}>): ReactNode {
  const change = useReportChange(reader, report.id);
  const [done, setDone] = useState<keyof typeof DONE>();
  const [last, setLast] = useState<keyof typeof DONE>();
  const failure = changeFailure(change.error, last);
  const action = report.resolved_at === undefined ? "resolve" : "reopen";
  function send(
    kind: keyof typeof DONE,
    request: Parameters<typeof change.mutate>[0],
    onSuccess?: () => void,
  ): void {
    if (change.isPending) {
      return;
    }
    setDone(undefined);
    setLast(kind);
    change.mutate(request, {
      onSuccess: () => {
        setDone(kind);
        onSuccess?.();
      },
    });
  }
  return (
    <section aria-label="Answer" className="card">
      {report.can_comment ? (
        <CommentForm
          pending={change.isPending}
          onSend={(text, onSent) => {
            send("comment", (api) => api.comment(report.id, text), onSent);
          }}
        >
          {reader.handles ? (
            <button
              type="button"
              className="btn-primary"
              aria-disabled={change.isPending}
              onClick={() => {
                send(action, (api) => api.change(report.id, action));
              }}
            >
              {action === "resolve" ? "Resolve" : "Open again"}
            </button>
          ) : null}
        </CommentForm>
      ) : (
        <p>{REPORT_FULL}</p>
      )}
      {failure === undefined ? null : <p role="alert">{failure.message}</p>}
      <p role="status">{done === undefined ? "" : DONE[done]}</p>
    </section>
  );
}

// children are more buttons for the same row.
function CommentForm({
  pending,
  children,
  onSend,
}: Readonly<{
  pending: boolean;
  children: ReactNode;
  onSend: (text: string, onSent: () => void) => void;
}>): ReactNode {
  const id = useId();
  const field = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState("");
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const comment = text.trim();
    if (comment === "") {
      return;
    }
    onSend(comment, () => {
      // What the person typed since then is the next comment.
      setText((current) => (current.trim() === comment ? "" : current));
      field.current?.focus();
    });
  }
  return (
    <form aria-label="Comment" onSubmit={handleSubmit}>
      <div className="field">
        <label htmlFor={`${id}-comment`}>Add a comment</label>
        <textarea
          id={`${id}-comment`}
          ref={field}
          rows={3}
          maxLength={MAX_REPORT_TEXT}
          value={text}
          onChange={(event) => {
            setText(event.target.value);
          }}
        />
      </div>
      <div className="form-actions">
        <button
          type="submit"
          aria-disabled={pending}
          disabled={text.trim() === ""}
        >
          Send comment
        </button>
        {children}
      </div>
    </form>
  );
}
