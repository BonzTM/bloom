import { useId, type ReactNode } from "react";
import {
  mediaKindSchema,
  requestSortSchema,
  requestStatusSchema,
  type MediaKind,
  type Requester,
  type RequestSort,
  type RequestStatus,
} from "../api/requests-schemas.js";
import type { RequestsFilter } from "../api/requests-api.js";
import { kindLabel, statusLabel } from "./request-format.js";

export type FilterChoice = Readonly<{
  status: RequestStatus | "all";
  kind: MediaKind | "all";
  requesterId: string;
  sort: RequestSort;
}>;

export function toRequestsFilter(choice: FilterChoice): RequestsFilter {
  return {
    ...(choice.status === "all" ? {} : { status: choice.status }),
    ...(choice.kind === "all" ? {} : { kind: choice.kind }),
    ...(choice.requesterId === "" ? {} : { requesterId: choice.requesterId }),
    ...(choice.sort === "newest" ? {} : { sort: choice.sort }),
  };
}

type RequestFiltersProps = Readonly<{
  value: FilterChoice;
  onChange: (value: FilterChoice) => void;
  // People to choose from; absent on a page that lists one person's requests.
  requesters?: readonly Requester[];
}>;

const SORT_LABELS: Readonly<Record<RequestSort, string>> = {
  newest: "Newest first",
  oldest: "Oldest first",
};

export function RequestFilters({
  value,
  onChange,
  requesters,
}: RequestFiltersProps): ReactNode {
  return (
    <div className="request-filters" role="group" aria-label="Filter requests">
      <Choice
        label="Status"
        value={value.status}
        options={[
          ["all", "All statuses"],
          ...requestStatusSchema.options.map(
            (status) => [status, statusLabel(status)] as const,
          ),
        ]}
        onChange={(next) => {
          onChange({
            ...value,
            status: next === "all" ? "all" : requestStatusSchema.parse(next),
          });
        }}
      />
      <Choice
        label="Kind"
        value={value.kind}
        options={[
          ["all", "All kinds"],
          ...mediaKindSchema.options.map(
            (kind) => [kind, kindLabel(kind)] as const,
          ),
        ]}
        onChange={(next) => {
          onChange({
            ...value,
            kind: next === "all" ? "all" : mediaKindSchema.parse(next),
          });
        }}
      />
      {requesters === undefined ? null : (
        <Choice
          label="Requester"
          value={value.requesterId}
          options={[
            ["", "Everyone"],
            ...requesters.map(
              (person) =>
                [
                  person.account_id,
                  person.username === "" ? "Unknown" : person.username,
                ] as const,
            ),
          ]}
          onChange={(next) => {
            onChange({ ...value, requesterId: next });
          }}
        />
      )}
      <Choice
        label="Sort"
        value={value.sort}
        options={requestSortSchema.options.map(
          (sort) => [sort, SORT_LABELS[sort]] as const,
        )}
        onChange={(next) => {
          onChange({ ...value, sort: requestSortSchema.parse(next) });
        }}
      />
    </div>
  );
}

function Choice({
  label,
  value,
  options,
  onChange,
}: Readonly<{
  label: string;
  value: string;
  options: readonly (readonly [string, string])[];
  onChange: (value: string) => void;
}>): ReactNode {
  const id = useId();
  return (
    <div>
      <label htmlFor={id}>{label}</label>
      <select
        id={id}
        value={value}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      >
        {options.map(([key, text]) => (
          <option key={key} value={key}>
            {text}
          </option>
        ))}
      </select>
    </div>
  );
}
