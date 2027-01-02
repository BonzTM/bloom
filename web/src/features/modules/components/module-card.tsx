import { useId, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "../../../lib/api/errors.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import type { Module } from "../api/modules-api.js";
import { missingOf, type useSwitchModule } from "../hooks/modules-queries.js";

type Known = Readonly<{
  label: string;
  about: string;
  page?: Readonly<{ to: string; label: string }>;
}>;

const KNOWN: Readonly<Record<string, Known>> = {
  indexers: {
    label: "Indexers",
    about:
      "Connects Bloom to the sites that list releases. While it is off, Bloom calls none of them and keeps what you set up.",
    page: { to: "/admin/indexers", label: "Set up indexers" },
  },
  downloaders: {
    label: "Downloaders",
    about:
      "Connects Bloom to your download clients. It sends them releases from a search, and follows the downloads. It needs Indexers. While it is off, Bloom calls no client and keeps what you set up.",
    page: { to: "/admin/download-clients", label: "Set up download clients" },
  },
};

function moduleLabel(name: string): string {
  return KNOWN[name]?.label ?? name;
}

const STATES: Readonly<
  Record<Module["status"], Readonly<{ label: string; badge: string }>>
> = {
  off: { label: "Off", badge: "badge-neutral" },
  starting: { label: "Starting", badge: "badge-info" },
  on: { label: "On", badge: "badge-success" },
  stopping: { label: "Still stopping", badge: "badge-warning" },
};

const DOES_NOT_WORK = { label: "Does not work", badge: "badge-danger" };

const DETAILS: Readonly<Partial<Record<Module["status"], string>>> = {
  starting: "It starts within a few seconds.",
  stopping:
    "No new call starts. One that was under way ends within 30 seconds.",
};

// One module with its switch. The answer to a switch takes about 4 seconds, because
// it comes when every process of Bloom knows the change, so the card says that.
export function ModuleCard({
  module,
  change,
  known: isKnown,
}: Readonly<{
  module: Module;
  // Whether the state is from the last reading, and not from before it.
  known: boolean;
  change: ReturnType<typeof useSwitchModule>;
}>): ReactNode {
  const headingId = useId();
  const known = KNOWN[module.name];
  const label = moduleLabel(module.name);
  const mine = change.variables?.name === module.name;
  const working = mine && change.isPending;
  const missing = missingOf(module).map(moduleLabel).join(", ");
  const state = missing === "" ? STATES[module.status] : DOES_NOT_WORK;
  const turning = change.variables?.enabled === true ? "on" : "off";
  return (
    <section className="card panel" aria-labelledby={headingId}>
      <div className="section-head">
        <h2 id={headingId}>{label}</h2>
        <span className={`badge ${state.badge}`}>{state.label}</span>
      </div>
      {known === undefined ? null : (
        <p className="section-intro">{known.about}</p>
      )}
      <div className="stack">
        <span className="row-actions">
          <button
            type="button"
            className={module.enabled ? undefined : "btn-primary"}
            aria-disabled={change.isPending}
            onClick={() => {
              if (!change.isPending) {
                change.mutate({ name: module.name, enabled: !module.enabled });
              }
            }}
          >
            {working
              ? `Turning ${turning}…`
              : module.enabled
                ? "Turn off"
                : "Turn on"}{" "}
            <span className="visually-hidden">{label}</span>
          </button>
          {module.enabled && missing === "" && known?.page !== undefined ? (
            <Link to={known.page.to} className="btn">
              {known.page.label}
            </Link>
          ) : null}
        </span>
        {missing === "" ? null : (
          <p>
            It is turned on, but it does not work, because it needs {missing}.
            Turn on {missing} to use it again.
          </p>
        )}
        <p role="status" className="field-hint">
          {working
            ? "This takes about 4 seconds, until every part of Bloom knows it."
            : DETAILS[module.status]}
        </p>
        {mine && change.isError ? (
          <SwitchFailure
            error={change.error}
            label={label}
            wanted={change.variables.enabled}
            enabled={isKnown ? module.enabled : undefined}
          />
        ) : null}
      </div>
    </section>
  );
}

// Without an answer, the switch can have worked all the same. The state was read again
// before this shows, so it tells which of both happened.
function SwitchFailure({
  error,
  label,
  wanted,
  enabled,
}: Readonly<{
  error: unknown;
  label: string;
  wanted: boolean;
  enabled: boolean | undefined;
}>): ReactNode {
  if (!isAnswerLost(error)) {
    return <p role="alert">{describeSwitchError(error)}</p>;
  }
  if (enabled === undefined) {
    return (
      <p role="alert">
        Bloom did not answer, so it is not known whether {label} was switched.
      </p>
    );
  }
  const state = enabled ? "on" : "off";
  return enabled === wanted ? (
    <p role="status">
      The answer got lost, but {label} is {state}.
    </p>
  ) : (
    <p role="alert">
      Bloom did not answer, and {label} is still {state}. Try again.
    </p>
  );
}

function isAnswerLost(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.kind !== "http" || (error.status ?? 0) >= 500)
  );
}

function describeSwitchError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    const others = error.modules.map(moduleLabel).join(", ");
    switch (error.code) {
      case "module_missing":
        return `It needs ${others}. Turn that on first.`;
      case "module_in_use":
        return `${others} needs it. Turn that off first.`;
      case "module_switched_again":
        return "Somebody else switched it in the meantime. What you see is its state now.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "The module could not be switched.");
}
