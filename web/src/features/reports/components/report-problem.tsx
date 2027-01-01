import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { Link } from "react-router-dom";
import { NavIcon } from "../../../app/nav-icons.js";
import { ModalDialog } from "../../../components/modal-dialog.js";
import { useHeldSeasons } from "../../requests/hooks/requests-queries.js";
import {
  MAX_REPORT_TEXT,
  problemKindSchema,
  type CreateReportInput,
} from "../api/reports-schemas.js";
import { useCreateReport } from "../hooks/reports-queries.js";
import {
  PROBLEM_LABELS,
  reportFailure,
  type ReportFailure,
} from "./report-format.js";

type ReportProblemProps = Readonly<{
  accountId: string;
  kind: "movie" | "series";
  providerId: string;
  title: string;
}>;

// Opens in a modal overlay from an action button in the title header.
export function ReportProblem(props: ReportProblemProps): ReactNode {
  const [open, setOpen] = useState(false);
  const [sent, setSent] = useState<string>();
  const button = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(false);
  useEffect(() => {
    if (wasOpen.current && !open) {
      button.current?.focus();
    }
    wasOpen.current = open;
  }, [open]);
  return (
    <div className="report-problem">
      <button
        type="button"
        ref={button}
        className="btn-report"
        aria-label="Report a problem"
        aria-haspopup="dialog"
        title="Report a problem"
        onClick={() => {
          setSent(undefined);
          setOpen(true);
        }}
      >
        <NavIcon name="alert-triangle" />
      </button>
      <p role="status">
        {sent === undefined ? (
          ""
        ) : (
          <>
            Thank you. Your report is sent.{" "}
            <Link to={`/problem-reports/${sent}`}>Open the report</Link>
          </>
        )}
      </p>
      {open ? (
        <ModalDialog
          title="Report a problem"
          closeLabel="Close problem report dialog"
          onClose={() => {
            setOpen(false);
          }}
        >
          <ReportForm
            {...props}
            onCancel={() => {
              setOpen(false);
            }}
            onSent={(reportId) => {
              setOpen(false);
              setSent(reportId);
            }}
          />
        </ModalDialog>
      ) : null}
    </div>
  );
}

type ReportFormProps = ReportProblemProps &
  Readonly<{
    onCancel: () => void;
    onSent: (reportId: string) => void;
  }>;

function ReportForm({
  accountId,
  kind,
  providerId,
  title,
  onCancel,
  onSent,
}: ReportFormProps): ReactNode {
  const id = useId();
  const create = useCreateReport(accountId);
  const [failure, setFailure] = useState<ReportFailure>();
  const form = useRef<HTMLFormElement>(null);
  const first = useRef<HTMLSelectElement>(null);
  useEffect(() => {
    first.current?.focus();
  }, []);

  function show(next: ReportFailure | undefined): void {
    setFailure(next);
    const field = form.current?.elements.namedItem(next?.field ?? "");
    if (field instanceof HTMLElement) {
      field.focus();
    }
  }
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (create.isPending) {
      return;
    }
    const result = readReport(new FormData(event.currentTarget), {
      kind,
      provider_id: providerId,
    });
    show(result.failure);
    if (result.input !== undefined) {
      create.mutate(result.input, {
        onSuccess: (report) => {
          onSent(report.id);
        },
        onError: (error) => {
          show(reportFailure(error));
        },
      });
    }
  }
  // Only the field that is wrong says so, with the sentence that explains it.
  const state = (field: string) =>
    failure?.field === field
      ? { "aria-invalid": true, "aria-describedby": `${id}-error` }
      : {};

  return (
    <form
      ref={form}
      aria-label={`Report a problem with ${title}`}
      aria-busy={create.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      <div className="field">
        <label htmlFor={`${id}-problem`}>What is wrong?</label>
        <select
          id={`${id}-problem`}
          ref={first}
          name="problem"
          defaultValue="video"
        >
          {problemKindSchema.options.map((option) => (
            <option key={option} value={option}>
              {PROBLEM_LABELS[option]}
            </option>
          ))}
        </select>
      </div>
      {kind === "series" ? (
        <SeasonFields
          accountId={accountId}
          providerId={providerId}
          state={state}
        />
      ) : null}
      <div className="field">
        <label htmlFor={`${id}-text`}>Describe the problem</label>
        <textarea
          id={`${id}-text`}
          name="text"
          rows={4}
          maxLength={MAX_REPORT_TEXT}
          {...state("text")}
        />
      </div>
      {failure === undefined ? null : (
        <p role="alert" id={`${id}-error`}>
          {failure.message}
        </p>
      )}
      <div className="form-actions">
        {/* A disabled button would lose the focus while the report is sent. */}
        <button
          type="submit"
          className="btn-primary"
          aria-disabled={create.isPending}
        >
          {create.isPending ? "Sending…" : "Send report"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
      <p className="row-detail">
        Only you and the people who handle reports can read it.
      </p>
    </form>
  );
}

type FieldState = (field: string) => Readonly<{
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
}>;

// A report about the whole series works also while the seasons load, and when
// they cannot be loaded.
function SeasonFields({
  accountId,
  providerId,
  state,
}: Readonly<{
  accountId: string;
  providerId: string;
  state: FieldState;
}>): ReactNode {
  const id = useId();
  const seasons = useHeldSeasons(accountId, providerId, true).data ?? [];
  const [season, setSeason] = useState("");
  return (
    <>
      <div className="field">
        <label htmlFor={`${id}-season`}>Season</label>
        <select
          id={`${id}-season`}
          name="season"
          value={season}
          onChange={(event) => {
            setSeason(event.target.value);
          }}
          {...state("season")}
        >
          <option value="">The whole series</option>
          {seasons.map((item) => (
            <option key={item.number} value={item.number}>
              {item.number === 0 ? "Specials" : `Season ${String(item.number)}`}
            </option>
          ))}
        </select>
      </div>
      {season === "" ? null : (
        <div className="field">
          <label htmlFor={`${id}-episode`}>Episode number (optional)</label>
          <input
            id={`${id}-episode`}
            name="episode"
            inputMode="numeric"
            {...state("episode")}
          />
        </div>
      )}
    </>
  );
}

type ReadReport =
  | Readonly<{ input: CreateReportInput; failure?: undefined }>
  | Readonly<{ input?: undefined; failure: ReportFailure }>;

function readReport(
  data: FormData,
  subject: Pick<CreateReportInput, "kind" | "provider_id">,
): ReadReport {
  const text = (name: string): string => {
    const value = data.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const season = text("season");
  const episode = text("episode");
  if (!/^[0-9]{0,5}$/.test(episode)) {
    return {
      failure: { field: "episode", message: "Enter the episode as a number." },
    };
  }
  if (text("text") === "") {
    return { failure: { field: "text", message: "Describe the problem." } };
  }
  return {
    input: {
      ...subject,
      problem: problemKindSchema.parse(text("problem")),
      text: text("text"),
      ...(season === "" ? {} : { season: Number(season) }),
      ...(season === "" || episode === "" ? {} : { episode: Number(episode) }),
    },
  };
}
